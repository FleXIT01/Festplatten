package fsx

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func squashBild(t testing.TB, dir string, args ...string) []byte {
	t.Helper()
	testutil.Need(t, "mksquashfs")
	img := filepath.Join(t.TempDir(), "t.sqfs")
	a := append([]string{dir, img, "-quiet", "-noappend", "-no-progress"}, args...)
	if out, err := exec.Command("mksquashfs", a...).CombinedOutput(); err != nil {
		t.Fatalf("mksquashfs %v: %v\n%s", args, err, out)
	}
	b, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// squashInhalt deckt die Fälle des Aufbaus ab: ganze Blöcke, Reste (Fragmente), Lücken, unkomprimierbare Daten,
// lange Ordner (mehrere Köpfe, erweiterter Ordner-Eintrag).
func squashInhalt() map[string][]byte {
	zufall := make([]byte, 300000)
	rand.New(rand.NewSource(1)).Read(zufall)
	mitLuecke := muster(700000)
	copy(mitLuecke[131072:], make([]byte, 400000))
	want := map[string][]byte{
		"klein.txt":                   []byte("hallo"),
		"leer":                        {},
		"Ärger mit Umlauten – 1.md":   []byte("ö"),
		"zufall.bin":                  zufall,
		"muster.bin":                  muster(1 << 20),
		"genau ein Block":             muster(131072),
		"ein Block und eins":          muster(131073),
		"mit luecke.bin":              mitLuecke,
		"nur nullen.bin":              make([]byte, 500000),
		"tief/1/2/3/4/5/6/7/8/9/zehn": []byte("tief"),
	}
	for i := 0; i < 700; i++ {
		want["viele/eine Datei mit recht langem Namen Nummer "+strconv.Itoa(1000+i)] = muster(i % 90)
	}
	return want
}

func squashLesen(t *testing.T, img []byte) map[string][]byte {
	t.Helper()
	l, err := OpenAny(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := l.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]byte{}
	for _, f := range files {
		if f.Dir {
			continue
		}
		var b bytes.Buffer
		if err := l.(Recoverer).Recover(f, &b); err != nil {
			t.Fatalf("%s: %v", f.Path, err)
		}
		if int64(b.Len()) != f.Size {
			t.Fatalf("%s: %d statt %d Bytes", f.Path, b.Len(), f.Size)
		}
		got[strings.TrimPrefix(f.Path, "/")] = b.Bytes()
	}
	return got
}

func TestSquashFSVerfahren(t *testing.T) {
	want := squashInhalt()
	dir := isoBaum(t, want)
	for name, args := range map[string][]string{
		"gzip": {"-comp", "gzip"}, "lzo": {"-comp", "lzo"}, "lz4": {"-comp", "lz4"}, "xz": {"-comp", "xz"},
		"zstd": {"-comp", "zstd"}, "lzma": {"-comp", "lzma"}, "unkomprimiert": {"-no-compression"},
		"kleine Bloecke": {"-b", "4096"}, "grosse Bloecke": {"-b", "1048576", "-comp", "zstd"},
		"ohne Fragmente": {"-no-fragments"}, "immer Fragmente": {"-always-use-fragments"},
	} {
		t.Run(name, func(t *testing.T) { isoVergleich(t, want, squashLesen(t, squashBild(t, dir, args...))) })
	}
}

// Verknüpfungen werden nie aufgelöst, Geräte-Dateien übersprungen, harte Verknüpfungen sind normale Dateien.
func TestSquashFSBesonderes(t *testing.T) {
	dir := isoBaum(t, map[string][]byte{"echt.txt": []byte("x")})
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "zeiger")); err != nil {
		t.Skip("keine Verknüpfungen möglich:", err)
	}
	if err := os.Link(filepath.Join(dir, "echt.txt"), filepath.Join(dir, "zweiter Name")); err != nil {
		t.Skip("keine harten Verknüpfungen möglich:", err)
	}
	img := squashBild(t, dir, "-p", "geraet c 666 0 0 1 3", "-p", "platte b 666 0 0 8 0")
	isoVergleich(t, map[string][]byte{"echt.txt": []byte("x"), "zweiter Name": []byte("x"), "zeiger": []byte("/etc/passwd")}, squashLesen(t, img))
}

