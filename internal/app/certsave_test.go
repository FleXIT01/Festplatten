package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/cert"
)

// fpt cert save in einen Ordner: alle Dateien kopiert, Prüfkette am Ziel intakt, wiederholtes Sichern
// derselben Sitzung landet im selben Unterordner.
func TestCertSaveToFolder(t *testing.T) {
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	src := t.TempDir()
	for i := 0; i < 2; i++ {
		p := cert.NewPayload("disk-clean", "Festplatten-Toolkit", "test")
		p.Result = "ERFOLGREICH"
		if _, err := cert.WriteChained(src, p); err != nil {
			t.Fatal(err)
		}
	}
	stick := t.TempDir()
	if err := certSave(stick, src, false); err != nil {
		t.Fatal(err)
	}
	dirs, _ := filepath.Glob(filepath.Join(stick, "fpt-zertifikate-*"))
	if len(dirs) != 1 {
		t.Fatalf("erwartet ein Unterordner, gefunden %v", dirs)
	}
	all, _ := os.ReadDir(src)
	var srcFiles []os.DirEntry
	for _, e := range all {
		if !strings.HasSuffix(e.Name(), ".lock") { // Sperrdatei der Prüfkette gehört nicht auf den Stick
			srcFiles = append(srcFiles, e)
		}
	}
	dstFiles, _ := os.ReadDir(dirs[0])
	if len(srcFiles) != len(dstFiles) {
		t.Fatalf("%d Dateien im Original, %d gesichert", len(srcFiles), len(dstFiles))
	}
	if _, intact, err := cert.VerifyChain(dirs[0], ""); err != nil || !intact {
		t.Fatalf("Prüfkette am Ziel: intakt=%v err=%v", intact, err)
	}
	// dritte Löschung derselben Sitzung, erneut sichern → selber Ordner, jetzt 3 Glieder
	p := cert.NewPayload("disk-clean", "Festplatten-Toolkit", "test")
	if _, err := cert.WriteChained(src, p); err != nil {
		t.Fatal(err)
	}
	if err := certSave(stick, src, false); err != nil {
		t.Fatal(err)
	}
	dirs2, _ := filepath.Glob(filepath.Join(stick, "fpt-zertifikate-*"))
	entries, intact, _ := cert.VerifyChain(dirs2[0], "")
	if len(dirs2) != 1 || !intact || len(entries) != 3 {
		t.Fatalf("zweites Sichern: Ordner %v, intakt %v, Glieder %d", dirs2, intact, len(entries))
	}
}

func TestCertSaveErrors(t *testing.T) {
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	if err := certSave(t.TempDir(), t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "keine Zertifikate") {
		t.Fatalf("leerer Ordner: %v", err)
	}
	src := t.TempDir()
	if _, err := cert.WriteChained(src, cert.NewPayload("disk-clean", "x", "t")); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "datei.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	if err := certSave(f, src, false); err == nil {
		t.Fatal("eine normale Datei als Ziel wurde akzeptiert")
	}
}
