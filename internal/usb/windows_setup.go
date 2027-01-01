package usb

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
)

// WindowsSetup sind die Voreinstellungen für die Windows-Installation. fpt schreibt sie als Antwortdatei
// (autounattend.xml) auf den Stick; Windows Setup liest sie beim Start vom Stick. Das Laufwerk, auf dem Windows
// landet, steht nie darin: Das wählt immer der Benutzer im Setup.
type WindowsSetup struct {
	SkipRequirements bool   // Windows 11 auch ohne TPM 2.0, Secure Boot, 4 GB RAM und passenden Prozessor
	LocalUser        string // lokales Konto mit diesem Namen, ohne Microsoft-Konto
	SkipPrivacy      bool   // Datenschutzfragen überspringen, alles auf die sparsamste Einstellung
	NoBitLocker      bool   // Laufwerk nicht von selbst verschlüsseln
	Region           string // z. B. „de-AT“, siehe WindowsRegions
	ComputerName     string
	Repair           bool // nichts installieren: fpt starten, das ein kaputtes Windows repariert
}

// WindowsRegion fasst Sprache, Tastatur und Zeitzone eines Landes zusammen.
type WindowsRegion struct{ ID, Name, Keyboard, TimeZone string }

// WindowsRegions: Kennungen laut Microsoft (Sprachkennung:Tastaturbelegung, Namen der Zeitzonen).
var WindowsRegions = []WindowsRegion{
	{"de-AT", "Österreich", "0c07:00000407", "W. Europe Standard Time"},
	{"de-DE", "Deutschland", "0407:00000407", "W. Europe Standard Time"},
	{"de-CH", "Schweiz", "0807:00000807", "W. Europe Standard Time"},
	{"en-GB", "Großbritannien", "0809:00000809", "GMT Standard Time"},
	{"en-US", "USA (Ostküste)", "0409:00000409", "Eastern Standard Time"},
	{"es-ES", "Spanien", "0c0a:0000040a", "Romance Standard Time"},
	{"fr-FR", "Frankreich", "040c:0000040c", "Romance Standard Time"},
	{"it-IT", "Italien", "0410:00000410", "W. Europe Standard Time"},
	{"nl-NL", "Niederlande", "0413:00020409", "W. Europe Standard Time"},
	{"pl-PL", "Polen", "0415:00000415", "Central European Standard Time"},
}

func windowsRegion(id string) *WindowsRegion {
	for i := range WindowsRegions {
		if strings.EqualFold(WindowsRegions[i].ID, id) {
			return &WindowsRegions[i]
		}
	}
	return nil
}

func regionIDs() string {
	ids := make([]string, len(WindowsRegions))
	for i, r := range WindowsRegions {
		ids[i] = r.ID
	}
	return strings.Join(ids, ", ")
}

// Empty: keine Voreinstellung gewählt, es braucht keine Antwortdatei.
func (s WindowsSetup) Empty() bool { return s == WindowsSetup{} }

// Check prüft die Eingaben, bevor der Stick gelöscht wird.
func (s WindowsSetup) Check() error {
	if s.Repair && s != (WindowsSetup{Repair: true}) {
		return fmt.Errorf("Ein Reparatur-Stick installiert nichts. Bitte ohne die Voreinstellungen für die Installation erstellen")
	}
	if s.LocalUser != "" {
		if err := checkWindowsUser(s.LocalUser); err != nil {
			return err
		}
	}
	if s.Region != "" && windowsRegion(s.Region) == nil {
		return fmt.Errorf("Region %q kennt fpt nicht. Möglich sind: %s", s.Region, regionIDs())
	}
	if n := s.ComputerName; n != "" {
		digits := true
		for _, r := range n {
			if !(r == '-' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
				return fmt.Errorf("Der Computername darf nur Buchstaben ohne Umlaute, Ziffern und Bindestriche enthalten")
			}
			digits = digits && r >= '0' && r <= '9'
		}
		if len(n) > 15 || digits || strings.HasPrefix(n, "-") || strings.HasSuffix(n, "-") {
			return fmt.Errorf("Der Computername darf höchstens 15 Zeichen haben, nicht nur aus Ziffern bestehen und nicht mit einem Bindestrich beginnen oder enden")
		}
	}
	return nil
}

