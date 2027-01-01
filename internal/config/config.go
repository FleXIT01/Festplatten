// Package config speichert dauerhafte Einstellungen (Bearbeiter, Organisation, Firmenlogo,
// Standard-Zertifikatsordner, Zentrale) im Benutzerprofil, damit sie nicht bei jedem Aufruf neu
// angegeben werden müssen. Keine Geheimnisse – Kennwörter kommen weiter über Umgebungsvariablen.
package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
)

// Config sind die gespeicherten Einstellungen.
type Config struct {
	Operator     string `json:"operator,omitempty"`
	Organization string `json:"organization,omitempty"`
	CertDir      string `json:"cert_dir,omitempty"`
	Report       string `json:"report,omitempty"`
	LogoDataURI  string `json:"logo,omitempty"` // data:image/...;base64,...
	UpdateURL    string `json:"update_url,omitempty"`
	TSA          string `json:"tsa,omitempty"` // Zeitstempeldienst (RFC 3161) für Zertifikate
	// ShowVirtual: Loop-/Snap-Geräte und eingehängte Abbilder in Laufwerkslisten zeigen (Standard: aus)
	ShowVirtual bool `json:"show_virtual,omitempty"`
	// WorkCert: Arbeitsnachweis für Aufträge, die nichts löschen: "ja", "nein" oder leer (in Oberfläche, Menü und Live-System)
	WorkCert string `json:"work_cert,omitempty"`
}

// ParseBool deutet ja/nein-Angaben (ja, an, 1, true, yes, on bzw. nein, aus, 0, false, no, off).
func ParseBool(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "ja", "an", "ein", "1", "true", "yes", "on":
		return true, nil
	case "nein", "aus", "0", "false", "no", "off", "":
		return false, nil
	}
	return false, fmt.Errorf("%q ist weder ja noch nein (ja/nein, an/aus, 1/0)", v)
}

// SecureURL: Programme und Updates nur über https. Unverschlüsseltes http ist nur für den eigenen Rechner erlaubt
// (etwa eine Testquelle) – entscheidend ist der ganze Rechnername, nicht sein Anfang („127.0.0.1.example.com“).
func SecureURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	h := u.Hostname()
	ip := net.ParseIP(h)
	return u.Scheme == "https" || u.Scheme == "http" && (h == "localhost" || ip != nil && ip.IsLoopback())
}

// Path liefert den Ort der Einstellungsdatei (FPT_CONFIG überschreibt).
func Path() string {
	if p := os.Getenv("FPT_CONFIG"); p != "" {
		return p
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "fpt", "einstellungen.json")
}

// Load liest die Einstellungen (leere Config, wenn keine Datei da ist).
func Load() *Config {
	c := &Config{}
	p := Path()
	if p == "" {
		return c
	}
	if b, err := os.ReadFile(p); err == nil {
		if n, err := decode(b); err == nil {
			return n
		}
	}
	return c
}

func decode(b []byte) (*Config, error) {
	c := &Config{}
	err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), c) // der Windows-Editor setzt gern eine Kennung davor
	return c, err
}

// Save schreibt die Einstellungen. Ist die vorhandene Datei beschädigt, bleibt sie als „.defekt“ liegen.
func (c *Config) Save() error {
	p := Path()
	if p == "" {
		return fmt.Errorf("kein Einstellungsordner verfügbar")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if old, err := os.ReadFile(p); err == nil {
		if _, err := decode(old); err != nil {
			_ = os.Rename(p, p+".defekt")
		}
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return atomicfile.Write(p, b, 0o600)
}

// Set ändert einen Wert per Schlüsselname.
func (c *Config) Set(key, val string) error {
	switch strings.ToLower(key) {
	case "operator", "bearbeiter":
		c.Operator = val
	case "org", "organization", "organisation":
		c.Organization = val
	case "cert-dir", "certdir", "zertifikate":
		c.CertDir = val
	case "report", "zentrale":
		c.Report = val
	case "update-url", "update":
		if val != "" && !SecureURL(val) {
			return fmt.Errorf("Update-URL muss mit https:// beginnen (unverschlüsselt könnte jemand im Netz ein fremdes Programm unterschieben)")
		}
		c.UpdateURL = val
	case "tsa", "zeitstempel":
		c.TSA = val
	case "show-virtual", "virtuelle", "virtuelle-laufwerke":
		b, err := ParseBool(val)
		if err != nil {
			return err
		}
		c.ShowVirtual = b
	case "nachweis", "work-cert":
		if c.WorkCert = ""; val != "" && val != "auto" {
			b, err := ParseBool(val)
			if err != nil {
				return err
			}
			c.WorkCert = yesNo(b)
		}
	default:
		return fmt.Errorf("unbekannte Einstellung %q (operator, org, cert-dir, report, update-url, tsa, show-virtual, nachweis, logo)", key)
	}
	return nil
}

// SetLogo lädt eine Bilddatei (PNG/JPEG/GIF/SVG) als eingebettetes Logo.
func (c *Config) SetLogo(path string) error {
	if path == "" {
		c.LogoDataURI = ""
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(b) > 512<<10 {
		return fmt.Errorf("Logo zu groß (max. 512 KB)")
	}
	ct := http.DetectContentType(b)
	if strings.HasSuffix(strings.ToLower(path), ".svg") {
		ct = "image/svg+xml"
	}
	if !strings.HasPrefix(ct, "image/") {
		return fmt.Errorf("keine Bilddatei (erkannt: %s)", ct)
	}
	c.LogoDataURI = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b)
	return nil
}

// Masked gibt die Einstellungen als anzeigbare Schlüssel-Wert-Liste zurück (Logo gekürzt).
func (c *Config) Masked() [][2]string {
	logo := "– (keines)"
	if c.LogoDataURI != "" {
		logo = fmt.Sprintf("gesetzt (%d Byte, eingebettet)", len(c.LogoDataURI))
	}
	return [][2]string{
		{"Bearbeiter", c.Operator}, {"Organisation", c.Organization}, {"Zertifikatsordner", c.CertDir},
		{"Zentrale", c.Report}, {"Update-URL", c.UpdateURL}, {"Zeitstempeldienst", c.TSA}, {"Logo", logo},
		{"Virtuelle Laufwerke zeigen", yesNo(c.ShowVirtual)},
		{"Arbeitsnachweise", map[string]string{"": "automatisch"}[c.WorkCert] + c.WorkCert},
	}
}

func yesNo(b bool) string {
	if b {
		return "ja"
	}
	return "nein"
}
