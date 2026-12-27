package fsx

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/udf"
)

// isoBaum legt Testdateien an: Name → Inhalt ("/" trennt Ordner).
func isoBaum(t *testing.T, dateien map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, inhalt := range dateien {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, inhalt, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// isoBild erzeugt mit xorriso ein Abbild des Ordners.
func isoBild(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	testutil.Need(t, "xorriso")
	iso := filepath.Join(t.TempDir(), "t.iso")
	a := append(append([]string{"-as", "mkisofs", "-quiet", "-o", iso}, args...), dir)
	if out, err := exec.Command("xorriso", a...).CombinedOutput(); err != nil {
		t.Fatalf("xorriso: %v\n%s", err, out)
	}
	b, err := os.ReadFile(iso)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// isoLesen öffnet das Abbild und holt jede Datei: Pfad → Inhalt.
func isoLesen(t *testing.T, img []byte) map[string][]byte {
	t.Helper()
	l, err := OpenAny(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	if l.Kind() != "ISO9660" {
		t.Fatalf("Art: %s", l.Kind())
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

func muster(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

func isoVergleich(t *testing.T, want, got map[string][]byte) {
	t.Helper()
	for name, inhalt := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s fehlt", name)
		} else if !bytes.Equal(g, inhalt) {
			t.Errorf("%s: Inhalt anders (%d statt %d Bytes)", name, len(g), len(inhalt))
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("zu viel: %s", name)
		}
	}
}

func TestISO9660Grundform(t *testing.T) {
	want := map[string][]byte{"A.TXT": []byte("hallo"), "LEER.DAT": {}, "GROSS.BIN": muster(300001), "OHNE": []byte("x"),
		"EINS/ZWEI/DREI/TIEF.TXT": []byte("tief")}
	for i := 0; i < 120; i++ { // Verzeichnis über mehrere Sektoren
		want["VIELE/DATEI"+string(rune('A'+i/26))+string(rune('A'+i%26))+".TXT"] = muster(i)
	}
	isoVergleich(t, want, isoLesen(t, isoBild(t, isoBaum(t, want))))
}

// isoDefekt liefert für einen Bereich Lesefehler.
type isoDefekt struct {
	r        ReaderAt
	von, bis int64
}

func (d isoDefekt) ReadAt(p []byte, off int64) (int, error) {
	if off < d.bis && off+int64(len(p)) > d.von {
		n := 0
		if off < d.von {
			n, _ = d.r.ReadAt(p[:d.von-off], off)
		}
		return n, errors.New("Lesefehler")
	}
	return d.r.ReadAt(p, off)
}

// Unlesbare Ordner werden genannt, unlesbare Stellen in Dateien als Lücke gemeldet.
func TestISO9660Unlesbar(t *testing.T) {
	want := map[string][]byte{"A.BIN": muster(10000), "ORDNER/B.TXT": []byte("b")}
	img := isoBild(t, isoBaum(t, want))
	f, err := OpenISO9660(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	var ordner, datei *FileEntry
	files, err := f.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range files {
		switch e.Path {
		case "/ORDNER":
			ordner = e
		case "/A.BIN":
			datei = e
		}
	}
	at := int64(ordner.ID) * isoSector
	f, _ = OpenISO9660(isoDefekt{bytes.NewReader(img), at, at + isoSector}, 0)
	files, err = f.List(false, nil)
	if err != nil || len(files) != 2 || len(f.Unlesbar) != 1 || f.Unlesbar[0] != "/ORDNER" {
		t.Fatalf("unlesbarer Ordner: %d Einträge, %q, %v", len(files), f.Unlesbar, err)
	}
	at = int64(datei.ID)*isoSector + 4096
	f, _ = OpenISO9660(isoDefekt{bytes.NewReader(img), at, at + 100}, 0)
	var b bytes.Buffer
	var gap *GapError
	if err := f.Recover(datei, &b); !errors.As(err, &gap) || gap.Missing == 0 || gap.Missing > 4096 || b.Len() != 10000 {
		t.Fatalf("Lücke: %v, %d Bytes", err, b.Len())
	}
}

// Beschädigte Abbilder dürfen weder abstürzen noch hängen.
func FuzzISO9660(f *testing.F) {
	img := make([]byte, 22*isoSector)
	pvd := img[16*isoSector:]
	copy(pvd, "\x01CD001\x01")
	pvd[129] = 8 // Blockgröße 2048
	rec := func(name string, lba, size int, flags byte) []byte {
		r := make([]byte, 33+len(name)+(len(name)+1)%2)
		r[0], r[25], r[32] = byte(len(r)), flags, byte(len(name))
		r[2], r[10], r[11] = byte(lba), byte(size), byte(size>>8)
		copy(r[33:], name)
		return r
	}
	copy(pvd[156:], rec("\x00", 18, isoSector, 2))
	copy(img[18*isoSector:], append(append(rec("\x00", 18, isoSector, 2), rec("A.TXT;1", 20, 5, 0)...), rec("D", 19, isoSector, 2)...))
	copy(img[19*isoSector:], rec("SCHLEIFE", 18, isoSector, 2))
	f.Add(img)
	// dasselbe mit Rock-Ridge-Feldern: Kennzeichen, langer Name, Verknüpfung, Fortsetzung, verlegter Ordner
	rr := append([]byte(nil), img...)
	mit := func(r []byte, fields string) []byte {
		r = append(append([]byte(nil), r...), fields...)
		r[0] = byte(len(r))
		return r
	}
	root := rr[18*isoSector:]
	copy(root[:isoSector], make([]byte, isoSector))
	copy(root, bytes.Join([][]byte{mit(rec("\x00", 18, isoSector, 2), "SP\x07\x01\xbe\xef\x00"),
		mit(rec("A.TXT;1", 20, 5, 0), "NM\x0a\x01\x00langnSL\x0a\x01\x00\x00\x03abc"),
		mit(rec("B", 20, 5, 0), "CL\x0c\x01\x13\x00\x00\x00\x00\x00\x00\x13"),
		mit(rec("C", 20, 5, 0), "CE\x1c\x01\x14\x00\x00\x00\x00\x00\x00\x14\x00\x00\x00\x00\x00\x00\x00\x00\x40\x00\x00\x00\x00\x00\x00\x40")}, nil))
	f.Add(rr)
	f.Fuzz(func(t *testing.T, b []byte) {
		fs, err := OpenISO9660(bytes.NewReader(b), 0)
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

// Lange Namen: Rock Ridge (Linux), Joliet (Windows) und beides zusammen.
func TestISO9660LangeNamen(t *testing.T) {
	want := map[string][]byte{
		"Liesmich zum Projekt.txt":                      []byte("hallo"),
		"Ärger mit Umlauten – später.md":                []byte("ö"),
		"gemischt/GroSS und klein/a.TXT":                []byte("a"),
		"gemischt/GroSS und klein/A.txt.bak":            muster(5000),
		"tief/1/2/3/4/5/6/7/8/9/zehn Ebenen darunter.x": []byte("tief"),
	}
	for i := 0; i < 80; i++ {
		want["viele Dateien/ein recht langer Dateiname Nummer "+strconv.Itoa(1000+i)+".dat"] = muster(i)
	}
	dir := isoBaum(t, want)
	for _, c := range []struct {
		name string
		args []string
	}{
		{"Rock Ridge", []string{"-R"}},
		{"Joliet", []string{"-J", "-joliet-long"}},
		{"beides", []string{"-R", "-J", "-joliet-long"}},
		{"Rock Ridge mit verlegten Ordnern", []string{"-R", "-rr_reloc_dir", "rr_moved"}},
	} {
		t.Run(c.name, func(t *testing.T) { isoVergleich(t, want, isoLesen(t, isoBild(t, dir, c.args...))) })
	}
	// sehr lange Namen stehen bei Rock Ridge in einem Fortsetzungsblock
	lang := map[string][]byte{strings.Repeat("langer Name ", 19) + ".txt": []byte("x")}
	isoVergleich(t, lang, isoLesen(t, isoBild(t, isoBaum(t, lang), "-R")))
}

// Verknüpfungen werden nie aufgelöst und nicht als leere Datei ausgegeben (wie bei ext).
func TestISO9660Verknuepfung(t *testing.T) {
	dir := isoBaum(t, map[string][]byte{"echt.txt": []byte("x")})
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "zeiger")); err != nil {
		t.Skip("keine Verknüpfungen möglich:", err)
	}
	// wie bei ext: gezeigt und wiederhergestellt wird nur das Ziel der Verknüpfung als Text
	isoVergleich(t, map[string][]byte{"echt.txt": []byte("x"), "zeiger": []byte("/etc/passwd")}, isoLesen(t, isoBild(t, dir, "-R")))
}

// Eine Datei aus zwei Teilen (so liegen Dateien über 4 GB im Abbild), und ein abgeschnittenes Abbild.
func TestISO9660TeileUndAbgeschnitten(t *testing.T) {
	img := make([]byte, 24*isoSector)
	pvd := img[16*isoSector:]
	copy(pvd, "\x01CD001\x01")
	pvd[129] = 8
	rec := func(name string, lba, size int, flags byte) []byte {
		r := make([]byte, 33+len(name)+(len(name)+1)%2)
		r[0], r[25], r[32] = byte(len(r)), flags, byte(len(name))
		r[2], r[10], r[11] = byte(lba), byte(size), byte(size>>8)
		copy(r[33:], name)
		return r
	}
	copy(pvd[156:], rec("\x00", 18, isoSector, 2))
	copy(img[18*isoSector:], bytes.Join([][]byte{
		rec("GROSS.BIN;1", 20, isoSector, isoMoreFlag), rec("GROSS.BIN;1", 22, 100, 0), rec("B.TXT;1", 23, 5, 0)}, nil))
	want := muster(isoSector + 100)
	copy(img[20*isoSector:], want[:isoSector])
	copy(img[22*isoSector:], want[isoSector:])
	copy(img[23*isoSector:], "hallo")
	isoVergleich(t, map[string][]byte{"GROSS.BIN": want, "B.TXT": []byte("hallo")}, isoLesen(t, img))

	f, err := OpenISO9660(bytes.NewReader(img[:22*isoSector+10]), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.List(false, nil)
	if err != nil || len(files) != 2 {
		t.Fatalf("%d, %v", len(files), err)
	}
	var b bytes.Buffer
	var gap *GapError
	if err := f.Recover(files[0], &b); !errors.As(err, &gap) || gap.Missing != 90 || b.Len() != len(want) {
		t.Fatalf("abgeschnitten: %v, %d Bytes", err, b.Len())
	}
}

// genisoBild erzeugt ein Abbild mit UDF und ISO9660.
func genisoBild(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	testutil.Need(t, "genisoimage")
	iso := filepath.Join(t.TempDir(), "u.iso")
	a := append(append([]string{"-quiet", "-udf", "-o", iso}, args...), dir)
	if out, err := exec.Command("genisoimage", a...).CombinedOutput(); err != nil {
		t.Fatalf("genisoimage: %v\n%s", err, out)
	}
	b, err := os.ReadFile(iso)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Wie bei Windows-ISOs steht im ISO9660-Teil nur ein Hinweis, alles andere im UDF-Teil.
func TestISO9660MitUDF(t *testing.T) {
	want := map[string][]byte{"README.TXT": []byte("hinweis"), "sources/install.wim": muster(300000)}
	dir := isoBaum(t, want)
	img := genisoBild(t, dir, "-hide", "sources", "-hide", "install.wim")
	isoVergleich(t, want, isoLesen(t, img))

	// gleich viele Dateien in beiden: es bleibt bei ISO9660 mit seinen Angaben
	gleich := map[string][]byte{"Ein langer Name.txt": []byte("x")}
	img = genisoBild(t, isoBaum(t, gleich), "-R")
	f, err := OpenISO9660(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.List(false, nil)
	if err != nil || len(files) != 1 || f.AusUDF || files[0].Modified.IsZero() {
		t.Fatalf("%d, %v, aus UDF %v", len(files), err, f.AusUDF)
	}

	// auch hinter einem Versatz (Partition) und auf den bisherigen Wegen lesbar
	img = genisoBild(t, dir, "-hide", "sources", "-hide", "install.wim")
	f, err = OpenISO9660(bytes.NewReader(append(make([]byte, 1<<20), img...)), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if files, err = f.List(false, nil); err != nil || !f.AusUDF || len(files) != 3 {
		t.Fatalf("mit Versatz: %d, %v, aus UDF %v", len(files), err, f.AusUDF)
	}
	u, err := udf.Open(bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	if es, err := u.Files(); err != nil || len(es) != 3 {
		t.Fatalf("UDF allein: %d, %v", len(es), err)
	}
}
