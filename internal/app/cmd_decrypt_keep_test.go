package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"bytes"
	"compress/gzip"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"io"
	"runtime"
	"strings"
)

func imageSums(t *testing.T, img string, off int64) map[string][32]byte {
	t.Helper()
	d, err := disk.Open(img, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	return treeSums(t, d, off)
}

// Verschlüsseln und wieder entschlüsseln, beides an Ort und Stelle, auf einem Laufwerk mit einer Partition.
func TestUnlockRemove(t *testing.T) {
	for _, kind := range []string{"luks", "veracrypt"} {
		t.Run(kind, func(t *testing.T) {
			dir := keepSetup(t)
			img := keepImage(t, 60<<20)
			want := imageSums(t, img, 1<<20)
			if err := cmdEncrypt([]string{img, "--keep", "--type", kind, "--journal", dir}); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FPT_KEY", "falsch-falsch")
			before, _ := os.ReadFile(img)
			if kind == "luks" { // VeraCrypt probiert bei falschem Kennwort alles durch, das dauert
				if err := cmdUnlock([]string{img, "--remove", "--journal", dir}); err == nil {
					t.Fatal("falsches Kennwort angenommen")
				}
				if now, _ := os.ReadFile(img); !reflect.DeepEqual(now, before) {
					t.Fatal("mit falschem Kennwort verändert")
				}
			}
			t.Setenv("FPT_KEY", "Pruef-Kennwort-2026")
			if err := cmdUnlock([]string{img, "--remove", "--journal", dir}); err != nil {
				t.Fatal(err)
			}
			if got := imageSums(t, img, 1<<20); !reflect.DeepEqual(got, want) {
				t.Error("Dateien nach dem Entschlüsseln anders")
			}
			if l, _ := os.ReadDir(dir); len(l) != 0 {
				t.Errorf("Journal nicht aufgeräumt: %v", l)
			}
		})
	}
}

// weg ist ein Laufwerk, das nach n Schreibvorgängen verschwindet.
type weg struct {
	disk.Device
	n int
}

func (w *weg) WriteAt(p []byte, off int64) (int, error) {
	if w.n--; w.n < 0 {
		return 0, syscall.EIO
	}
	return w.Device.WriteAt(p, off)
}

func (w *weg) ReadAt(p []byte, off int64) (int, error) {
	if w.n < 0 {
		return 0, syscall.EIO
	}
	return w.Device.ReadAt(p, off)
}

// Das Laufwerk verschwindet mittendrin und taucht unter anderem Namen wieder auf, neben einem gleich großen fremden.
func TestKeepRejoin(t *testing.T) {
	dir := keepSetup(t)
	img := keepImage(t, 60<<20)
	want := imageSums(t, img, 1<<20)
	if err := cmdEncrypt([]string{img, "--keep", "--type", "luks", "--journal", dir}); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "fremd.img")
	raw, _ := os.ReadFile(img)
	if err := os.WriteFile(other, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "neu.img")
	oldList, oldPause := driveList, rejoinPause
	defer func() { driveList, rejoinPause = oldList, oldPause }()
	rejoinPause = time.Millisecond
	calls := 0
	parts := []disk.PartInfo{{Start: 1 << 20, Size: 58 << 20}}
	driveList = func() ([]disk.Info, error) {
		calls++
		l := []disk.Info{{Path: other, Size: 60 << 20, Partitions: parts}}
		if calls == 3 {
			if err := os.Rename(img, moved); err != nil {
				return nil, err
			}
		}
		if calls >= 3 {
			l = append(l, disk.Info{Path: moved, Size: 60 << 20, Partitions: parts})
		}
		return l, nil
	}
	f, err := disk.Open(img, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	d := &weg{f, 6}
	k := &keepJob{undo: true, journal: dir, dev: d, kind: "luks"}
	defer func() { k.dev.Close() }()
	w := &keepTarget{d: disk.Window(d, 1<<20, 58<<20), off: 1 << 20, path: img, open: img, info: &disk.Info{Path: img}}
	id := fde.NewInPlaceID()
	base := filepath.Join(dir, keepPrefix+id[:12])
	err = fde.StartDecryptInPlace(w.d, fde.DecryptSpec{Kind: "luks", ID: id, Open: openAtStart}, base, fde.InPlaceOptions{})
	if !errors.Is(err, fde.ErrInPlaceGone) {
		t.Fatal(err)
	}
	w, err = k.again(w, base, err, func(d disk.Device) error { return fde.ResumeDecryptInPlace(d, base, openAtStart, fde.InPlaceOptions{}) }, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if w.path != moved || calls < 3 {
		t.Errorf("weiter auf %s nach %d Abfragen", w.path, calls)
	}
	if got := imageSums(t, moved, 1<<20); !reflect.DeepEqual(got, want) {
		t.Error("Dateien anders")
	}
	if now, _ := os.ReadFile(other); !reflect.DeepEqual(now, raw) {
		t.Error("fremdes Laufwerk verändert")
	}
}

// Falsches Kennwort mitten in der Entschlüsselung: Das Laufwerk ist halb fertig, das muss dabeistehen.
func TestUnlockRemoveResumeWrongPassword(t *testing.T) {
	dir := keepSetup(t)
	img := keepImage(t, 60<<20)
	if err := cmdEncrypt([]string{img, "--keep", "--type", "luks", "--journal", dir}); err != nil {
		t.Fatal(err)
	}
	f, err := disk.Open(img, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	id := fde.NewInPlaceID()
	spec := fde.DecryptSpec{Kind: "luks", ID: id, Open: openAtStart}
	err = fde.StartDecryptInPlace(disk.Window(&weg{f, 6}, 1<<20, 58<<20), spec, filepath.Join(dir, keepPrefix+id[:12]), fde.InPlaceOptions{})
	f.Close()
	if !errors.Is(err, fde.ErrInPlaceGone) {
		t.Fatal(err)
	}
	t.Setenv("FPT_KEY", "falsch-falsch")
	err = cmdUnlock([]string{img, "--remove", "--journal", dir})
	if !errors.Is(err, fde.ErrInPlacePassword) {
		t.Fatalf("falsches Kennwort: %v", err)
	}
	if !strings.Contains(err.Error(), "NICHT formatieren") || !strings.Contains(err.Error(), "--remove") {
		t.Errorf("Warnung und Fortsetzen-Befehl fehlen: %v", err)
	}
}

// FileVault entfernt nur macOS: unter Linux klar ablehnen, statt das Kennwort als VeraCrypt zu probieren.
// Das Abbild kommt aus dissect.apfs (tests/_data), wie bei den Tests in internal/fsx.
func TestUnlockRemoveFileVault(t *testing.T) {
	data := os.Getenv("FPT_APFS_DATA")
	if data == "" || runtime.GOOS != "linux" {
		t.Skip("FPT_APFS_DATA nicht gesetzt")
	}
	dir := keepSetup(t)
	z, err := os.Open(filepath.Join(data, "encrypted.bin.gz"))
	if err != nil {
		t.Skip(err)
	}
	defer z.Close()
	r, err := gzip.NewReader(z)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(t.TempDir(), "mac.img")
	if err := os.WriteFile(img, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	err = cmdUnlock([]string{img, "--remove", "--journal", dir})
	if err == nil || !strings.Contains(err.Error(), "FileVault") || !strings.Contains(err.Error(), "Mac") {
		t.Errorf("keine klare Ablehnung: %v", err)
	}
	if now, _ := os.ReadFile(img); !bytes.Equal(now, raw) {
		t.Error("Abbild verändert")
	}
}
