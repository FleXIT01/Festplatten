package photos

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// box baut eine Box wie in HEIC, CR3, MP4 und MOV: Länge, Art, Inhalt.
func mkBox(typ string, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	return append(append(be32(uint32(8+len(b))), typ...), b...)
}

func be16(v uint16) []byte { return []byte{byte(v >> 8), byte(v)} }
func be32(v uint32) []byte { return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }

// tiffMit baut eine TIFF-Struktur mit genau einer Datumsangabe.
func tiffMit(tag uint16, dt string) []byte {
	var t bytes.Buffer
	t.WriteString("II")
	for _, v := range []interface{}{uint16(42), uint32(8), uint16(1), tag, uint16(2), uint32(20), uint32(26), uint32(0)} {
		binary.Write(&t, binary.LittleEndian, v)
	}
	val := make([]byte, 20)
	copy(val, dt)
	t.Write(val)
	return t.Bytes()
}

// heicMit baut ein kleines HEIC: meta nennt den Exif-Eintrag und wo er in der Datei liegt.
func heicMit(dt string) []byte {
	item := append(append(be32(6), "Exif\x00\x00"...), tiffMit(0x9003, dt)...)
	ftyp := mkBox("ftyp", []byte("heic"), be32(0), []byte("mif1heic"))
	meta := func(pos uint32) []byte {
		infe := func(id uint16, typ string) []byte {
			return mkBox("infe", []byte{2, 0, 0, 0}, be16(id), be16(0), []byte(typ), []byte{0})
		}
		iinf := mkBox("iinf", []byte{0, 0, 0, 0}, be16(2), infe(1, "hvc1"), infe(2, "Exif"))
		// iloc Version 0: Position und Länge je 4 Bytes, keine Basis
		iloc := mkBox("iloc", []byte{0, 0, 0, 0, 0x44, 0x00}, be16(2),
			be16(1), be16(0), be16(1), be32(0), be32(1),
			be16(2), be16(0), be16(1), be32(pos), be32(uint32(len(item))))
		return mkBox("meta", []byte{0, 0, 0, 0}, iinf, iloc)
	}
	pos := uint32(len(ftyp) + len(meta(0)) + 8)
	return bytes.Join([][]byte{ftyp, meta(pos), mkBox("mdat", item)}, nil)
}

// cr3Mit baut ein kleines Canon-CR3: moov → Canon-uuid → CMT1 (Datum der Datei) und CMT2 (Aufnahme).
func cr3Mit(datei, aufnahme string) []byte {
	uuid := []byte{0x85, 0xc0, 0xb6, 0x87, 0x82, 0x0f, 0x11, 0xe0, 0x81, 0x11, 0xf4, 0xce, 0x46, 0x2b, 0x6a, 0x48}
	parts := [][]byte{uuid, mkBox("CMT1", tiffMit(0x0132, datei))}
	if aufnahme != "" {
		parts = append(parts, mkBox("CMT2", tiffMit(0x9003, aufnahme)))
	}
	return append(mkBox("ftyp", []byte("crx "), be32(1), []byte("crx isom")), mkBox("moov", mkBox("uuid", parts...))...)
}

// aufnahme liest das Datum aus einer Datei mit diesem Inhalt ("" = keines).
func aufnahme(t *testing.T, name string, inhalt []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, inhalt, 0o644); err != nil {
		t.Fatal(err)
	}
	when, ok := shotTime(p)
	if !ok {
		return ""
	}
	return when.UTC().Format("2006-01-02 15:04:05")
}

func TestShotTimeHEIC(t *testing.T) {
	heic := heicMit("2022:08:09 10:11:12")
	if got := aufnahme(t, "a.heic", heic); got != "2022-08-09 10:11:12" {
		t.Fatalf("HEIC: %q", got)
	}
	// abgeschnitten (nach einer Rettung möglich): kein Datum, kein Absturz
	for n := 0; n < len(heic); n += 7 {
		aufnahme(t, "a.heic", heic[:n])
	}
}

func TestShotTimeCR3(t *testing.T) {
	cr3 := cr3Mit("2020:01:01 00:00:00", "2019:05:06 07:08:09")
	if got := aufnahme(t, "a.cr3", cr3); got != "2019-05-06 07:08:09" {
		t.Fatalf("CR3, Aufnahmedatum: %q", got)
	}
	if got := aufnahme(t, "a.cr3", cr3Mit("2020:01:02 03:04:05", "")); got != "2020-01-02 03:04:05" {
		t.Fatalf("CR3 nur mit CMT1: %q", got)
	}
	for n := 0; n < len(cr3); n += 7 {
		aufnahme(t, "a.cr3", cr3[:n])
	}
}
