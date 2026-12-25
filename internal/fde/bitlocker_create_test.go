package fde

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/testutil"
)

func TestBitLockerAnlegen(t *testing.T) {
	const pw, off = "Kase-Geheim 1", 1 << 20
	for _, ci := range BitLockerCiphers {
		img := filepath.Join(t.TempDir(), "b.img")
		if err := os.WriteFile(img, bytes.Repeat([]byte{0xA7}, 100<<20), 0o600); err != nil {
			t.Fatal(err)
		}
		d, err := disk.OpenRaw(img, disk.OpenOptions{Write: true})
		if err != nil {
			t.Fatal(err)
		}
		rec := NewRecoveryPassword()
		v, err := FormatBitLocker(d, off, 98<<20, pw, rec, ci)
		if err != nil {
			t.Fatal(ci, err)
		}
		res, size := v.FSArea()
		if ci == "aes128" {
			err = fsx.FormatFAT32Reserve(v, 0, size, 512, "TEST", 0, res)
		} else {
			err = fsx.FormatExFATReserve(v, 0, size, 512, "Test", 0, res)
		}
		if err != nil {
			t.Fatal(ci, err)
		}
		// Daten quer über den ganzen Bereich, angeschnittene Sektoren
		data := make([]byte, 300001)
		rand.New(rand.NewSource(1)).Read(data)
		for _, o := range []int64{40<<20 + 13, size - int64(len(data))} {
			if _, err := v.WriteAt(data, o); err != nil {
				t.Fatal(err)
			}
		}
		for _, cr := range []Credentials{{Password: pw}, {RecoveryPassword: rec}} {
			r, err := OpenBitLocker(d, off, cr)
			if err != nil {
				t.Fatal(ci, err)
			}
			if i := fsx.Detect(r, 0); i == nil || (i.Type != "exFAT" && i.Type != "FAT32") {
				t.Errorf("%s: Dateisystem nicht erkannt: %+v", ci, i)
			}
			got := make([]byte, len(data))
			for _, o := range []int64{40<<20 + 13, size - int64(len(data))} {
				if _, err := r.ReadAt(got, o); err != nil || !bytes.Equal(got, data) {
					t.Errorf("%s: Daten bei %d falsch (%v)", ci, o, err)
				}
			}
		}
		if _, err := OpenBitLocker(d, off, Credentials{Password: pw + "x"}); err == nil {
			t.Error("falsches Kennwort angenommen")
		}
		d.Close()
		// Unabhängige Gegenprobe
		if !testutil.Has(t, "cryptsetup") {
			continue
		}
		b, _ := os.ReadFile(img)
		p := filepath.Join(t.TempDir(), "p.img")
		os.WriteFile(p, b[off:99<<20], 0o600)
		for _, k := range []string{pw, rec} {
			c := exec.Command("cryptsetup", "open", "--type", "bitlk", "--test-passphrase", "--key-file", "-", p)
			c.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
			c.Stdin = strings.NewReader(k)
			if out, err := c.CombinedOutput(); err != nil {
				t.Errorf("%s: cryptsetup öffnet es mit %q nicht: %v %s", ci, k, err, out)
			}
		}
	}
}
