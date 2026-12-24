package fde

import (
	"bytes"
	"crypto/rand"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// Gegen den Linux-Kernel (dm-crypt): cryptsetup legt an, fpt liest – und umgekehrt, je Verfahren und Sektorgröße.
// Braucht root und den Device-Mapper.
func TestLUKS2GegenKernel(t *testing.T) {
	if os.Getenv("FPT_DM_TEST") == "" {
		t.Skip("FPT_DM_TEST nicht gesetzt (braucht root, cryptsetup und den Device-Mapper)")
	}
	const pw, size = "Geheim!123", 40 << 20
	data := make([]byte, 3<<20)
	rand.Read(data)
	run := func(t *testing.T, args ...string) {
		c := exec.Command("cryptsetup", args...)
		c.Stdin = strings.NewReader(pw)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("cryptsetup %v: %v %s", args, err, out)
		}
	}
	for _, ci := range LUKS2CipherNames {
		for _, ss := range []string{"512", "4096"} {
			t.Run(ci+"-"+ss, func(t *testing.T) {
				img, name := filepath.Join(t.TempDir(), "l.img"), "fpttest"+ci+ss
				os.WriteFile(img, make([]byte, size), 0o600)
				run(t, "luksFormat", "-q", "--type", "luks2", "--cipher", ci+"-xts-plain64", "--key-size", "512", "--sector-size", ss,
					"--pbkdf-memory", "4096", "--pbkdf-force-iterations", "4", "--key-file", "-", img)
				run(t, "open", "--key-file", "-", img, name)
				werr := os.WriteFile("/dev/mapper/"+name, data, 0o600)
				run(t, "close", name)
				if werr != nil {
					t.Fatal(werr)
				}
				d, err := disk.OpenRaw(img, disk.OpenOptions{Write: true})
				if err != nil {
					t.Fatal(err)
				}
				got := make([]byte, len(data))
				v, err := OpenLUKS(d, 0, []byte(pw))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.ReadFull(io.NewSectionReader(v, 0, v.Size()), got); err != nil || !bytes.Equal(got, data) {
					t.Errorf("fpt liest falsch: %v (%s)", err, v.Info)
				}
				w, err := FormatLUKS2Device(d, []byte(pw), CreateOptions{Cipher: ci, Time: 4, Memory: 4096, Sector: v.sectorSize})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := w.WriteAt(data, 0); err != nil {
					t.Fatal(err)
				}
				w.Sync()
				w.Close()
				run(t, "open", "--key-file", "-", img, name)
				f, err := os.Open("/dev/mapper/" + name)
				if err == nil {
					_, err = io.ReadFull(f, got)
					f.Close()
				}
				run(t, "close", name)
				if err != nil || !bytes.Equal(got, data) {
					t.Errorf("Kernel liest anders, als fpt geschrieben hat (%v)", err)
				}
			})
		}
	}
}

// Von fpt bis 2.12.0 verschlüsselte 4K-Laufwerke haben die IV-Nummern falsch gezählt und müssen lesbar bleiben.
func TestLUKS2AlteZaehlung(t *testing.T) {
	for _, alt := range []bool{false, true} {
		img := filepath.Join(t.TempDir(), "l.img")
		os.WriteFile(img, make([]byte, 20<<20), 0o600)
		d, err := disk.OpenRaw(img, disk.OpenOptions{Write: true})
		if err != nil {
			t.Fatal(err)
		}
		v, err := FormatLUKS2Device(d, []byte("kennwort"), CreateOptions{Label: "fpt", Time: 1, Memory: 1024, Sector: 4096})
		if err != nil {
			t.Fatal(err)
		}
		if v.ivStep != 8 {
			t.Fatalf("Schritt %d", v.ivStep)
		}
		if alt {
			v.ivStep = 1
		}
		want := make([]byte, 24*4096)
		rand.Read(want)
		copy(want[12*4096:13*4096], want[:4096])
		if _, err := v.WriteAt(want, 0); err != nil {
			t.Fatal(err)
		}
		r, err := OpenLUKS(d, 0, []byte("kennwort"))
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(want))
		if _, err := r.ReadAt(got, 0); err != nil || !bytes.Equal(got, want) {
			t.Errorf("alt=%v: Inhalt falsch (%v)", alt, err)
		}
		d.Close()
	}
	if _, err := crypt.NewDMCrypt("gibtsnicht", "xts-plain64", make([]byte, 64)); err == nil {
		t.Error("unbekanntes Verfahren angenommen")
	}
}
