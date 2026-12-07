package datamap

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// Testdaten je Art, jeweils n Bytes.
func sample(kind string, n int) []byte {
	r := rand.New(rand.NewSource(int64(len(kind))))
	switch kind {
	case "zero":
		return make([]byte, n)
	case "ff":
		return bytes.Repeat([]byte{0xFF}, n)
	case "sparse":
		b := make([]byte, n)
		for i := 0; i < n; i += 512 {
			b[i] = byte(i >> 9)
			b[i+1] = 0x55
		}
		return b
	case "text":
		var s strings.Builder
		for s.Len() < n {
			fmt.Fprintf(&s, "Größe %d: Übertragung abgeschlossen, Prüfsumme in Ordnung – nächster Block folgt.\n", r.Intn(1e6))
		}
		return []byte(s.String()[:n])
	case "utf16":
		u := utf16.Encode([]rune(strings.Repeat("C:\\Users\\Anna\\Dokumente\\Rechnung 2024.docx ", n/40)))
		b := make([]byte, 0, n)
		for _, c := range u {
			b = append(b, byte(c), byte(c>>8))
		}
		return b[:n]
	case "random":
		b := make([]byte, n)
		r.Read(b)
		return b
	case "aes":
		blk, _ := aes.NewCipher(make([]byte, 32))
		b := sample("text", n)
		cipher.NewCTR(blk, make([]byte, 16)).XORKeyStream(b, b)
		return b
	case "gzip":
		var buf bytes.Buffer
		w, _ := gzip.NewWriterLevel(&buf, 9)
		for buf.Len() < n+Block {
			w.Write(sample("text", 1<<20))
			fmt.Fprintf(w, "%x", r.Int63())
			// Text allein ist sehr gleichförmig; etwas Programmcode-artiges dazu
			for i := 0; i < 20000; i++ {
				binary.Write(w, binary.LittleEndian, uint32(r.Intn(1<<20)))
			}
			w.Flush()
		}
		return buf.Bytes()[Block : Block+n] // Kopf überspringen
	case "jpeg":
		img := image.NewRGBA(image.Rect(0, 0, 1600, 1600))
		for y := 0; y < 1600; y++ {
			for x := 0; x < 1600; x++ {
				v := uint8(128 + 60*math.Sin(float64(x)/37) + float64(r.Intn(60)))
				img.Set(x, y, color.RGBA{v, uint8(x + y), uint8(x ^ y), 255})
			}
		}
		var buf bytes.Buffer
		jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
		for buf.Len() < n+Block {
			jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
		}
		return buf.Bytes()[Block : Block+n]
	case "wav": // unkomprimierter Ton mit Rauschen: hohe Entropie, aber ungleich verteilt
		b := make([]byte, 0, n)
		for i := 0; len(b) < n; i++ {
			v := int16(8000*math.Sin(float64(i)*0.05) + 3000*math.Sin(float64(i)*0.31) + r.NormFloat64()*300)
			b = append(b, byte(v), byte(v>>8))
		}
		return b[:n]
	case "binary": // Verwaltungsdaten: Datensätze mit Zählern, Zeiten, Namen
		var buf bytes.Buffer
		for buf.Len() < n {
			binary.Write(&buf, binary.LittleEndian, struct {
				ID, Size uint64
				Time     int64
				Flags    uint32
			}{uint64(buf.Len()), uint64(r.Intn(1 << 24)), 1700000000 + int64(r.Intn(1e7)), uint32(r.Intn(16))})
			buf.WriteString("datei")
			buf.Write(make([]byte, 11))
		}
		return buf.Bytes()[:n]
	}
	panic(kind)
}

func TestClassify(t *testing.T) {
	want := map[string]Class{"zero": Zero, "ff": FF, "sparse": Sparse, "text": Text, "utf16": Text, "random": Random,
		"aes": Random, "gzip": Compressed, "jpeg": Compressed, "wav": Binary, "binary": Binary}
	for kind, w := range want {
		got, st := Classify(sample(kind, Block))
		if got != w {
			t.Errorf("%s: %s, erwartet %s (Entropie %.3f, χ² %.0f)", kind, got.Name(), w.Name(), st.Entropy, st.Chi2)
		} else {
			t.Logf("%-7s → %-22s Entropie %.3f  χ² %.0f", kind, got.Name(), st.Entropy, st.Chi2)
		}
	}
	// Text am Dateiende mit Nullen bis zum Blockende bleibt Text
	b := sample("text", Block)
	for i := Block / 3; i < Block; i++ {
		b[i] = 0
	}
	if c, _ := Classify(b); c != Text {
		t.Errorf("Text mit Nullen am Ende: %s", c.Name())
	}
}

// Zufallsdaten dürfen kaum je als „komprimiert“ gelten: 2000 Blöcke, Schwelle 4,6 Streuungen.
func TestRandomFalsePositives(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	b := make([]byte, Block)
	bad := 0
	for i := 0; i < 2000; i++ {
		r.Read(b)
		if c, _ := Classify(b); c != Random {
			bad++
		}
	}
	if bad > 2 {
		t.Fatalf("%d von 2000 Zufallsblöcken falsch eingeordnet", bad)
	}
}

