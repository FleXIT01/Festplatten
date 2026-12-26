// Package repair repariert beschädigte oder abgeschnittene Mediendateien so weit, dass sie
// wieder geöffnet werden können – ohne Fremdbibliotheken. Schwerpunkt: abgeschnittene Aufnahmen
// (häufigster Schaden nach Datenrettung), bei denen nur der Abschluss fehlt.
package repair

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/carve"
	"github.com/flexit01/festplatten/internal/num"
)

// ErrFormat: keine Datei, die sich hier reparieren lässt – beim Durchsuchen eines Ordners kein Fehler.
var ErrFormat = errors.New("Format nicht erkannt oder nicht reparierbar (JPEG, PNG, MP4, ZIP/Office)")

// Result beschreibt das Ergebnis einer Reparatur.
type Result struct {
	Kind     string // jpg, png, mp4 …
	Action   string // was getan wurde
	Repaired bool
	Openable bool // Datei lässt sich (wieder) dekodieren
	InSize   int64
	OutSize  int64
}

// Repair erkennt den Typ von in und schreibt die reparierte Fassung nach out.
func Repair(in, out string) (*Result, error) {
	b, err := os.ReadFile(in)
	if err != nil {
		return nil, err
	}
	r := &Result{InSize: int64(len(b))}
	var fixed []byte
	head := b
	if len(head) > 1<<20 {
		head = head[:1<<20] // Signatur nur im Anfang suchen
	}
	switch {
	case bytes.Index(head, []byte{0xFF, 0xD8, 0xFF}) >= 0:
		r.Kind, fixed = "jpg", repairJPEG(b, r)
	case bytes.Index(head, []byte("\x89PNG\r\n\x1a\n")) >= 0:
		r.Kind, fixed = "png", repairPNG(b, r)
	case len(b) > 8 && bytes.Equal(b[4:8], []byte("ftyp")):
		r.Kind, fixed = "mp4", repairMP4(b, r)
	case len(b) > 30 && bytes.Equal(b[:4], []byte("PK\x03\x04")):
		r.Kind = "zip"
		var err error
		if fixed, err = repairZIP(b, r); err != nil {
			return nil, err
		}
	default:
		return nil, ErrFormat
	}
	if fixed == nil {
		fixed = b
	}
	r.OutSize = int64(len(fixed))
	if err := atomicfile.Write(out, fixed, 0o644); err != nil {
		return nil, err
	}
	if r.Kind == "zip" {
		r.Openable = zipIntact(fixed)
	} else {
		r.Openable = decodable(fixed)
	}
	return r, nil
}

func decodable(b []byte) bool {
	_, _, err := image.Decode(bytes.NewReader(b))
	return err == nil
}

// repairJPEG: Garbage vor SOI entfernen, Daten nach dem letzten gültigen Marker beschneiden und
// EOI anhängen. So öffnet sich auch eine abgeschnittene Aufnahme (mit grauem Rest unten).
func repairJPEG(b []byte, r *Result) []byte {
	if i := bytes.Index(b, []byte{0xFF, 0xD8, 0xFF}); i > 0 {
		b = b[i:]
		r.Action = "Müll vor dem Bildanfang entfernt; "
	}
	if bytes.HasSuffix(b, []byte{0xFF, 0xD9}) && decodable(b) {
		r.Action += "bereits vollständig"
		return b
	}
	// Teilrettung: jeden Abschnitt zwischen Neustartmarken einzeln prüfen, nur beschädigte grau
	// ersetzen; ohne Marken ab der Fehlerstelle grau auffüllen.
	if out, rs, err := carve.ResyncJPEG(b); err == nil {
		r.Repaired = true
		switch {
		case rs.Restart:
			r.Action += fmt.Sprintf("%d von %d Bildabschnitten beschädigt und grau ersetzt, die übrigen unverändert (Neustartmarken)", rs.Bad, rs.Sections)
		case rs.GrayFrom >= 0:
			r.Action += fmt.Sprintf("ab Bildblock %d von %d beschädigt oder abgeschnitten – Rest grau aufgefüllt, davor unverändert", rs.GrayFrom, rs.MCUs)
		default:
			r.Action += "Bilddaten heil, Abschluss ergänzt"
		}
		return out
	}
	// Scandaten: ab SOS (FFDA) bis zum letzten vollständigen MCU – wir schneiden am letzten
	// Byte vor einem abgeschnittenen Restmarker und hängen EOI an.
	end := len(b)
	// Ein evtl. halber Marker am Dateiende (FF ohne Folgebyte) wegschneiden
	for end > 2 && b[end-1] == 0xFF {
		end--
	}
	out := make([]byte, 0, end+2)
	out = append(out, b[:end]...)
	out = append(out, 0xFF, 0xD9)
	r.Repaired = true
	r.Action += "abgeschnittenes JPEG mit Abschlussmarke (EOI) ergänzt"
	return out
}

