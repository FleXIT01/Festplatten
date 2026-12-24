package app

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

func TestGUIRights(t *testing.T) {
	cases := []struct {
		args []string
		need int
	}{
		{[]string{"list"}, 1}, {[]string{"smart", "/dev/sda"}, 1}, {[]string{"bootsec"}, 1}, {[]string{"advise", "/dev/sda", "--map", "x.map"}, 1},
		{[]string{"rescue-report", "--map", "x.map", "--files", "gerettet", "--out", "b.pdf"}, 2}, {[]string{"rescue-report", "--map", "x.map", "--out", "/dev/sdb"}, 3},
		{[]string{"hwtest", "/dev/sda"}, 1}, {[]string{"hwtest", "/dev/sda", "--destructive"}, 3},
		{[]string{"surface", "/dev/sda"}, 1}, {[]string{"surface", "/dev/sda", "--mode", "write"}, 3}, {[]string{"surface", "x", "--mode=remap"}, 3},
		{[]string{"cert", "verify", "a.json"}, 1}, {[]string{"cert", "save", "/dev/sdc"}, 2}, {[]string{"cert", "timestamp", "a.json"}, 2},
		{[]string{"undelete", "/dev/sda", "--out", "x"}, 2}, {[]string{"rescue", "/dev/sda", "x.img"}, 2},
		{[]string{"image", "create", "/dev/sda", "x.img"}, 2}, {[]string{"image", "restore", "x.img", "/dev/sda"}, 3},
		{[]string{"rescue", "/dev/sda", "/dev/sdb"}, 3}, {[]string{"rescue", "/dev/sda", `\\.\PhysicalDrive2`, "--retries", "1"}, 3},
		{[]string{"rescue", "--retries", "1", "/dev/sda", "/dev/sdb"}, 3}, {[]string{"rescue", "/dev/sda", "x.img", "--map", "/dev/sdb"}, 3},
		{[]string{"retten", "/dev/sda", "/dev/sdb"}, 3}, {[]string{"image", "create", "/dev/sda", "/dev/sdb"}, 3},
		{[]string{"unlock", "/dev/sda", "--out", "/dev/sdb"}, 3}, {[]string{"unlock", "/dev/sda", "--out=/dev/sdb"}, 3},
		{[]string{"unlock", "/dev/sda", "--remove"}, 3}, {[]string{"unlock", "/dev/sda", "--remove=true"}, 3}, {[]string{"unlock", "/dev/sda", "-remove"}, 3},
		{[]string{"unlock", "/dev/sda", "--files", "x"}, 2}, {[]string{"unlock", "/dev/sda", "--files", "/dev/sdb"}, 3},
		{[]string{"encrypt", "/dev/sda", "--type", "bitlocker"}, 3},
		{[]string{"unlock", "/dev/sda", "--out", "x.img"}, 2}, {[]string{"carve", "/dev/sda", "-o", "/dev/sdb"}, 3},
		{[]string{"undelete", "/dev/sda", "--bodyfile", "/dev/sdb"}, 3}, {[]string{"undelete", "/dev/sda", "--timeline", "/dev/sdb"}, 3},
		{[]string{"undelete", "/dev/sda", "--timeline-html=/dev/sdb"}, 3}, {[]string{"undelete", "/dev/sda", "--bodyfile", "b.txt"}, 2},
		{[]string{"undelete", "--all", "/dev/sda", "--timeline", "t.csv"}, 2}, // Schalter schluckt die Quelle nicht
		{[]string{"carve", "/dev/sda", "--künftig=/dev/sdb"}, 3},              // auch unbekannte Optionen mit Laufwerk als Wert
		{[]string{"rescue-report", "--device", "/dev/sda", "--out", "b.pdf"}, 2}, {[]string{"raid", "/dev/sda", "--member", "/dev/sdb"}, 2},
		{[]string{"support"}, 2}, {[]string{"support", "/dev/sdc"}, 2}, {[]string{"diagnose", "--out", "x.zip"}, 2}, {[]string{"support", "/dev/sda", "--force"}, 3},
		{[]string{"mobile", "backup"}, 2}, {[]string{"mobile", "wipe"}, 3},
		{[]string{"wipe", "/dev/sda"}, 3}, {[]string{"clean", "/dev/sda"}, 3}, {[]string{"sanitize", "/dev/sda"}, 3},
		{[]string{"part", "delete", "/dev/sda", "1"}, 3}, {[]string{"clone", "a", "b"}, 3}, {[]string{"firmware", "x"}, 3},
		{[]string{"loeschen", "/dev/sda"}, 3}, // deutscher Alias zählt wie das Original
		{[]string{"gibtsnicht"}, 3},           // Unbekanntes gilt als destruktiv
	}
	for _, c := range cases {
		if got := commandLevel(c.args); got != c.need {
			t.Errorf("%v: Stufe %d, erwartet %d", c.args, got, c.need)
		}
	}
	if rightsAllow("lesen", []string{"wipe", "/dev/sda"}) == nil || rightsAllow("retten", []string{"clean", "/dev/sda"}) == nil {
		t.Fatal("destruktiver Befehl mit eingeschränkten Rechten erlaubt")
	}
	if rightsAllow("retten", []string{"undelete", "/dev/sda"}) != nil || rightsAllow("alles", []string{"wipe", "/dev/sda"}) != nil {
		t.Fatal("erlaubter Befehl abgelehnt")
	}
}

