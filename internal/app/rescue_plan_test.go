package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/rescue"
)

func TestRescuePlanKeepsSourceTargetAndMapUnchanged(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	dst := filepath.Join(dir, "ziel.img")
	mapFile := dst + ".map"
	data := bytes.Repeat([]byte{0x42}, 64<<10)
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}

	out := mustOK(t, "rescue", "--plan", "--write-block", src, dst)
	if !strings.Contains(out, "Neuer Rettungsvorgang") || !strings.Contains(out, "Benötigte Zielkapazität") {
		t.Fatal(out)
	}
	for _, path := range []string{dst, mapFile} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("Vorschau hat %s angelegt: %v", path, err)
		}
	}

	mustOK(t, "rescue", src, dst)
	before, err := os.ReadFile(mapFile)
	if err != nil {
		t.Fatal(err)
	}
	out = mustOK(t, "rescue", src, dst, "--plan")
	if !strings.Contains(out, "Fortsetzung möglich") {
		t.Fatal(out)
	}
	if err := os.Truncate(dst, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := makeRescuePlan(src, dst, mapFile, false); !errors.Is(err, rescue.ErrMapMismatch) {
		t.Fatalf("gekürztes Ziel akzeptiert: %v", err)
	}
	if info, err := os.Stat(dst); err != nil || info.Size() != 0 {
		t.Fatalf("Zieldatei wurde verändert: %v, %v", info, err)
	}
	if after, err := os.ReadFile(mapFile); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("Mapdatei wurde verändert: %v", err)
	}
	if after, err := os.ReadFile(src); err != nil || !bytes.Equal(data, after) {
		t.Fatalf("Quelle wurde verändert: %v", err)
	}
}
