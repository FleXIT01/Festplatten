package vdisk

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"hash/adler32"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// ex01Writer erzeugt Ex01-Segmente nach der EWF2-Formatbeschreibung (libewf):
// Abschnittsdaten, dahinter 64-Byte-Deskriptor mit Verweis auf den vorigen.
type ex01Writer struct {
	buf      bytes.Buffer
	prevDesc int64
}

func (w *ex01Writer) section(typ uint32, data []byte) {
	for len(data)%16 != 0 {
		data = append(data, 0)
	}
	w.buf.Write(data)
	d := make([]byte, 64)
	binary.LittleEndian.PutUint32(d, typ)
	binary.LittleEndian.PutUint64(d[8:], uint64(w.prevDesc))
	binary.LittleEndian.PutUint64(d[16:], uint64(len(data)))
	binary.LittleEndian.PutUint32(d[24:], 64)
	binary.LittleEndian.PutUint32(d[60:], adler32.Checksum(d[:60]))
	w.prevDesc = int64(w.buf.Len())
	w.buf.Write(d)
}

func ex01Meta(lines ...string) []byte {
	s := ""
	for _, l := range lines {
		s += l + "\n"
	}
	u := utf16.Encode([]rune(s))
	b := []byte{0xFF, 0xFE}
	for _, x := range u {
		b = append(b, byte(x), byte(x>>8))
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(b)
	zw.Close()
	return z.Bytes()
}

func writeEx01(t *testing.T, dir string, media []byte, spc int) string {
	const bps = 512
	cs := spc * bps
	nchunks := len(media) / cs
	header := func(seg int) []byte {
		h := make([]byte, 32)
		copy(h, ewf2Sig)
		h[8], h[9] = 2, 1
		binary.LittleEndian.PutUint16(h[10:], 1) // zlib
		binary.LittleEndian.PutUint32(h[12:], uint32(seg))
		return h
	}
	half := nchunks / 2
	for seg, rng := range [][2]int{{0, half}, {half, nchunks}} {
		w := &ex01Writer{}
		w.buf.Write(header(seg + 1))
		w.section(ewf2DeviceInfo, ex01Meta("1", "main", "sn\tmd\tts\tbp", "SN123\tTestplatte\t"+itoa(len(media)/bps)+"\t512", ""))
		w.section(ewf2CaseData, ex01Meta("1", "main", "nm\tsb\tcp\ttb", "Fall\t"+itoa(spc)+"\t1\t"+itoa(nchunks), ""))
		// Sektordaten: Chunks in drei Varianten
		var data bytes.Buffer
		dataStart := int64(w.buf.Len())
		type ent struct {
			off   uint64
			size  uint32
			flags uint32
		}
		var ents []ent
		for c := rng[0]; c < rng[1]; c++ {
			chunk := media[c*cs : (c+1)*cs]
			allSame := bytes.Equal(chunk, bytes.Repeat(chunk[:8], cs/8))
			switch {
			case allSame:
				ents = append(ents, ent{binary.LittleEndian.Uint64(chunk), 0, ewf2Compressed | ewf2Pattern})
			case c%3 == 1: // unkomprimiert mit Adler-32
				off := dataStart + int64(data.Len())
				data.Write(chunk)
				var ck [4]byte
				binary.LittleEndian.PutUint32(ck[:], adler32.Checksum(chunk))
				data.Write(ck[:])
				ents = append(ents, ent{uint64(off), uint32(cs + 4), ewf2HasChecksum})
			default:
				var z bytes.Buffer
				zw := zlib.NewWriter(&z)
				zw.Write(chunk)
				zw.Close()
				off := dataStart + int64(data.Len())
				data.Write(z.Bytes())
				ents = append(ents, ent{uint64(off), uint32(z.Len()), ewf2Compressed})
			}
			for data.Len()%16 != 0 {
				data.WriteByte(0)
			}
		}
		w.section(0x03, data.Bytes())
		tab := make([]byte, 32)
		binary.LittleEndian.PutUint64(tab, uint64(rng[0]))
		binary.LittleEndian.PutUint32(tab[8:], uint32(len(ents)))
		binary.LittleEndian.PutUint32(tab[16:], adler32.Checksum(tab[:16]))
		var es []byte
		for _, e := range ents {
			b := make([]byte, 16)
			binary.LittleEndian.PutUint64(b, e.off)
			binary.LittleEndian.PutUint32(b[8:], e.size)
			binary.LittleEndian.PutUint32(b[12:], e.flags)
			es = append(es, b...)
		}
		tab = append(tab, es...)
		ft := make([]byte, 16)
		binary.LittleEndian.PutUint32(ft, adler32.Checksum(es))
		w.section(ewf2SectorTable, append(tab, ft...))
		if seg == 0 {
			w.section(ewf2Next, nil)
		} else {
			w.section(ewf2Done, nil)
		}
		name := filepath.Join(dir, "beweis.Ex0"+itoa(seg+1))
		os.WriteFile(name, w.buf.Bytes(), 0o644)
	}
	return filepath.Join(dir, "beweis.Ex01")
}

func itoa(n int) string { return string(appendInt(nil, n)) }
func appendInt(b []byte, n int) []byte {
	if n >= 10 {
		b = appendInt(b, n/10)
	}
	return append(b, byte('0'+n%10))
}

func TestEx01(t *testing.T) {
	media := make([]byte, 64*32768) // 64 Chunks à 32 KiB
	rand.Read(media[:20*32768])
	copy(media[30*32768:], bytes.Repeat([]byte("fpt-Ex01 Testdaten "), 40000))
	for i := 50 * 32768; i < 52*32768; i++ { // Füllmuster-Chunks
		media[i] = 0xAB
	}
	dir := t.TempDir()
	first := writeEx01(t, dir, media, 64)
	d, ok, err := Open(first)
	if err != nil || !ok {
		t.Fatalf("Ex01: %v", err)
	}
	if d.Size() != int64(len(media)) || d.SectorSize() != 512 {
		t.Fatalf("Größe %d / Sektor %d", d.Size(), d.SectorSize())
	}
	got, _ := hashDev(t, d)
	if got != sha256.Sum256(media) {
		t.Fatal("Ex01-Inhalt weicht ab")
	}
	if !bytes.Contains([]byte(d.(*Device).Info), []byte("Testplatte")) {
		t.Fatalf("Info: %s", d.(*Device).Info)
	}
	d.Close() // Windows: geöffnete Dateien lassen sich nicht löschen
	// fehlendes zweites Segment und beschädigter Deskriptor
	if err := os.Remove(filepath.Join(dir, "beweis.Ex02")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(first); err == nil {
		t.Fatal("fehlendes Segment nicht bemerkt")
	}
	writeEx01(t, dir, media, 64)
	b, _ := os.ReadFile(first)
	b[len(b)-10] ^= 0xFF
	os.WriteFile(first, b, 0o644)
	if _, _, err := Open(first); err == nil {
		t.Fatal("beschädigter Deskriptor nicht bemerkt")
	}
}

// Erzeugt testdata/small.Ex01.gz für den Fuzzer: FPT_WRITE_EX01=1 go test -run WriteEx01Fixture
func TestWriteEx01Fixture(t *testing.T) {
	if os.Getenv("FPT_WRITE_EX01") == "" {
		t.Skip()
	}
	media := bytes.Repeat([]byte("fpt"), 8*32768/3+1)[:8*32768]
	dir := t.TempDir()
	writeEx01(t, dir, media, 64)
	b, _ := os.ReadFile(filepath.Join(dir, "beweis.Ex01")) // erstes Segment endet mit 'next' – für den Fuzzer genügt es
	var z bytes.Buffer
	gw := gzip.NewWriter(&z)
	gw.Write(b)
	gw.Close()
	os.WriteFile("testdata/small.Ex01.gz", z.Bytes(), 0o644)
}
