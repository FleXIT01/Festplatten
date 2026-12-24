package fde

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// strictDev verhält sich wie ein Laufwerk unter Windows und macOS: Lesen und Schreiben nur in ganzen Sektoren.
type strictDev struct {
	disk.Device
	ss int
}

func (s strictDev) check(n int, off int64) error {
	if n%s.ss != 0 || off%int64(s.ss) != 0 {
		return fmt.Errorf("The parameter is incorrect (%d Bytes ab %d)", n, off)
	}
	return nil
}

func (s strictDev) ReadAt(p []byte, off int64) (int, error) {
	if err := s.check(len(p), off); err != nil {
		return 0, err
	}
	return s.Device.ReadAt(p, off)
}

func (s strictDev) WriteAt(p []byte, off int64) (int, error) {
	if err := s.check(len(p), off); err != nil {
		return 0, err
	}
	return s.Device.WriteAt(p, off)
}
func (s strictDev) IsFile() bool            { return false }
func (s strictDev) SectorSize() int         { return s.ss }
func (s strictDev) PhysicalSectorSize() int { return s.ss }

func TestFormatDeviceSectorAligned(t *testing.T) {
	pw := []byte("Laufwerk-Kennwort")
	for _, ss := range []int{512, 4096} {
		for _, kind := range []string{"luks", "vera"} {
			t.Run(fmt.Sprintf("%s-%d", kind, ss), func(t *testing.T) {
				p := filepath.Join(t.TempDir(), "d.img")
				os.WriteFile(p, make([]byte, 40<<20), 0o600)
				f, err := disk.Open(p, disk.OpenOptions{Write: true})
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				d := strictDev{f, ss}
				var v *Volume
				if kind == "luks" {
					v, err = FormatLUKS2Device(d, pw, fastKDF)
				} else {
					v, err = FormatVeraCryptDevice(d, pw, "")
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := v.Fill(nil, nil); err != nil {
					t.Fatal(err)
				}
				if err := fsx.FormatExFAT(v, 0, v.Size(), ss, "GEHEIM", 0); err != nil {
					t.Fatal(err)
				}
				if _, err := v.WriteAt([]byte("krumm"), 10<<20+777); err != nil {
					t.Fatal(err)
				}
				r, err := v.Reopen(pw)
				if err != nil {
					t.Fatal(err)
				}
				if i := fsx.Detect(r, 0); i == nil || i.Type != "exFAT" {
					t.Fatalf("Dateisystem: %v", i)
				}
				b := make([]byte, 5)
				if _, err := r.ReadAt(b, 10<<20+777); err != nil || string(b) != "krumm" {
					t.Fatalf("%q %v", b, err)
				}
				if HasBootSignature(d) {
					t.Error("Startsignatur auf verschlüsseltem Laufwerk")
				}
			})
		}
	}
}

// Unter 0x10b behandelt VeraCrypt unter Windows das Volume als altes Format und findet die Daten nicht.
func TestVeraCryptRequiredVersion(t *testing.T) {
	pw := []byte("Laufwerk-Kennwort")
	p := filepath.Join(t.TempDir(), "d.img")
	os.WriteFile(p, make([]byte, 2<<20), 0o600)
	d, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := FormatVeraCryptDevice(d, pw, ""); err != nil {
		t.Fatal(err)
	}
	for _, off := range []int64{0, d.Size() - 2*vcHiddenHeaderOffset} { // Haupt- und Sicherungskopf
		r, err := vcFindHeader(d, []vcCand{{off: off}}, pw, VeraCryptOptions{Hash: "sha512", Cipher: "AES"})
		if err != nil {
			t.Fatal(err)
		}
		if v := binary.BigEndian.Uint16(r.buf[6:8]); v != 0x010b {
			t.Errorf("Kopf bei %d: Mindestversion %#x", off, v)
		}
	}
}
