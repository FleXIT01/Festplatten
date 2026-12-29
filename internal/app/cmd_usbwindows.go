package app

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/usb"
)

// winOpts sind die Schalter von „fpt usb windows“.
type winOpts struct {
	assets, label, scheme string
	splitMB               int
	setup                 usb.WindowsSetup
	persist               string      // Linux: Größe des Datenspeichers
	pi                    usb.PiSetup // Raspberry Pi: Name, Benutzer und Region stehen in setup
}

// winFlags meldet die Schalter für die Windows-Voreinstellungen an.
func winFlags(fs *flag.FlagSet) *winOpts {
	o := &winOpts{}
	fs.StringVar(&o.scheme, "scheme", "mbr", "windows, reset: Partitionsschema des Sticks – mbr (UEFI und BIOS) oder gpt (nur UEFI)")
	fs.BoolVar(&o.setup.SkipRequirements, "skip-requirements", false, "windows: Windows 11 auch ohne TPM 2.0, Secure Boot, 4 GB RAM und passenden Prozessor installieren")
	fs.StringVar(&o.setup.LocalUser, "local-user", "", "windows: lokales Konto mit diesem Namen anlegen, ohne Microsoft-Konto (das Kennwort verlangt Windows beim ersten Anmelden); Raspberry Pi: Benutzer anlegen (Kennwort per Eingabe oder FPT_KEY)")
	fs.BoolVar(&o.setup.SkipPrivacy, "skip-privacy", false, "windows: Datenschutzfragen überspringen, möglichst wenig Daten an Microsoft")
	fs.BoolVar(&o.setup.NoBitLocker, "no-bitlocker", false, "windows: Laufwerk nicht von selbst verschlüsseln")
	fs.StringVar(&o.setup.Region, "region", "", "windows, Raspberry Pi: Sprache, Tastatur und Zeitzone, z. B. de-AT, de-DE, de-CH, en-US")
	fs.StringVar(&o.setup.ComputerName, "computer-name", "", "windows, Raspberry Pi: Name des Rechners")
	fs.StringVar(&o.persist, "persistence", "", "linux: Datenspeicher anlegen, damit das Live-System Dateien und Einstellungen behält – Größe (z. B. 8G) oder max (Ubuntu, Mint, Debian Live, Kali Live und Verwandte)")
	fs.BoolVar(&o.pi.SSH, "ssh", false, "Raspberry Pi: Fernzugriff (SSH) einschalten")
	fs.StringVar(&o.pi.SSHKey, "ssh-key", "", "Raspberry Pi: öffentlicher SSH-Schlüssel (Text oder .pub-Datei), Anmeldung dann nur damit")
	fs.StringVar(&o.pi.WiFi, "wifi", "", "Raspberry Pi: Name des WLANs (Kennwort per Eingabe oder FPT_WIFI_KEY)")
	return o
}

