package carve

import (
	"bytes"
	"compress/bzip2"
	"encoding/binary"
	"hash/crc32"
	"io"

	"github.com/flexit01/festplatten/internal/mem"
	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

// Weitere Dateiformate (B4). Wo die exakte Länge nicht aus der Struktur berechenbar ist, wird bis zur
// nächsten bekannten Signatur bzw. bis zu einer typischen Obergrenze gelesen (wie PhotoRec). Zusammen
// mit den Container-Formaten (ZIP → docx/xlsx/…, ISO-BMFF → mp4/mov/heic/…, RIFF, TIFF-RAW, OLE) erkennt
// fpt damit weit über 100 Ausgabetypen.

// le16/le32/le64/be32 Hilfen
func le16(b []byte, o int) int64  { return int64(binary.LittleEndian.Uint16(b[o:])) }
func le32m(b []byte, o int) int64 { return int64(binary.LittleEndian.Uint32(b[o:])) }

// trailerLen: feste Kopf-/Fußstruktur – Länge = bis einschließlich marker + after.
func untilNextHeader(r Reader, off, max int64, selfMagic []byte) int64 {
	// bis zur nächsten Signatur irgendeines bekannten Formats (frühestens off+512), sonst max
	const chunk = 2 << 20
	best := max
	for _, m := range knownMagics {
		if len(m.magic) < 4 {
			continue
		}
	}
	for p := off + 512; p < off+max; p += chunk - 64 {
		b := rd(r, p, chunk)
		if len(b) < 64 {
			break
		}
		for _, m := range knownMagics {
			if len(m.magic) < 4 {
				continue
			}
			if i := bytes.Index(b, m.magic); i >= 0 {
				cand := p + int64(i) - int64(m.at) - off
				if cand > 0 && cand < best {
					best = cand
				}
			}
		}
		if best < max {
			break
		}
	}
	return best
}

type magicRef struct {
	magic []byte
	at    int
}

var knownMagics []magicRef

// rarLen: RAR4/RAR5 bis zum Endblock, sonst bis nächste Signatur.
func rarLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 8)
	if bytes.HasPrefix(h, []byte("Rar!\x1a\x07\x01\x00")) {
		return untilNextHeader(r, off, max, nil), "rar" // RAR5
	}
	if bytes.HasPrefix(h, []byte("Rar!\x1a\x07\x00")) {
		return untilNextHeader(r, off, max, nil), "rar" // RAR4
	}
	return 0, ""
}

// bzip2Len/xzLen/zstdLen/lz4Len: Streamformate ohne Gesamtlänge im Kopf → bis nächste Signatur.
func streamToNext(r Reader, off, max int64, kind string) (int64, string) {
	l := untilNextHeader(r, off, max, nil)
	if l < 16 {
		return 0, ""
	}
	return l, kind
}

// bzip2Len findet das Stream-Ende exakt: bzip2 ist bitorientiert, daher wird auf Bitebene nach dem
// 48-Bit-Endmuster (0x177245385090) gesucht; danach folgen 32 Bit Gesamt-CRC, dann Byte-Auffüllung.
func bzip2Len(r Reader, off, max int64) (int64, string) {
	// Erst den Kopf prüfen, dann erst den (bis zu 2 GiB großen) Bereich lesen: Auf
	// „BZh1“–„BZh9“ folgt laut Format byte-ausgerichtet die Blockkennung
	// 0x314159265359 oder – bei leerem Strom – die Ende-Kennung 0x177245385090.
	// Zufällige „BZh“-Stellen scheiden damit sofort aus (früher: Speicher anlegen
	// und Entpacker starten für jeden Kandidaten).
	h := rd(r, off, 10)
	if len(h) < 10 || h[0] != 'B' || h[1] != 'Z' || h[2] != 'h' || h[3] < '1' || h[3] > '9' {
		return 0, ""
	}
	if m := string(h[4:10]); m != "\x31\x41\x59\x26\x53\x59" && m != "\x17\x72\x45\x38\x50\x90" {
		return 0, ""
	}
	b := rd(r, off, int(min64(max, 2<<30)))
	if len(b) < 14 {
		return 0, ""
	}
	// Dekompression als Plausibilitätsprüfung: ein echter Strom liefert Ausgabe, bevor er auf die
	// nachfolgenden Fremddaten trifft (der Fehler danach wird ignoriert).
	oc := &outCounter{}
	io.Copy(oc, bzip2.NewReader(bytes.NewReader(b)))
	if oc.n == 0 {
		return 0, ""
	}
	const endMagic = 0x177245385090 // „sqrtpi“ – Stream-Ende
	var win uint64
	bits := 0
	// Bitstrom ab Byte 4 (nach „BZhN“)
	for i := 4; i < len(b); i++ {
		for bit := 7; bit >= 0; bit-- {
			win = (win<<1 | uint64(b[i]>>uint(bit)&1)) & ((1 << 48) - 1)
			bits++
			if bits >= 48 && win == endMagic {
				// Ende-Magie endet an Bitposition (i*8 + (7-bit)); danach 32 Bit CRC
				endBit := i*8 + (7 - bit) + 1 + 32
				return int64((endBit + 7) / 8), "bz2"
			}
		}
	}
	return 0, ""
}

