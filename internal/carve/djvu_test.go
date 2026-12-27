package carve

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func werkzeug(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func TestDjVuEchteDateien(t *testing.T) {
	testutil.Need(t, "cjb2", "djvm")
	dir := t.TempDir()
	p := func(n string) string { return filepath.Join(dir, n) }
	pbm := append([]byte("P4\n640 480\n"), make([]byte, 80*480)...)
	rand.New(rand.NewSource(2)).Read(pbm[11 : 11+80*100])
	os.WriteFile(p("seite.pbm"), pbm, 0o644)
	werkzeug(t, "cjb2", p("seite.pbm"), p("eins.djvu"))
	werkzeug(t, "djvm", "-c", p("buch.djvu"), p("eins.djvu"), p("eins.djvu"))
	eins, _ := os.ReadFile(p("eins.djvu"))
	buch, _ := os.ReadFile(p("buch.djvu"))
	if len(eins) == 0 || len(buch) <= len(eins) || !bytes.HasPrefix(buch, []byte("AT&TFORM")) {
		t.Fatalf("Vorlagen: %d, %d", len(eins), len(buch))
	}
	exaktGefunden(t, []string{"djvu", "djvu"}, eins, buch)
}

func TestDjVuKeineFehltreffer(t *testing.T) { keineFehltreffer(t, "djvu") }
