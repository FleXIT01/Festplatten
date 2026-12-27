package photos

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// mvhd baut den Filmkopf mit dem Erstellzeitpunkt (Sekunden seit 1904), Version 0 oder 1.
func mvhd(version byte, secs uint64) []byte {
	t := be32(uint32(secs))
	if version == 1 {
		t = append(be32(uint32(secs>>32)), t...)
	}
	return mkBox("mvhd", []byte{version, 0, 0, 0}, t, make([]byte, 80))
}

// appleMeta baut die QuickTime-Angaben von Apple mit dem Aufnahmedatum (samt Zeitzone).
func appleMeta(fullbox bool, datum string) []byte {
	key := func(name string) []byte {
		return append(append(be32(uint32(8+len(name))), "mdta"...), name...)
	}
	parts := [][]byte{
		mkBox("hdlr", make([]byte, 8), []byte("mdta"), make([]byte, 14)),
		mkBox("keys", make([]byte, 4), be32(2), key("com.apple.quicktime.make"), key("com.apple.quicktime.creationdate")),
		mkBox("ilst",
			mkBox(string(be32(1)), mkBox("data", be32(1), be32(0), []byte("Apple"))),
			mkBox(string(be32(2)), mkBox("data", be32(1), be32(0), []byte(datum)))),
	}
	if fullbox {
		parts = append([][]byte{make([]byte, 4)}, parts...)
	}
	return mkBox("meta", parts...)
}

// seit1904 sind die Sekunden vom 1. 1. 1904 bis 15. 7. 2021 10:30:00 UTC.
const seit1904 = 1626345000 + 2082844800

func TestShotTimeVideo(t *testing.T) {
	film := func(moov ...[]byte) []byte {
		return bytes.Join([][]byte{mkBox("ftyp", []byte("isom"), be32(0)), mkBox("mdat", make([]byte, 100)), mkBox("moov", moov...)}, nil)
	}
	alt := bytes.Join([][]byte{mkBox("wide"), mkBox("mdat", make([]byte, 100)), mkBox("moov", mvhd(0, seit1904))}, nil)
	for _, c := range []struct {
		name, datei, want string
		inhalt            []byte
	}{
		{"mvhd", "a.mp4", "2021-07-15 10:30:00", film(mvhd(0, seit1904))},
		{"mvhd 64 Bit", "a.mp4", "2021-07-15 10:30:00", film(mvhd(1, seit1904))},
		{"MOV ohne ftyp", "a.mov", "2021-07-15 10:30:00", alt},
		{"mvhd leer", "a.mp4", "", film(mvhd(0, 0))},
		{"ohne mvhd", "a.mp4", "", film()},
		// Apple geht vor, und es zählt die Ortszeit der Aufnahme
		{"Apple", "a.mov", "2019-12-31 23:15:00", film(mvhd(0, seit1904), appleMeta(false, "2019-12-31T23:15:00+0200"))},
		{"Apple in MP4", "a.mp4", "2019-12-31 23:15:00", film(appleMeta(true, "2019-12-31T23:15:00+02:00"), mvhd(0, seit1904))},
		{"Apple unter udta", "a.mp4", "2019-12-31 23:15:00", film(mvhd(0, 0), mkBox("udta", appleMeta(true, "2019-12-31T23:15:00+0200")))},
		{"Apple unlesbar", "a.mov", "2021-07-15 10:30:00", film(mvhd(0, seit1904), appleMeta(false, "gestern"))},
	} {
		got := aufnahme(t, c.datei, c.inhalt)
		if strings.HasPrefix(c.name, "Apple") && c.name != "Apple unlesbar" {
			got = aufnahmeWand(t, c.datei, c.inhalt)
		}
		if got != c.want {
			t.Errorf("%s: %q, erwartet %q", c.name, got, c.want)
		}
		for n := 0; n < len(c.inhalt); n += 5 {
			aufnahme(t, c.datei, c.inhalt[:n])
		}
	}
}

// aufnahmeWand liefert das Datum so, wie es als Ordner verwendet wird (Uhrzeit am Aufnahmeort).
func aufnahmeWand(t *testing.T, name string, inhalt []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, inhalt, 0o644); err != nil {
		t.Fatal(err)
	}
	when, ok := shotTime(p)
	if !ok {
		return ""
	}
	return when.Format("2006-01-02 15:04:05")
}