type outCounter struct{ n int64 }

func (o *outCounter) Write(p []byte) (int, error) { o.n += int64(len(p)); return len(p), nil }

// xzLen liest den xz-Datenstrom exakt (Stream-Struktur + Footer).
func xzLen(r Reader, off, max int64) (int64, string) {
	// Kopf vorab prüfen: 2 Byte Stream-Flags (erstes 0, oberes Halbbyte des zweiten 0)
	// und deren CRC32 – erst dann den großen Bereich lesen.
	h := rd(r, off, 12)
	if len(h) < 12 || h[6] != 0 || h[7]&0xF0 != 0 || crc32.ChecksumIEEE(h[6:8]) != binary.LittleEndian.Uint32(h[8:12]) {
		return 0, ""
	}
	if n, raw := xz.Measure(r, off, max); n > 0 && unpacks(r, off, n, raw, xz.StreamLen) {
		return n, "xz"
	}
	return 0, ""
}

// unpacks packt kleine Archive zur Kontrolle aus. Bei großen steht die Länge schon durch ihren Aufbau fest, und Auspacken
// bräuchte viel Speicher.
func unpacks(r Reader, off, n, raw int64, check func([]byte) (int, error)) bool {
	if n > 16<<20 || raw > 64<<20 {
		return true
	}
	done, err := mem.Big(n + raw)
	if err != nil {
		return true
	}
	defer done()
	_, err = check(rd(r, off, int(n)))
	return err == nil
}

// zstdLen liest die zstd-Frames exakt (Frame-Struktur).
func zstdLen(r Reader, off, max int64) (int64, string) {
	// Frame_Header_Descriptor: Bit 3 ist reserviert und muss 0 sein.
	if h := rd(r, off, 5); len(h) < 5 || h[4]&0x08 != 0 {
		return 0, ""
	}
	if n, raw := zstd.Measure(r, off, max); n > 0 && unpacks(r, off, n, raw, zstd.StreamLen) {
		return n, "zst"
	}
	return 0, ""
}

func lz4Len(r Reader, off, max int64) (int64, string) { return streamToNext(r, off, max, "lz4") }

// tarLen: 512-Byte-Blöcke, Dateigrößen im Oktalkopf, Ende = zwei Nullblöcke.
func tarLen(r Reader, off, max int64) (int64, string) {
	p := off
	for p < off+max {
		h := rd(r, p, 512)
		if len(h) < 512 {
			break
		}
		if isZeroBlock(h) {
			// zweiter Nullblock?
			h2 := rd(r, p+512, 512)
			end := p + 1024
			if !isZeroBlock(h2) {
				end = p + 512
			}
			if end-off < 1024 {
				return 0, ""
			}
			// tar füllt mit Nullen auf volle 10 KiB auf
			if full := off + (end-off+10239)/10240*10240; full > end && full <= off+max {
				if pad := rd(r, end, int(full-end)); int64(len(pad)) == full-end && allZero(pad) {
					end = full
				}
			}
			return end - off, "tar"
		}
		if string(h[257:262]) != "ustar" {
			if p == off {
				return 0, ""
			}
			break
		}
		sz := octal(h[124:136])
		p += 512 + (sz+511)/512*512
	}
	if p-off >= 1024 {
		return p - off, "tar"
	}
	return 0, ""
}

