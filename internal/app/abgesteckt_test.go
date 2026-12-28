package app

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// wegDisk ist ein Laufwerk, das nach einer gewissen Menge gelesener Daten abgesteckt wird.
type wegDisk struct {
	*testutil.MemDisk
	mu   sync.Mutex
	rest int64
	weg  bool
	nach int // Lesezugriffe nach dem Abstecken
}

func (d *wegDisk) ReadAt(p []byte, off int64) (int, error) {
	d.mu.Lock()
	d.rest -= int64(len(p))
	d.weg = d.weg || d.rest < 0
	weg := d.weg
	if weg {
		d.nach++
	}
	d.mu.Unlock()
	if weg {
		disk.NoteLost(d.Path())                                             // wie beim echten Laufwerk nach einem Lesefehler
		return 0, &os.PathError{Op: "read", Path: "weg:", Err: syscall.EIO} // so meldet es Linux
	}
	return d.MemDisk.ReadAt(p, off)
}

func (d *wegDisk) Lost() bool   { d.mu.Lock(); defer d.mu.Unlock(); return d.weg }
func (d *wegDisk) Path() string { return "weg:" }

func fatAbbild(t *testing.T) []byte {
	f, err := os.Open("../fsx/testdata/fat16.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Wird das Laufwerk beim Lesen abgesteckt, endet jeder Befehl rasch, mit einer klaren Meldung und ohne so zu tun,
// als wäre alles gelesen worden.
func TestAbgesteckt(t *testing.T) {
	var data []byte
	var after int64
	disk.RegisterScheme("weg:", func(string, disk.OpenOptions) (disk.Device, error) {
		m := testutil.NewMemDisk(int64(len(data)))
		copy(m.Data, data)
		return &wegDisk{MemDisk: m, rest: after}, nil
	})
	big := make([]byte, 64<<20)
	for i := range big {
		big[i] = byte(i % 251)
	}
	fat := fatAbbild(t)
	d := t.TempDir()
	for i, c := range []struct {
		args  []string
		data  []byte
		after int64
	}{
		{[]string{"image", "create", "weg:", "a.img"}, big, 8 << 20},
		{[]string{"image", "create", "weg:", "a.img.gz"}, big, 8 << 20},
		{[]string{"image", "create", "weg:", "a.E01"}, big, 8 << 20},
		{[]string{"image", "create", "weg:", "a.vhd"}, big, 8 << 20},
		{[]string{"image", "create", "weg:", "s.img", "--skip-errors"}, big, 8 << 20},
		{[]string{"clone", "weg:", "k.img"}, big, 8 << 20},
		{[]string{"backup", "run", "weg:", "repo"}, big, 8 << 20},
		{[]string{"undelete", "weg:", "--out", "u", "--all"}, fat, 8 << 10},
		{[]string{"carve", "weg:", "c"}, big, 8 << 20},
		{[]string{"datamap", "weg:"}, big, 8 << 20},
		{[]string{"search", "weg:", "nichtda"}, big, 8 << 20},
		{[]string{"surface", "weg:"}, big, 8 << 20},
		{[]string{"bench", "weg:"}, big, 8 << 20},
		{[]string{"slack", "weg:", "--out", "sl"}, fat, 8 << 10},
		{[]string{"thumbs", "weg:", "th"}, big, 8 << 20},
		{[]string{"rescue", "weg:", "r.img"}, big, 8 << 20},
	} {
		data, after = c.data, c.after
		args := append([]string(nil), c.args[1:]...)
		for n, a := range args { // Ziele in den Testordner
			if a == "a.img" || a == "a.img.gz" || a == "a.E01" || a == "a.vhd" || a == "s.img" || a == "k.img" || a == "repo" ||
				a == "u" || a == "c" || a == "sl" || a == "th" || a == "r.img" {
				args[n] = filepath.Join(d, fmt.Sprint(i), a)
			}
		}
		os.MkdirAll(filepath.Join(d, fmt.Sprint(i)), 0o755)
		done := make(chan error, 1)
		go func() { done <- safeRun(find(c.args[0]), args) }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "abgesteckt") && !strings.Contains(err.Error(), "abgezogen") {
				t.Errorf("%v: %v", c.args, err)
			}
		case <-time.After(60 * time.Second):
			t.Fatalf("%v hängt", c.args)
		}
		if atomic.LoadInt32(&Stop) != 0 {
			t.Fatalf("%v: „Anhalten“ blieb für den nächsten Auftrag gesetzt", c.args)
		}
	}
}

// Der Laufwerks-Check fällt über ein abgestecktes Laufwerk kein Urteil.
func TestAbgestecktKeinUrteil(t *testing.T) {
	m := testutil.NewMemDisk(128 << 20)
	d := &wegDisk{MemDisk: m, rest: 20 << 20}
	done := watchLost("check")
	r, err := runCheck(d, &disk.Info{Path: "weg:", Size: d.Size(), Removable: true, Transport: "usb"})
	err = done(err)
	if err == nil || !strings.Contains(err.Error(), "abgesteckt") || r.Verdict != "" || r.SuspectFake {
		t.Fatalf("%v, Urteil %q, Verdacht %v", err, r.Verdict, r.SuspectFake)
	}
}
