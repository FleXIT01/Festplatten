package usb

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// PiSetup sind die Voreinstellungen für ein Raspberry-Pi-Abbild. Sie gelten beim ersten Start (cloud-init).
type PiSetup struct {
	Hostname       string
	User, Password string // Password landet nur als Hash auf dem Stick
	SSH            bool
	SSHKey         string // öffentlicher Schlüssel; dann ist die Anmeldung mit Kennwort über SSH aus
	WiFi, WiFiPass string // WiFiPass landet nur als abgeleiteter Schlüssel auf dem Stick
	Region         string // z. B. „de-AT“
}

type piRegion struct{ country, locale, keyboard, zone string }

var piRegions = map[string]piRegion{
	"de-AT": {"AT", "de_AT.UTF-8", "at", "Europe/Vienna"},
	"de-DE": {"DE", "de_DE.UTF-8", "de", "Europe/Berlin"},
	"de-CH": {"CH", "de_CH.UTF-8", "ch", "Europe/Zurich"},
	"en-GB": {"GB", "en_GB.UTF-8", "gb", "Europe/London"},
	"en-US": {"US", "en_US.UTF-8", "us", "America/New_York"},
	"es-ES": {"ES", "es_ES.UTF-8", "es", "Europe/Madrid"},
	"fr-FR": {"FR", "fr_FR.UTF-8", "fr", "Europe/Paris"},
	"it-IT": {"IT", "it_IT.UTF-8", "it", "Europe/Rome"},
	"nl-NL": {"NL", "nl_NL.UTF-8", "us", "Europe/Amsterdam"},
	"pl-PL": {"PL", "pl_PL.UTF-8", "pl", "Europe/Warsaw"},
}

func (s PiSetup) region() (piRegion, bool) {
	for id, r := range piRegions {
		if strings.EqualFold(id, s.Region) {
			return r, true
		}
	}
	return piRegion{}, false
}

// Empty: nichts gewählt.
func (s PiSetup) Empty() bool { return s == PiSetup{} }

// Check prüft die Eingaben, bevor der Stick gelöscht wird.
func (s PiSetup) Check() error {
	if s.Hostname != "" && !validHostname(s.Hostname) {
		return fmt.Errorf("Der Computername darf nur Buchstaben ohne Umlaute, Ziffern und Bindestriche enthalten")
	}
	if (s.User == "") != (s.Password == "") {
		return fmt.Errorf("Benutzername und Kennwort bitte beide angeben")
	}
	if s.User != "" && !validLinuxUser(s.User) {
		return fmt.Errorf("Der Benutzername darf nur aus Kleinbuchstaben ohne Umlaute, Ziffern, _ und - bestehen, muss mit einem Buchstaben beginnen und darf höchstens 31 Zeichen haben. „root“ geht nicht")
	}
	if strings.ContainsAny(s.Password, "\r\n\x00") {
		return fmt.Errorf("Das Kennwort darf keinen Zeilenumbruch enthalten")
	}
	if s.SSH && s.User == "" {
		return fmt.Errorf("Für den Fernzugriff (SSH) braucht es Benutzername und Kennwort")
	}
	if k := s.SSHKey; k != "" && (!strings.HasPrefix(k, "ssh-") && !strings.HasPrefix(k, "ecdsa-") && !strings.HasPrefix(k, "sk-") || strings.ContainsAny(k, "\r\n")) {
		return fmt.Errorf("Das ist kein öffentlicher SSH-Schlüssel. Er steht in einer Zeile und beginnt z. B. mit ssh-ed25519")
	}
	if s.WiFi == "" && s.WiFiPass != "" {
		return fmt.Errorf("Zum WLAN-Kennwort fehlt der Name des WLANs")
	}
	if len(s.WiFi) > 32 || strings.ContainsAny(s.WiFi, "\r\n\x00") {
		return fmt.Errorf("Der WLAN-Name ist zu lang")
	}
	if s.WiFiPass != "" && (len(s.WiFiPass) < 8 || len(s.WiFiPass) > 63) {
		return fmt.Errorf("Das WLAN-Kennwort muss 8 bis 63 Zeichen haben")
	}
	if _, ok := s.region(); s.Region != "" && !ok {
		return fmt.Errorf("Region %q kennt fpt nicht. Möglich sind: %s", s.Region, regionIDs())
	}
	if s.WiFi != "" && s.Region == "" {
		return fmt.Errorf("Für WLAN bitte auch die Region angeben: Der Raspberry Pi schaltet WLAN erst ein, wenn er das Land kennt")
	}
	return nil
}

func validHostname(n string) bool {
	if len(n) > 63 || strings.HasPrefix(n, "-") || strings.HasSuffix(n, "-") {
		return false
	}
	for _, r := range n {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
			return false
		}
	}
	return n != ""
}

func validLinuxUser(n string) bool {
	if len(n) > 31 || n == "root" || n == "" || n[0] < 'a' || n[0] > 'z' {
		return false
	}
	for _, r := range n {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z') {
			return false
		}
	}
	return true
}