func isZeroBlock(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return len(b) == 512
}

func octal(b []byte) int64 {
	var v int64
	for _, c := range b {
		if c >= '0' && c <= '7' {
			v = v*8 + int64(c-'0')
		} else if c == ' ' || c == 0 {
			if v != 0 {
				break
			}
		}
	}
	return v
}

// cabLen: Microsoft Cabinet – Gesamtlänge im Kopf.
func cabLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 36)
	if len(h) < 36 || string(h[:4]) != "MSCF" {
		return 0, ""
	}
	l := le32m(h, 8)
	if l < 36 || l > max {
		return 0, ""
	}
	return l, "cab"
}

// psdLen: Photoshop-Datei – Summe der fünf Abschnittslängen.
func psdLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 26)
	if len(h) < 26 || string(h[:4]) != "8BPS" {
		return 0, ""
	}
	p := off + 26
	colorLen := be32(rd(r, p, 4), 0)
	p += 4 + colorLen
	resLen := be32(rd(r, p, 4), 0)
	p += 4 + resLen
	layerLen := be32(rd(r, p, 4), 0)
	p += 4 + layerLen
	// Bildabschnitt: Länge nicht im Kopf → bis nächste Signatur
	if p-off < 26 || p-off > max {
		return 0, ""
	}
	l := untilNextHeader(r, off, max, nil)
	if l < p-off {
		l = p - off
	}
	return l, "psd"
}

func be32(b []byte, o int) int64 {
	if len(b) < o+4 {
		return 0
	}
	return int64(binary.BigEndian.Uint32(b[o:]))
}

// icoLen: Windows-Icon/Cursor – Verzeichnis + größtes Bildende.
func icoLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 6)
	if len(h) < 6 {
		return 0, ""
	}
	n := le16(h, 4)
	if n <= 0 || n > 256 {
		return 0, ""
	}
	ext := "ico"
	if le16(h, 2) == 2 {
		ext = "cur"
	}
	var end int64
	for i := int64(0); i < n; i++ {
		e := rd(r, off+6+i*16, 16)
		if len(e) < 16 {
			return 0, ""
		}
		sz := le32m(e, 8)
		o := le32m(e, 12)
		if o+sz > end {
			end = o + sz
		}
	}
	if end < 6 || end > max {
		return 0, ""
	}
	return end, ext
}

// flvLen: Flash-Video – Tags bis zum Ende.
// flvLen folgt der FLV-Spezifikation (Version 1): Kopf mit Version 1, nur die
// Flags Audio (0x04) und Video (0x01), Datenbeginn immer 9; danach abwechselnd
// PreviousTagSize (muss der Größe des vorigen Tags entsprechen) und Tags vom Typ
// Audio (8), Video (9) oder Skript (18) mit Stream-ID 0. Die Datei endet nach der
// letzten passenden PreviousTagSize. Früher wurde der Datenbeginn ungeprüft
// übernommen – in Zufallsdaten entstanden so „Videos“ von Hunderten MB.
func flvLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 9)
	if len(h) < 9 || string(h[:3]) != "FLV" || h[3] != 1 || h[4]&^0x05 != 0 {
		return 0, ""
	}
	if binary.BigEndian.Uint32(h[5:]) != 9 {
		return 0, ""
	}
	p := off + 9
	prev := int64(0)
	end := int64(0)
	tags := 0
	for p+4 <= off+max {
		ps := rd(r, p, 4)
		if len(ps) < 4 || int64(binary.BigEndian.Uint32(ps)) != prev {
			break
		}
		end = p + 4 // bis hierher ist die Datei stimmig
		t := rd(r, p+4, 11)
		if len(t) < 11 {
			break
		}
		typ := t[0] & 0x1F
		if t[0]&0xC0 != 0 || (typ != 8 && typ != 9 && typ != 18) || t[8]|t[9]|t[10] != 0 {
			break
		}
		ds := int64(t[1])<<16 | int64(t[2])<<8 | int64(t[3])
		if p+4+11+ds+4 > off+max {
			break
		}
		prev = 11 + ds
		p += 4 + prev
		tags++
	}
	if tags == 0 || end-off < 100 {
		return 0, ""
	}
	return end - off, "flv"
}