func usbWindows(iso, dev string, o winOpts) error {
	if o.scheme != "mbr" && o.scheme != "gpt" {
		return fmt.Errorf("--scheme: mbr oder gpt")
	}
	if err := o.setup.Check(); err != nil {
		return err
	}
	inf, err := usb.InspectWindowsISO(iso)
	if err != nil {
		return err
	}
	ui.Printf("  Medium: %s – Dateien: %d, %s\n", inf.Label, inf.Files, ui.SI(inf.Bytes))
	if inf.Image != "" {
		ui.Printf("  Abbild: %s (%s)%s\n", inf.Image, ui.SI(inf.ImageSize), map[bool]string{true: " – wird für FAT32 geteilt (.swm)", false: ""}[inf.NeedsSplit])
	}
	ui.Printf("  Start:  UEFI %s, BIOS %s\n", jaNein(inf.UEFI), jaNein(inf.BIOS && o.assets != "" && o.scheme == "mbr"))
	if inf.BIOS && o.assets == "" && o.scheme == "mbr" {
		ui.Warn("GRUB-Bootbausteine nicht gefunden (--assets) – Stick startet nur per UEFI.")
	}
	answers, err := windowsAnswers(inf, o.setup)
	if err != nil {
		return err
	}
	if o.scheme == "gpt" && !inf.UEFI {
		return fmt.Errorf("Dieses Windows startet nur per BIOS, ein GPT-Stick aber nur per UEFI. Bitte MBR wählen")
	}
	d, dinf, err := openForWrite(dev, false, false)
	if err != nil {
		return err
	}
	defer d.Close()
	if !ui.ConfirmDestructive("JA", "%s wird zum Windows-Installationsstick (alle Daten gehen verloren)", describe(dinf)) {
		return fmt.Errorf("abgebrochen")
	}
	res, err := usb.MakeWindows(d, iso, usb.WindowsOptions{Assets: o.assets, Label: o.label, SplitLimit: int64(o.splitMB) << 20, Scheme: o.scheme, Answers: answers})
	if err != nil {
		return err
	}
	ui.OK("Windows-Installationsstick fertig (FAT32, UEFI%s).", map[bool]string{true: " + BIOS", false: ""}[res.BIOS])
	if res.Parts > 0 {
		ui.Info("install.wim liegt in Teilen vor: %d (install.swm, install2.swm, …) – Windows Setup liest sie direkt.", res.Parts)
	}
	if answers != nil {
		ui.OK("Voreinstellungen gespeichert. Windows Setup übernimmt sie, wenn du vom Stick startest.")
		ui.Info("Auf welches Laufwerk Windows kommt, fragt das Setup weiterhin. Willst du die Voreinstellungen nicht mehr, lösche die Datei autounattend.xml auf dem Stick.")
	}
	return nil
}

// piSetup stellt die Voreinstellungen für einen Raspberry Pi zusammen und fragt fehlende Kennwörter ab.
func (o *winOpts) piSetup() (usb.PiSetup, error) {
	p := o.pi
	p.Hostname, p.User, p.Region = o.setup.ComputerName, o.setup.LocalUser, o.setup.Region
	if o.setup.SkipRequirements || o.setup.SkipPrivacy || o.setup.NoBitLocker {
		return p, fmt.Errorf("--skip-requirements, --skip-privacy und --no-bitlocker gibt es nur für Windows-Sticks")
	}
	if p.SSHKey != "" {
		p.SSH = true
		if b, err := os.ReadFile(p.SSHKey); err == nil {
			p.SSHKey = strings.TrimSpace(string(b))
		}
	}
	if p.User != "" {
		pw, err := askNewPassword(ui.Tf("Kennwort für „%s“: ", p.User))
		if err != nil {
			return p, err
		}
		p.Password = pw
	}
	if p.WiFi != "" {
		var ok bool
		if p.WiFiPass, ok = os.LookupEnv("FPT_WIFI_KEY"); !ok {
			p.WiFiPass = ui.ReadPassword(ui.Tf("WLAN-Passwort für „%s“: ", p.WiFi))
		}
	}
	return p, p.Check()
}

// windowsAnswers baut die Antwortdatei, nil ohne Voreinstellungen.
func windowsAnswers(inf *usb.WindowsInfo, s usb.WindowsSetup) ([]byte, error) {
	if s.Empty() {
		return nil, nil
	}
	if inf.Answers {
		return nil, fmt.Errorf("Das ISO enthält schon eigene Voreinstellungen (autounattend.xml). Bitte ohne Voreinstellungen erstellen oder das Original-ISO von Microsoft verwenden")
	}
	if inf.Arch == "" {
		return nil, fmt.Errorf("Für dieses Windows kann fpt keine Voreinstellungen anlegen: Die UEFI-Startdatei fehlt, der Prozessortyp ist unklar")
	}
	return s.AnswerFile(inf.Arch)
}
