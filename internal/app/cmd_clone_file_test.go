package app

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/ui"
)

// klonOrt legt eine Quelle (32 MB, Zufall) an und liefert ihren Pfad, ihren Inhalt und den Ordner.
func klonOrt(t *testing.T) (dir, src string, data []byte) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir = t.TempDir()
	src, data = filepath.Join(dir, "quelle.img"), make([]byte, 32<<20)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	legeAn(t, src, data)
	return dir, src, data
}

func legeAn(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func inhalt(t *testing.T, p string, want []byte, was string) {
	t.Helper()
	if b, err := os.ReadFile(p); !bytes.Equal(b, want) {
		t.Errorf("%s: %s hat %d statt %d Bytes oder anderen Inhalt (%v)", was, p, len(b), len(want), err)
	}
}

func klone(t *testing.T, src, dst string) (out string, err error) {
	t.Helper()
	out = captureOutput(t, func() { err = cmdClone([]string{src, dst}) })
	return out, err
}

func nichtsUebrig(t *testing.T, dst string) {
	t.Helper()
	if rest, _ := filepath.Glob(dst + ".*"); len(rest) != 0 {
		t.Error("Zwischendatei übrig:", rest)
	}
}

type bricht struct {
	disk.Device
	ab int64
}

func (b bricht) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > b.ab {
		return 0, errors.New("Lesefehler (nachgebaut)")
	}
	return b.Device.ReadAt(p, off)
}

// wie215 hinterlässt, was 2.15.0 nach einem Abbruch hinterlassen hat: den Anfang des Klons direkt in der Zieldatei
// und den Stand zum Fortsetzen.
func wie215(t *testing.T, srcPath, dstPath string) {
	t.Helper()
	old := imaging.CheckpointEvery
	imaging.CheckpointEvery = 256 << 10
	defer func() { imaging.CheckpointEvery = old }()
	src, err := disk.Open(srcPath, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := disk.Open(dstPath, disk.OpenOptions{Write: true, Create: true})
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	o := imaging.Options{}
	o.StateFile, o.StateKey, o.SrcID, o.DstID = cloneStateFor(srcPath, dstPath, disk.InfoFor(srcPath), disk.InfoFor(dstPath), src.Size())
	if _, err := imaging.Clone(bricht{src, 20 << 20}, dst, o); err == nil || !fileExists(o.StateFile) {
		t.Fatal("kein abgebrochener Stand entstanden:", err)
	}
}

// Ein mit 2.15.0 angefangener Klon wird fortgesetzt.
func TestKlonDatei215Fortsetzen(t *testing.T) {
	dir, src, data := klonOrt(t)
	dst := filepath.Join(dir, "klon.img")
	wie215(t, src, dst)
	out, err := klone(t, src, dst)
	if err != nil || !strings.Contains(out, "Setze den abgebrochenen Klonvorgang") {
		t.Fatal("nicht fortgesetzt:", err, out)
	}
	inhalt(t, dst, data, "fortgesetzt")
	nichtsUebrig(t, dst)
}

// Liegt unter dem Namen inzwischen etwas anderes, wird es nicht für den angefangenen Klon gehalten.
func TestKlonDateiFremderStand(t *testing.T) {
	dir, src, data := klonOrt(t)
	dst := filepath.Join(dir, "klon.img")
	wie215(t, src, dst)
	fremd := bytes.Repeat([]byte("fremd "), 6<<20)
	legeAn(t, dst, fremd)
	atomic.StoreInt32(&Stop, 1)
	defer atomic.StoreInt32(&Stop, 0)
	if _, err := klone(t, src, dst); err == nil {
		t.Fatal("angehalten, aber kein Fehler")
	}
	inhalt(t, dst, fremd, "fremde Datei nach dem Anhalten")
	atomic.StoreInt32(&Stop, 0)
	if out, err := klone(t, src, dst); err != nil || strings.Contains(out, "Setze den abgebrochenen") {
		t.Fatal(err, out)
	}
	if b, _ := os.ReadFile(dst); !bytes.HasPrefix(b, data) || len(b) != len(fremd) {
		t.Error("Klon falsch oder Länge nicht wie bisher:", len(b))
	}
}

// Passen alte und neue Datei nicht nebeneinander, wird gar nicht erst angefangen.
func TestKlonDateiZuWenigPlatz(t *testing.T) {
	dir, src, data := klonOrt(t)
	dst := filepath.Join(dir, "klon.img")
	legeAn(t, dst, []byte("alt"))
	echt := freeSpace
	freeSpace = func(string) (int64, bool) { return 5 << 20, true }
	defer func() { freeSpace = echt }()
	_, err := klone(t, src, dst)
	if err == nil {
		t.Fatal("trotz zu wenig Platz geklont")
	}
	for _, w := range []string{"Zu wenig Platz", ui.SI(32 << 20), ui.SI(5 << 20), dst} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("%q fehlt in: %v", w, err)
		}
	}
	inhalt(t, dst, []byte("alt"), "alte Datei")
	nichtsUebrig(t, dst)
	neu := filepath.Join(dir, "neu.img") // ohne alte Datei bleibt es wie bisher
	if out, err := klone(t, src, neu); err != nil {
		t.Fatal(err, out)
	}
	inhalt(t, neu, data, "neue Datei")
}

