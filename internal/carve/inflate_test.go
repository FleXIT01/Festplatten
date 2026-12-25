package carve

import (
	"bytes"
	"compress/flate"
	"io"
	"math/rand"
	"testing"
	"unicode/utf8"
)

// inflateAll entpackt b ab dem Stand d bis zum Ende oder bis zum ersten Fehler.
func inflateAll(d *inflater) (out []byte, ok bool) {
	for {
		n := d.n
		ok, end := d.step()
		out = append(out, d.out[len(d.out)-int(d.n-n):]...)
		if !ok || end {
			return out, ok
		}
	}
}

func inflaterFor(b []byte) *inflater {
	return &inflater{in: func(off int64) []byte {
		if off >= int64(len(b)) {
			return nil
		}
		return b[off:min64(off+100, int64(len(b)))]
	}}
}

func deflateSamples(t *testing.T, r *rand.Rand) [][]byte {
	t.Helper()
	noise := make([]byte, 90000)
	r.Read(noise)
	var words bytes.Buffer
	for words.Len() < 1500000 {
		words.WriteString([]string{"Straße ", "Übung\n", "fpt ", "<w:t>", "€ 12 ", "der ", "🎄"}[r.Intn(7)])
	}
	var res [][]byte
	for _, src := range [][]byte{nil, []byte("a"), noise, words.Bytes(), append(append([]byte(nil), words.Bytes()[:50000]...), noise...)} {
		for _, level := range []int{flate.NoCompression, flate.HuffmanOnly, 1, 6, 9} {
			var c bytes.Buffer
			w, err := flate.NewWriter(&c, level)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(src)
			_ = w.Close()
			res = append(res, c.Bytes())
		}
	}
	return res
}

// Der eigene Entpacker liefert dasselbe wie compress/flate – auch bei beschädigten Daten bis zur selben Stelle.
func TestInflaterMatchesFlate(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	good, bad := 0, 0
	for _, c := range deflateSamples(t, r) {
		for round := 0; round < 40; round++ {
			b := append([]byte(nil), c...)
			if round > 0 {
				for k := r.Intn(3); k >= 0; k-- {
					b[r.Intn(len(b))] ^= 1 << r.Intn(8)
				}
				if r.Intn(4) == 0 {
					b = b[:r.Intn(len(b)+1)]
				}
			}
			want, err := io.ReadAll(flate.NewReader(bytes.NewReader(b)))
			got, ok := inflateAll(inflaterFor(b))
			if err == io.ErrUnexpectedEOF && len(got) > len(want) && len(got) < len(want)+16 {
				got = got[:len(want)] // compress/flate verlangt am Ende ein paar Bits auf Vorrat
			}
			if ok != (err == nil) || !bytes.Equal(got, want) {
				t.Fatalf("Runde %d: ok=%v err=%v, %d statt %d Bytes", round, ok, err, len(got), len(want))
			}
			if ok {
				good++
			} else {
				bad++
			}
		}
	}
	if good < 25 || bad < 200 {
		t.Fatalf("zu wenig geprüft: %d heil, %d beschädigt", good, bad)
	}
}

// Ein gesicherter Stand hängt nur von den verbrauchten Bytes ab: Alles dahinter darf sich ändern.
func TestInflaterSave(t *testing.T) {
	r := rand.New(rand.NewSource(6))
	for _, c := range deflateSamples(t, r) {
		want, err := io.ReadAll(flate.NewReader(bytes.NewReader(c)))
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 5; i++ {
			cut := int64(r.Intn(len(c) + 1))
			broken := append([]byte(nil), c...)
			r.Read(broken[cut:])
			d := inflaterFor(broken)
			s := d.save()
			for ok, end := true, false; ok && !end && d.at() <= cut; ok, end = d.step() {
				s = d.save()
			}
			before := s.n
			s.in = inflaterFor(c).in
			got, ok := inflateAll(&s)
			if !ok || !bytes.Equal(got, want[before:]) {
				t.Fatalf("Schnitt %d von %d: falsch weitergemacht (ok=%v, ab %d)", cut, len(c), ok, before)
			}
		}
	}
}

func TestUTF8Check(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	set := []byte{0, 9, 10, 13, 31, 32, 'a', 0x7F, 0x80, 0x8F, 0x90, 0x9F, 0xA0, 0xBF, 0xC0, 0xC1, 0xC2, 0xDF, 0xE0, 0xE1, 0xED, 0xEF, 0xF0, 0xF1, 0xF4, 0xF5, 0xFF}
	n := map[bool]int{}
	for i := 0; i < 300000; i++ {
		b := make([]byte, 1+r.Intn(4))
		for k := range b {
			b[k] = set[r.Intn(len(set))]
		}
		want := utf8.Valid(b)
		for _, c := range b {
			want = want && (c >= 0x20 && c != 0x7F || c == '\n' || c == '\r' || c == '\t')
		}
		var u utf8Check
		got := true
		for _, c := range b {
			got = got && u.ok(c)
		}
		if got = got && u.need == 0; got != want {
			t.Fatalf("% x: %v statt %v", b, got, want)
		}
		n[got]++
	}
	if n[true] < 1000 || n[false] < 1000 {
		t.Fatal(n)
	}
}