// Kein Alias darf einen Befehlsnamen oder einen anderen Alias verdecken (sonst startet der falsche Befehl –
// so lief „fpt firmware“ eine Zeit lang die Boot-Sicherheitsprüfung statt des Firmware-Updates).
func TestCommandNamesUnique(t *testing.T) {
	seen := map[string]string{}
	for _, c := range commands {
		for _, n := range append([]string{c.name}, c.aliases...) {
			if other, ok := seen[n]; ok {
				t.Errorf("„%s“ gehört zu %s und %s", n, other, c.name)
			}
			seen[n] = c.name
		}
	}
	if c := find("firmware"); c == nil || c.name != "firmware" {
		t.Fatalf("fpt firmware startet %v", c)
	}
}

// Die Ablehnung kommt in der Sprache der Browser-Oberfläche (die englische GUI schickt FPT_LANG=en mit),
// auch wenn der Server selbst deutsch läuft.
func TestGUIRightsMessageLanguage(t *testing.T) {
	s := &guiServer{jobs: map[string]*job{}, rights: "retten"}
	for _, c := range []struct{ body, want string }{
		{`{"args":["rescue","/dev/sda","/dev/sdb"],"env":{"FPT_LANG":"en"}}`, `not allowed: "fpt rescue /dev/sda /dev/sdb" needs the rights level "alles"`},
		{`{"args":["rescue","/dev/sda","/dev/sdb"]}`, "nicht erlaubt: „fpt rescue /dev/sda /dev/sdb“ braucht die Rechtestufe „alles“"},
	} {
		w := httptest.NewRecorder()
		s.run(w, httptest.NewRequest("POST", "/api/run", strings.NewReader(c.body)))
		if w.Code != 403 || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %q, erwartet 403 mit %q", c.body, w.Code, w.Body.String(), c.want)
		}
	}
}

// Die Vorprüfung erkennt Laufwerke so, wie disk.Open sie auflöst – nicht nur am Pfadanfang:
// Kurzform („null“ → /dev/null), Verknüpfung auf ein Gerät, simuliertes Laufwerk.
func TestGUIRightsResolvesDevicePaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix-Geräteknoten")
	}
	t.Setenv("FPT_SIM", "1")
	link := filepath.Join(t.TempDir(), "harmlos.img")
	if err := os.Symlink("/dev/null", link); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir) // „null“ darf hier keine Datei sein
	short := "null"
	if runtime.GOOS == "darwin" { // macOS: nur „diskN“ ist eine Kurzform
		short = "disk0"
	}
	for _, args := range [][]string{
		{"rescue", "quelle.img", link},
		{"rescue", "quelle.img", short},
		{"rescue", "quelle.img", "sim:ata:stick"},
		{"unlock", "quelle.img", "--out", link},
		{"dbrecover", "a.sqlite", "--out=" + link},
	} {
		if got := commandLevel(args); got != 3 {
			t.Errorf("%v: Stufe %d, erwartet 3", args, got)
		}
	}
	if got := commandLevel([]string{"rescue", "quelle.img", filepath.Join(dir, "neu.img")}); got != 2 {
		t.Errorf("Rettung in neue Datei: Stufe %d, erwartet 2", got)
	}
}

// Verbindlich ist die Stufe im Auftrag selbst: Auch wenn die Vorprüfung ein Ziel nicht erkennt (hier
// nimmt sie „64K“ für die Quelle), öffnet ein Auftrag mit FPT_RIGHTS=retten kein Laufwerk zum Schreiben.
func TestRightsEnforcedInJob(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix-Geräteknoten")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	os.WriteFile(src, make([]byte, 1<<20), 0o644)
	link := filepath.Join(dir, "ziel.img")
	if err := os.Symlink("/dev/null", link); err != nil {
		t.Fatal(err)
	}
	sqlite := filepath.Join(dir, "a.sqlite")
	os.WriteFile(sqlite, make([]byte, 4096), 0o644)
	t.Setenv("FPT_RIGHTS", "retten")
	gzb, err := os.ReadFile("../fsx/testdata/fat16.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(gzb))
	raw, _ := io.ReadAll(zr)
	fat := filepath.Join(dir, "stick.img")
	os.WriteFile(fat, raw, 0o644)
	for _, args := range [][]string{
		{"rescue", "--block", "64K", src, link},
		{"dbrecover", sqlite, "--out", link},
		{"undelete", fat, "--bodyfile", link},
		{"undelete", fat, "--timeline", link},
		{"undelete", fat, "--timeline-html", link},
	} {
		code, out := runFpt(t, args...)
		if code == 0 || !strings.Contains(out, "Schreiben auf Laufwerke erlaubt nur die Stufe „alles“") {
			t.Errorf("%v mit Stufe „retten“: Code %d, Ausgabe:\n%s", args, code, out)
		}
	}
	// Ohne eingeschränkte Stufe ist die Sperre wieder aus (Kommandozeile, Stufe „alles“).
	t.Setenv("FPT_RIGHTS", "")
	runFpt(t, "version")
	if disk.WriteGuard != nil {
		t.Fatal("Schreibsperre bleibt nach einem Auftrag ohne Rechtestufe aktiv")
	}
}
