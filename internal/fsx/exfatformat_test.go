package fsx

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Verschiedene Größen und Sektorgrößen: fpt liest das Ergebnis, fsck.exfat (falls da) findet keinen Fehler.
func TestFormatExFAT(t *testing.T) {
	for _, c := range []struct {
		size int64
		bps  int
	}{{2 << 20, 512}, {5<<20 + 512*3, 512}, {63 << 20, 512}, {64 << 20, 4096}, {257 << 20, 512}, {33 << 30, 512}, {3 << 40, 4096}} {
		t.Run(fmt.Sprintf("%d-%d", c.size, c.bps), func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "x.img")
			f, err := os.Create(p)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := f.Truncate(c.size); err != nil {
				t.Skip(err)
			}
			f.WriteAt([]byte("alter Inhalt"), 4096)
			if err := FormatExFAT(f, 0, c.size, c.bps, "Müller-2", 0); err != nil {
				t.Fatal(err)
			}
			if i := Detect(f, 0); i == nil || i.Type != "exFAT" {
				t.Fatalf("nicht erkannt: %+v", i)
			}
			if l, err := func() ([]*FileEntry, error) {
				x, err := OpenFAT(f, 0)
				if err != nil {
					return nil, err
				}
				return x.listExFAT(false)
			}(); err != nil || len(l) != 0 {
				t.Fatalf("Verzeichnis: %v %v", l, err)
			}
			if _, err := exec.LookPath("fsck.exfat"); err != nil {
				t.Skip("fsck.exfat fehlt")
			}
			if out, err := exec.Command("fsck.exfat", "-n", p).CombinedOutput(); err != nil {
				t.Fatalf("fsck.exfat: %v\n%s", err, out)
			}
			cmd := exec.Command("exfatlabel", p)
			cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
			if out, err := cmd.CombinedOutput(); err == nil && !strings.Contains(string(out), "Müller-2") {
				t.Errorf("Name: %s", out)
			}
		})
	}
	if FormatExFAT(nil, 0, 1<<20, 512, "", 0) == nil {
		t.Error("1 MB angenommen")
	}
}
