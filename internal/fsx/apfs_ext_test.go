package fsx

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

// RFC 3394, Abschnitt 4.1 und 4.6
func TestAESUnwrapRFC3394(t *testing.T) {
	h := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	k, err := aesUnwrap(h("000102030405060708090A0B0C0D0E0F"), h("1FA68B0A8112B447AEF34BD8FB5A7B829D3E862371D2CFE5"))
	if err != nil || !bytes.Equal(k, h("00112233445566778899AABBCCDDEEFF")) {
		t.Fatalf("4.1: %x %v", k, err)
	}
	k, err = aesUnwrap(h("000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F"),
		h("28C9F404C4B810F4CBCCB35CFB87F8263F5786E2D80ED326CBC7F0E71A99F43BFB988B9B7A02DD21"))
	if err != nil || !bytes.Equal(k, h("00112233445566778899AABBCCDDEEFF000102030405060708090A0B0C0D0E0F")) {
		t.Fatalf("4.6: %x %v", k, err)
	}
	if _, err := aesUnwrap(h("000102030405060708090A0B0C0D0E0F"), h("1FA68B0A8112B447AEF34BD8FB5A7B829D3E862371D2CFE6")); err == nil {
		t.Fatal("verfälschte Daten akzeptiert")
	}
}

func TestDERKeyblob(t *testing.T) {
	inner := []byte{0x80, 1, 0, 0x83, 3, 'a', 'b', 'c', 0x84, 2, 0x01, 0x00}
	outer := append([]byte{0x80, 1, 0, 0xA3, byte(len(inner))}, inner...)
	blob := append([]byte{0x30, byte(len(outer))}, outer...)
	kb := keyblob(blob)
	if string(kb[0x83]) != "abc" || derInt(kb[0x84]) != 256 {
		t.Fatalf("%v", kb)
	}
	_ = keyblob([]byte{0x30, 0x85, 1}) // darf nicht abstürzen
}

func TestDecmpfsForks(t *testing.T) {
	a := &APFS{bs: 4096}
	want := []byte(strings.Repeat("Festplatten-Toolkit ", 5000)) // 100 kB → 2 Blöcke
	// zlib-Ressourcenzweig (Typ 4)
	var blocks [][]byte
	for o := 0; o < len(want); o += cmpChunk {
		e := o + cmpChunk
		if e > len(want) {
			e = len(want)
		}
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write(want[o:e])
		w.Close()
		blocks = append(blocks, z.Bytes())
	}
	blocks[1] = append([]byte{0xFF}, want[cmpChunk:]...) // unkomprimiert gespeicherter Block
	var data bytes.Buffer
	binary.Write(&data, binary.LittleEndian, uint32(len(blocks)))
	off := 4 + 8*len(blocks)
	for _, b := range blocks {
		binary.Write(&data, binary.LittleEndian, uint32(off))
		binary.Write(&data, binary.LittleEndian, uint32(len(b)))
		off += len(b)
	}
	for _, b := range blocks {
		data.Write(b)
	}
	fork := make([]byte, 0x100)
	binary.BigEndian.PutUint32(fork, 0x100)
	binary.BigEndian.PutUint32(fork[8:], uint32(4+data.Len()))
	lenField := make([]byte, 4)
	binary.BigEndian.PutUint32(lenField, uint32(data.Len()))
	fork = append(append(fork, lenField...), data.Bytes()...)
	var out bytes.Buffer
	info := &apFile{cmp: &apCmp{typ: 4, fork: fork, forkSize: int64(len(fork))}}
	if err := a.decompress(info, int64(len(want)), &out); err != nil || !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("zlib-Zweig: %v", err)
	}
	// LZVN-Zweig (Typ 8) mit unkomprimiert gespeicherten Blöcken (0x06-Präfix)
	small := want[:1000]
	var lz bytes.Buffer
	binary.Write(&lz, binary.LittleEndian, []uint32{8, 8 + 1001})
	lz.WriteByte(0x06)
	lz.Write(small)
	out.Reset()
	info = &apFile{cmp: &apCmp{typ: 8, fork: lz.Bytes(), forkSize: int64(lz.Len())}}
	if err := a.decompress(info, 1000, &out); err != nil || !bytes.Equal(out.Bytes(), small) {
		t.Fatalf("LZVN-Zweig: %v", err)
	}
	// LZFSE im Attribut (Typ 11) mit Referenzvektor
	comp, err1 := os.ReadFile("../lzfse/testdata/large.txt.lzfse")
	plain, err2 := os.ReadFile("../lzfse/testdata/large.txt")
	if err1 != nil || err2 != nil {
		t.Fatal("Testvektor fehlt")
	}
	out.Reset()
	info = &apFile{cmp: &apCmp{typ: 11, data: comp}}
	if err := a.decompress(info, int64(len(plain)), &out); err != nil || !bytes.Equal(out.Bytes(), plain) {
		t.Fatalf("LZFSE: %v", err)
	}
	// beschädigt: Fehler statt Absturz
	info = &apFile{cmp: &apCmp{typ: 8, fork: []byte{0xFF, 0xFF, 0xFF, 0x7F}, forkSize: 4}}
	if err := a.decompress(info, 5000, &bytes.Buffer{}); err == nil {
		t.Fatal("beschädigte Tabelle akzeptiert")
	}
}