// exifJPEG ist der Exif-Teil eines JPEG samt „Exif“-Kennung, wie ihn manche Programme ablegen.
func exifJPEG(dt string) []byte { j := jpegWithExif(dt); return j[6 : len(j)-2] }

func rafMit(dt string) []byte {
	jpg := jpegWithExif(dt)
	head := make([]byte, 160)
	copy(head, "FUJIFILMCCD-RAW 0201FF383501")
	copy(head[84:], be32(160))
	copy(head[88:], be32(uint32(len(jpg))))
	return append(head, jpg...)
}

func pngMit(exif []byte) []byte {
	chunk := func(typ string, data []byte) []byte {
		return bytes.Join([][]byte{be32(uint32(len(data))), []byte(typ), data, be32(0)}, nil)
	}
	return bytes.Join([][]byte{[]byte("\x89PNG\r\n\x1a\n"), chunk("IHDR", make([]byte, 13)), chunk("IDAT", make([]byte, 33)),
		chunk("eXIf", exif), chunk("IEND", nil)}, nil)
}

func webpMit(exif []byte) []byte {
	chunk := func(typ string, data []byte) []byte {
		n := len(data)
		b := append([]byte(typ), byte(n), byte(n>>8), byte(n>>16), byte(n>>24))
		return append(append(b, data...), make([]byte, n&1)...) // Stücke beginnen an geraden Stellen
	}
	body := bytes.Join([][]byte{[]byte("WEBP"), chunk("VP8X", make([]byte, 10)), chunk("VP8 ", make([]byte, 31)), chunk("EXIF", exif)}, nil)
	return append(append([]byte("RIFF"), byte(len(body)), byte(len(body)>>8), 0, 0), body...)
}

func TestShotTimeRAFPNGWebP(t *testing.T) {
	const dt, want = "2018:03:04 05:06:07", "2018-03-04 05:06:07"
	for name, inhalt := range map[string][]byte{
		"a.raf":  rafMit(dt),
		"a.png":  pngMit(tiffMit(0x9003, dt)),
		"b.png":  pngMit(exifJPEG(dt)),
		"a.webp": webpMit(tiffMit(0x9003, dt)),
		"b.webp": webpMit(exifJPEG(dt)),
	} {
		if got := aufnahme(t, name, inhalt); got != want {
			t.Errorf("%s: %q", name, got)
		}
		for n := 0; n < len(inhalt); n += 5 {
			aufnahme(t, name, inhalt[:n])
		}
	}
}

// Daten vor 1990 oder mehr als einen Tag in der Zukunft sind Unsinn (leere Kamerauhr, kaputte Datei).
func TestShotTimeUnsinn(t *testing.T) {
	exif := func(tm time.Time) []byte { return jpegWithExif(tm.Format("2006:01:02 15:04:05")) }
	film := func(tm time.Time) []byte {
		return append(mkBox("ftyp", []byte("isom")), mkBox("moov", mvhd(1, uint64(tm.Unix()+2082844800)))...)
	}
	for _, c := range []struct {
		name string
		tm   time.Time
		gut  bool
	}{
		{"1980", time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"1989", time.Date(1989, 6, 1, 0, 0, 0, 0, time.UTC), false},
		{"1990", time.Date(1990, 6, 1, 0, 0, 0, 0, time.UTC), true},
		{"gerade eben", time.Now().Add(-time.Hour), true},
		{"in drei Tagen", time.Now().Add(72 * time.Hour), false},
		{"2090", time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC), false},
	} {
		for datei, inhalt := range map[string][]byte{"a.jpg": exif(c.tm), "a.mp4": film(c.tm)} {
			if got := aufnahme(t, datei, inhalt); (got != "") != c.gut {
				t.Errorf("%s %s: %q", c.name, datei, got)
			}
		}
	}
	// unsinnige Angabe von Apple: dann zählt der Filmkopf
	v := append(mkBox("ftyp", []byte("qt  ")), mkBox("moov", mvhd(0, seit1904), appleMeta(false, "1970-01-01T00:00:00+0000"))...)
	if got := aufnahme(t, "a.mov", v); got != "2021-07-15 10:30:00" {
		t.Errorf("Rückfall auf den Filmkopf: %q", got)
	}
}
