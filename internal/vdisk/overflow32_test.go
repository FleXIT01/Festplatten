package vdisk

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"testing"
)

// Offsets ab 2³¹ werden auf 32 Bit als int negativ, ko+kl kann dort überlaufen.
// Vor der Korrektur ergab das einen Absturz (Slice mit negativem Index).
func TestVHDXParentPathsOverflow(t *testing.T) {
	b := make([]byte, 64)
	binary.LittleEndian.PutUint16(b[18:], 2)
	e := b[20:]
	binary.LittleEndian.PutUint32(e[0:], 0x7FFFFFFF) // ko+kl läuft auf 32 Bit über
	binary.LittleEndian.PutUint16(e[8:], 16)
	binary.LittleEndian.PutUint16(e[10:], 2)
	e = b[32:]
	binary.LittleEndian.PutUint32(e[0:], 0xFFFFFFF0) // auf 32 Bit negativ
	binary.LittleEndian.PutUint32(e[4:], 0xFFFFFFF0)
	binary.LittleEndian.PutUint16(e[8:], 4)
	binary.LittleEndian.PutUint16(e[10:], 4)
	if p := vhdxParentPaths(b); len(p) != 3 || p[0] != "" {
		t.Fatalf("beschädigte Einträge übernommen: %q", p)
	}
}

// Metadaten-Eintrag mit Länge ab 2³¹: auf 32 Bit negativ, vorher Absturz beim Zuschneiden.
func TestVHDXMetadataLengthOverflow(t *testing.T) {
	f, err := os.Open("testdata/small.vhdx.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for off := 0; off+65536 <= len(b); off += 65536 {
		if string(b[off:off+8]) == "metadata" {
			cnt := int(binary.LittleEndian.Uint16(b[off+10:]))
			for i := 0; i < cnt; i++ {
				binary.LittleEndian.PutUint32(b[off+32+32*i+20:], 0xFFFFFFF0)
			}
			found = cnt > 0
			break
		}
	}
	if !found {
		t.Fatal("Metadatenbereich im Testabbild nicht gefunden")
	}
	_, _ = openVHDX("x.vhdx", bytes.NewReader(b), int64(len(b))) // darf nicht abstürzen
}
