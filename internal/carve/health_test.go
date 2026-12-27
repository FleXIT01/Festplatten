package carve

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func testPhoto(r *rand.Rand, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x*3 + r.Intn(60)), uint8(y*2 + r.Intn(30)), uint8(x + y), 255})
		}
	}
	return img
}

func testJPEGs(t *testing.T, r *rand.Rand) [][]byte {
	t.Helper()
	cam, err := os.ReadFile("testdata/jpeg/rst-camera.jpg")
	if err != nil {
		t.Fatal(err)
	}
	res := [][]byte{cam}
	gray := image.NewGray(image.Rect(0, 0, 131, 77))
	r.Read(gray.Pix)
	for _, img := range []image.Image{testPhoto(r, 200, 150), testPhoto(r, 17, 9), gray} {
		for _, q := range []int{20, 75, 100} {
			var b bytes.Buffer
			if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q}); err != nil {
				t.Fatal(err)
			}
			res = append(res, b.Bytes())
		}
	}
	return res
}

func mutate(r *rand.Rand, b []byte) []byte {
	b = append([]byte(nil), b...)
	for k := r.Intn(3); k >= 0; k-- {
		at := r.Intn(len(b))
		switch r.Intn(5) {
		case 0:
			b = b[:at+1]
		case 1:
			b[at] ^= 1 << r.Intn(8)
		case 2:
			b[r.Intn(int(min64(int64(len(b)), 700)))] = byte(r.Intn(256))
		case 3:
			b = append(b[:at:at], b[int(min64(int64(len(b)-1), int64(at+1+r.Intn(3)))):]...)
		case 4:
			b = append(append(b[:at:at], 0xFF, byte(r.Intn(256))), b[at:]...)
		}
	}
	return b
}

// „heil“ darf die schnelle Prüfung nur sagen, wenn auch der vollständige Dekoder das Foto öffnet; heile Fotos soll sie
// erkennen, sonst ist sie nutzlos.
func TestIntactJPEG(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	yes, no := 0, 0
	for _, b := range testJPEGs(t, r) {
		if !intactJPEG(b) {
			t.Errorf("heiles Foto (%d Bytes) nicht erkannt", len(b))
		}
		for i := 0; i < 400; i++ {
			m := mutate(r, b)
			if !intactJPEG(m) {
				no++
				continue
			}
			yes++
			if _, err := jpeg.Decode(bytes.NewReader(m)); err != nil {
				t.Fatalf("beschädigtes Foto gilt als heil: %v", err)
			}
		}
	}
	if yes < 100 || no < 1000 {
		t.Fatalf("zu wenig geprüft: %d heil, %d beschädigt", yes, no)
	}
}

// Steht gleich am Anfang eine Ende-Marke, hört der vollständige Dekoder dort auf: Das Foto ist nicht heil, auch wenn
// dahinter alles stimmt.
func TestIntactJPEGFrueheEndeMarke(t *testing.T) {
	for _, b := range testJPEGs(t, rand.New(rand.NewSource(13))) {
		// die Ende-Marke mit einer „Länge“ dahinter: Der schnelle Kopfleser überspringt sie wie einen Abschnitt
		m := append([]byte{0xFF, 0xD8, 0xFF, 0xD9, 0, 4, 0, 0}, b[2:]...)
		if _, err := jpeg.Decode(bytes.NewReader(m)); err == nil {
			t.Fatal("der vollständige Dekoder öffnet das Foto, der Fall prüft nichts")
		}
		if intactJPEG(m) {
			t.Errorf("Ende-Marke am Anfang (%d Bytes) gilt als heil", len(m))
		}
	}
}

func TestIntactPNG(t *testing.T) {
	r := rand.New(rand.NewSource(12))
	var b bytes.Buffer
	if err := png.Encode(&b, testPhoto(r, 90, 60)); err != nil {
		t.Fatal(err)
	}
	if !intactPNG(b.Bytes()) {
		t.Fatal("heiles PNG nicht erkannt")
	}
	for i := 0; i < 3000; i++ {
		if m := mutate(r, b.Bytes()); !bytes.Equal(m, b.Bytes()) && intactPNG(m) {
			t.Fatalf("Runde %d: beschädigtes PNG gilt als heil", i)
		}
	}
}

