package cert

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Gedrucktes Zertifikat einscannen: Das PDF wird gerastert (pdftoppm) und von zbar gelesen – Inventar- und
// Seriennummer müssen als Code-128-Strichcode herauskommen.
func TestPDFBarcodesScan(t *testing.T) {
	for _, x := range []string{"pdftoppm", "zbarimg"} {
		if _, err := exec.LookPath(x); err != nil {
			t.Skipf("%s nicht installiert", x)
		}
	}
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	scan := func(p *Payload) []string {
		t.Helper()
		key, err := LoadOrCreateKey()
		if err != nil {
			t.Fatal(err)
		}
		env, err := Sign(p, key)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		pf := filepath.Join(dir, "z.pdf")
		os.WriteFile(pf, RenderPDF(p, env), 0o644)
		if out, err := exec.Command("pdftoppm", "-r", "200", "-gray", "-png", "-f", "1", "-l", "1", pf, filepath.Join(dir, "s")).CombinedOutput(); err != nil {
			t.Fatalf("pdftoppm: %v %s", err, out)
		}
		pngs, _ := filepath.Glob(filepath.Join(dir, "s*.png"))
		if len(pngs) != 1 {
			t.Fatalf("Seiten: %v", pngs)
		}
		out, _ := exec.Command("zbarimg", "-q", "-Sdisable", "-Scode128.enable", pngs[0]).Output()
		var got []string
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if l != "" {
				got = append(got, l)
			}
		}
		sort.Strings(got)
		return got
	}
	p := NewPayload("disk-wipe", "Festplatten-Toolkit", "test")
	p.Device = &DeviceSection{Model: "WDC WD10EZEX", Serial: "WD-WCC6Y1234567", Size: 1e12}
	p.AssetTag, p.Result, p.Standard = "INV-2026-0042", "ERFOLGREICH", "NIST SP 800-88 Clear"
	if got := scan(p); strings.Join(got, "|") != "CODE-128:INV-2026-0042|CODE-128:WD-WCC6Y1234567" {
		t.Fatalf("gescannt: %q", got)
	}
	// Umlaute kann Code 128 nicht: kein Strichcode für die Inventarnummer, die Seriennummer bleibt
	p.AssetTag = "Büro-17"
	if got := scan(p); strings.Join(got, "|") != "CODE-128:WD-WCC6Y1234567" {
		t.Fatalf("gescannt: %q", got)
	}
	if h := RenderLabels([]*Payload{p}, "a4"); strings.Contains(h, `class="l wb"`) {
		t.Fatal("Etikett mit Strichcode trotz Umlaut")
	}
	p.AssetTag = "INV-7"
	if h := RenderLabels([]*Payload{p}, "62x29"); !strings.Contains(h, `class="l wb"`) || strings.Count(h, "<svg") != 2 {
		t.Fatal("Etikett ohne Strichcode der Inventarnummer")
	}
	if h := RenderHTML(p, &Envelope{}); strings.Count(h, `<figure class="bc">`) != 2 {
		t.Fatal("HTML-Zertifikat ohne Strichcodes")
	}
}
