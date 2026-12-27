package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Rettung mit unlesbaren und offenen Bereichen plus Ordner mit geretteten Dateien (heile und kaputte).
func reportFixture(t *testing.T) (mapFile, dir string) {
	t.Helper()
	base := t.TempDir()
	const mb = 1 << 20
	m := &rescue.Map{Size: 100 * mb, Regions: []rescue.Region{
		{Pos: 0, Size: 90 * mb, Status: rescue.Finished},
		{Pos: 90 * mb, Size: 1 * mb, Status: rescue.BadSector},
		{Pos: 91 * mb, Size: 4 * mb, Status: rescue.Finished},
		{Pos: 95 * mb, Size: 5 * mb, Status: rescue.NonTried},
	}}
	mapFile = filepath.Join(base, "rettung.map")
	if err := m.Save(mapFile, "test"); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(base, "gerettet")
	os.MkdirAll(filepath.Join(dir, "Bilder", "Urlaub"), 0o755)
	w := func(name string, b []byte) { os.WriteFile(filepath.Join(dir, name), b, 0o644) }
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 2000)...)
	w("Bilder/Urlaub/IMG_0001.JPG", jpeg)
	w("Bilder/Urlaub/IMG_0002.JPG", jpeg)
	w("Bilder/Urlaub/IMG_0003.JPG", make([]byte, 4096))                          // genullt (TRIM/Fehlerbereich)
	w("Bilder/rechnung.pdf", append([]byte("%PDF-1.7\n"), make([]byte, 500)...)) // Dokument heil
	w("Bilder/brief.docx", []byte("das ist kein zip-archiv, sondern fremder inhalt"))
	w("notizen.txt", []byte("Einkaufsliste"))
	w("leer.mp4", nil)
	w("fpt-carve-bericht.csv", []byte("eigener Bericht – zählt nicht"))
	return mapFile, dir
}

func TestRescueReportContent(t *testing.T) {
	mapFile, dir := reportFixture(t)
	out := mustOK(t, "rescue-report", "--map", mapFile, "--files", dir, "--device", "sim:ata:hdd:pending:rep1",
		"--customer", "Familie Größ", "--order", "A-2026-117", "--list", "--json")
	var r rescueReport
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	m := r.Map
	if m == nil || m.Percent != 94 || m.Bad != 1<<20 || m.Open != 5<<20 || m.ErrAreas != 1 {
		t.Fatalf("Map: %+v", m)
	}
	if len(m.Bar) != reportBarCells || m.Bar[90] != '-' || m.Bar[96] != '?' || m.Bar[10] != '+' || strings.Count(m.Bar, "-") != 1 {
		t.Fatalf("Übersicht: %s", m.Bar)
	}
	f := r.Files
	if f == nil || f.Count != 7 || f.Damaged != 3 {
		t.Fatalf("Dateien: %+v", f)
	}
	cats := map[string]reportCat{}
	for _, c := range f.Cats {
		cats[c.Name] = c
	}
	if c := cats["Fotos & Bilder"]; c.Count != 3 || c.Damaged != 1 {
		t.Errorf("Fotos: %+v", c)
	}
	if c := cats["Dokumente"]; c.Count != 3 || c.Damaged != 1 { // pdf heil, docx fremd, txt ungeprüft
		t.Errorf("Dokumente: %+v", c)
	}
	if c := cats["Videos"]; c.Count != 1 || c.Damaged != 1 {
		t.Errorf("Videos: %+v", c)
	}
	if r.Device == nil || r.Device.Health != "VORSICHT" || r.Device.Serial == "" {
		t.Errorf("Datenträger: %+v", r.Device)
	}
	sum := strings.Join(r.Summary, " ")
	for _, want := range []string{"94,00 %", "unlesbar", "nicht gelesen", "7 Dateien", "Bei 3 Dateien", "nicht mehr für wichtige Daten"} {
		if !strings.Contains(sum, want) {
			t.Errorf("Zusammenfassung ohne %q: %s", want, sum)
		}
	}
}

