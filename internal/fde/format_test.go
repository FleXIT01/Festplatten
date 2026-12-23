package fde

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// Laufwerk/Partition verschlüsseln und formatieren: wieder geöffnet ist ein sauberes Dateisystem da, und
// cryptsetup (unabhängig) nimmt das Kennwort des LUKS-Laufwerks. Alte Kennungen am Anfang und Ende sind weg.
func TestFormatDevice(t *testing.T) {
	pw := []byte("Laufwerk-Kennwort")
	for _, kind := range []string{"luks", "vera", "vera-kaskade"} {
		t.Run(kind, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "d.img")
			old := make([]byte, 48<<20+512)
			for i := range old {
				old[i] = 0xA5
			}
			os.WriteFile(p, old, 0o600)
			d, err := disk.Open(p, disk.OpenOptions{Write: true})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			var v *Volume
			switch kind {
			case "luks":
				v, err = FormatLUKS2Device(d, pw, fastKDF)
			case "vera":
				v, err = FormatVeraCryptDevice(d, pw, "")
			default:
				v, err = FormatVeraCryptDevice(d, pw, "Serpent-Twofish-AES")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := fsx.FormatExFAT(v, 0, v.Size(), d.SectorSize(), "GEHEIM", 0); err != nil {
				t.Fatal(err)
			}
			r := v
			if kind == "luks" {
				r, err = OpenLUKS(d, 0, pw)
			} else {
				r, err = OpenVeraCryptOpts(d, 0, pw, false, VeraCryptOptions{Hash: "sha512"})
			}
			if err != nil || r.Size() != v.Size() {
				t.Fatalf("öffnen: %v", err)
			}
			if i := fsx.Detect(r, 0); i == nil || i.Type != "exFAT" {
				t.Fatalf("Dateisystem: %v", i)
			}
			if kind == "luks" {
				b := make([]byte, 4096)
				d.ReadAt(b, 40<<10+300<<10)
				if strings.Count(string(b), "\x00") != 4096 {
					t.Error("Rest des Kopfbereichs nicht geleert")
				}
			}
			if err := v.Fill(nil, nil); err != nil {
				t.Fatal(err)
			}
			b := make([]byte, 1<<20)
			r.ReadAt(b, 20<<20)
			if strings.Trim(string(b), "\x00") != "" {
				t.Error("Fill: entschlüsselt keine Nullen")
			}
			if _, err := exec.LookPath("cryptsetup"); err != nil {
				t.Skip("cryptsetup fehlt")
			}
			if kind != "luks" {
				return // cryptsetup braucht dafür Serpent/Twofish im Kernel – macht .github/workflows/verschluesselung.yml
			}
			c := exec.Command("cryptsetup", "open", "--test-passphrase", p, "--key-file", "-")
			c.Stdin = strings.NewReader(string(pw))
			if out, err := c.CombinedOutput(); err != nil {
				t.Fatalf("cryptsetup: %v\n%s", err, out)
			}
		})
	}
}
