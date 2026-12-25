package carve

import (
	"bytes"
	"compress/flate"
	"image"
	"image/jpeg"
	"io"
	"math/rand"
	"testing"
)

type memR []byte

func (m memR) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m)) {
		return 0, nil
	}
	return copy(p, m[off:]), nil
}

func FuzzFormats(f *testing.F) {
	for _, fm := range Formats {
		seed := make([]byte, fm.MagicAt+len(fm.Magic)+32)
		copy(seed[fm.MagicAt:], fm.Magic)
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, fm := range Formats {
			b := make([]byte, len(data)+fm.MagicAt+len(fm.Magic))
			copy(b[fm.MagicAt:], fm.Magic)
			copy(b[fm.MagicAt+len(fm.Magic):], data)
			l, _ := SafeLength(&fm, memR(b), 0, int64(len(b)))
			if l < 0 || l > int64(len(b)) {
				t.Fatalf("%s: Länge %d außerhalb (max %d)", fm.Ext, l, len(b))
			}
		}
	})
}

func FuzzInflater(f *testing.F) {
	for _, src := range []string{"", "fpt", "Straße Straße Straße Übung Übung"} {
		for _, level := range []int{flate.NoCompression, flate.HuffmanOnly, 9} {
			var c bytes.Buffer
			w, _ := flate.NewWriter(&c, level)
			_, _ = w.Write([]byte(src))
			_ = w.Close()
			f.Add(c.Bytes())
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 4096 {
			return // sonst entstehen einige MB Ausgabe je Versuch
		}
		want, err := io.ReadAll(flate.NewReader(bytes.NewReader(b)))
		got, ok := inflateAll(inflaterFor(b))
		if err == nil != ok || ok && !bytes.Equal(got, want) || !bytes.HasPrefix(got, want) && !bytes.HasPrefix(want, got) {
			t.Fatalf("eigener Entpacker: %d Bytes, %v; compress/flate: %d Bytes, %v", len(got), ok, len(want), err)
		}
	})
}

// „heil“ nur, wenn auch der vollständige Dekoder das Foto öffnet.
func FuzzIntactJPEG(f *testing.F) {
	for _, img := range []image.Image{image.NewGray(image.Rect(0, 0, 17, 9)), testPhoto(rand.New(rand.NewSource(1)), 40, 24)} {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, nil); err != nil {
			f.Fatal(err)
		}
		f.Add(b.Bytes())
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if c, err := jpeg.DecodeConfig(bytes.NewReader(b)); err == nil && c.Width*c.Height > 1<<22 {
			return
		}
		if intactJPEG(b) {
			if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
				t.Fatalf("beschädigtes Foto gilt als heil: %v", err)
			}
		}
	})
}
