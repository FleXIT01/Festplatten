package fde

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Absturz beim Aufräumen: Nach jeder gelöschten Datei ist einmal Schluss. Der nächste Anlauf muss alles wegbringen.
func TestInPlaceCleanupCrash(t *testing.T) {
	defer func() { removeFile = os.Remove }()
	c := ipCase{kind: "luks", size: 24 << 20, ss: 512}
	const chunk = 1 << 20
	orig, spec := ipOrig(c.size), c.spec()
	spec.ID = NewInPlaceID()
	resumed := 0
	for n := 0; n < 6; n++ {
		dir := filepath.Join(t.TempDir(), "mit [Klammern]")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		base, other := filepath.Join(dir, "j"), filepath.Join(dir, "j2.json")
		done := 0
		removeFile = func(f string) error {
			if done >= n {
				return errors.New("abgestürzt")
			}
			err := os.Remove(f)
			if err == nil {
				done++
			}
			return err
		}
		d := newStrom(append([]byte(nil), orig...), 512, -1, 1)
		if err := StartInPlace(d, spec, base, InPlaceOptions{chunk: chunk}); err != nil {
			t.Fatal(err)
		}
		removeFile = os.Remove
		if _, err := os.Stat(base + ".json"); err != nil {
			if l, _ := os.ReadDir(dir); len(l) != 0 {
				t.Fatalf("%d gelöscht: Der Stand ist weg, übrig %v", n, l)
			}
			break // Aufräumen war schon vollständig
		}
		for _, f := range []string{base + ".json.tmp0a1b2c3d", base + ".stueck.tmp0a1b2c3d", other} {
			if err := os.WriteFile(f, []byte("halb"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		data := append([]byte(nil), d.data...)
		if err := ResumeInPlace(d, base, ipPw, InPlaceOptions{chunk: chunk}); err != nil {
			t.Fatalf("%d gelöscht, fortsetzen: %v", n, err)
		}
		resumed++
		if !bytes.Equal(data, d.data) {
			t.Errorf("%d gelöscht: Laufwerk beim Aufräumen verändert", n)
		}
		l, _ := os.ReadDir(dir)
		if len(l) != 1 || l[0].Name() != "j2.json" {
			t.Errorf("%d gelöscht: übrig %v, erwartet nur j2.json", n, l)
		}
	}
	if resumed < 2 {
		t.Errorf("nur %d Abbruchstellen", resumed)
	}
}
