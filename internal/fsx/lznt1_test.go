package fsx

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"os"
	"testing"
)

// Echte NTFS-komprimierte Daten: die Kompressionseinheit von Compressed/NIST_logo.jpg aus dem Image
// nps-2009-ntfs1-gen2 (Digital Corpora, gemeinfrei). Der MD5 stammt aus der Musterlösung (DFXML).
func TestLZNT1RealData(t *testing.T) {
	raw, err := os.ReadFile("testdata/lznt1/nist_logo.lznt1")
	if err != nil {
		t.Fatal(err)
	}
	out := lznt1Decompress(raw, 16*512)
	if len(out) < 2205 {
		t.Fatalf("nur %d Byte entpackt", len(out))
	}
	sum := md5.Sum(out[:2205])
	if got := hex.EncodeToString(sum[:]); got != "d651f3132416847bfe874d3d63a4198a" {
		t.Fatalf("MD5 %s – Entpacken falsch", got)
	}
	if !bytes.HasPrefix(out, []byte{0xFF, 0xD8}) {
		t.Fatal("kein JPEG-Anfang")
	}
}

// Handgebaute Blöcke: unkomprimierter Block, Rückverweis, Auffüllen auf 4096 Byte.
func TestLZNT1Vectors(t *testing.T) {
	// komprimierter Block: "abc" als Literale, dann Rückverweis Abstand 3, Länge 6 → "abcabcabc"
	// Position 3: lg=0 → Länge = (tok & 0xFFF)+3, Abstand = (tok>>12)+1 → tok = (2<<12)|3
	data := []byte{0x08, 'a', 'b', 'c', 0x03, 0x20}
	hdr := uint16(0x8000 | (len(data) + 2 - 3))
	in := append([]byte{byte(hdr), byte(hdr >> 8)}, data...)
	out := lznt1Decompress(in, 8192)
	if string(out[:9]) != "abcabcabc" || len(out) != 4096 {
		t.Fatalf("Rückverweis: %q (%d Byte)", out[:12], len(out))
	}
	for _, b := range out[9:] {
		if b != 0 {
			t.Fatal("Rest des Blocks nicht mit Nullen aufgefüllt")
		}
	}
	// unkomprimierter Block (Bit 15 aus), 4096 Byte Nutzdaten
	plain := bytes.Repeat([]byte("x"), 4096)
	h2 := uint16(4096 + 2 - 3)
	in2 := append([]byte{byte(h2), byte(h2 >> 8)}, plain...)
	if out := lznt1Decompress(in2, 4096); !bytes.Equal(out, plain) {
		t.Fatal("unkomprimierter Block falsch")
	}
	// unplausibler Rückverweis (vor den Blockanfang) darf nicht abstürzen
	bad := []byte{0x01, 0xFF, 0xFF}
	hb := uint16(0x8000 | (len(bad) + 2 - 3))
	lznt1Decompress(append([]byte{byte(hb), byte(hb >> 8)}, bad...), 4096)
}

func FuzzLZNT1(f *testing.F) {
	if raw, err := os.ReadFile("testdata/lznt1/nist_logo.lznt1"); err == nil {
		f.Add(raw)
	}
	f.Add([]byte{0x03, 0x80, 0x08, 'a'})
	f.Fuzz(func(t *testing.T, b []byte) {
		if out := lznt1Decompress(b, 65536); len(out) > 65536 {
			t.Fatal("mehr als erlaubt entpackt")
		}
	})
}