// Durch eine Verknüpfung wird wie bisher in die Datei dahinter geklont; die Verknüpfung bleibt.
func TestKlonDateiVerknuepfung(t *testing.T) {
	dir, src, data := klonOrt(t)
	for _, name := range []string{"vorhanden", "fehlt"} {
		ziel, link := filepath.Join(dir, name+".img"), filepath.Join(dir, name+".link")
		if name == "vorhanden" {
			legeAn(t, ziel, []byte("alt"))
		}
		if err := os.Symlink(name+".img", link); err != nil {
			t.Skip("keine Verknüpfungen:", err)
		}
		if out, err := klone(t, src, link); err != nil {
			t.Fatal(err, out)
		}
		if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Error(name+": aus der Verknüpfung wurde eine Datei", err)
		}
		inhalt(t, ziel, data, name)
		nichtsUebrig(t, ziel)
		nichtsUebrig(t, link)
	}
}

// Rechte und Besitzer der vorhandenen Datei bleiben.
func TestKlonDateiRechte(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix-Rechte")
	}
	dir, src, data := klonOrt(t)
	dst := filepath.Join(dir, "klon.img")
	legeAn(t, dst, []byte("alt"))
	if err := os.Chmod(dst, 0o600); err != nil {
		t.Fatal(err)
	}
	wem := besitzer(t, dst)
	if os.Geteuid() == 0 {
		if err := os.Chown(dst, 1234, 2345); err != nil {
			t.Fatal(err)
		}
		wem = "1234:2345"
	}
	if out, err := klone(t, src, dst); err != nil {
		t.Fatal(err, out)
	}
	inhalt(t, dst, data, "Klon")
	st, err := os.Stat(dst)
	if err != nil || st.Mode().Perm() != 0o600 || besitzer(t, dst) != wem {
		t.Errorf("Rechte %v, Besitzer %s statt -rw------- %s (%v)", st.Mode(), besitzer(t, dst), wem, err)
	}
}

// Eine Datei mit zweitem Namen (feste Verknüpfung) wird wie bisher direkt beschrieben – und das steht auch da.
func TestKlonDateiZweiterName(t *testing.T) {
	dir, src, data := klonOrt(t)
	dst, zwei := filepath.Join(dir, "klon.img"), filepath.Join(dir, "zweitname.img")
	legeAn(t, dst, []byte("alt"))
	if err := os.Link(dst, zwei); err != nil {
		t.Skip("keine festen Verknüpfungen:", err)
	}
	atomic.StoreInt32(&Stop, 1)
	defer atomic.StoreInt32(&Stop, 0)
	out, err := klone(t, src, dst)
	if err == nil || !strings.Contains(out, "direkt überschrieben") || !strings.Contains(out, "unvollständig") {
		t.Fatal(err, out)
	}
	atomic.StoreInt32(&Stop, 0)
	if out, err := klone(t, src, dst); err != nil {
		t.Fatal(err, out)
	}
	inhalt(t, dst, data, "Klon")
	inhalt(t, zwei, data, "zweiter Name")
}

// Nach einem Abbruch steht da, welche Datei die alte ist.
func TestKlonDateiSagtWasAltIst(t *testing.T) {
	dir, src, _ := klonOrt(t)
	dst := filepath.Join(dir, "klon.img")
	legeAn(t, dst, []byte("alt"))
	atomic.StoreInt32(&Stop, 1)
	defer atomic.StoreInt32(&Stop, 0)
	out, err := klone(t, src, dst)
	if err == nil || !strings.Contains(out, "Die alte Datei "+dst+" ist unverändert") {
		t.Fatal(err, out)
	}
}
