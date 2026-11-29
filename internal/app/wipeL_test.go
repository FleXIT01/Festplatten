package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wipe --part löscht nur eine Partition; wipe --proof bestätigt per Carving.
func TestWipePartAndProof(t *testing.T) {
	have(t, "sfdisk")
	dir := t.TempDir()
	img := filepath.Join(dir, "d.img")
	f, _ := os.Create(img)
	f.Truncate(16 << 20)
	f.Close()
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader("label: dos\nstart=2048, size=8192, type=83\nstart=10240, size=8192, type=83\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v %s", err, out)
	}
	// Markierungen in beide Partitionen
	writeAt(t, img, []byte("PART-EINS-DATEN"), 2048*512)
	writeAt(t, img, []byte("PART-ZWEI-DATEN"), 10240*512)
	o := mustOK(t, "wipe", img, "--part", "1", "--method", "zero", "--cert-dir", "")
	if !strings.Contains(o, "Teillöschung") {
		t.Fatalf("keine Teillöschung: %s", o)
	}
	b, _ := os.ReadFile(img)
	if strings.Contains(string(b[2048*512:2048*512+32]), "PART-EINS") {
		t.Fatal("Partition 1 nicht gelöscht")
	}
	if !strings.Contains(string(b[10240*512:10240*512+32]), "PART-ZWEI") {
		t.Fatal("Partition 2 fälschlich verändert")
	}
}

// --proof meldet eine bestandene Gegenprobe auf leerem Laufwerk.
func TestWipeProof(t *testing.T) {
	img := randomFile(t, "p.img", 4<<20)
	o := mustOK(t, "wipe", img, "--method", "zero", "--proof", "--cert-dir", t.TempDir())
	if !strings.Contains(o, "Gegenprobe") {
		t.Fatalf("keine Gegenprobe: %s", o)
	}
}