// Beschädigte und abgeschnittene Stellen werden als Lücke gemeldet, nie verschwiegen.
func TestSquashFSBeschaedigt(t *testing.T) {
	daten := muster(3 * 131072)
	img := squashBild(t, isoBaum(t, map[string][]byte{"a.bin": daten}), "-comp", "gzip")
	img[96] ^= 0xFF // der erste gepackte Block
	img[97] ^= 0xFF
	f, err := OpenSquashFS(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.List(false, nil)
	if err != nil || len(files) != 1 {
		t.Fatalf("%d, %v", len(files), err)
	}
	var b bytes.Buffer
	var gap *GapError
	if err := f.Recover(files[0], &b); !errors.As(err, &gap) || gap.Missing != 131072 || b.Len() != len(daten) {
		t.Fatalf("beschädigt: %v, %d Bytes", err, b.Len())
	}
	if !bytes.Equal(b.Bytes()[131072:], daten[131072:]) {
		t.Fatal("die heilen Blöcke sind falsch")
	}
	if _, err := OpenSquashFS(bytes.NewReader(img[:200]), 0); err != nil {
		t.Fatal("der Kopf allein ist lesbar:", err)
	}
	cut, _ := OpenSquashFS(bytes.NewReader(img[:200]), 0)
	if _, err := cut.List(false, nil); err == nil {
		t.Fatal("abgeschnitten: kein Fehler")
	}
}

// Von den xz-Zusatzfiltern (BCJ) kann fpt nur x86. Ist ein anderer erlaubt gewesen, muss das schon beim Öffnen
// feststehen, damit es gesagt wird.
func TestSquashFSFilter(t *testing.T) {
	dir := isoBaum(t, map[string][]byte{"a.txt": []byte("x")})
	for _, c := range []struct {
		args []string
		want bool
	}{{[]string{"-comp", "xz", "-Xbcj", "x86"}, false}, {[]string{"-comp", "xz", "-Xbcj", "arm"}, true},
		{[]string{"-comp", "xz", "-Xbcj", "x86,powerpc"}, true}, {[]string{"-comp", "xz"}, false}, {[]string{"-comp", "xz", "-Xdict-size", "8192"}, false}} {
		f, err := OpenSquashFS(bytes.NewReader(squashBild(t, dir, c.args...)), 0)
		if err != nil || f.XZFilter != c.want {
			t.Fatalf("%v: %v, %v", c.args, f.XZFilter, err)
		}
	}
}

// Beschädigte Abbilder dürfen weder abstürzen noch hängen.
func FuzzSquashFS(f *testing.F) {
	if _, err := exec.LookPath("mksquashfs"); err == nil {
		dir := f.TempDir()
		os.WriteFile(filepath.Join(dir, "a"), muster(9000), 0o644)
		os.Mkdir(filepath.Join(dir, "d"), 0o755)
		os.WriteFile(filepath.Join(dir, "d", "b"), []byte("b"), 0o644)
		os.Symlink("a", filepath.Join(dir, "l"))
		for _, args := range [][]string{{"-no-compression", "-b", "4096"}, {"-comp", "gzip", "-b", "4096"}, {"-comp", "xz", "-Xbcj", "x86", "-b", "4096"}, {"-comp", "xz", "-Xbcj", "arm", "-b", "4096"}} {
			img := filepath.Join(f.TempDir(), "s")
			if exec.Command("mksquashfs", append([]string{dir, img, "-quiet", "-noappend", "-no-progress", "-nopad"}, args...)...).Run() == nil {
				b, _ := os.ReadFile(img)
				f.Add(b)
			}
		}
	}
	f.Add([]byte("hsqs"))
	f.Fuzz(func(t *testing.T, b []byte) {
		fs, err := OpenSquashFS(bytes.NewReader(b), 0)
		if err != nil {
			return
		}
		files, err := fs.List(false, nil)
		if err != nil {
			return
		}
		for i, e := range files {
			if i < 20 && !e.Dir && e.Size < 1<<20 {
				fs.Recover(e, io.Discard)
			}
		}
	})
}
