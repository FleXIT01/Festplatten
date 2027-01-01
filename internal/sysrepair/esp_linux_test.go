package sysrepair

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Eine zerstörte EFI-Partition: Ist die Kopie des ersten Sektors noch da, bleibt der Inhalt, sonst entsteht sie leer neu.
func TestRestoreESP(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("braucht root")
	}
	for _, p := range []string{"sfdisk", "mkfs.vfat", "mcopy", "mdir"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " fehlt")
		}
	}
	const mb, off = 1 << 20, 1 << 20
	for _, c := range []struct {
		name string
		junk int
		kept bool
	}{{"erster Sektor", 512, true}, {"alles", 40 * mb, false}, {"samt Kopie", 8 * 512, false}} {
		img := filepath.Join(t.TempDir(), "d.img")
		if err := os.WriteFile(img, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(img, 80*mb); err != nil {
			t.Fatal(err)
		}
		run := func(in string, a ...string) error {
			cmd := exec.Command(a[0], a[1:]...)
			cmd.Stdin = bytes.NewBufferString(in)
			b, err := cmd.CombinedOutput()
			if err != nil {
				t.Logf("%v: %s", a, b)
			}
			return err
		}
		if run("label: gpt\nstart=2048, size=131072, type=U\n", "sfdisk", "-q", img) != nil ||
			run("", "mkfs.vfat", "-F32", "--offset", "2048", img, "65536") != nil {
			t.Fatal("Abbild")
		}
		note := filepath.Join(t.TempDir(), "merk.txt")
		if err := os.WriteFile(note, []byte("da"), 0o600); err != nil {
			t.Fatal(err)
		}
		if run("", "mcopy", "-i", img+"@@1M", note, "::/") != nil {
			t.Fatal("mcopy")
		}
		vs, err := Scan([]string{img}, true)
		if err != nil {
			t.Skipf("Loop-Geräte gehen hier nicht: %v", err)
		}
		if _, p, err := vs.unreadableESP(img, false); err != nil || p != nil {
			t.Errorf("heil gilt als zerstört: %v %v", p, err)
		}
		if err := vs.Close(); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(img, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt(bytes.Repeat([]byte{0xA7}, c.junk), off); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if vs, err = Scan([]string{img}, false); err != nil {
			t.Fatal(err)
		}
		if err := RestoreESP(img, &vs, false); err != nil || len(vs) != 1 {
			t.Errorf("%s: %v, %d Dateisysteme", c.name, err, len(vs))
		}
		if err := vs.Close(); err != nil {
			t.Error(err)
		}
		if kept := run("", "mdir", "-i", img+"@@1M", "::/merk.txt") == nil; kept != c.kept {
			t.Errorf("%s: Inhalt erhalten %v, erwartet %v", c.name, kept, c.kept)
		}
		if err := RestoreESP(img, &Volumes{&Volume{Disk: img, Part: 1}}, false); err == nil {
			t.Errorf("%s: eine lesbare Partition darf nie neu angelegt werden", c.name)
		}
	}
}

func TestESPDir(t *testing.T) {
	m := &Mounted{Root: t.TempDir()}
	if got := m.espDir(false); got != "" {
		t.Error(got)
	}
	if got := m.espDir(true); got != "/boot/efi" {
		t.Error(got)
	}
	if err := os.MkdirAll(filepath.Join(m.Root, "efi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := m.espDir(true); got != "/efi" {
		t.Error(got)
	}
}
