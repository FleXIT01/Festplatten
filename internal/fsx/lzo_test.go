package fsx

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// lzopBlocks zerlegt eine .lzo-Datei (lzop-Containerformat) in Blöcke.
func lzopBlocks(t *testing.T, b []byte) (out [][2][]byte) {
	if !bytes.HasPrefix(b, []byte("\x89LZO\x00\r\n\x1a\n")) {
		t.Fatal("kein lzop")
	}
	p := 9
	ver := binary.BigEndian.Uint16(b[p:])
	p += 4 // version, lib_version
	if ver >= 0x0940 {
		p += 2
	}
	p += 1 // method
	if ver >= 0x0940 {
		p++
	}
	flags := binary.BigEndian.Uint32(b[p:])
	p += 4
	if flags&0x800 != 0 {
		p += 4
	}
	p += 8 // mode, mtime_low
	if ver >= 0x0940 {
		p += 4
	}
	p += 1 + int(b[p]) + 4 // Name, Kopf-Prüfsumme
	for {
		dl := binary.BigEndian.Uint32(b[p:])
		p += 4
		if dl == 0 {
			return
		}
		sl := binary.BigEndian.Uint32(b[p:])
		p += 4
		if flags&1 != 0 {
			p += 4
		}
		if flags&0x100 != 0 {
			p += 4
		}
		if sl < dl {
			if flags&2 != 0 {
				p += 4
			}
			if flags&0x200 != 0 {
				p += 4
			}
		}
		out = append(out, [2][]byte{b[p : p+int(sl)], make([]byte, dl)})
		p += int(sl)
	}
}

func TestLZO1XAgainstLzop(t *testing.T) {
	want, _ := os.ReadFile("testdata/lzo.txt")
	for _, f := range []string{"testdata/lzo.txt.lzo", "testdata/lzo1.txt.lzo"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var got []byte
		for _, blk := range lzopBlocks(t, b) {
			if len(blk[0]) == len(blk[1]) {
				got = append(got, blk[0]...)
				continue
			}
			d, err := lzo1xDecompress(blk[0], len(blk[1]))
			if err != nil || len(d) != len(blk[1]) {
				t.Fatalf("%s: %v (%d/%d)", f, err, len(d), len(blk[1]))
			}
			got = append(got, d...)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: Inhalt falsch", f)
		}
	}
}

func FuzzLZO(f *testing.F) {
	f.Add([]byte{0x11, 0, 0})
	f.Add([]byte{0x15, 'a', 'b', 'c', 'd', 0x11, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = lzo1xDecompress(b, 8192) })
}