// aiffLen/caf: AIFF („FORM“ … „AIFF“) – Länge im Kopf.
func aiffLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 12)
	if len(h) < 12 || string(h[:4]) != "FORM" {
		return 0, ""
	}
	form := string(h[8:12])
	if form != "AIFF" && form != "AIFC" {
		return 0, ""
	}
	l := be32(h, 4) + 8
	if l < 12 || l > max {
		return 0, ""
	}
	return l, "aif"
}

// amrLen: Adaptive Multi-Rate (Sprachaufnahmen) – bis nächste Signatur.
func amrLen(r Reader, off, max int64) (int64, string) { return streamToNext(r, off, max, "amr") }

// pcapLen: Netzwerkmitschnitt – bis nächste Signatur (Länge nicht im Kopf).
func pcapLen(r Reader, off, max int64) (int64, string) { return streamToNext(r, off, max, "pcap") }

// elfLen: ELF-Programm/Bibliothek (Linux) – Ende aus Section-Header-Tabelle.
func elfLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 64)
	if len(h) < 64 || h[4] == 0 || h[4] > 2 {
		return 0, ""
	}
	cls := h[4] // 1=32, 2=64
	le := h[5] == 1
	rd32 := func(o int) int64 {
		if le {
			return int64(binary.LittleEndian.Uint32(h[o:]))
		}
		return int64(binary.BigEndian.Uint32(h[o:]))
	}
	rd64 := func(o int) int64 {
		if le {
			return int64(binary.LittleEndian.Uint64(h[o:]))
		}
		return int64(binary.BigEndian.Uint64(h[o:]))
	}
	var shoff, shentsize, shnum int64
	if cls == 2 {
		shoff = rd64(40)
		shentsize = int64(binary.LittleEndian.Uint16(h[58:]))
		shnum = int64(binary.LittleEndian.Uint16(h[60:]))
		if !le {
			shentsize = int64(binary.BigEndian.Uint16(h[58:]))
			shnum = int64(binary.BigEndian.Uint16(h[60:]))
		}
	} else {
		shoff = rd32(32)
		shentsize = int64(binary.LittleEndian.Uint16(h[46:]))
		shnum = int64(binary.LittleEndian.Uint16(h[48:]))
		if !le {
			shentsize = int64(binary.BigEndian.Uint16(h[46:]))
			shnum = int64(binary.BigEndian.Uint16(h[48:]))
		}
	}
	l := shoff + shentsize*shnum
	if l < 64 || l > max {
		return 0, ""
	}
	return l, ""
}

// ttfLen/otf: Schriftarten – Ende aus Tabellenverzeichnis.
func fontLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 12)
	if len(h) < 12 {
		return 0, ""
	}
	n := int64(binary.BigEndian.Uint16(h[4:]))
	if n == 0 || n > 4096 {
		return 0, ""
	}
	var end int64
	for i := int64(0); i < n; i++ {
		e := rd(r, off+12+i*16, 16)
		if len(e) < 16 {
			return 0, ""
		}
		o := be32(e, 8)
		ln := be32(e, 12)
		if o+ln > end {
			end = o + ln
		}
	}
	end = (end + 3) &^ 3
	ext := "ttf"
	if string(h[:4]) == "OTTO" {
		ext = "otf"
	}
	if end < 12 || end > max {
		return 0, ""
	}
	return end, ext
}