// reservedUsers: Diese Namen vergibt Windows selbst.
var reservedUsers = []string{"administrator", "guest", "gast", "defaultaccount", "defaultuser0", "wdagutilityaccount", "system", "none", "network", "local service", "network service", "krbtgt"}

func checkWindowsUser(n string) error {
	if len(utf16.Encode([]rune(n))) > 20 || strings.TrimSpace(n) != n || strings.HasSuffix(n, ".") {
		return fmt.Errorf("Der Benutzername darf höchstens 20 Zeichen haben und nicht mit einem Punkt oder Leerzeichen enden")
	}
	for _, r := range n {
		// % ^ & ! und Anführungszeichen hätten in der Befehlszeile eine eigene Bedeutung
		if unicode.IsControl(r) || strings.ContainsRune(`"/\[]:;|=,+*?<>@%^&!`, r) {
			return fmt.Errorf("Der Benutzername darf das Zeichen %q nicht enthalten", string(r))
		}
	}
	for _, x := range reservedUsers {
		if strings.EqualFold(n, x) {
			return fmt.Errorf("Den Benutzernamen %q vergibt Windows selbst. Bitte einen anderen wählen", n)
		}
	}
	return nil
}

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// answerFile baut die Antwortdatei Abschnitt für Abschnitt auf.
type answerFile struct {
	b    strings.Builder
	arch string
}

func (a *answerFile) pass(name string, parts ...string) {
	body := strings.Join(parts, "")
	if body != "" {
		fmt.Fprintf(&a.b, "  <settings pass=\"%s\">\n%s  </settings>\n", name, body)
	}
}

func (a *answerFile) component(name, body string) string {
	if body == "" {
		return ""
	}
	return fmt.Sprintf("    <component name=\"%s\" processorArchitecture=\"%s\" publicKeyToken=\"31bf3856ad364e35\" language=\"neutral\" versionScope=\"nonSxS\">\n%s    </component>\n", name, a.arch, body)
}

// commands nummeriert Befehle; element ist RunSynchronous oder FirstLogonCommands.
func commands(element, item, line string, cmds []string) string {
	if len(cmds) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "      <%s>\n", element)
	for i, c := range cmds {
		fmt.Fprintf(&b, "        <%s wcm:action=\"add\"><Order>%d</Order><%s>%s</%s></%s>\n", item, i+1, line, xmlText(c), line, item)
	}
	fmt.Fprintf(&b, "      </%s>\n", element)
	return b.String()
}

func regDWORD(key, name string, v int) string {
	return fmt.Sprintf(`reg add "%s" /v %s /t REG_DWORD /d %d /f`, key, name, v)
}

// AnswerFile liefert den Inhalt der autounattend.xml. arch ist amd64, arm64 oder x86.
func (s WindowsSetup) AnswerFile(arch string) ([]byte, error) {
	if err := s.Check(); err != nil {
		return nil, err
	}
	a := &answerFile{arch: arch}
	a.b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<!-- Festplatten-Toolkit (fpt): Voreinstellungen für die Windows-Installation. Ohne diese Datei fragt Windows wieder alles selbst. -->\n" +
		"<unattend xmlns=\"urn:schemas-microsoft-com:unattend\" xmlns:wcm=\"http://schemas.microsoft.com/WMIConfig/2002/State\">\n")
	a.pass("windowsPE", s.bootPass(a))
	a.pass("specialize", s.specializePass(a)...)
	a.pass("oobeSystem", s.oobePass(a)...)
	a.b.WriteString("</unattend>\n")
	return []byte(a.b.String()), nil
}