// Das PDF ist gültig und enthält Kunde, Ergebnis, Arten und den Anhang – samt Umlauten.
func TestRescueReportPDF(t *testing.T) {
	mapFile, dir := reportFixture(t)
	pdfFile := filepath.Join(t.TempDir(), "bericht.pdf")
	t.Setenv("FPT_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	mustOK(t, "config", "set", "organization", "Datenrettung Größ GmbH")
	out := mustOK(t, "rescue-report", "--map", mapFile, "--files", dir, "--customer", "Familie Größ", "--order", "A-2026-117",
		"--model", "WDC WD10EZEX", "--serial", "WD-WCC123", "--list", "--out", pdfFile)
	if !strings.Contains(out, "Kundenbericht") {
		t.Fatalf("%s", out)
	}
	b, err := os.ReadFile(pdfFile)
	if err != nil || !strings.HasPrefix(string(b), "%PDF") {
		t.Fatalf("kein PDF: %v", err)
	}
	testutil.Need(t, "pdftotext")
	txt, err := exec.Command("pdftotext", "-enc", "UTF-8", "-layout", pdfFile, "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	s := string(txt)
	for _, want := range []string{"Datenrettungsbericht", "Datenrettung Größ GmbH", "Familie Größ", "A-2026-117", "WDC WD10EZEX", "WD-WCC123",
		"94,00 %", "Fotos & Bilder", "Dokumente", "Anhang", "IMG_0003.JPG", "beschädigt", "Übernommen (Kunde)"} {
		if !strings.Contains(s, want) {
			t.Errorf("PDF ohne %q", want)
		}
	}
	if strings.Contains(s, "fpt-carve-bericht") {
		t.Error("fpt-eigener Bericht als gerettete Datei gezählt")
	}
	if !testutil.Has(t, "pdfinfo") {
		return // unter Windows liegt nur pdftotext bei (Git)
	}
	if info, err := exec.Command("pdfinfo", pdfFile).CombinedOutput(); err != nil || !regexp.MustCompile(`Pages:\s+2\n`).Match(info) {
		t.Errorf("pdfinfo: %v\n%s", err, info)
	}
}

func TestRescueReportNeedsInput(t *testing.T) {
	if code, out := runFpt(t, "rescue-report", "--out", filepath.Join(t.TempDir(), "x.pdf")); code == 0 || !strings.Contains(out, "--map oder --files") {
		t.Fatalf("ohne Angaben: Exit %d\n%s", code, out)
	}
	mapFile, _ := reportFixture(t)
	dev := "/dev/sda"
	if runtime.GOOS == "windows" {
		dev = `\\.\PhysicalDrive0`
	}
	if code, out := runFpt(t, "rescue-report", "--map", mapFile, "--out", dev); code == 0 || !strings.Contains(out, "ist ein Laufwerk") {
		t.Fatalf("Laufwerk als Ziel angenommen: Exit %d\n%s", code, out)
	}
	bad := filepath.Join(t.TempDir(), "kaputt.map")
	os.WriteFile(bad, []byte("0x0 +\n0x0 0x100 +\n0x50 0x100 -\n"), 0o644)
	if code, out := runFpt(t, "rescue-report", "--map", bad, "--json"); code == 0 {
		t.Fatalf("überlappende Map angenommen:\n%s", out)
	}
}

// Die Abbrüche von „fpt rescue-report“ und ein Bericht nur aus einer Mapdatei.
func TestRescueReportAbbrueche(t *testing.T) {
	dir := t.TempDir()
	map1, _ := reportFixture(t)
	kaputt := filepath.Join(dir, "kaputt.map")
	if err := os.WriteFile(kaputt, []byte("keine Mapdatei\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pdf := filepath.Join(dir, "b.pdf")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"extra", "--map", map1, "--out", pdf}, `unerwartete Angabe "extra"`},
		{[]string{"--map", map1}, "--out BERICHT.pdf angeben"},
		{[]string{"--map", kaputt, "--out", pdf}, "Mapdatei"},
		{[]string{"--map", filepath.Join(dir, "fehlt.map"), "--out", pdf}, "Mapdatei: "},
		{[]string{"--files", filepath.Join(dir, "fehlt"), "--out", pdf}, "fehlt"},
	} {
		code, out := runFpt(t, append([]string{"rescue-report"}, c.args...)...)
		if code == 0 || !strings.Contains(out, c.want) {
			t.Errorf("%v: Exit %d, ohne %q:\n%s", c.args, code, c.want, out)
		}
	}
	out := mustOK(t, "rescue-report", "--map", map1, "--json")
	var r rescueReport
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.Device == nil || r.Device.Size == 0 || r.Device.Size != r.Map.Size || r.Files != nil {
		t.Errorf("Größe aus der Mapdatei: %+v %+v", r.Device, r.Map)
	}
}