// Der schnelle Weg des Prüfers hinterlässt genau denselben Stand wie der Byte für Byte.
func TestFastMCUMatchesSlow(t *testing.T) {
	r := rand.New(rand.NewSource(13))
	fast, slow := 0, 0
	for _, b := range testJPEGs(t, r) {
		for i := 0; i < 60; i++ {
			m := b
			if i > 0 {
				m = mutate(r, b)
			}
			get := func(off int64, n int) []byte {
				if off < 0 || off >= int64(len(m)) {
					return nil
				}
				return m[off:min64(off+int64(n), int64(len(m)))]
			}
			l, err := parseJPEGHead(get)
			if err != nil {
				continue
			}
			var va, vb []int32
			a := &jdec{l: l, get: get, s: jstate{pos: l.scan}, dc: func(_, _ int, v int32) bool { va = append(va, v); return true }}
			c := &jdec{l: l, get: get, s: a.s, dc: func(_, _ int, v int32) bool { vb = append(vb, v); return true }}
			for a.s.mcu < l.total {
				if l.ri > 0 && a.s.mcu > 0 && a.s.mcu%l.ri == 0 {
					want := 0xD0 + byte(a.s.rst&7)
					if ok := a.marker(want); ok != c.marker(want) {
						t.Fatal("Neustartmarke verschieden")
					} else if !ok {
						break
					}
					a.s.rst, c.s.rst = a.s.rst+1, c.s.rst+1
					a.s.pred, c.s.pred = [4]int32{}, [4]int32{}
				}
				if len(a.buf) == 0 {
					a.byteAt(a.s.pos) // Puffer laden, sonst nimmt der erste Aufruf den langsamen Weg
				}
				ok := a.fastMCU()
				if ok {
					fast++
				} else {
					slow++
					ok = a.slowMCU()
				}
				if ok != c.slowMCU() {
					t.Fatalf("MCU %d: schnell %v, langsam %v", a.s.mcu, ok, !ok)
				}
				mask := uint32(1)<<uint(a.s.nbits) - 1
				a.s.acc, c.s.acc = a.s.acc&mask, c.s.acc&(uint32(1)<<uint(c.s.nbits)-1)
				if a.s != c.s || len(va) != len(vb) || len(va) > 0 && va[len(va)-1] != vb[len(vb)-1] {
					t.Fatalf("MCU %d: Stand verschieden\n%+v\n%+v", a.s.mcu, a.s, c.s)
				}
				if !ok {
					break
				}
				a.s.mcu, c.s.mcu = a.s.mcu+1, c.s.mcu+1
			}
		}
	}
	if fast < 10*slow || slow == 0 {
		t.Fatalf("schneller Weg %d-mal, langsamer %d-mal", fast, slow)
	}
}

func testBMP(w, h, bpp int) []byte {
	row := (w*bpp + 31) / 32 * 4
	pal := 0
	if bpp <= 8 {
		pal = 4 << bpp
	}
	b := make([]byte, 54+pal+row*h)
	le := binary.LittleEndian
	copy(b, "BM")
	le.PutUint32(b[2:], uint32(len(b)))
	le.PutUint32(b[10:], uint32(54+pal))
	le.PutUint32(b[14:], 40)
	le.PutUint32(b[18:], uint32(w))
	le.PutUint32(b[22:], uint32(h))
	le.PutUint16(b[26:], 1)
	le.PutUint16(b[28:], uint16(bpp))
	return b
}

func TestBMPHealth(t *testing.T) {
	dir := t.TempDir()
	check := func(what string, b []byte, want string) {
		t.Helper()
		p := filepath.Join(dir, "x.bmp")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := checkHealth(p, "bmp"); got != want {
			t.Errorf("%s: %q statt %q", what, got, want)
		}
	}
	for _, bpp := range []int{1, 8, 24, 32} {
		b := testBMP(33, 20, bpp)
		check("heil", b, "heil")
		check("abgeschnitten", b[:len(b)-5], "teilweise")
	}
	check("nur Kopf", testBMP(33, 20, 24)[:20], "beschädigt")
}

