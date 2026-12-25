package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSaveLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "neu", "einstellungen.json")
	t.Setenv("FPT_CONFIG", p)
	if c := Load(); !reflect.DeepEqual(c, &Config{}) {
		t.Fatalf("ohne Datei: %+v", c)
	}
	c := &Config{}
	for k, v := range map[string]string{"operator": "Bäcker", "ORG": "Firma", "zertifikate": "/z", "zentrale": "https://z", "update": "https://u.example/x", "tsa": "http://t", "show-virtual": "ja"} {
		if err := c.Set(k, v); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	want := &Config{Operator: "Bäcker", Organization: "Firma", CertDir: "/z", Report: "https://z", UpdateURL: "https://u.example/x", TSA: "http://t", ShowVirtual: true}
	if got := Load(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	b, _ := os.ReadFile(p)
	os.WriteFile(p, append([]byte("\xef\xbb\xbf"), b...), 0o600)
	if got := Load(); !reflect.DeepEqual(got, want) {
		t.Fatalf("mit Kennung vom Windows-Editor: %+v", got)
	}
	if err := c.Set("farbe", "rot"); err == nil {
		t.Error("unbekannte Einstellung angenommen")
	}
	for _, kv := range c.Masked() {
		if kv[0] == "Virtuelle Laufwerke zeigen" && kv[1] != "ja" {
			t.Errorf("Anzeige: %v", kv)
		}
	}
}

func TestDamagedFileIsKept(t *testing.T) {
	p := filepath.Join(t.TempDir(), "e.json")
	t.Setenv("FPT_CONFIG", p)
	const broken = `{"operator": "Bäcker", "organization": `
	os.WriteFile(p, []byte(broken), 0o600)
	if c := Load(); !reflect.DeepEqual(c, &Config{}) {
		t.Fatalf("halb gelesen: %+v", c)
	}
	if err := (&Config{Operator: "neu"}).Save(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p + ".defekt"); string(b) != broken || Load().Operator != "neu" {
		t.Errorf("beschädigte Datei nicht aufgehoben: %q", b)
	}
}

func TestSecureURL(t *testing.T) {
	for u, want := range map[string]bool{
		"https://example.com/x": true, "HTTPS://example.com": true, "http://127.0.0.1:8080/": true, "http://localhost:1/x": true, "http://[::1]/": true,
		"http://example.com": false, "http://127.0.0.1.example.com/": false, "http://localhost.example.com/": false, "http://127.example.com": false,
		"http://localhost@example.com/": false, "ftp://localhost/": false, "https://": false, "": false, "example.com": false,
	} {
		if SecureURL(u) != want {
			t.Errorf("%q: %v", u, !want)
		}
	}
	if (&Config{}).Set("update-url", "http://127.0.0.1.example.com/") == nil {
		t.Error("unsichere Update-Adresse angenommen")
	}
}

func TestSetLogo(t *testing.T) {
	dir := t.TempDir()
	file := func(n string, b []byte) string {
		p := filepath.Join(dir, n)
		os.WriteFile(p, b, 0o600)
		return p
	}
	c := &Config{}
	if err := c.SetLogo(file("a.png", []byte("\x89PNG\r\n\x1a\nxxxx"))); err != nil || !strings.HasPrefix(c.LogoDataURI, "data:image/png;base64,") {
		t.Errorf("PNG: %v %q", err, c.LogoDataURI)
	}
	if err := c.SetLogo(file("a.svg", []byte("<svg/>"))); err != nil || !strings.HasPrefix(c.LogoDataURI, "data:image/svg+xml;") {
		t.Errorf("SVG: %v", err)
	}
	for _, p := range []string{file("a.txt", []byte("text")), file("gross.png", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 600<<10)...)), filepath.Join(dir, "fehlt")} {
		if c.SetLogo(p) == nil {
			t.Errorf("%s angenommen", filepath.Base(p))
		}
	}
	if c.SetLogo("") != nil || c.LogoDataURI != "" {
		t.Error("Logo nicht entfernt")
	}
}
