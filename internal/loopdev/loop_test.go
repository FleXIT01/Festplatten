//go:build linux

package loopdev

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Bereich einer Datei als Loop-Gerät: genau die erwarteten Bytes, genau die erwartete Größe.
func TestAttachRegion(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("braucht root")
	}
	if _, err := os.Stat("/dev/loop-control"); err != nil {
		t.Skip("keine Loop-Geräte")
	}
	p := filepath.Join(t.TempDir(), "img")
	data := make([]byte, 8<<20)
	for i := range data {
		data[i] = byte(i / 4096)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dev, err := Attach(p, 1<<20, 3<<20, false)
	if err != nil {
		t.Fatal(err)
	}
	defer Detach(dev)
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4<<20)
	n, _ := f.ReadAt(got, 0)
	if n != 3<<20 || !bytes.Equal(got[:n], data[1<<20:4<<20]) {
		t.Fatalf("gelesen %d Byte, Inhalt passt: %v", n, bytes.Equal(got[:n], data[1<<20:4<<20]))
	}
	if _, err := f.WriteAt([]byte("FPT"), 0); err != nil {
		t.Fatal(err)
	}
	f.Sync()
	f.Close()
	if err := Detach(dev); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	if string(after[1<<20:1<<20+3]) != "FPT" || !bytes.Equal(after[:1<<20], data[:1<<20]) {
		t.Fatal("Schreiben landete nicht an der richtigen Stelle")
	}
}
