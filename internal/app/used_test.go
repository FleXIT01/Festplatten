package app

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// buildDisk: GPT mit ext4 (Dateien), FAT32 (Datei) und einer unbekannten Partition; alles andere Zufall.
func buildDisk(t *testing.T) (img string, files map[string][]byte) {
	testutil.Need(t, "sfdisk", "mkfs.ext4", "mkfs.vfat", "mcopy", "e2fsck", "fsck.vfat", "debugfs", "mtype")
	dir := t.TempDir()
	img = filepath.Join(dir, "platte.img")
	b := make([]byte, 128<<20)
	rand.Read(b)
	os.WriteFile(img, b, 0o644)
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader("label: gpt\nstart=2048, size=81920, type=L\nstart=83968, size=81920, type=EBD0A0A2-B9E5-4433-87C0-68B6B72699C7\nstart=165888, size=40960, type=L\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v %s", err, out)
	}
	src := filepath.Join(dir, "inhalt")
	os.MkdirAll(src, 0o755)
	files = map[string][]byte{"daten.bin": make([]byte, 5<<20+333), "brief.txt": []byte("Grüß Gott\n")}
	rand.Read(files["daten.bin"])
	for n, c := range files {
		os.WriteFile(filepath.Join(src, n), c, 0o644)
	}
	part := func(start, size int64) string {
		p := filepath.Join(dir, "p.img")
		all, _ := os.ReadFile(img)
		os.WriteFile(p, all[start*512:(start+size)*512], 0o644)
		return p
	}
	put := func(p string, start int64) {
		pb, _ := os.ReadFile(p)
		all, _ := os.ReadFile(img)
		copy(all[start*512:], pb)
		os.WriteFile(img, all, 0o644)
	}
	e := part(2048, 81920)
	sh(t, "mkfs.ext4", "-q", "-F", "-E", "nodiscard", "-d", src, e)
	put(e, 2048)
	f := part(83968, 81920)
	sh(t, "mkfs.vfat", "-F", "32", f)
	sh(t, "mcopy", "-i", f, filepath.Join(src, "brief.txt"), "::brief.txt")
	put(f, 83968)
	return img, files
}

func checkDisk(t *testing.T, img string, files map[string][]byte, orig string) {
	t.Helper()
	ext := extract(t, img, 2048, 81920)
	sh(t, "e2fsck", "-fn", ext)
	for n, want := range files {
		got, _ := exec.Command("debugfs", "-R", "cat /"+n, ext).Output()
		if !bytes.Equal(got, want) {
			t.Errorf("%s im Ziel verändert", n)
		}
	}
	fat := extract(t, img, 83968, 81920)
	sh(t, "fsck.vfat", "-n", fat)
	if got := sh(t, "mtype", "-i", fat, "::brief.txt"); got != "Grüß Gott\n" {
		t.Errorf("FAT-Datei: %q", got)
	}
	a, _ := os.ReadFile(orig)
	b, _ := os.ReadFile(img)
	if !bytes.Equal(a[165888*512:(165888+40960)*512], b[165888*512:(165888+40960)*512]) {
		t.Error("unbekannte Partition nicht vollständig kopiert")
	}
	if !bytes.Equal(a[:34*512], b[:34*512]) {
		t.Error("Partitionstabelle nicht kopiert")
	}
}

// emptyMB zählt die Stellen (je 1 MB), an denen im Ziel nichts steht, obwohl die Quelle dort Daten hat.
func emptyMB(t *testing.T, src, dst string) (n int) {
	a, err := os.ReadFile(src)
	b, err2 := os.ReadFile(dst)
	if err != nil || err2 != nil || len(a) != len(b) {
		t.Fatalf("%v %v, %d und %d Byte", err, err2, len(a), len(b))
	}
	empty := make([]byte, 1<<20)
	for o := 0; o+len(empty) <= len(a); o += len(empty) {
		if bytes.Equal(b[o:o+len(empty)], empty) && !bytes.Equal(a[o:o+len(empty)], empty) {
			n++
		}
	}
	return n
}

func TestCloneAndImageUsedOnly(t *testing.T) {
	img, files := buildDisk(t)
	dir := t.TempDir()
	// Klonen in eine vorhandene Datei mit altem Inhalt (Muster 0xAA): Sie entsteht neu, freie Bereiche bleiben leer.
	// (Auf einem Laufwerk bleibt dort der alte Inhalt stehen, das prüft imaging/TestCloneUnbenutzt.)
	dst := filepath.Join(dir, "ziel.img")
	os.WriteFile(dst, bytes.Repeat([]byte{0xAA}, 128<<20), 0o644)
	out := mustOK(t, "clone", img, dst, "--used-only", "--verify")
	if !strings.Contains(out, "übersprungen") || !strings.Contains(out, "Verifikation erfolgreich") || !strings.Contains(out, "vollständig kopiert") {
		t.Fatalf("clone --used-only:\n%s", out)
	}
	checkDisk(t, dst, files, img)
	if skipped := emptyMB(t, img, dst); skipped < 40 {
		t.Errorf("freie Bereiche wurden mitkopiert: nur %d MB übersprungen", skipped)
	}
	// komprimiertes Image nur der belegten Bereiche, zurückspielen
	gz := filepath.Join(dir, "sicherung.img.gz")
	mustOK(t, "image", "create", img, gz, "--used-only")
	full := filepath.Join(dir, "voll.img.gz")
	mustOK(t, "image", "create", img, full)
	// freie Bereiche der beiden Dateisysteme (~70 MB) fallen weg; unpartitionierter Bereich und die
	// unbekannte Partition werden absichtlich vollständig gesichert (dort können Daten liegen)
	if a, b := fileLen(gz), fileLen(full); a*10 > b*6 {
		t.Errorf("Image nur der belegten Bereiche nicht deutlich kleiner: %d vs. %d", a, b)
	}
	back := filepath.Join(dir, "zurueck.img")
	os.WriteFile(back, make([]byte, 128<<20), 0o644)
	mustOK(t, "image", "restore", gz, back)
	checkDisk(t, back, files, img)
	// Rettung mit Vorrang für Dateisystem-Metadaten und belegte Daten
	res := filepath.Join(dir, "rettung.img")
	out = mustOK(t, "rescue", img, res, "--fs-first", "--map", filepath.Join(dir, "r.map"))
	if !strings.Contains(out, "Vorrang: Dateisystem-Metadaten") || !strings.Contains(out, "Vollständig gerettet") {
		t.Fatalf("rescue --fs-first:\n%s", out)
	}
	if a, b := mustRead(t, img), mustRead(t, res); !bytes.Equal(a, b) {
		t.Fatal("Rettungsabbild weicht ab")
	}
}

func fileLen(p string) int64 { st, _ := os.Stat(p); return st.Size() }
func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
