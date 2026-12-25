package repair

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"strings"

	"github.com/flexit01/festplatten/internal/num"
)

// Teilrettung beschädigter ZIP-Archive (auch docx, xlsx, pptx, odt, jar, apk, epub).
//
// Jeder Eintrag trägt eine CRC-32 seines Inhalts. Einträge, deren Prüfsumme stimmt, sind
// nachweislich heil und werden unverändert (gepackt wie im Original) in ein neues Archiv
// übernommen. Ungepackte Einträge mit genau einem gekippten Bit werden über die Prüfsumme
// korrigiert. Ist das zentrale Verzeichnis selbst zerstört, werden die Einträge über ihre lokalen
// Köpfe gefunden.

type zipItem struct {
	hdr zip.FileHeader
	raw []byte // gepackte Daten wie im Archiv
}

var le = binary.LittleEndian

// zipVerify entpackt raw und prüft Größe und CRC-32.
func zipVerify(method uint16, raw []byte, crc uint32, usize uint64) bool {
	var rd io.Reader
	switch method {
	case zip.Store:
		rd = bytes.NewReader(raw)
	case zip.Deflate:
		f := flate.NewReader(bytes.NewReader(raw))
		defer f.Close()
		rd = f
	default:
		return false
	}
	h := crc32.NewIEEE()
	n, err := io.Copy(h, rd)
	return err == nil && uint64(n) == usize && h.Sum32() == crc
}

// zipFromCD liest die Einträge über das zentrale Verzeichnis.
func zipFromCD(b []byte) ([]*zipItem, int, bool) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, 0, false
	}
	var items []*zipItem
	for _, f := range zr.File {
		r, err := f.OpenRaw()
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(r)
		if err != nil || uint64(len(raw)) != f.CompressedSize64 {
			continue
		}
		items = append(items, &zipItem{hdr: f.FileHeader, raw: raw})
	}
	return items, len(zr.File), true
}

// zipFromLocal sucht die Einträge über ihre lokalen Köpfe (zentrales Verzeichnis zerstört).
func zipFromLocal(b []byte) []*zipItem {
	var items []*zipItem
	for p := 0; p+30 <= len(b); {
		k := bytes.Index(b[p:], []byte("PK\x03\x04"))
		if k < 0 {
			break
		}
		p += k
		h := b[p:]
		flags, method := le.Uint16(h[6:]), le.Uint16(h[8:])
		crc, csize, usize := le.Uint32(h[14:]), num.Len(le.Uint32(h[18:])), uint64(le.Uint32(h[22:]))
		nl, el := int(le.Uint16(h[26:])), int(le.Uint16(h[28:]))
		data := p + 30 + nl + el
		if data > len(b) || nl == 0 {
			p += 4
			continue
		}
		name := string(b[p+30 : p+30+nl])
		if flags&8 != 0 {
			// Größen stehen in der Datenbeschreibung dahinter: die passende suchen
			csize = -1
			for q := data; q+16 <= len(b); {
				j := bytes.Index(b[q:], []byte("PK\x07\x08"))
				if j < 0 {
					break
				}
				q += j
				if num.Len(le.Uint32(b[q+8:])) == q-data {
					crc, csize, usize = le.Uint32(b[q+4:]), q-data, uint64(le.Uint32(b[q+12:]))
					break
				}
				q += 4
			}
		}
		if csize < 0 || data+csize > len(b) {
			p += 4
			continue
		}
		fh := zip.FileHeader{Name: name, Method: method, CRC32: crc, CompressedSize64: uint64(csize), UncompressedSize64: usize}
		items = append(items, &zipItem{hdr: fh, raw: b[data : data+csize]})
		p = data + csize
	}
	return items
}

// repairZIP baut ein Archiv aus allen nachweislich heilen (oder per Prüfsumme korrigierten) Einträgen.
func repairZIP(b []byte, r *Result) ([]byte, error) {
	items, total, cdOK := zipFromCD(b)
	if !cdOK {
		items = zipFromLocal(b)
		total = len(items)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("keine lesbaren Einträge")
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	good, fixed := 0, 0
	var lost []string
	for _, it := range items {
		ok := zipVerify(it.hdr.Method, it.raw, it.hdr.CRC32, it.hdr.UncompressedSize64)
		if !ok && it.hdr.Method == zip.Store {
			raw := append([]byte(nil), it.raw...)
			if at, crcOnly := fixSingleBit(raw, it.hdr.CRC32); at >= 0 {
				it.raw, ok = raw, true
				fixed++
			} else if crcOnly {
				it.hdr.CRC32 = crc32.ChecksumIEEE(raw)
				ok = true
				fixed++
			}
		}
		if !ok {
			lost = append(lost, it.hdr.Name)
			continue
		}
		good++
		h := it.hdr
		h.Flags &^= 8 // Größen stehen im Kopf, keine Datenbeschreibung nötig
		fw, err := w.CreateRaw(&h)
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(it.raw); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	missing := total - len(items) // im Verzeichnis, aber Daten nicht lesbar
	if good == total && fixed == 0 && cdOK {
		r.Action = "alle Einträge heil (CRC-32 geprüft)"
		return b, nil
	}
	r.Repaired = true
	src := "zentrales Verzeichnis"
	if !cdOK {
		src = "lokale Köpfe (zentrales Verzeichnis zerstört)"
	}
	r.Action = fmt.Sprintf("%d von %d Einträgen heil übernommen (CRC-32 geprüft, über %s)", good, total, src)
	if fixed > 0 {
		r.Action += fmt.Sprintf(", davon %d mit gekipptem Bit korrigiert", fixed)
	}
	if n := len(lost) + missing; n > 0 {
		show := lost
		if len(show) > 5 {
			show = append(show[:5:5], "…")
		}
		r.Action += fmt.Sprintf("; %d beschädigt weggelassen", n)
		if len(show) > 0 {
			r.Action += ": " + strings.Join(show, ", ")
		}
	}
	return buf.Bytes(), nil
}

// zipIntact: Archiv lesbar und jeder Eintrag mit stimmender Prüfsumme.
func zipIntact(b []byte) bool {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(zr.File) == 0 {
		return false
	}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return false
		}
		_, err = io.Copy(io.Discard, rc)
		rc.Close()
		if err != nil {
			return false
		}
	}
	return true
}
