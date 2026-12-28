package zipaes

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Eine ausgepackte Datei bekommt ihren Namen erst, wenn sie ganz und geprüft ist.
func TestExtractKeineHalbenDateien(t *testing.T) {
	src := t.TempDir()
	data := make([]byte, 3<<20)
	rand.Read(data)
	if err := os.WriteFile(filepath.Join(src, "gross.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	zip := filepath.Join(t.TempDir(), "a.zip")
	if _, err := Create(zip, []string{filepath.Join(src, "gross.bin")}, []byte("geheimnis123"), Options{}); err != nil {
		t.Fatal(err)
	}
	seen := &testutil.Halbe{Dir: t.TempDir()}
	n, err := Extract(zip, seen.Dir, []byte("geheimnis123"), Options{Progress: func(int64) { seen.Look() }})
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	seen.Check(t)
	if _, err := Extract(zip, seen.Dir, []byte("geheimnis123"), Options{}); !os.IsExist(err) && err == nil {
		t.Error("vorhandene Datei wurde überschrieben")
	}
}