// carveOne sucht auf m und erwartet genau n Funde.
func carveOne(t *testing.T, m *testutil.MemDisk, o Options, n int) *Stats {
	t.Helper()
	if o.OutDir == "" {
		o.OutDir = t.TempDir()
	}
	st, err := Run(m, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != n {
		t.Fatalf("%d Funde statt %d: %+v", len(st.Files), n, st.Files)
	}
	return st
}

// Ein defekter Sektor nimmt nur sich selbst mit, nicht seine Umgebung – auch wenn die Datei mitten in einem Sektor beginnt.
func TestCarveBadSector(t *testing.T) {
	b := testBMP(1500, 1000, 24)
	rand.New(rand.NewSource(3)).Read(b[54:])
	bmp := FormatByExt([]string{"bmp"})
	for _, at := range []int{1 << 20, 1<<20 + 100} {
		m := testutil.NewMemDisk(8 << 20)
		copy(m.Data[at:], b)
		const bad = 1<<20/512 + 3000
		m.BadRead[bad] = true
		st := carveOne(t, m, Options{Formats: bmp, Align: 4}, 1)
		want := append([]byte(nil), m.Data[at:at+len(b)]...)
		for i := bad*512 - at; i < bad*512-at+512; i++ {
			want[i] = 0
		}
		got, err := os.ReadFile(st.Files[0].Path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("Beginn %d: falscher Inhalt (%v)", at, err)
		}
	}
}

// Zwei Funde im selben Sektor bekommen verschiedene Namen.
func TestCarveSameSector(t *testing.T) {
	m := testutil.NewMemDisk(1 << 20)
	a, b := testBMP(5, 3, 24), testBMP(6, 2, 24)
	copy(m.Data[4096:], a)
	copy(m.Data[4096+200:], b)
	st := carveOne(t, m, Options{Formats: FormatByExt([]string{"bmp"}), Align: 1}, 2)
	for i, want := range [][]byte{a, b} {
		got, err := os.ReadFile(st.Files[i].Path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("Fund %d (%s): falscher Inhalt (%v)", i, st.Files[i].Path, err)
		}
	}
}

// Lässt sich ein Fund nicht schreiben, endet der Lauf mit einem Fehler statt mit „fertig“.
func TestCarveWriteFails(t *testing.T) {
	m := testutil.NewMemDisk(48 << 20)
	copy(m.Data[4096:], testBMP(100, 100, 24))
	copy(m.Data[1<<20:], testBMP(4000, 3500, 24)) // über saveWhole: der Weg für große Dateien
	bmp := FormatByExt([]string{"bmp"})
	for _, start := range []int64{0, 1 << 20} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, bmp[0].Group), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if st, err := Run(m, Options{OutDir: dir, Formats: bmp, Start: start}); err == nil {
			t.Errorf("ab %d: kein Fehler, %d Funde", start, len(st.Files))
		}
	}
}

// Ein Probelauf setzt keine Fotos zusammen – das dauerte länger als der echte Lauf.
func TestCarveDryRunNoJoin(t *testing.T) {
	m := testutil.NewMemDisk(4 << 20)
	p := noisyJPEG(t)
	copy(m.Data[1<<20:], p[:16384])
	rand.New(rand.NewSource(4)).Read(m.Data[1<<20+16384 : 1<<20+32768])
	copy(m.Data[1<<20+32768:], p[16384:])
	st, err := Run(m, Options{Formats: FormatByExt([]string{"jpg"}), Fragments: true, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range st.Files {
		if f.Class != ClassOriginal {
			t.Errorf("Probelauf hat zusammengesetzt: %+v", f)
		}
	}
}

// Auch mitten in einer großen Datei lässt sich anhalten. Eine halbe Datei bleibt nicht liegen, Fortsetzen holt sie ganz.
func TestCarveStopInsideBigFile(t *testing.T) {
	m := testutil.NewMemDisk(48 << 20)
	b := testBMP(4000, 3500, 24)
	rand.New(rand.NewSource(9)).Read(b[54:])
	copy(m.Data[1<<20:], b)
	bmp, dir := FormatByExt([]string{"bmp"}), t.TempDir()
	var stop int32
	st, err := Run(m, Options{OutDir: dir, Formats: stopAt(bmp, 1<<20, &stop), Stop: &stop})
	if err != nil || !st.Unfinished || len(st.Files) != 0 {
		t.Fatalf("nicht angehalten: %+v %v", st, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*", "bmp", "*")); len(left) != 0 {
		t.Fatalf("halbe Datei liegt noch da: %v", left)
	}
	st = carveOne(t, m, Options{OutDir: dir, Formats: bmp, Resume: true}, 1)
	if got, err := os.ReadFile(st.Files[0].Path); err != nil || !bytes.Equal(got, b) || st.Files[0].Health != "heil" {
		t.Errorf("nach dem Fortsetzen: %+v %v", st.Files[0], err)
	}
}
