package photos

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// jpegWithExif baut ein winziges JPEG mit APP1-Exif und DateTimeOriginal.
func jpegWithExif(dt string) []byte {
	// TIFF (little endian), IFD0 mit einem Eintrag: Exif-Sub-IFD-Zeiger (0x8769)
	var t bytes.Buffer
	t.WriteString("II")
	binary.Write(&t, binary.LittleEndian, uint16(42))
	binary.Write(&t, binary.LittleEndian, uint32(8)) // IFD0 bei 8
	// IFD0: 1 Eintrag
	binary.Write(&t, binary.LittleEndian, uint16(1))
	binary.Write(&t, binary.LittleEndian, uint16(0x8769)) // ExifIFDPointer
	binary.Write(&t, binary.LittleEndian, uint16(4))      // LONG
	binary.Write(&t, binary.LittleEndian, uint32(1))
	// Sub-IFD-Offset berechnen: nach IFD0 (2+12+4=18) → bei 8+18=26
	subOff := uint32(26)
	binary.Write(&t, binary.LittleEndian, subOff)
	binary.Write(&t, binary.LittleEndian, uint32(0)) // kein next
	// Sub-IFD: 1 Eintrag DateTimeOriginal (0x9003), ASCII, 20 Zeichen, Wert dahinter
	binary.Write(&t, binary.LittleEndian, uint16(1))
	binary.Write(&t, binary.LittleEndian, uint16(0x9003))
	binary.Write(&t, binary.LittleEndian, uint16(2)) // ASCII
	binary.Write(&t, binary.LittleEndian, uint32(20))
	valOff := subOff + 2 + 12 + 4 // nach Sub-IFD + next
	binary.Write(&t, binary.LittleEndian, valOff)
	binary.Write(&t, binary.LittleEndian, uint32(0)) // next
	val := make([]byte, 20)
	copy(val, dt)
	t.Write(val)

	var j bytes.Buffer
	j.Write([]byte{0xFF, 0xD8})
	app1 := append([]byte("Exif\x00\x00"), t.Bytes()...)
	j.Write([]byte{0xFF, 0xE1})
	binary.Write(&j, binary.BigEndian, uint16(len(app1)+2))
	j.Write(app1)
	j.Write([]byte{0xFF, 0xD9})
	return j.Bytes()
}

func TestExifSortAndDedup(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	foto := jpegWithExif("2021:07:15 10:30:00")
	os.WriteFile(filepath.Join(src, "a.jpg"), foto, 0o644)
	os.WriteFile(filepath.Join(src, "b.jpg"), foto, 0o644) // Duplikat
	os.WriteFile(filepath.Join(src, "c.jpg"), jpegWithExif("2019:01:02 08:00:00"), 0o644)
	os.WriteFile(filepath.Join(src, "notiz.txt"), []byte("x"), 0o644)

	r, err := SortByDate(src, dst, false, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Moved != 2 || r.Skipped != 1 {
		t.Fatalf("erwartet 2 verschoben, 1 Duplikat: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dst, "2021", "07", "a.jpg")); err != nil {
		t.Fatalf("2021/07 fehlt: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "2019", "01")); err != nil {
		t.Fatalf("2019/01 fehlt: %v", err)
	}
}

func TestShotTime(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.jpg")
	os.WriteFile(p, jpegWithExif("2022:12:24 18:00:00"), 0o644)
	when, ok := shotTime(p)
	if !ok || when.Year() != 2022 || when.Month() != time.December || when.Day() != 24 {
		t.Fatalf("EXIF-Datum falsch: %v %v", when, ok)
	}
}

func TestFindDuplicates(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "1.bin"), bytes.Repeat([]byte("A"), 1000), 0o644)
	os.WriteFile(filepath.Join(dir, "2.bin"), bytes.Repeat([]byte("A"), 1000), 0o644)
	os.WriteFile(filepath.Join(dir, "3.bin"), bytes.Repeat([]byte("B"), 1000), 0o644)
	g, err := FindDuplicates(dir, nil, nil)
	if err != nil || len(g) != 1 || len(g[0].Files) != 2 {
		t.Fatalf("Duplikate: %v %+v", err, g)
	}
}
