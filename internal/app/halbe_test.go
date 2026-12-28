package app

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/testutil"
)

type guckReader struct {
	r    fsx.ReaderAt
	look *func()
}

func (g guckReader) ReadAt(p []byte, off int64) (int, error) {
	(*g.look)()
	return g.r.ReadAt(p, off)
}

// Eine gerettete Datei bekommt ihren Namen erst, wenn sie ganz geschrieben ist.
func TestRettenKeineHalbenDateien(t *testing.T) {
	f, err := os.Open("../fsx/testdata/fat16.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	img, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	look := func() {}
	l, err := fsx.OpenAny(guckReader{bytes.NewReader(img), &look}, 0)
	if err != nil {
		t.Fatal(err)
	}
	all, err := l.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int64{0, 1 << 30} {
		seen := &testutil.Halbe{Dir: t.TempDir()}
		look = seen.Look
		u := &undeleteJob{out: seen.Dir, limit: limit}
		for _, e := range all {
			if !e.Dir && e.Size > 0 {
				u.recover(e)
			}
		}
		u.wait()
		if u.recovered < 2 || u.failed != 0 {
			t.Fatalf("gerettet %d, Fehler %d", u.recovered, u.failed)
		}
		seen.Check(t)
	}
}

// Ein Bericht, der einen älteren ersetzt, schneidet den alten nicht an Ort und Stelle ab.
func TestBerichtErsetztGanz(t *testing.T) {
	dir := t.TempDir()
	p, alt := filepath.Join(dir, "bericht.txt"), filepath.Join(dir, "alt.txt")
	if err := os.WriteFile(p, []byte("der alte Bericht"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(p, alt); err != nil {
		t.Skip("keine festen Verknüpfungen: ", err)
	}
	if err := writeOutput(p, []byte("neu"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(alt); string(b) != "der alte Bericht" {
		t.Errorf("der alte Bericht wurde an Ort und Stelle überschrieben: %q", b)
	}
}

// Ein Export liegt erst unter seinem Namen, wenn er ganz ist.
func TestExportKeineHalbeDatei(t *testing.T) {
	p := filepath.Join(t.TempDir(), "export.csv")
	err := writeFileWith(p, func(f *os.File) error {
		f.WriteString("erste Zeile\n")
		if _, err := os.Stat(p); err == nil {
			t.Error("halb geschriebener Export liegt schon unter dem endgültigen Namen")
		}
		return errors.New("Ziel weg")
	})
	if _, serr := os.Stat(p); err == nil || serr == nil {
		t.Errorf("nach einem Fehler: %v, Datei da: %v", err, serr == nil)
	}
}

// Ein Container bekommt seinen Namen erst, wenn er fertig eingerichtet und geprüft ist.
func TestContainerKeineHalbeDatei(t *testing.T) {
	alt, altHook := fastKDF, beimEinrichten
	defer func() { fastKDF, beimEinrichten = alt, altHook }()
	fastKDF = &fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000}
	p := filepath.Join(t.TempDir(), "tresor.luks")
	n := 0
	beimEinrichten = func() {
		n++
		if _, err := os.Stat(p); err == nil {
			t.Error("halb angelegter Container liegt schon unter dem endgültigen Namen")
		}
	}
	e := &encryptJob{kind: "luks", fs: "fat32", pw: "geheimnis123"}
	if err := e.file(p, 64<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

// Die Datei mit dem BitLocker-Ersatzschlüssel heißt nach dem Container, nicht nach dem Zwischennamen.
func TestContainerSchluesselName(t *testing.T) {
	keys, p := t.TempDir(), filepath.Join(t.TempDir(), "tresor.vhd")
	e := &encryptJob{kind: "bitlocker-neu", fs: "fat32", pw: "geheimnis123", keyDir: keys}
	if err := e.file(p, 128<<20); err != nil {
		t.Fatal(err)
	}
	names, err := filepath.Glob(filepath.Join(keys, "*"))
	if err != nil || len(names) != 1 || !strings.Contains(names[0], "-tresor_vhd-") {
		t.Fatal(names, err)
	}
}

// Scheitert eine der Slack-Dateien, gilt keine als fertig; Leeres bleibt nicht liegen.
func TestSlackFehlerLaesstNichtsFertiges(t *testing.T) {
	dir := t.TempDir()
	o, err := newSlackOut(dir)
	if err != nil {
		t.Fatal(err)
	}
	o.csv.f.File.Close() // wie ein volles Ziel: das Schreiben scheitert
	o.bin.Write([]byte("Rest"))
	if err := o.close(true); err == nil {
		t.Fatal("kein Fehler gemeldet")
	}
	for _, n := range []string{"slack-bericht.csv", "slack-text.txt", "slack.bin"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			t.Error(n + " liegt wie eine fertige Datei da")
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "slack-text-UNVOLLSTAENDIG.txt")); err == nil {
		t.Error("leere Datei liegen gelassen")
	}
}

// Ein angehaltener Klon in eine Datei sieht nicht wie ein fertiger aus, macht beim nächsten Mal weiter und lässt
// eine ältere Datei gleichen Namens bis dahin stehen.
func TestKlonDateiKeineHalbe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	defer atomic.StoreInt32(&Stop, 0)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "quelle.img"), filepath.Join(dir, "klon.img")
	data := bytes.Repeat([]byte("klonen "), 3<<20)
	for p, b := range map[string][]byte{src: data, dst: []byte("älterer Klon")} {
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	atomic.StoreInt32(&Stop, 1)
	if err := cmdClone([]string{src, dst}); err == nil {
		t.Fatal("angehalten, aber kein Fehler")
	}
	if b, _ := os.ReadFile(dst); string(b) != "älterer Klon" {
		t.Errorf("unter dem endgültigen Namen liegt jetzt ein halber Klon (%d Bytes)", len(b))
	}
	atomic.StoreInt32(&Stop, 0)
	if err := cmdClone([]string{src, dst}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); !bytes.Equal(b, data) {
		t.Errorf("Klon weicht ab (%d statt %d Bytes)", len(b), len(data))
	}
	if rest, _ := filepath.Glob(dst + ".*"); len(rest) != 0 {
		t.Error("Zwischendatei übrig:", rest)
	}
}

// Mit gesichertem Stand bleibt die Zwischendatei zum Fortsetzen, ohne Stand wird neu begonnen.
func TestKlonDateiFortsetzen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	src := testutil.NewMemDisk(1 << 20)
	dir := t.TempDir()
	dst := filepath.Join(dir, "klon.img")
	state, _, _, _ := cloneStateFor("quelle", dst, disk.InfoFor("quelle"), disk.InfoFor(dst), src.Size())
	for _, mitStand := range []bool{true, false} {
		if err := os.WriteFile(dst+".fpt-neu", []byte("angefangen"), 0o644); err != nil {
			t.Fatal(err)
		}
		if mitStand {
			os.WriteFile(state, []byte("Stand"), 0o600)
		}
		j := &cloneJob{src: src, dstPath: dst}
		if err := j.openFile("quelle", true); err != nil {
			t.Fatal(err)
		}
		j.dropPartial(state)
		b, err := os.ReadFile(dst + ".fpt-neu")
		if mitStand && string(b) != "angefangen" {
			t.Errorf("zum Fortsetzen nicht mehr da: %q, %v", b, err)
		}
		if !mitStand && err == nil {
			t.Errorf("ohne Stand liegen geblieben: %d Bytes", len(b))
		}
		os.Remove(state)
	}
}