// yamlText: JSON-Zeichenketten sind auch in YAML gültig.
func yamlText(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// userData liefert die Einstellungen für cloud-init.
func (s PiSetup) userData() (string, error) {
	var b strings.Builder
	p := func(f string, a ...interface{}) { fmt.Fprintf(&b, f+"\n", a...) }
	p("#cloud-config")
	p("# Festplatten-Toolkit (fpt)")
	if s.Hostname != "" {
		p("hostname: %s\nmanage_etc_hosts: true", yamlText(s.Hostname))
	}
	r, region := s.region()
	if region {
		p("locale: %s\ntimezone: %s\nkeyboard:\n  model: pc105\n  layout: %s", r.locale, r.zone, r.keyboard)
	}
	if s.User != "" {
		h, err := crypt.SHA512Crypt(s.Password)
		if err != nil {
			return "", err
		}
		p("users:\n- name: %s\n  gecos: %s\n  shell: /bin/bash", s.User, s.User)
		p("  groups: [adm, dialout, cdrom, audio, users, sudo, video, games, plugdev, input, gpio, spi, i2c, netdev, render]")
		p("  lock_passwd: false\n  passwd: %s", yamlText(h))
		if s.SSHKey != "" {
			p("  ssh_authorized_keys:\n  - %s", yamlText(s.SSHKey))
		}
	}
	p("ssh_pwauth: %v", s.SSH && s.SSHKey == "")
	var run []string
	if s.WiFi != "" {
		run = append(run, fmt.Sprintf("[ sh, -c, \"command -v raspi-config >/dev/null && raspi-config nonint do_wifi_country %s || true\" ]", r.country))
	}
	if s.SSH {
		run = append(run, "[ systemctl, enable, --now, ssh ]")
	}
	if len(run) > 0 {
		p("runcmd:\n- %s", strings.Join(run, "\n- "))
	}
	return b.String(), nil
}

// networkConfig: Kabel und WLAN, beide mit DHCP; keines hält den Start auf.
func (s PiSetup) networkConfig() string {
	r, _ := s.region()
	out := "network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: true\n      optional: true\n" +
		"  wifis:\n    wlan0:\n      dhcp4: true\n      optional: true\n      regulatory-domain: " + r.country + "\n      access-points:\n        " + yamlText(s.WiFi) + ":"
	if s.WiFiPass == "" {
		return out + " {}\n"
	}
	key := crypt.PBKDF2(sha1.New, []byte(s.WiFiPass), []byte(s.WiFi), 4096, 32)
	return out + "\n          password: \"" + hex.EncodeToString(key) + "\"\n"
}

// ApplyPiSetup trägt die Voreinstellungen in ein fertig geschriebenes Raspberry-Pi-Abbild ein.
func ApplyPiSetup(d disk.Device, s PiSetup) error {
	if err := s.Check(); err != nil {
		return err
	}
	user, err := s.userData()
	if err != nil {
		return err
	}
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	rw := sectorRW{d}
	for _, p := range t.Partitions {
		off := int64(p.StartLBA) * int64(t.SectorSize)
		if _, err := fsx.ReadFATFile(rw, off, "user-data"); err != nil {
			continue
		}
		if err := putAndCheck(rw, off, "user-data", user); err != nil {
			return err
		}
		if s.WiFi != "" {
			if err := putAndCheck(rw, off, "network-config", s.networkConfig()); err != nil {
				return err
			}
			if err := setWiFiCountry(rw, off, s); err != nil {
				return err
			}
		}
		return d.Sync()
	}
	return fmt.Errorf("Dieses Abbild kennt keine Voreinstellungen (cloud-init fehlt). Der Stick selbst ist fertig, richte das System beim ersten Start ein")
}

// setWiFiCountry: Ohne Land bleibt WLAN beim ersten Start gesperrt.
func setWiFiCountry(rw sectorRW, off int64, s PiSetup) error {
	cmd, err := fsx.ReadFATFile(rw, off, "cmdline.txt")
	if err != nil {
		return err
	}
	line := strings.TrimSpace(string(cmd))
	if strings.Contains(line, "cfg80211.ieee80211_regdom=") {
		return nil
	}
	r, _ := s.region()
	return putAndCheck(rw, off, "cmdline.txt", line+" cfg80211.ieee80211_regdom="+r.country+"\n")
}

func putAndCheck(rw sectorRW, off int64, name, text string) error {
	if err := fsx.ReplaceFATFile(rw, off, name, []byte(text)); err != nil {
		return fmt.Errorf("Voreinstellungen speichern (%s): %w", name, err)
	}
	if back, err := fsx.ReadFATFile(rw, off, name); err != nil || string(back) != text {
		return fmt.Errorf("Voreinstellungen speichern (%s): falsch zurückgelesen (Stick defekt?)", name)
	}
	return nil
}

// sectorRW erlaubt beliebige Zugriffe auf ein Gerät, das nur ganze, ausgerichtete Blöcke annimmt.
type sectorRW struct{ d disk.Device }

const rwBlock = 4096

func (s sectorRW) ReadAt(p []byte, off int64) (int, error) {
	start := off / rwBlock * rwBlock
	n := int((off + int64(len(p)) - start + rwBlock - 1) / rwBlock * rwBlock)
	b, err := disk.ReadSectors(s.d, start, n)
	if err != nil {
		return 0, err
	}
	if int64(len(b)) < off-start+int64(len(p)) {
		return 0, fmt.Errorf("Offset %d hinter Laufwerksende", off)
	}
	return copy(p, b[off-start:]), nil
}

func (s sectorRW) WriteAt(p []byte, off int64) (int, error) {
	start := off / rwBlock * rwBlock
	n := int((off + int64(len(p)) - start + rwBlock - 1) / rwBlock * rwBlock)
	b := disk.AlignedBuf(n)
	if start == off && n == len(p) { // ganze Blöcke: nichts zu erhalten
		copy(b, p)
		_, err := s.d.WriteAt(b, off)
		return len(p), err
	}
	old, err := disk.ReadSectors(s.d, start, n)
	if err != nil {
		return 0, err
	}
	copy(b, old)
	copy(b[off-start:], p)
	if _, err := s.d.WriteAt(b[:len(old)], start); err != nil {
		return 0, err
	}
	return len(p), nil
}
