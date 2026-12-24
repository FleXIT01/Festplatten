package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	sums := map[string]string{}
	for i, n := range needed {
		sums[n] = strings.Repeat(string("0123456789abcdef"[i%16]), 64)
	}
	d := data{Version: "9.8.7", Repo: repo, Homepage: homepage, DescDE: descDE, DescEN: descEN, WingetID: wingetID,
		Sum: sums, Desktop: strings.Repeat("d", 64), Icon: strings.Repeat("e", 64)}
	out := t.TempDir()
	names, err := generate(d, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 15 {
		t.Fatalf("%d Dateien: %v", len(names), names)
	}
	all := ""
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(out, n))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		all += s
		if strings.Contains(s, "<no value>") || strings.Contains(s, "{{") {
			t.Fatalf("%s: Vorlage nicht vollständig ersetzt", n)
		}
	}
	// jede Prüfsumme landet in den Beschreibungen, die Version überall
	for n, s := range sums {
		if !strings.Contains(all, s) && !strings.Contains(all, strings.ToUpper(s)) {
			t.Errorf("Prüfsumme von %s fehlt", n)
		}
	}
	var j map[string]any
	b, _ := os.ReadFile(filepath.Join(out, "bucket/fpt.json"))
	if err := json.Unmarshal(b, &j); err != nil || j["version"] != "9.8.7" {
		t.Fatalf("Scoop-JSON: %v %v", err, j["version"])
	}
	for _, f := range []string{"Formula/fpt.rb", "aur/PKGBUILD", "aur/.SRCINFO", "snap/snapcraft.yaml", "chocolatey/festplatten-toolkit.nuspec"} {
		b, _ := os.ReadFile(filepath.Join(out, f))
		if !strings.Contains(string(b), "9.8.7") {
			t.Errorf("%s ohne Version", f)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "winget/manifests/f/FleXIT01/Festplatten-Toolkit/9.8.7/FleXIT01.Festplatten-Toolkit.installer.yaml")); err != nil {
		t.Fatal(err)
	}
	// Chocolatey verlangt für das Symbol ein CDN statt raw.githubusercontent.com
	b, _ = os.ReadFile(filepath.Join(out, "chocolatey/festplatten-toolkit.nuspec"))
	if s := string(b); !strings.Contains(s, "<iconUrl>https://cdn.jsdelivr.net/gh/FleXIT01/Festplatten@v") || strings.Contains(s, "raw.githubusercontent.com") {
		t.Errorf("nuspec:\n%s", s)
	}
	// Chocolatey: Das Paket lädt beim Installieren nichts nach (deren automatische Prüfung lehnt das sonst ab)
	b, _ = os.ReadFile(filepath.Join(out, "chocolatey/tools/chocolateyinstall.ps1"))
	if s := string(b); strings.Contains(s, "http") || strings.Contains(s, "WebFile") || !strings.Contains(s, "arm64") {
		t.Errorf("chocolateyinstall.ps1:\n%s", s)
	}
	for _, f := range []string{"LICENSE.txt", "VERIFICATION.txt", "chocolateyuninstall.ps1"} {
		if _, err := os.Stat(filepath.Join(out, "chocolatey/tools", f)); err != nil {
			t.Error(err)
		}
	}
	// fehlende Datei in der Veröffentlichung → Fehler statt halber Beschreibung
	delete(sums, "fpt-linux-armv7")
	if _, err := generate(d, t.TempDir()); err == nil {
		t.Fatal("fehlende Prüfsumme muss scheitern")
	}
}
