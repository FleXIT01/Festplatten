package fsx

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

type memRW []byte

func (m memRW) ReadAt(p []byte, off int64) (int, error)  { return copy(p, m[off:]), nil }
func (m memRW) WriteAt(p []byte, off int64) (int, error) { return copy(m[off:], p), nil }

func TestFATWriterValidatedByFsck(t *testing.T) {
	img := make(memRW, 64<<20)
	if err := FormatFAT32(img, 0, int64(len(img)), 512, "TEST", 0); err != nil {
		t.Fatal(err)
	}
	w, err := NewFATWriter(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 300000)
	rand.Read(data)
	w.WriteFile("/boot/grub/grub.cfg", bytes.NewReader(make([]byte, 9000)), 9000)
	w.WriteFile("/BOOT/GRUB/GRUB.CFG", bytes.NewReader([]byte("set timeout=5\n")), 14) // ersetzt die vorige Datei
	w.WriteFile("/iso/Sehr langer Dateiname mit Umlauten äöü.iso", bytes.NewReader(data), int64(len(data)))
	for i := 0; i < 300; i++ { // viele Dateien → Verzeichnis über mehrere Cluster
		w.WriteFile(fmt.Sprintf("/boot/grub/i386-pc/modul_nummer_%03d.mod", i), bytes.NewReader([]byte{byte(i)}), 1)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// eigener Leser
	fs, err := OpenFAT(memR(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := fs.List(false, nil)
	got := map[string]*FileEntry{}
	for _, f := range files {
		got[f.Path] = f
	}
	f := got["/iso/Sehr langer Dateiname mit Umlauten äöü.iso"]
	if f == nil || len(got) < 302 {
		t.Fatalf("Dateien fehlen (%d)", len(got))
	}
	var b bytes.Buffer
	fs.Recover(f, &b)
	if !bytes.Equal(b.Bytes(), data) {
		t.Fatal("Inhalt falsch")
	}
	n := 0
	for _, f := range files {
		if strings.EqualFold(f.Path, "/boot/grub/grub.cfg") {
			n++
			b.Reset()
			fs.Recover(f, &b)
			if b.String() != "set timeout=5\n" {
				t.Fatalf("ersetzte Datei: %q", b.String())
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d Einträge grub.cfg", n)
	}
	// unabhängige Prüfung mit fsck.vfat, falls vorhanden
	if testutil.Has(t, "fsck.vfat") {
		p := filepath.Join(t.TempDir(), "f.img")
		os.WriteFile(p, img, 0o644)
		if out, err := exec.Command("fsck.vfat", "-n", p).CombinedOutput(); err != nil {
			t.Fatalf("fsck.vfat meldet Fehler: %v\n%s", err, out)
		}
	}
}
