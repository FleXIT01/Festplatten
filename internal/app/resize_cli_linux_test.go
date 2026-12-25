//go:build linux

package app

import (
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Assistenten über die Kommandozeile: Platz schaffen, verschieben, wieder ausdehnen – mit echtem
// NTFS und ext4, danach prüfen die Werkzeuge selbst die Dateisysteme.
func TestPartUmbauCLI(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("braucht root (Loop-Geräte)")
	}
	testutil.Need(t, "mkfs.ntfs", "ntfsresize", "mkfs.ext4", "resize2fs", "e2fsck", "dumpe2fs", "sfdisk")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	dir := t.TempDir()
	img := filepath.Join(dir, "platte.img")
	if err := os.WriteFile(img, make([]byte, 600<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "part", "create-table", img, "gpt")
	mustOK(t, "part", "add", img, "--size", "300M", "--type", "windows")
	mustOK(t, "part", "add", img, "--size", "100M")
	mkfsRegion := func(off, size int64, args ...string) {
		l, err := exec.Command("losetup", "-f", "--show", "-o", fmt.Sprint(off), "--sizelimit", fmt.Sprint(size), img).Output()
		if err != nil {
			t.Fatal(err)
		}
		loop := strings.TrimSpace(string(l))
		defer exec.Command("losetup", "-d", loop).Run()
		if out, err := exec.Command(args[0], append(args[1:], loop)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	mkfsRegion(1<<20, 300<<20, "mkfs.ntfs", "-q", "-F", "-f", "-L", "Windows", "-p", "2048")
	mkfsRegion(301<<20, 100<<20, "mkfs.ext4", "-q", "-F", "-L", "daten")
	// Platz schaffen: die größte Partition (NTFS) um 120 MB verkleinern
	out := mustOK(t, "part", "platz", img, "120M")
	if !strings.Contains(out, "Partition 1 (NTFS") || !strings.Contains(out, "Umbau abgeschlossen") {
		t.Fatalf("platz:\n%s", out)
	}
	// ext4 nach vorn an die NTFS-Partition schieben
	out = mustOK(t, "part", "move", img, "2", "anfang")
	if !strings.Contains(out, "nach vorn") {
		t.Fatalf("move:\n%s", out)
	}
	// nur anzeigen
	out = mustOK(t, "part", "ausdehnen", img, "1", "--dry-run")
	if !strings.Contains(out, "vergrößern") || !strings.Contains(out, "nichts verändert") {
		t.Fatalf("dry-run:\n%s", out)
	}
	// ausdehnen: ext4 wandert ans Ende, NTFS nimmt den Platz
	out = mustOK(t, "part", "ausdehnen", img, "1")
	if !strings.Contains(out, "nach hinten") || !strings.Contains(out, "Umbau abgeschlossen") {
		t.Fatalf("ausdehnen:\n%s", out)
	}
	sf, err := exec.Command("sfdisk", "-d", img).Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sf), "start=        2048, size=     1019904") || !strings.Contains(string(sf), "size=      204800") {
		t.Fatalf("Endlage:\n%s", sf)
	}
	// JSON-Plan mit Fehler für die Oberfläche
	out = mustOK(t, "part", "umbau", img, "1:size=1M", "--json")
	if !strings.Contains(out, `"error"`) || !strings.Contains(out, "mindestens") {
		t.Fatalf("json:\n%s", out)
	}
}

// Nach einem Stromausfall weiß nur das Journal noch vom Umbau; die Übersicht fragt danach.
func TestUmbauOpen(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	get := func() string {
		w := httptest.NewRecorder()
		(&guiServer{}).umbauOpen(w, httptest.NewRequest("GET", "/api/umbau-open", nil))
		return strings.TrimSpace(w.Body.String())
	}
	p, err := umbauJournalDefault()
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(p), 0o700)
	for _, c := range []struct{ journal, want string }{
		{"", "{}"},
		{"{", "{}"},
		{`{"plan":{"version":1,"sector_size":512,"device":"/dev/sdx"},"step":1}`, `{"dev":"/dev/sdx"}`},
		{`{"plan":{"version":1,"sector_size":512,"device":"/dev/sdx"},"step":1,"finished":true}`, "{}"},
	} {
		if c.journal != "" {
			os.WriteFile(p, []byte(c.journal), 0o600)
		}
		if got := strings.Join(strings.Fields(get()), ""); got != c.want {
			t.Errorf("%q: %s statt %s", c.journal, got, c.want)
		}
	}
}
