package fsx

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestNTFSUndeleteRoundtrip beweist die NTFS-Wiederherstellung gegen echte
// Werkzeuge: mkntfs legt ein echtes NTFS an, ntfs-3g hängt es ein, wir schreiben
// Dateien mit bekanntem Inhalt (klein → resident im MFT, groß → eigene Cluster)
// in verschachtelten Ordnern, löschen sie, hängen aus – und fpt muss sie über
// den Voll-MFT-Scan mit korrektem Pfad und Byte-für-Byte gleichem Inhalt finden.
func TestNTFSUndeleteRoundtrip(t *testing.T) {
	for _, bin := range []string{"mkntfs", "ntfs-3g", "fusermount"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s nicht installiert", bin)
		}
	}
	dir := t.TempDir()
	img := filepath.Join(dir, "nt.img")
	if err := os.WriteFile(img, make([]byte, 48<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("mkntfs", "-Q", "-F", "-s", "512", img).CombinedOutput(); err != nil {
		t.Fatalf("mkntfs: %v\n%s", err, out)
	}

	mnt := filepath.Join(dir, "mnt")
	if err := os.Mkdir(mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ntfs-3g", img, mnt).CombinedOutput(); err != nil {
		t.Skipf("ntfs-3g mount nicht möglich (fuse?): %v\n%s", err, out)
	}
	unmounted := false
	umount := func() {
		if unmounted {
			return
		}
		exec.Command("fusermount", "-u", mnt).Run()
		unmounted = true
	}
	defer umount()

	// klein: resident im MFT; groß: eigene Cluster (nicht-resident)
	small := []byte("GEHEIM: Vertrag 2026, Betrag 12.345,67 EUR – bitte nicht verlieren.\n")
	big := make([]byte, 400*1024)
	rand.Read(big)
	want := map[string][]byte{
		"/brief.txt":               small,
		"/Projekte/2026/plan.bin":  big,
		"/Projekte/2026/notiz.txt": []byte("kurze Notiz, ebenfalls resident\n"),
	}
	if err := os.MkdirAll(filepath.Join(mnt, "Projekte", "2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, data := range want {
		if err := os.WriteFile(filepath.Join(mnt, filepath.FromSlash(p[1:])), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := exec.Command("sync").Run(); err != nil {
		t.Fatal(err)
	}
	// löschen und aushängen, damit der Treiber alles schreibt
	for p := range want {
		if err := os.Remove(filepath.Join(mnt, filepath.FromSlash(p[1:]))); err != nil {
			t.Fatal(err)
		}
	}
	exec.Command("sync").Run()
	umount()

	raw, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	n, err := OpenNTFS(memR(raw), 0)
	if err != nil {
		t.Fatalf("OpenNTFS: %v", err)
	}
	files, err := n.List(true, nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	found := map[string]bool{}
	for _, f := range files {
		data, ok := want[f.Path]
		if !ok || f.Dir {
			continue
		}
		var buf bytes.Buffer
		if err := n.Recover(f, &buf); err != nil {
			t.Errorf("%s: Recover: %v", f.Path, err)
			continue
		}
		if !bytes.Equal(buf.Bytes(), data) {
			t.Errorf("%s: Inhalt weicht ab (%d vs %d Bytes, Chance=%q)", f.Path, buf.Len(), len(data), f.Chance)
			continue
		}
		found[f.Path] = true
	}
	for p := range want {
		if !found[p] {
			t.Errorf("gelöschte Datei %s nicht byte-identisch wiederhergestellt", p)
		}
	}
}
