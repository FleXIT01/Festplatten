package fsx

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type fileReader struct{ f *os.File }

func (r fileReader) ReadAt(p []byte, off int64) (int, error) { return r.f.ReadAt(p, off) }

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func needTools(t *testing.T, tools ...string) {
	for _, x := range tools {
		if _, err := exec.LookPath(x); err != nil {
			t.Skipf("%s nicht installiert", x)
		}
	}
}

// zeroFree überschreibt alle als frei gemeldeten Bereiche mit Nullen und liefert die Belegung.
func zeroFree(t *testing.T, img string) *Allocation {
	f, err := os.OpenFile(img, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	a, err := AllocationAt(fileReader{f}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range a.Free {
		if _, err := f.WriteAt(make([]byte, r[1]), r[0]); err != nil {
			t.Fatal(err)
		}
	}
	if a.UsedBytes <= 0 || a.UsedBytes >= a.Size || len(a.Meta) == 0 {
		t.Fatalf("%s: unplausibel: belegt %d von %d, %d Metadatenbereiche", a.FS, a.UsedBytes, a.Size, len(a.Meta))
	}
	return a
}

// randomImage legt eine Datei voller Zufallsdaten an – freier Platz ist so nie zufällig null.
func randomImage(t *testing.T, size int) string {
	p := filepath.Join(t.TempDir(), "fs.img")
	b := make([]byte, size)
	rand.Read(b)
	os.WriteFile(p, b, 0o644)
	return p
}

func payload(t *testing.T) (string, map[string][]byte) {
	dir := filepath.Join(t.TempDir(), "inhalt")
	os.MkdirAll(filepath.Join(dir, "ordner"), 0o755)
	files := map[string][]byte{"klein.txt": []byte("Hallo aus Wien\n"), "ordner/gross.bin": make([]byte, 3<<20+12345)}
	rand.Read(files["ordner/gross.bin"])
	for n, b := range files {
		os.WriteFile(filepath.Join(dir, n), b, 0o644)
	}
	return dir, files
}

// Nach dem Nullen aller „freien“ Bereiche muss das Dateisystem fehlerfrei und jede Datei unverändert
// sein – sonst hätte die Belegungskarte Daten als frei gemeldet. Zusätzlich: freie Blöcke wie e2fsprogs.
func TestAllocationExt4(t *testing.T) {
	needTools(t, "mkfs.ext4", "e2fsck", "debugfs", "dumpe2fs")
	img := randomImage(t, 64<<20)
	dir, files := payload(t)
	run(t, "mkfs.ext4", "-q", "-F", "-E", "nodiscard", "-d", dir, img)
	a := zeroFree(t, img)
	run(t, "e2fsck", "-fn", img)
	for n, want := range files {
		got, _ := exec.Command("debugfs", "-R", "cat /"+n, img).Output() // nur stdout (Versionszeile steht in stderr)
		if !bytes.Equal(got, want) {
			t.Errorf("%s nach dem Nullen verändert (%d statt %d Bytes)", n, len(got), len(want))
		}
	}
	info := run(t, "dumpe2fs", "-h", img)
	free, _ := strconv.ParseInt(regexp.MustCompile(`Free blocks:\s+(\d+)`).FindStringSubmatch(info)[1], 10, 64)
	if got := (a.Size - a.UsedBytes) / a.Unit; got != free {
		t.Errorf("freie Blöcke: %d, e2fsprogs: %d", got, free)
	}
}

func TestAllocationFAT32(t *testing.T) {
	needTools(t, "mkfs.vfat", "mcopy", "fsck.vfat", "mtype")
	img := randomImage(t, 64<<20)
	run(t, "mkfs.vfat", "-F", "32", img)
	dir, files := payload(t)
	run(t, "mcopy", "-s", "-i", img, filepath.Join(dir, "klein.txt"), filepath.Join(dir, "ordner"), "::")
	zeroFree(t, img)
	run(t, "fsck.vfat", "-n", img)
	for n, want := range files {
		if got := run(t, "mtype", "-i", img, "::"+n); got != string(want) {
			t.Errorf("%s verändert", n)
		}
	}
}

func TestAllocationNTFS(t *testing.T) {
	needTools(t, "mkfs.ntfs", "ntfscp", "ntfscat", "ntfsfix")
	img := randomImage(t, 64<<20)
	run(t, "mkfs.ntfs", "-q", "-F", "-f", img)
	_, files := payload(t)
	for n, b := range files {
		src := filepath.Join(t.TempDir(), "x")
		os.WriteFile(src, b, 0o644)
		run(t, "ntfscp", "-f", img, src, strings.ReplaceAll(filepath.Base(n), "/", "_"))
	}
	zeroFree(t, img)
	if out := run(t, "ntfsfix", "-n", img); strings.Contains(out, "rror") {
		t.Fatalf("ntfsfix:\n%s", out)
	}
	for n, want := range files {
		if got := run(t, "ntfscat", img, filepath.Base(n)); got != string(want) {
			t.Errorf("%s verändert", n)
		}
	}
}

func TestAllocationExFAT(t *testing.T) {
	needTools(t, "mkfs.exfat", "fsck.exfat")
	img := randomImage(t, 64<<20)
	run(t, "mkfs.exfat", img)
	zeroFree(t, img)
	run(t, "fsck.exfat", "-n", img)
}

func TestMergeInvert(t *testing.T) {
	m := Merge([][2]int64{{10, 5}, {0, 4}, {12, 10}, {30, 1}})
	if len(m) != 3 || m[1] != [2]int64{10, 12} {
		t.Fatal(m)
	}
	if inv := Invert(m, 0, 40); len(inv) != 3 || inv[0] != [2]int64{4, 6} || inv[2] != [2]int64{31, 9} {
		t.Fatal(inv)
	}
}