// woffLen: Web-Schrift – Gesamtlänge im Kopf.
func woffLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 16)
	if len(h) < 16 {
		return 0, ""
	}
	l := be32(h, 8)
	ext := "woff"
	if string(h[:4]) == "wOF2" {
		ext = "woff2"
	}
	if l < 16 || l > max {
		return 0, ""
	}
	return l, ext
}

// pstLen: Outlook-Datenbank (PST/OST) – Gesamtgröße im Kopf.
func pstLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 184)
	if len(h) < 184 || string(h[:4]) != "!BDN" {
		return 0, ""
	}
	ver := le16(h, 10)
	var l int64
	if ver >= 36 { // Unicode (PST 2003+)
		l = int64(binary.LittleEndian.Uint64(h[184-16:]))
		if l == 0 {
			l = int64(binary.LittleEndian.Uint64(h[168:]))
		}
	} else { // ANSI
		l = le32m(h, 168)
	}
	if l < 512 || l > max {
		return 0, ""
	}
	return l, "pst"
}

// rtfLen: Rich Text – bis zur schließenden Klammer auf Ebene 0.
func rtfLen(r Reader, off, max int64) (int64, string) {
	const chunk = 1 << 20
	depth := 0
	started := false
	var p int64
	for p = off; p < off+max; p += chunk {
		b := rd(r, p, chunk)
		if len(b) == 0 {
			break
		}
		for i, c := range b {
			switch c {
			case '{':
				depth++
				started = true
			case '}':
				depth--
				if started && depth == 0 {
					return p + int64(i) + 1 - off, "rtf"
				}
			}
		}
	}
	return 0, ""
}

// pemLen: Schlüssel/Zertifikat im Textformat – bis „-----END“.
func pemLen(r Reader, off, max int64) (int64, string) {
	b := rd(r, off, int(min64(max, 1<<20)))
	i := bytes.Index(b, []byte("-----END"))
	if i < 0 {
		return 0, ""
	}
	j := bytes.IndexByte(b[i:], '\n')
	if j < 0 {
		return int64(i) + 8, "pem"
	}
	return int64(i + j + 1), "pem"
}

// rafLen: Fujifilm-RAW – bis nächste Signatur.
func rafLen(r Reader, off, max int64) (int64, string) {
	if !bytes.HasPrefix(rd(r, off, 16), []byte("FUJIFILMCCD-RAW")) {
		return 0, ""
	}
	return streamToNext(r, off, max, "raf")
}

// x3fLen: Sigma-RAW.
func x3fLen(r Reader, off, max int64) (int64, string) { return streamToNext(r, off, max, "x3f") }

// midiLen: MIDI-Datei – Kopf „MThd“ und so viele „MTrk“-Blöcke, wie der Kopf angibt.
func midiLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 14)
	if len(h) < 14 || string(h[:4]) != "MThd" || binary.BigEndian.Uint32(h[4:]) != 6 {
		return 0, ""
	}
	ntrk := int(binary.BigEndian.Uint16(h[10:]))
	if binary.BigEndian.Uint16(h[8:]) > 2 || ntrk == 0 {
		return 0, ""
	}
	pos := int64(14)
	for i := 0; i < ntrk; i++ {
		c := rd(r, off+pos, 8)
		if len(c) < 8 || string(c[:4]) != "MTrk" {
			return 0, ""
		}
		pos += 8 + int64(binary.BigEndian.Uint32(c[4:]))
		if pos > max {
			return 0, ""
		}
	}
	return pos, ""
}

