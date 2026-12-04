package app

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fpt undelete --snapshots / --snapshot am echten APFS-Image mit 512 Snapshots (dissect.apfs-Testdaten):
// Die Datei /file gibt es nur noch in den Snapshots – sie muss mit dem damaligen Inhalt zurückkommen.
func TestUndeleteAPFSSnapshot(t *testing.T) {
	dir := os.Getenv("FPT_APFS_DATA")
	if dir == "" {
		t.Skip("FPT_APFS_DATA nicht gesetzt")
	}
	f, err := os.Open(filepath.Join(dir, "snapshot.bin.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	img := filepath.Join(tmp, "snap.img")
	o, _ := os.Create(img)
	if _, err := io.Copy(o, zr); err != nil {
		t.Fatal(err)
	}
	o.Close()

	out := mustOK(t, "undelete", img, "--snapshots")
	for _, want := range []string{"Snapshots", "512", "Snapshot 0", "Snapshot 511"} {
		if !strings.Contains(out, want) {
			t.Fatalf("Liste ohne %q:\n%s", want, out)
		}
	}
	dst := filepath.Join(tmp, "out")
	out = mustOK(t, "undelete", img, "--snapshot", "Snapshot 42", "--out", dst)
	if !strings.Contains(out, "seit dem Snapshot gelöscht") {
		t.Fatalf("Chance fehlt:\n%s", out)
	}
	b, err := os.ReadFile(filepath.Join(dst, "file"))
	if err != nil || string(b) != "Snapshot 42\n" {
		t.Fatalf("/file aus Snapshot: %q (%v)\n%s", b, err, out)
	}
	if code, out := runFpt(t, "undelete", img, "--snapshot", "gibt es nicht"); code == 0 || !strings.Contains(out, "nicht gefunden") {
		t.Fatalf("unbekannter Snapshot: Exit %d\n%s", code, out)
	}
	if code, out := runFpt(t, "undelete", img, "--apfs-volume", "Daten"); code == 0 || !strings.Contains(out, "nicht gefunden") {
		t.Fatalf("unbekanntes Volume: Exit %d\n%s", code, out)
	}
}
