package carve

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// TestJPEGTruncated: ein abgeschnittenes Foto endet dort, wo seine Bilddaten aufhören –
// vor dem nächsten Foto (das nicht mehr verschluckt wird) und vor leerem Bereich
// (statt bis zu 100 MB weiterzulesen).
func TestJPEGTruncated(t *testing.T) {
	a := testJPEG(t, 640, 480)
	b := testJPEG(t, 500, 400)
	cut := a[:len(a)*2/3]
	cutEnd := int64(bytes.LastIndexByte(cut, 0xFF)) // FF am Ende ist mehrdeutig
	if cutEnd < int64(len(cut))-1 {
		cutEnd = int64(len(cut))
	}

	// 1) Abgeschnittenes Foto, im nächsten Sektor das nächste.
	next := (1<<20 + len(cut) + 511) &^ 511
	m := testutil.NewMemDisk(8 << 20)
	copy(m.Data[1<<20:], cut)
	copy(m.Data[next:], b)
	st, err := Run(m, Options{OutDir: t.TempDir(), Formats: FormatByExt([]string{"jpg"})})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 2 {
		t.Fatalf("%d Funde statt 2: %+v", len(st.Files), st.Files)
	}
	if st.Files[0].Size > int64(next-1<<20) || st.Files[0].Size < cutEnd-2 {
		t.Fatalf("abgeschnittenes Foto: Länge %d statt %d", st.Files[0].Size, len(cut))
	}
	if st.Files[1].Offset != int64(next) || st.Files[1].Size != int64(len(b)) {
		t.Fatalf("zweites Foto: %+v", st.Files[1])
	}

	// 2) Abgeschnittenes Foto, dahinter nur Nullen: wenig lesen.
	m = testutil.NewMemDisk(256 << 20)
	copy(m.Data[1<<20:], cut)
	d := &countDev{MemDisk: m}
	if l, _ := jpegLen(d, 1<<20, 100<<20); l < cutEnd-2 || l > int64(len(cut)) {
		t.Fatalf("vor Nullen: Länge %d statt %d", l, len(cut))
	}
	if d.bytes > 4<<20 {
		t.Fatalf("%d MiB gelesen", d.bytes>>20)
	}

	// 3) Dahinter Zufallsdaten: endet früh, nicht beim zufälligen FFD9.
	r := rand.New(rand.NewSource(7))
	m = testutil.NewMemDisk(4 << 20)
	copy(m.Data, cut)
	r.Read(m.Data[len(cut):])
	if l, _ := jpegLen(m, 0, int64(len(m.Data))); l < int64(len(cut))-2 || l > int64(len(cut))+64<<10 {
		t.Fatalf("vor Zufallsdaten: Länge %d (abgeschnitten bei %d)", l, len(cut))
	}

	// 4) Progressives JPEG bleibt ganz (Marker zwischen den Durchgängen sind erlaubt).
	for _, nx := range []byte{0xC4, 0xDA, 0xDD, 0xFE, 0xE1, 0x00, 0xD3} {
		if !jpegInScan(nx) {
			t.Fatalf("FF%02X fälschlich als Bildende gewertet", nx)
		}
	}
	for _, nx := range []byte{0xD8, 0x01, 0x50, 0xF0} {
		if jpegInScan(nx) {
			t.Fatalf("FF%02X müsste das Bild beenden", nx)
		}
	}
}
