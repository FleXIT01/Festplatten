package loopdev

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Während des Einbindens liest udev das Gerät mit. Sichtbar sein darf dabei nur der gewünschte Bereich, nie (auch nicht aus
// dem Zwischenspeicher) der Anfang der Datei.
func TestAttachMitleser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("braucht root")
	}
	p := filepath.Join(t.TempDir(), "a.img")
	const off = 1 << 20
	b := append(bytes.Repeat([]byte{'A'}, off), bytes.Repeat([]byte{'B'}, off)...)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { // wie udev: jedes neue Gerät sofort lesen
		defer close(done)
		buf := make([]byte, 64<<10)
		for {
			select {
			case <-stop:
				return
			default:
			}
			for _, d := range []string{"/dev/loop0", "/dev/loop1", "/dev/loop2", "/dev/loop3"} {
				if f, err := os.Open(d); err == nil {
					f.Read(buf)
					f.Close()
				}
			}
		}
	}()
	defer func() { close(stop); <-done }()
	bad := 0
	const n = 3000
	for i := 0; i < n; i++ {
		dev, err := Attach(p, off, off, true)
		if err != nil {
			if i == 0 {
				t.Skip(err)
			}
			t.Fatal(err)
		}
		got := make([]byte, 4096)
		f, err := os.Open(dev)
		if err == nil {
			_, err = f.Read(got)
			f.Close()
		}
		if e := Detach(dev); e != nil {
			t.Fatal(e)
		}
		if err != nil {
			t.Fatal(err)
		}
		if got[0] != 'B' {
			bad++
		}
	}
	if bad > 0 {
		t.Fatalf("%d von %d Mal falscher Inhalt", bad, n)
	}
}
