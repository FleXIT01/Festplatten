package carve

import (
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// plainScan prüft dasselbe wie photoScan, aber so einfach wie möglich: Code für Code, ohne Tabellen und ohne Vorgriff.
func plainScan(l *jpegLayout, b []byte) bool {
	n, rst := l.total, byte(0)
	for n > 0 {
		var seg []byte
		for {
			if len(b) < 2 {
				return false
			}
			if b[0] == 0xFF && b[1] != 0 {
				break
			}
			seg = append(seg, b[0])
			if b[0] == 0xFF {
				b = b[1:]
			}
			b = b[1:]
		}
		part, mark := n, byte(0xD9)
		if l.ri > 0 && n > l.ri {
			part, mark = l.ri, 0xD0+rst&7
		}
		if b[1] != mark || !plainSegment(l, seg, part) {
			return false
		}
		b, n, rst = b[2:], n-part, rst+1
	}
	return l.total > 0
}

func plainSegment(l *jpegLayout, seg []byte, mcus int) bool {
	p := 0
	code := func(h *jhuff) (int, bool) {
		v := uint32(0)
		for i := 0; i < 32; i++ {
			v <<= 1
			if at := (p + i) / 8; at < len(seg) {
				v |= uint32(seg[at]>>(7-(p+i)%8)) & 1
			}
		}
		f := h.first(v)
		p += int(f >> 8)
		return int(f & 0xFF), f != 0
	}
	for ; mcus > 0; mcus-- {
		for i, c := range l.comps {
			for j := 0; j < l.blocks[i]; j++ {
				size, ok := code(l.dc[c.dc])
				if !ok || size > 11 {
					return false
				}
				p += size
				for k := 1; k < 64; k++ {
					v, ok := code(l.ac[c.ac])
					if !ok || v&15 > 10 {
						return false
					}
					if v&15 == 0 && v>>4 != 15 {
						break
					}
					if k += v >> 4; k > 63 {
						return false
					}
					p += v & 15
				}
			}
		}
	}
	return (p+7)/8 == len(seg)
}

func layoutOf(b []byte) *jpegLayout {
	l, err := parseJPEGHead(func(off int64, n int) []byte {
		if off >= int64(len(b)) {
			return nil
		}
		return b[off:min64(off+int64(n), int64(len(b)))]
	})
	if err != nil {
		return nil
	}
	return l
}

// scanAlone prüft ohne Partner.
func scanAlone(s *photoScan) bool {
	for ok := s.next(); ok; {
		if done, _ := s.step(nil); done {
			return s.good
		}
	}
	return false
}

// Die schnelle Prüfung muss bei heilen und bei beschädigten Fotos dasselbe sagen wie die einfache, allein und zu zweit.
func TestPhotoScanMatchesPlain(t *testing.T) {
	rnd := rand.New(rand.NewSource(5))
	fotos := testJPEGs(t, rnd)
	if dir := os.Getenv("FPT_FOTOS"); dir != "" { // eigene Fotos zum Vergleichen
		names, _ := filepath.Glob(filepath.Join(dir, "*.jpg"))
		fotos = nil
		for _, n := range names {
			b, err := os.ReadFile(n)
			if err != nil {
				t.Fatal(err)
			}
			fotos = append(fotos, b)
		}
	}
	type fall struct {
		l    *jpegLayout
		b    []byte
		want bool
	}
	var alle []fall
	heil := 0
	for _, b := range fotos {
		l := layoutOf(b)
		if l == nil {
			continue
		}
		runden := 2 + int(min64(1500, 96<<20/int64(len(b))))/len(fotos) // große Fotos seltener: Die einfache Prüfung ist langsam
		for i := 0; i < runden; i++ {
			m := append([]byte(nil), b[l.scan:]...)
			if i > 0 && len(m) > 0 {
				if m = mutate(rnd, m); i%3 == 0 { // knapp vor dem Ende
					m = append([]byte(nil), b[l.scan:]...)
					m[len(m)-1-rnd.Intn(int(min64(20, int64(len(m)))))] ^= 1 << uint(rnd.Intn(8))
				}
			}
			f := fall{l, m, plainScan(l, m)}
			if f.want {
				heil++
			}
			if got := scanAlone(newPhotoScan(l, m)); got != f.want {
				t.Fatalf("Foto %d Bytes, Runde %d: allein %v, einfach %v", len(b), i, got, f.want)
			}
			alle = append(alle, f)
		}
	}
	if heil < len(alle)/50 || heil > len(alle)*9/10 {
		t.Fatalf("nur %d von %d heil: Der Vergleich sagt so wenig aus", heil, len(alle))
	}
	rnd.Shuffle(len(alle), func(i, j int) { alle[i], alle[j] = alle[j], alle[i] })
	var wg sync.WaitGroup
	next := make(chan fall)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range next {
				if got := photos.check(newPhotoScan(f.l, f.b)); got != f.want {
					t.Errorf("Foto %d Bytes: zu zweit %v, einfach %v", len(f.b), got, f.want)
				}
			}
		}()
	}
	for _, f := range alle {
		next <- f
	}
	close(next)
	wg.Wait()
	photos.Lock()
	defer photos.Unlock()
	if len(photos.wait) > 0 {
		t.Errorf("%d Fotos liegen geblieben", len(photos.wait))
	}
}
