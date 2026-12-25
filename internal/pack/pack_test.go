package pack

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"math/rand"
	"testing"
)

func samples() map[string][]byte {
	rnd := make([]byte, 1<<20)
	rand.New(rand.NewSource(1)).Read(rnd)
	text := bytes.Repeat([]byte("Das ist ein Laufwerk mit Text und Zahlen 12345.\n"), 20000)
	return map[string][]byte{"leer": {}, "kurz": []byte("abc"), "Nullen": make([]byte, 1<<20), "Zufall": rnd, "Text": text,
		"Zufall doppelt": append(append([]byte(nil), rnd[:20000]...), bytes.Repeat(rnd[:20000], 40)...),
		"gemischt":       append(append([]byte(nil), rnd[:300000]...), text...)}
}

func TestPack(t *testing.T) {
	for _, gz := range []bool{true, false} {
		for _, level := range []int{-1, 1, 6, 9} {
			p, err := New(gz, level)
			if err != nil {
				t.Fatal(err)
			}
			for name, b := range samples() {
				var ref bytes.Buffer // so groß wäre es ohne Abkürzungen
				if gz {
					w, _ := gzip.NewWriterLevel(&ref, level)
					w.Write(b)
					w.Close()
				} else {
					w, _ := zlib.NewWriterLevel(&ref, level)
					w.Write(b)
					w.Close()
				}
				for i := 0; i < 2; i++ { // zweimal: Nullen kommen dann aus dem Speicher
					z := p.Pack(b)
					var r io.Reader
					if gz {
						r, err = gzip.NewReader(bytes.NewReader(z))
					} else {
						r, err = zlib.NewReader(bytes.NewReader(z))
					}
					if err != nil {
						t.Fatal(err)
					}
					if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, b) {
						t.Fatalf("%s gz=%v Stufe %d: Inhalt falsch (%v)", name, gz, level, err)
					}
					if len(z) > ref.Len()+ref.Len()/25+20 {
						t.Errorf("%s gz=%v Stufe %d: %d Byte, sonst %d", name, gz, level, len(z), ref.Len())
					}
					if n, ok := MemberSize(z); ok != gz || gz && n != len(z) {
						t.Errorf("%s: Länge %d (%v), tatsächlich %d", name, n, ok, len(z))
					}
				}
			}
		}
	}
	if _, err := New(true, 42); err == nil {
		t.Error("ungültige Stufe angenommen")
	}
}

// Leere und andere Blöcke abwechselnd: Der gemerkte leere Block darf nicht überschrieben werden.
func TestPackAlternating(t *testing.T) {
	p, _ := New(true, 6)
	s := samples()
	for i := 0; i < 3; i++ {
		for _, name := range []string{"Nullen", "Text", "Nullen", "Zufall", "kurz", "Nullen"} {
			r, err := gzip.NewReader(bytes.NewReader(p.Pack(s[name])))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, s[name]) {
				t.Fatalf("Runde %d, %s: %v", i, name, err)
			}
		}
	}
}

func TestPackIndependent(t *testing.T) {
	p, _ := New(true, 6)
	a := p.Pack(make([]byte, 5000))
	c := append([]byte(nil), a...)
	a[30] ^= 0xff // darf den gemerkten Block nicht verändern
	if !bytes.Equal(p.Pack(make([]byte, 5000)), c) {
		t.Error("Ergebnisse teilen sich Speicher")
	}
}