// bootPass gilt, solange das Setup vom Stick läuft.
func (s WindowsSetup) bootPass(a *answerFile) string {
	if s.Repair {
		// Welchen Buchstaben der Stick hat, steht vorher nicht fest.
		return a.component("Microsoft-Windows-Setup", commands("RunSynchronous", "RunSynchronousCommand", "Path",
			[]string{`cmd /c for %i in (C D E F G H I J K L M N O P Q R S T U V W Y Z) do @if exist %i:\fpt\reparatur.cmd %i:\fpt\reparatur.cmd`}))
	}
	if !s.SkipRequirements {
		return ""
	}
	var cmds []string
	for _, n := range []string{"BypassTPMCheck", "BypassSecureBootCheck", "BypassRAMCheck", "BypassCPUCheck", "BypassStorageCheck"} {
		cmds = append(cmds, regDWORD(`HKLM\SYSTEM\Setup\LabConfig`, n, 1))
	}
	// Der leere Schlüssel verlangt, dass Setup nach der Ausgabe (Home, Pro …) fragt, statt abzubrechen.
	return a.component("Microsoft-Windows-Setup", "      <UserData><ProductKey><Key></Key></ProductKey></UserData>\n"+
		commands("RunSynchronous", "RunSynchronousCommand", "Path", cmds))
}

func (s WindowsSetup) specializePass(a *answerFile) []string {
	var cmds []string
	if s.LocalUser != "" {
		cmds = append(cmds, regDWORD(`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\OOBE`, "BypassNRO", 1))
	}
	if s.NoBitLocker {
		cmds = append(cmds, regDWORD(`HKLM\SYSTEM\CurrentControlSet\Control\BitLocker`, "PreventDeviceEncryption", 1))
	}
	name := ""
	if s.ComputerName != "" {
		name = "      <ComputerName>" + xmlText(s.ComputerName) + "</ComputerName>\n"
	}
	return []string{a.component("Microsoft-Windows-Deployment", commands("RunSynchronous", "RunSynchronousCommand", "Path", cmds)),
		a.component("Microsoft-Windows-Shell-Setup", name)}
}

func (s WindowsSetup) oobePass(a *answerFile) []string {
	var intl, shell string
	if s.Region != "" {
		r := windowsRegion(s.Region)
		intl = fmt.Sprintf("      <InputLocale>%s</InputLocale>\n      <SystemLocale>%s</SystemLocale>\n      <UserLocale>%s</UserLocale>\n", r.Keyboard, r.ID, r.ID)
		shell += "      <TimeZone>" + r.TimeZone + "</TimeZone>\n"
	}
	if s.SkipPrivacy || s.LocalUser != "" {
		shell += "      <OOBE>\n"
		if s.LocalUser != "" {
			shell += "        <HideOnlineAccountScreens>true</HideOnlineAccountScreens>\n"
		}
		if s.SkipPrivacy {
			shell += "        <ProtectYourPC>3</ProtectYourPC>\n"
		}
		shell += "      </OOBE>\n"
	}
	if s.LocalUser != "" {
		// Leeres Kennwort: Windows verlangt beim ersten Anmelden ein eigenes. So steht keines auf dem Stick.
		shell += "      <UserAccounts><LocalAccounts><LocalAccount wcm:action=\"add\">\n        <Password><Value>" + unattendPassword("") +
			"</Value><PlainText>false</PlainText></Password>\n        <Name>" + xmlText(s.LocalUser) + "</Name>\n        <DisplayName>" + xmlText(s.LocalUser) +
			"</DisplayName>\n        <Group>Administrators</Group>\n      </LocalAccount></LocalAccounts></UserAccounts>\n" +
			commands("FirstLogonCommands", "SynchronousCommand", "CommandLine", []string{fmt.Sprintf(`net user "%s" /logonpasswordchg:yes`, s.LocalUser)})
	}
	return []string{a.component("Microsoft-Windows-International-Core", intl), a.component("Microsoft-Windows-Shell-Setup", shell)}
}

// unattendPassword verschleiert ein Kennwort wie der Windows System Image Manager: Text + „Password“, UTF-16, Base64.
func unattendPassword(pw string) string {
	var b []byte
	for _, u := range utf16.Encode([]rune(pw + "Password")) {
		b = append(b, byte(u), byte(u>>8))
	}
	return base64.StdEncoding.EncodeToString(b)
}
