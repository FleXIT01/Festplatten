package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Im Live-System darf der Live-Stick (ISO 9660 mit Kennung FPT_LIVE) ohne --force-system nicht
// beschrieben werden; außerhalb des Live-Systems (z. B. Stick neu beschreiben) schon.
func TestLiveMediumProtected(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "stick.img")
	b := make([]byte, 64*2048)
	pvd := b[16*2048:]
	pvd[0] = 1
	copy(pvd[1:6], "CD001")
	copy(pvd[40:72], "FPT_LIVE                        ")
	if err := os.WriteFile(iso, b, 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "platte.img")
	if err := os.WriteFile(other, make([]byte, 64*2048), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("FPT_LIVE", "")
	if !runningLive() {
		if _, err := checkWritable(iso, false); err != nil {
			t.Fatalf("außerhalb des Live-Systems muss ein Live-Stick beschreibbar sein: %v", err)
		}
	}

	t.Setenv("FPT_LIVE", "1")
	_, err := checkWritable(iso, false)
	if err == nil || !strings.Contains(err.Error(), "fpt-Live-Medium") {
		t.Fatalf("Live-Stick im Live-System nicht geschützt: %v", err)
	}
	if _, err := checkWritable(iso, true); err != nil {
		t.Fatalf("--force-system muss den Schutz aufheben: %v", err)
	}
	if _, err := checkWritable(other, false); err != nil {
		t.Fatalf("andere Laufwerke dürfen nicht betroffen sein: %v", err)
	}
	if _, _, err := openForWrite(iso, false, false); err == nil {
		t.Fatal("openForWrite hat den Live-Stick geöffnet")
	}
}
