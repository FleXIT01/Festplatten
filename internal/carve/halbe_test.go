package carve

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

type guckReader struct {
	r    Reader
	look func()
}

func (g guckReader) ReadAt(p []byte, off int64) (int, error) {
	g.look()
	return g.r.ReadAt(p, off)
}

// Nach einem Stromausfall darf keine halb geschriebene Fundsache wie eine fertige daliegen: Beide Wege, die eine
// Datei Stück für Stück aus der Quelle schreiben.
func TestCarveKeineHalbenDateien(t *testing.T) {
	data := bytes.Repeat([]byte("Fund "), 3*savePiece/5)
	for name, write := range map[string]func(src Reader, path string) error{
		"am Stück": func(src Reader, path string) error { _, err := extract(src, 0, int64(len(data)), path); return err },
		"zerteilt": func(src Reader, path string) error {
			_, err := writeFragFile(src, &fragMap{size: int64(len(data))}, path)
			return err
		},
	} {
		seen := &testutil.Halbe{Dir: t.TempDir()}
		if err := write(guckReader{bytes.NewReader(data), seen.Look}, filepath.Join(seen.Dir, "f.bin")); err != nil {
			t.Fatal(name, err)
		}
		seen.Check(t)
	}
}

// Dasselbe für große Funde, die während der Suche geschrieben werden.
func TestCarveGrosseFundeKeineHalben(t *testing.T) {
	r := &run{room: make(chan struct{}, 64), sem: make(chan struct{}, 1)}
	path := filepath.Join(t.TempDir(), "gross.bin")
	s := &saving{fd: Found{Path: path, Size: 8, Ext: "bin"}, pieces: make(chan []byte), done: make(chan struct{})}
	go r.finishPieces(s)
	for _, b := range []string{"abcd", "efgh"} {
		r.reserve(int64(len(b)))
		s.pieces <- []byte(b)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("halb geschriebene Datei liegt schon unter dem endgültigen Namen")
	}
	close(s.pieces)
	<-s.done
	if got, err := os.ReadFile(path); err != nil || string(got) != "abcdefgh" {
		t.Fatalf("fertige Datei %q, %v", got, err)
	}
}
