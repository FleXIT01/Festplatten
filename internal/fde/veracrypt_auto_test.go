package fde

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// Die gemeinsame Suche findet dasselbe wie die einzelnen Aufrufe: normales und verstecktes Volume, auch wenn nur
// noch der Sicherungskopf stimmt, und sie lehnt ein falsches Kennwort ab.
func TestVeraCryptAuto(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "veracrypt", "vc-hidden.hc"))
	if err != nil {
		t.Fatal(err)
	}
	o := VeraCryptOptions{Hash: "sha512", Cipher: "AES"}
	open := func(b []byte, pw string) (*Volume, error) {
		p := filepath.Join(t.TempDir(), "c.hc")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		d, err := disk.Open(p, disk.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return OpenVeraCryptAuto(d, 0, []byte(pw), o)
	}
	broken := append([]byte(nil), src...) // beide Hauptköpfe überschrieben
	for i := 0; i < 512; i++ {
		broken[i], broken[vcHiddenHeaderOffset+i] = 0x11, 0x22
	}
	boot := append([]byte(nil), broken...) // Startsektor davor: zuerst als Systemverschlüsselung versucht
	boot[510], boot[511] = 0x55, 0xAA
	for name, b := range map[string][]byte{"heil": src, "Hauptköpfe defekt": broken, "mit Startsektor": boot} {
		for pw, hidden := range map[string]bool{"fpt-test-aussen": false, "fpt-test-innen": true} {
			v, err := open(b, pw)
			if err != nil {
				t.Errorf("%s, %s: %v", name, pw, err)
				continue
			}
			if v.Hidden != hidden {
				t.Errorf("%s, %s: versteckt = %v", name, pw, v.Hidden)
			}
			want, werr := OpenVeraCryptOpts(v.src, 0, []byte(pw), hidden, o)
			if werr != nil || want.Info != v.Info || string(want.key) != string(v.key) {
				t.Errorf("%s, %s: anderes Ergebnis als der einzelne Aufruf (%v)", name, pw, werr)
			}
		}
		if _, err := open(b, "ganz-falsch"); !errors.Is(err, ErrNoVeraCrypt) {
			t.Errorf("%s: falsches Kennwort → %v", name, err)
		}
	}
}

// badHead: Lesefehler im ersten Sektor (defekter Hauptkopf).
type badHead struct{ disk.Device }

func (b badHead) ReadAt(p []byte, off int64) (int, error) {
	if off < 512 {
		return 0, errors.New("Lesefehler")
	}
	return b.Device.ReadAt(p, off)
}

// Ist der Hauptkopf nicht lesbar, öffnet der Sicherungskopf; ohne Treffer bleibt der Lesefehler sichtbar.
func TestVeraCryptUnreadableHeader(t *testing.T) {
	d, err := disk.Open(filepath.Join("testdata", "veracrypt", "vc-normal.hc"), disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	o := VeraCryptOptions{Hash: "sha512", Cipher: "AES"}
	if _, err := OpenVeraCryptAuto(badHead{d}, 0, []byte("fpt-test-normal"), o); err != nil {
		t.Errorf("Sicherungskopf nicht benutzt: %v", err)
	}
	if _, err := OpenVeraCryptAuto(badHead{d}, 0, []byte("ganz-falsch"), o); err == nil || !strings.Contains(err.Error(), "Lesefehler") {
		t.Errorf("Lesefehler verschwiegen: %v", err)
	}
}
