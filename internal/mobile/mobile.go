// Package mobile bindet Smartphones über die üblichen Standardwerkzeuge an: Android über die
// Android Debug Bridge (adb), iPhone/iPad über libimobiledevice (idevice_id, ideviceinfo,
// idevicebackup2). fpt ruft diese Programme auf, wertet ihre Ausgabe aus und führt durch Sichern
// und Löschen. Ohne Root/Jailbreak ist kein Zugriff auf den rohen Flash-Speicher möglich – fpt
// arbeitet daher auf Dateiebene (Sichern) bzw. über den geführten Werksreset (Löschen).
package mobile

import (
	"bufio"
	"fmt"
	"os/exec"
	"strings"
)

// Tool-Namen (überschreibbar für Tests).
var (
	ADB        = "adb"
	IDeviceID  = "idevice_id"
	IDeviceInf = "ideviceinfo"
	IDeviceBak = "idevicebackup2"
	IDeviceEr  = "idevicediagnostics"
)

// Phone beschreibt ein erkanntes Gerät.
type Phone struct {
	Platform  string   `json:"platform"` // "android" oder "ios"
	ID        string   `json:"id"`       // Seriennummer/UDID
	Model     string   `json:"model"`
	Vendor    string   `json:"vendor,omitempty"`
	OSVersion string   `json:"os_version,omitempty"`
	Serial    string   `json:"serial,omitempty"`
	IMEI      string   `json:"imei,omitempty"`
	Encrypted string   `json:"encrypted,omitempty"` // "ja", "nein", "unbekannt"
	Accounts  []string `json:"accounts,omitempty"`
	State     string   `json:"state,omitempty"` // device, unauthorized, recovery …
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func have(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// MissingTools meldet, welche Werkzeuge für eine Plattform fehlen.
func MissingTools(platform string) []string {
	var need []string
	switch platform {
	case "android":
		if !have(ADB) {
			need = append(need, "adb (Paket android-tools-adb / platform-tools)")
		}
	case "ios":
		for _, t := range []string{IDeviceID, IDeviceInf} {
			if !have(t) {
				need = append(need, t+" (Paket libimobiledevice)")
			}
		}
	}
	return need
}

// Detect listet alle angeschlossenen Geräte beider Plattformen.
func Detect() ([]Phone, error) {
	var ps []Phone
	if have(ADB) {
		if out, err := run(ADB, "devices", "-l"); err == nil {
			sc := bufio.NewScanner(strings.NewReader(out))
			for sc.Scan() {
				l := sc.Text()
				if l == "" || strings.HasPrefix(l, "List of devices") {
					continue
				}
				f := strings.Fields(l)
				if len(f) < 2 {
					continue
				}
				p := Phone{Platform: "android", ID: f[0], State: f[1]}
				for _, kv := range f[2:] {
					if strings.HasPrefix(kv, "model:") {
						p.Model = strings.ReplaceAll(kv[6:], "_", " ")
					}
				}
				ps = append(ps, p)
			}
		}
	}
	if have(IDeviceID) {
		if out, err := run(IDeviceID, "-l"); err == nil {
			for _, id := range strings.Fields(out) {
				ps = append(ps, Phone{Platform: "ios", ID: id, State: "device"})
			}
		}
	}
	return ps, nil
}

// Info füllt die Details eines Geräts.
func Info(p *Phone) error {
	switch p.Platform {
	case "android":
		return androidInfo(p)
	case "ios":
		return iosInfo(p)
	}
	return fmt.Errorf("unbekannte Plattform %q", p.Platform)
}

func adbShell(id string, args ...string) (string, error) {
	return run(ADB, append([]string{"-s", id, "shell"}, args...)...)
}

func androidInfo(p *Phone) error {
	if !have(ADB) {
		return fmt.Errorf("adb nicht installiert")
	}
	get := func(prop string) string {
		v, _ := adbShell(p.ID, "getprop", prop)
		return strings.TrimSpace(v)
	}
	p.Vendor = get("ro.product.manufacturer")
	if p.Model == "" {
		p.Model = get("ro.product.model")
	}
	p.OSVersion = "Android " + get("ro.build.version.release")
	p.Serial = get("ro.serialno")
	if state := get("ro.crypto.state"); state != "" {
		if state == "encrypted" {
			p.Encrypted = "ja"
		} else {
			p.Encrypted = "nein"
		}
	} else {
		p.Encrypted = "unbekannt"
	}
	if imei, _ := adbShell(p.ID, "service", "call", "iphonesubinfo", "1"); imei != "" {
		p.IMEI = parseServiceCall(imei)
	}
	if acc, _ := adbShell(p.ID, "dumpsys", "account"); acc != "" {
		p.Accounts = parseAccounts(acc)
	}
	return nil
}

// parseServiceCall liest IMEI aus der Parcel-Ausgabe von „service call“ (ASCII-Zeichen je Wort).
func parseServiceCall(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		i := strings.Index(line, "'")
		if i < 0 {
			continue
		}
		j := strings.LastIndex(line, "'")
		for _, c := range line[i+1 : j] {
			if c >= '0' && c <= '9' {
				b.WriteRune(c)
			}
		}
	}
	return b.String()
}

func parseAccounts(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.Index(line, "name="); i >= 0 {
			rest := line[i+5:]
			if j := strings.IndexAny(rest, ", "); j >= 0 {
				rest = rest[:j]
			}
			if rest != "" && !seen[rest] {
				seen[rest] = true
				out = append(out, rest)
			}
		}
	}
	return out
}

func iosInfo(p *Phone) error {
	if !have(IDeviceInf) {
		return fmt.Errorf("ideviceinfo nicht installiert")
	}
	out, err := run(IDeviceInf, "-u", p.ID)
	if err != nil {
		return fmt.Errorf("ideviceinfo: %v", err)
	}
	kv := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, ": "); i > 0 {
			kv[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+2:])
		}
	}
	p.Vendor = "Apple"
	p.Model = firstNonEmpty(kv["ProductType"], kv["DeviceClass"])
	if n := kv["MarketingName"]; n != "" {
		p.Model = n
	}
	p.OSVersion = "iOS " + kv["ProductVersion"]
	p.Serial = kv["SerialNumber"]
	p.IMEI = kv["InternationalMobileEquipmentIdentity"]
	p.Encrypted = "ja" // iOS ist seit Jahren immer hardwareverschlüsselt
	return nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
