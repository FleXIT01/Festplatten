package fde

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

func (c ipCase) open(d disk.Device) (*Volume, error) {
	if c.kind == "luks" {
		return OpenLUKS(d, 0, []byte(ipPw))
	}
	return OpenVeraCryptOpts(d, 0, []byte(ipPw), false, VeraCryptOptions{Hash: "sha512", Cipher: c.cipher})
}

// unCheck: Das Dateisystem steht wieder offen am Anfang, und vom Schlüsselbereich ist nichts mehr da.
func unCheck(t *testing.T, c ipCase, dev, plain []byte) {
	t.Helper()
	if !bytes.Equal(dev[:len(plain)], plain) {
		for i := range plain {
			if dev[i] != plain[i] {
				t.Fatalf("Inhalt weicht ab Byte %d ab", i)
			}
		}
	}
	for i, b := range dev[len(plain):] {
		if b != 0 {
			t.Fatalf("Rest bei Byte %d nicht gelöscht", len(plain)+i)
		}
	}
	if v, err := c.open(newStrom(dev, c.ss, -1, 0)); err == nil {
		t.Fatalf("lässt sich noch als %s öffnen", v.kind)
	}
}

func TestDecryptInPlaceStromausfall(t *testing.T) {
	cases := []ipCase{
		{"luks", "luks", "aes", 26 << 20, 512, 3 << 20, 0},
		{"luks mit Ueberlappung", "luks", "aes", 58 << 20, 4096, 18 << 20, 10},
		{"veracrypt", "veracrypt", "AES", 9 << 20, 512, 2 << 20, 14},
		{"veracrypt ein Stueck", "veracrypt", "Serpent", 9 << 20, 4096, 16 << 20, 8},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			if bigSpace {
				t.Parallel()
			}
			s := c.spec()
			s.Prepare = nil
			base := filepath.Join(t.TempDir(), "j")
			d := newStrom(ipOrig(c.size), c.ss, -1, 1)
			vol, err := InPlaceVolSize(c.kind, int64(c.size), c.ss)
			if err != nil {
				t.Fatal(err)
			}
			plain := append([]byte(nil), d.data[:vol]...)
			if err := StartInPlace(d, s, base, InPlaceOptions{chunk: c.chunk}); err != nil {
				t.Fatal(err)
			}
			enc := append([]byte(nil), d.data...)
			opt, spec := InPlaceOptions{chunk: c.chunk}, DecryptSpec{Kind: c.kind, Open: c.open}
			d.ops = 0
			if err := StartDecryptInPlace(d, spec, base, opt); err != nil {
				t.Fatal(err)
			}
			unCheck(t, c, d.data, plain)
			if l, _ := filepath.Glob(base + "*"); len(l) != 0 {
				t.Errorf("Journal nicht aufgeräumt: %v", l)
			}
			total, step := d.ops, 1
			if c.points > 0 && total > c.points {
				step = total/c.points + 1
			}
			rnd := rand.New(rand.NewSource(3))
			for at := 0; at < total; at += step {
				dev := append([]byte(nil), enc...)
				err := StartDecryptInPlace(newStrom(dev, c.ss, at, int64(at)), spec, base, opt)
				if !errors.Is(err, errStrom) || !errors.Is(err, ErrInPlaceGone) {
					t.Fatalf("Abbruch %d: %v", at, err)
				}
				for _, f := range []string{".kopf", ".stueck"} { // im Journal darf nie Klartext stehen
					if b, _ := os.ReadFile(base + f); bytes.Contains(b, plain[1<<20-64:1<<20]) || bytes.Contains(b, plain[4<<20:4<<20+64]) {
						t.Fatalf("Klartext in %s", f)
					}
				}
				for _, f := range []string{".json", ".kopf"} { // eine der beiden Kopien ist beschädigt oder weg
					if at%3 == 0 {
						os.Remove(base + f)
					} else if b, err := os.ReadFile(base + f); err == nil && at%3 == 1 {
						b[len(b)/2] ^= 0x15
						if err := os.WriteFile(base+f, b, 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
				for n, left := 0, rnd.Intn(total-at+1); ; n++ { // beim Fortsetzen fällt der Strom noch einmal aus
					if n > 0 {
						left = -1
					}
					err = ResumeDecryptInPlace(newStrom(dev, c.ss, left, int64(at*100+n)), base, c.open, opt)
					if !errors.Is(err, errStrom) {
						break
					}
				}
				if errors.Is(err, ErrInPlaceUntouched) {
					if !bytes.Equal(dev, enc) {
						t.Fatalf("Abbruch %d: angeblich unverändert, stimmt aber nicht", at)
					}
					RemoveInPlaceJournal(base)
					continue
				}
				if err != nil {
					t.Fatalf("Abbruch %d, fortsetzen: %v", at, err)
				}
				unCheck(t, c, dev, plain)
			}
			t.Logf("%d Abbruchstellen", total/step)
		})
	}
}

const bigSpace = ^uint(0)>>32 != 0 // auf 32 Bit passen die Testlaufwerke nicht alle zugleich in den Speicher

// Unlesbare Stelle: Dort stehen danach Nullen, alles andere stimmt. Und Journale verschiedener Art vertragen sich nicht.
func TestDecryptInPlaceBad(t *testing.T) {
	c := ipCase{kind: "luks", cipher: "aes", size: 26 << 20, ss: 512}
	s := c.spec()
	s.Prepare = nil
	base := filepath.Join(t.TempDir(), "j")
	d := newStrom(ipOrig(c.size), c.ss, -1, 1)
	plain := append([]byte(nil), d.data[:c.size-luksDataOffset]...)
	if err := StartInPlace(d, s, base, InPlaceOptions{chunk: 3 << 20}); err != nil {
		t.Fatal(err)
	}
	old := ipReadWait
	ipReadWait = nil
	defer func() { ipReadWait = old }()
	const at = 5<<20 + 512
	z := &zickig{d, 0, 0, luksDataOffset + at}
	spec := DecryptSpec{Kind: "luks", Open: c.open}
	n := 0
	stop := func() bool { n++; return n > 2 }
	if err := StartDecryptInPlace(z, spec, base, InPlaceOptions{chunk: 1 << 20, SkipBad: true, Stop: stop}); !errors.Is(err, ErrInPlacePaused) {
		t.Fatal(err)
	}
	if err := ResumeInPlace(z, base, ipPw, InPlaceOptions{}); err == nil {
		t.Fatal("Entschlüsselung als Verschlüsselung fortgesetzt")
	}
	z.bad = luksDataOffset + at
	err := ResumeDecryptInPlace(&nurQuelle{z}, base, c.open, InPlaceOptions{SkipBad: true})
	if err != nil {
		t.Fatal(err)
	}
	g := int64(4096) // so groß sind die Einheiten von LUKS2 hier höchstens
	for i := at &^ (g - 1); i < at&^(g-1)+g; i++ {
		if d.data[i] != 0 && d.data[i] != plain[i] {
			t.Fatalf("Byte %d ist weder Null noch das Original", i)
		}
		plain[i] = d.data[i]
	}
	if d.data[at] != 0 || d.data[at+1] != 0 {
		t.Error("unlesbare Stelle nicht genullt")
	}
	unCheck(t, c, d.data, plain)
}

// nurQuelle: Der defekte Sektor wird heil, sobald er neu beschrieben ist (wie bei echten Laufwerken).
type nurQuelle struct{ *zickig }

func (q *nurQuelle) WriteAt(p []byte, off int64) (int, error) {
	if off <= q.bad && q.bad < off+int64(len(p)) {
		q.bad = 0
	}
	return q.zickig.WriteAt(p, off)
}