// repairPNG: gültige Chunks bis zum ersten kaputten CRC behalten und IEND anhängen.
func repairPNG(b []byte, r *Result) []byte {
	const sig = 8
	if i := bytes.Index(b, []byte("\x89PNG\r\n\x1a\n")); i > 0 {
		b = b[i:]
		r.Action = "Müll vor dem Bildanfang entfernt; "
	}
	if len(b) < sig+12 {
		return b
	}
	p := sig
	lastGood := sig
	sawIEND := false
	b = append([]byte(nil), b...)
	flips, crcFix := 0, 0
	for p+8 <= len(b) {
		ln := num.Len(binary.BigEndian.Uint32(b[p:]))
		if ln < 0 || p+12+ln > len(b) {
			break
		}
		typ := string(b[p+4 : p+8])
		crc := binary.BigEndian.Uint32(b[p+8+ln : p+12+ln])
		if crc32.ChecksumIEEE(b[p+4:p+8+ln]) != crc {
			// ein gekipptes Bit? Die Prüfsumme sagt, welches.
			at, crcOnly := fixSingleBit(b[p+4:p+8+ln], crc)
			switch {
			case crcOnly:
				binary.BigEndian.PutUint32(b[p+8+ln:], crc32.ChecksumIEEE(b[p+4:p+8+ln]))
				crcFix++
			case at >= 0:
				flips++
			default:
				goto cut
			}
		}
		p += 12 + ln
		lastGood = p
		if typ == "IEND" {
			sawIEND = true
			break
		}
	}
cut:
	if flips+crcFix > 0 {
		r.Repaired = true
		r.Action += fmt.Sprintf("%d gekippte(s) Bit(s) über die CRC-32 gefunden und zurückgesetzt", flips+crcFix)
		if crcFix > 0 {
			r.Action += fmt.Sprintf(" (davon %d in der Prüfsumme selbst)", crcFix)
		}
		if sawIEND && lastGood == p {
			return b[:lastGood]
		}
		r.Action += "; "
	}
	if sawIEND && lastGood == p {
		r.Action = "bereits vollständig"
		return b[:lastGood]
	}
	out := make([]byte, 0, lastGood+12)
	out = append(out, b[:lastGood]...)
	iend := []byte{0, 0, 0, 0, 'I', 'E', 'N', 'D'}
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], crc32.ChecksumIEEE(iend[4:]))
	out = append(out, iend...)
	out = append(out, crc[:]...)
	r.Repaired = true
	r.Action += "PNG an der letzten heilen Stelle beschnitten und Abschluss (IEND) ergänzt"
	return out
}

// repairMP4: fehlende/abgeschnittene mdat-Größe korrigieren. Ein fehlendes moov-Atom baut RebuildMP4
// mit einer Referenzaufnahme neu auf (fpt repair --ref).
func repairMP4(b []byte, r *Result) []byte {
	// größtes Atom am Ende prüfen: steht dort mdat mit Größe 0 oder über das Dateiende hinaus,
	// auf die tatsächliche Restlänge setzen
	p := int64(0)
	var out = b
	for p+8 <= int64(len(b)) {
		size := int64(binary.BigEndian.Uint32(b[p:]))
		typ := string(b[p+4 : p+8])
		if size == 0 && typ == "mdat" {
			// bis Dateiende
			binary.BigEndian.PutUint32(out[p:], uint32(int64(len(b))-p))
			r.Repaired = true
			r.Action = "mdat-Atom mit offener Länge auf das Dateiende gesetzt"
			break
		}
		if size == 1 { // 64-Bit-Größe
			if p+16 > int64(len(b)) {
				break
			}
			size = int64(binary.BigEndian.Uint64(b[p+8:]))
		}
		if size < 8 || p+size > int64(len(b)) {
			break
		}
		p += size
	}
	switch {
	case hasAtom(out, "moov"):
		if !r.Repaired {
			r.Action = "Struktur vollständig (moov vorhanden) – nichts zu reparieren"
		}
	case r.Repaired:
		r.Action += "; Index (moov) fehlt – mit einer heilen Aufnahme desselben Geräts neu aufbauen (fpt repair DATEI --ref REFERENZ)"
	default:
		r.Action = "moov-Atom fehlt – nur mit einer heilen Referenzaufnahme desselben Geräts rekonstruierbar (fpt repair --ref)"
	}
	return out
}

func hasAtom(b []byte, name string) bool {
	p := int64(0)
	for p+8 <= int64(len(b)) {
		size := int64(binary.BigEndian.Uint32(b[p:]))
		if string(b[p+4:p+8]) == name {
			return true
		}
		if size == 1 && p+16 <= int64(len(b)) {
			size = int64(binary.BigEndian.Uint64(b[p+8:]))
		}
		if size < 8 || p+size > int64(len(b)) {
			return false
		}
		p += size
	}
	return false
}