type errAt struct {
	*bytes.Reader
	bad int64
}

func (e errAt) ReadAt(p []byte, off int64) (int, error) {
	if off <= e.bad && e.bad < off+int64(len(p)) {
		return 0, fmt.Errorf("E/A-Fehler")
	}
	return e.Reader.ReadAt(p, off)
}

func TestScan(t *testing.T) {
	// Aufbau: 4 MiB Nullen, 2 MiB Text, 3 MiB Zufall, 1 MiB FF, 2 MiB JPEG, Lesefehler in Block 5 MiB
	layout := []struct {
		kind string
		mib  int
		cl   Class
	}{{"zero", 4, Zero}, {"text", 2, Text}, {"random", 3, Random}, {"ff", 1, FF}, {"jpeg", 2, Compressed}}
	var img []byte
	for _, l := range layout {
		img = append(img, sample(l.kind, l.mib<<20)...)
	}
	bad := int64(5<<20 + 100)
	var regions []Region
	var last int64
	m, err := Scan(errAt{bytes.NewReader(img), bad}, int64(len(img)), Options{Width: 16, Progress: func(d int64) { last = d },
		OnRegion: func(r Region) { regions = append(regions, r) }})
	if err != nil {
		t.Fatal(err)
	}
	if last != int64(len(img)) {
		t.Fatalf("Fortschritt endet bei %d", last)
	}
	wantBytes := map[Class]int64{Zero: 4 << 20, Text: 2<<20 - Block, Unreadable: Block, Random: 3 << 20, FF: 1 << 20, Compressed: 2 << 20}
	for c, w := range wantBytes {
		if m.Bytes[c] != w {
			t.Errorf("%s: %d Bytes, erwartet %d", c.Name(), m.Bytes[c], w)
		}
	}
	wantReg := []Region{{0, 4 << 20, Zero}, {4 << 20, 5 << 20, Text}, {5 << 20, 5<<20 + Block, Unreadable}, {5<<20 + Block, 6 << 20, Text},
		{6 << 20, 9 << 20, Random}, {9 << 20, 10 << 20, FF}, {10 << 20, 12 << 20, Compressed}}
	if fmt.Sprint(regions) != fmt.Sprint(wantReg) {
		t.Fatalf("Bereiche:\n%v\nerwartet\n%v", regions, wantReg)
	}
	if m.Largest[0] != (Region{0, 4 << 20, Zero}) {
		t.Errorf("größter Bereich %v", m.Largest[0])
	}
	// 192 Blöcke, ein Bildpunkt je Block, möglichst quadratisch: 14 breit → 14 Zeilen
	if m.PerPixel != 1 || len(m.Pixels) != 192 || m.Width != 14 || m.Image().Bounds().Dy() != 14 {
		t.Fatalf("Karte %d je Punkt, %d Punkte, %v", m.PerPixel, len(m.Pixels), m.Image().Bounds())
	}
	if m.Pixels[80] != Unreadable || m.Pixels[100] != Random || m.Pixels[191] != Compressed {
		t.Errorf("Bildpunkte %v %v %v", m.Pixels[80], m.Pixels[100], m.Pixels[191])
	}
	var h bytes.Buffer
	if err := m.WriteHTML(&h, "test.img", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"zufällig/verschlüsselt", "data:image/png;base64,", "nicht lesbar", "Größte zusammenhängende"} {
		if !strings.Contains(h.String(), s) {
			t.Errorf("HTML ohne %q", s)
		}
	}

	// Stichprobe: jeder 4. Block, Anteile hochgerechnet, Gesamtsumme stimmt
	m2, _ := Scan(bytes.NewReader(img), int64(len(img)), Options{Step: 4 * Block, MaxPixels: 10})
	if m2.Blocks != 48 || m2.Scanned() != int64(len(img)) || m2.Bytes[Zero] != 4<<20 {
		t.Fatalf("Stichprobe: %d Blöcke, %d Bytes, Nullen %d", m2.Blocks, m2.Scanned(), m2.Bytes[Zero])
	}
	if m2.PerPixel != 5 || len(m2.Pixels) != 10 {
		t.Fatalf("Stichprobe: %d je Punkt, %d Punkte", m2.PerPixel, len(m2.Pixels))
	}
}

// Classify darf bei keiner Eingabe abstürzen und liefert immer eine gültige Art.
func FuzzClassify(f *testing.F) {
	f.Add([]byte{})
	f.Add(sample("text", 4096))
	f.Add(sample("utf16", 1000))
	f.Add([]byte("Grüße\xff\xfe\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if c, st := Classify(b); c >= NumClasses || st.Entropy < 0 || st.Entropy > 8.0001 {
			t.Fatalf("%d %+v", c, st)
		}
	})
}
