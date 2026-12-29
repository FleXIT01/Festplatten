package app

import (
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// aussetzer ist ein Laufwerk, das nach einer Menge geschriebener Daten gar nicht mehr antwortet – wie ein Stick, der
// sich vom USB abmeldet.
type aussetzer struct {
	disk.Device
	rest int64
	weg  bool
}

func (a *aussetzer) ReadAt(p []byte, off int64) (int, error) {
	if a.weg {
		return 0, syscall.EIO
	}
	return a.Device.ReadAt(p, off)
}

func (a *aussetzer) WriteAt(p []byte, off int64) (int, error) {
	if a.weg {
		return 0, syscall.EIO
	}
	n, err := a.Device.WriteAt(p, off)
	a.rest -= int64(n)
	a.weg = a.rest <= 0
	return n, err
}

// Meldet sich das Laufwerk mitten im Verschlüsseln ab (#43), bleibt das Journal liegen: Nur damit lassen sich die
// Daten noch lesen. „Kennung nicht lesbar“ heißt nicht „noch nicht begonnen“.
func TestEncryptKeepLaufwerkWeg(t *testing.T) {
	for _, after := range []int64{1, 2 << 20, 20 << 20} {
		jr := keepSetup(t)
		img := keepImage(t, 100<<20)
		want := imgSums(t, img)
		f, err := disk.Open(img, disk.OpenOptions{Write: true})
		if err != nil {
			t.Fatal(err)
		}
		a := &aussetzer{Device: f, rest: after}
		k := &keepJob{kind: "luks", journal: jr}
		target, err := k.locate(a, nil, img, false)
		if err != nil {
			t.Fatal(err)
		}
		err = k.start(target, jr, img)
		if err == nil || !errors.Is(err, syscall.EIO) || !strings.Contains(err.Error(), "--resume") {
			t.Errorf("nach %d Bytes: %v", after, err)
		}
		if l, _ := filepath.Glob(filepath.Join(jr, "*.json")); len(l) != 1 {
			t.Fatalf("nach %d Bytes: Journal gelöscht, die Daten sind verloren", after)
		}
		// Fortsetzen, solange das Laufwerk noch nicht antwortet: Auch das darf nichts wegräumen
		if err := k.resume(target, jr, img); err == nil {
			t.Error("fortgesetzt, obwohl das Laufwerk nicht antwortet")
		}
		if l, _ := filepath.Glob(filepath.Join(jr, "*.json")); len(l) != 1 {
			t.Fatalf("nach %d Bytes: Journal beim Fortsetzen gelöscht", after)
		}
		f.Close()
		atomic.StoreInt32(&Stop, 0)
		if err := cmdEncrypt([]string{img, "--resume", "--journal", jr}); err != nil {
			t.Fatalf("nach %d Bytes, wieder angesteckt: %v", after, err)
		}
		sameSums(t, want, openedSums(t, img, "luks"))
	}
}