// moreFormats wird in init an Formats angehängt.
var moreFormats = []Format{
	{Ext: "rar", Name: "RAR-Archiv", Group: "Archive", Magic: []byte("Rar!\x1a\x07"), Max: 64 << 30, Length: rarLen},
	{Ext: "bz2", Name: "bzip2-Archiv", Group: "Archive", Magic: []byte("BZh"), Max: 16 << 30, Length: bzip2Len},
	{Ext: "xz", Name: "xz-Archiv", Group: "Archive", Magic: []byte{0xFD, '7', 'z', 'X', 'Z', 0x00}, Max: 16 << 30, Length: xzLen},
	{Ext: "zst", Name: "Zstandard-Archiv", Group: "Archive", Magic: []byte{0x28, 0xB5, 0x2F, 0xFD}, Max: 16 << 30, Length: zstdLen},
	{Ext: "lz4", Name: "LZ4-Archiv", Group: "Archive", Magic: []byte{0x04, 0x22, 0x4D, 0x18}, Max: 16 << 30, Length: lz4Len},
	{Ext: "tar", Name: "tar-Archiv", Group: "Archive", Magic: []byte("ustar"), MagicAt: 257, Max: 64 << 30, Length: tarLen},
	{Ext: "cab", Name: "Windows-Cabinet", Group: "Archive", Magic: []byte("MSCF"), Max: 2 << 30, Length: cabLen},
	{Ext: "psd", Name: "Photoshop-Dokument", Group: "Bilder", Magic: []byte("8BPS"), Max: 2 << 30, Length: psdLen},
	{Ext: "ico", Name: "Windows-Icon/Cursor", Group: "Bilder", Magic: []byte{0x00, 0x00, 0x01, 0x00}, Max: 2 << 20, Length: icoLen},
	{Ext: "cur", Name: "Windows-Cursor", Group: "Bilder", Magic: []byte{0x00, 0x00, 0x02, 0x00}, Max: 2 << 20, Length: icoLen},
	{Ext: "jp2", Name: "JPEG 2000", Group: "Bilder", Magic: []byte{0x00, 0x00, 0x00, 0x0C, 'j', 'P', ' ', ' '}, Max: 500 << 20, Length: jp2Len},
	{Ext: "raf", Name: "Fujifilm-RAW", Group: "Bilder", Magic: []byte("FUJIFILMCCD-RAW"), Max: 500 << 20, Length: rafLen},
	{Ext: "x3f", Name: "Sigma-RAW", Group: "Bilder", Magic: []byte("FOVb"), Max: 500 << 20, Length: x3fLen},
	{Ext: "wmv", Name: "ASF/WMV/WMA", Group: "Video", Magic: []byte{0x30, 0x26, 0xB2, 0x75}, Max: 16 << 30, Length: asfLen},
	{Ext: "flv", Name: "Flash-Video", Group: "Video", Magic: []byte("FLV"), Max: 8 << 30, Length: flvLen},
	{Ext: "ts", Name: "MPEG-Transportstrom (TS)", Group: "Video", Magic: []byte{0x47, 0x40}, Max: 64 << 30, Length: tsLen},
	{Ext: "mts", Name: "Camcorder-Video (AVCHD, MTS/M2TS)", Group: "Video", Magic: []byte{0x47, 0x40}, MagicAt: 4, Max: 64 << 30, Length: mtsLen},
	{Ext: "mpg", Name: "MPEG-Video (MPG, DVD-VOB)", Group: "Video", Magic: []byte{0, 0, 1, 0xBA}, Max: 64 << 30, Length: mpegPSLen},
	{Ext: "aif", Name: "AIFF-Audio", Group: "Audio", Magic: []byte("FORM"), Max: 2 << 30, Length: aiffLen},
	{Ext: "djvu", Name: "DjVu-Dokument", Group: "Dokumente", Magic: []byte("AT&TFORM"), Max: 2 << 30, Length: djvuLen},
	{Ext: "dcm", Name: "DICOM (Röntgenbilder)", Group: "Bilder", Magic: []byte("DICM"), MagicAt: 128, Max: 4 << 30, Length: dicomLen},
	{Ext: "mp3", Name: "MP3", Group: "Audio", Magic: []byte{0xFF, 0xFB}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp3", Name: "MP3", Group: "Audio", Magic: []byte{0xFF, 0xFA}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp3", Name: "MP3", Group: "Audio", Magic: []byte{0xFF, 0xF3}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp3", Name: "MP3", Group: "Audio", Magic: []byte{0xFF, 0xF2}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp3", Name: "MP3", Group: "Audio", Magic: []byte{0xFF, 0xE3}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp3", Name: "MP3", Group: "Audio", Magic: []byte{0xFF, 0xE2}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp2", Name: "MP2", Group: "Audio", Magic: []byte{0xFF, 0xFD}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp2", Name: "MP2", Group: "Audio", Magic: []byte{0xFF, 0xFC}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp2", Name: "MP2", Group: "Audio", Magic: []byte{0xFF, 0xF5}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "mp2", Name: "MP2", Group: "Audio", Magic: []byte{0xFF, 0xF4}, Max: 500 << 20, Length: bare(mpegFrame)},
	{Ext: "aac", Name: "AAC (ADTS)", Group: "Audio", Magic: []byte{0xFF, 0xF1}, Max: 500 << 20, Length: bare(adtsFrame)},
	{Ext: "aac", Name: "AAC (ADTS)", Group: "Audio", Magic: []byte{0xFF, 0xF9}, Max: 500 << 20, Length: bare(adtsFrame)},
	{Ext: "ac3", Name: "Dolby Digital (AC-3, E-AC-3)", Group: "Audio", Magic: []byte{0x0B, 0x77}, Max: 2 << 30, Length: bare(ac3Frame)},
	{Ext: "wv", Name: "WavPack", Group: "Audio", Magic: []byte("wvpk"), Max: 2 << 30, Length: wavpackLen},
	{Ext: "tta", Name: "True Audio (TTA)", Group: "Audio", Magic: []byte("TTA1"), Max: 2 << 30, Length: ttaLen},
	{Ext: "ape", Name: "Monkey's Audio (APE)", Group: "Audio", Magic: []byte("MAC "), Max: 2 << 30, Length: apeLen},
	{Ext: "mpc", Name: "Musepack", Group: "Audio", Magic: []byte("MPCK"), Max: 1 << 30, Length: mpcLen},
	{Ext: "au", Name: "Sun/NeXT-Audio (AU)", Group: "Audio", Magic: []byte(".snd"), Max: 4 << 30, Length: auLen},
	{Ext: "caf", Name: "Apple-Audio (CAF)", Group: "Audio", Magic: []byte("caff\x00\x01"), Max: 16 << 30, Length: cafLen},
	{Ext: "dsf", Name: "DSD-Musik (DSF)", Group: "Audio", Magic: []byte("DSD "), Max: 16 << 30, Length: dsfLen},
	{Ext: "dff", Name: "DSD-Musik (DFF)", Group: "Audio", Magic: []byte("FRM8"), Max: 16 << 30, Length: dffLen},
	{Ext: "wav", Name: "WAV (RF64)", Group: "Audio", Magic: []byte("RF64"), Max: 64 << 30, Length: rf64Len},
	{Ext: "html", Name: "Webseite (HTML)", Group: "Dokumente", Magic: []byte("<!DOCTYPE html"), Max: 64 << 20, Length: htmlLen},
	{Ext: "html", Name: "Webseite (HTML)", Group: "Dokumente", Magic: []byte("<!doctype html"), Max: 64 << 20, Length: htmlLen},
	{Ext: "html", Name: "Webseite (HTML)", Group: "Dokumente", Magic: []byte("<!DOCTYPE HTML"), Max: 64 << 20, Length: htmlLen},
	{Ext: "html", Name: "Webseite (HTML)", Group: "Dokumente", Magic: []byte("<html"), Max: 64 << 20, Length: htmlLen},
	{Ext: "html", Name: "Webseite (HTML)", Group: "Dokumente", Magic: []byte("<HTML"), Max: 64 << 20, Length: htmlLen},
	{Ext: "svg", Name: "Vektorgrafik, GPS-Spur (SVG, GPX, KML)", Group: "Dokumente", Magic: []byte("<?xml "), Max: 256 << 20, Length: xmlLen},
	{Ext: "svg", Name: "Vektorgrafik, GPS-Spur (SVG, GPX, KML)", Group: "Dokumente", Magic: []byte("<svg "), Max: 256 << 20, Length: xmlLen},
	{Ext: "eml", Name: "E-Mail", Group: "Dokumente", Magic: []byte("Return-Path: "), Max: 256 << 20, Length: emlLen},
	{Ext: "eml", Name: "E-Mail", Group: "Dokumente", Magic: []byte("Received: "), Max: 256 << 20, Length: emlLen},
	{Ext: "eml", Name: "E-Mail", Group: "Dokumente", Magic: []byte("Delivered-To: "), Max: 256 << 20, Length: emlLen},
	{Ext: "eml", Name: "E-Mail", Group: "Dokumente", Magic: []byte("From: "), Max: 256 << 20, Length: emlLen},
	{Ext: "eml", Name: "E-Mail", Group: "Dokumente", Magic: []byte("Message-ID: "), Max: 256 << 20, Length: emlLen},
	{Ext: "eml", Name: "E-Mail", Group: "Dokumente", Magic: []byte("MIME-Version: "), Max: 256 << 20, Length: emlLen},
	{Ext: "eml", Name: "E-Mail", Group: "Dokumente", Magic: []byte("X-Mozilla-Status: "), Max: 256 << 20, Length: emlLen},
	{Ext: "vcf", Name: "Kontakte (vCard)", Group: "Dokumente", Magic: []byte("BEGIN:VCARD"), Max: 64 << 20, Length: cardLen("VCARD")},
	{Ext: "ics", Name: "Kalender (iCalendar)", Group: "Dokumente", Magic: []byte("BEGIN:VCALENDAR"), Max: 64 << 20, Length: cardLen("VCALENDAR")},
	{Ext: "mid", Name: "MIDI-Musik", Group: "Audio", Magic: []byte("MThd\x00\x00\x00\x06"), Max: 64 << 20, Length: midiLen},
	{Ext: "amr", Name: "AMR-Sprachaufnahme", Group: "Audio", Magic: []byte("#!AMR"), Max: 200 << 20, Length: amrLen},
	{Ext: "pcap", Name: "Netzwerkmitschnitt (pcap)", Group: "Daten", Magic: []byte{0xD4, 0xC3, 0xB2, 0xA1}, Max: 8 << 30, Length: pcapLen},
	{Ext: "pcapng", Name: "Netzwerkmitschnitt (pcapng)", Group: "Daten", Magic: []byte{0x0A, 0x0D, 0x0D, 0x0A}, Max: 8 << 30, Length: func(r Reader, o, m int64) (int64, string) { return streamToNext(r, o, m, "pcapng") }},
	{Ext: "pst", Name: "Outlook-Datenbank (PST/OST)", Group: "Daten", Magic: []byte("!BDN"), Max: 100 << 30, Length: pstLen},
	{Ext: "rtf", Name: "Rich-Text-Dokument", Group: "Dokumente", Magic: []byte("{\\rtf"), Max: 200 << 20, Length: rtfLen},
	{Ext: "pem", Name: "Schlüssel/Zertifikat (PEM)", Group: "Daten", Magic: []byte("-----BEGIN "), Max: 1 << 20, Length: pemLen},
	{Ext: "elf", Name: "Linux-Programm (ELF)", Group: "Programme", Magic: []byte("\x7FELF"), Max: 2 << 30, Length: elfLen},
	{Ext: "ttf", Name: "TrueType-Schrift", Group: "Schriften", Magic: []byte{0x00, 0x01, 0x00, 0x00, 0x00}, Max: 64 << 20, Length: fontLen},
	{Ext: "otf", Name: "OpenType-Schrift", Group: "Schriften", Magic: []byte("OTTO"), Max: 64 << 20, Length: fontLen},
	{Ext: "woff", Name: "Web-Schrift (WOFF)", Group: "Schriften", Magic: []byte("wOFF"), Max: 64 << 20, Length: woffLen},
	{Ext: "woff2", Name: "Web-Schrift (WOFF2)", Group: "Schriften", Magic: []byte("wOF2"), Max: 64 << 20, Length: woffLen},
}

func init() {
	Formats = append(Formats, moreFormats...)
	for i := range Formats {
		knownMagics = append(knownMagics, magicRef{Formats[i].Magic, Formats[i].MagicAt})
	}
}
