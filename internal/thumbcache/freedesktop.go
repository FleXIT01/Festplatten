package thumbcache

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/num"
)

// Vorschaubilder unter Linux (GNOME, KDE, XFCE …) nach der freedesktop.org-Spezifikation
// „Thumbnail Managing Standard“: PNG-Dateien in ~/.cache/thumbnails (früher ~/.thumbnails)
// mit Textfeldern Thumb::URI (Pfad des Originals) und Thumb::MTime (dessen Änderungszeit).
// Anders als bei Windows ist damit auch der Name des Originals bekannt.

var pngSig = []byte("\x89PNG\r\n\x1a\n")

const maxPNG = 16 << 20

// pngThumb prüft, ob bei off ein PNG mit Thumb::URI beginnt, und liefert es samt Eintrag.
// Jeder Block wird per CRC geprüft; ohne IEND (abgeschnitten, überschrieben) kein Fund.
func pngThumb(r io.ReaderAt, off, n int64) (Entry, []byte, bool) {
	lim := n - off
	if lim > maxPNG {
		lim = maxPNG
	}
	var e Entry
	hd := make([]byte, 8)
	p := int64(8)
	for first := true; ; first = false {
		if p+12 > lim {
			return e, nil, false
		}
		if _, err := r.ReadAt(hd, off+p); err != nil {
			return e, nil, false
		}
		l := int64(binary.BigEndian.Uint32(hd))
		typ := string(hd[4:8])
		if l > lim-p-12 || (first && (typ != "IHDR" || l != 13)) {
			return e, nil, false
		}
		for _, c := range []byte(typ) {
			if c < 'A' || (c > 'Z' && c < 'a') || c > 'z' {
				return e, nil, false
			}
		}
		if typ == "IDAT" {
			p += 12 + l // Bilddaten erst am Ende im Ganzen prüfen
			continue
		}
		body := make([]byte, l+4)
		if _, err := r.ReadAt(body, off+p+8); err != nil {
			return e, nil, false
		}
		if crc32.Update(crc32.ChecksumIEEE(hd[4:8]), crc32.IEEETable, body[:l]) != binary.BigEndian.Uint32(body[l:]) {
			return e, nil, false
		}
		switch typ {
		case "IHDR":
			e.Width, e.Height = num.Len(binary.BigEndian.Uint32(body)), num.Len(binary.BigEndian.Uint32(body[4:]))
		case "tEXt", "iTXt":
			k, v, ok := bytes.Cut(body[:l], []byte{0})
			if ok && typ == "iTXt" { // Kompressionskennung, -verfahren, Sprache, übersetzter Schlüssel
				if len(v) < 2 || v[0] != 0 {
					break
				}
				parts := bytes.SplitN(v[2:], []byte{0}, 3)
				if len(parts) < 3 {
					break
				}
				v = parts[2]
			}
			switch string(k) {
			case "Thumb::URI":
				e.ID = uriPath(string(v))
			case "Thumb::MTime":
				if s, err := strconv.ParseFloat(string(v), 64); err == nil && s > 0 && s < 1e11 {
					e.MTime = time.Unix(int64(s), 0).UTC()
				}
			}
		}
		p += 12 + l
		if typ == "IEND" {
			break
		}
	}
	if e.ID == "" {
		return e, nil, false
	}
	data := make([]byte, p)
	if m, _ := r.ReadAt(data, off); int64(m) != p {
		return e, nil, false
	}
	for q := int64(8); q < p; { // IDAT-Prüfsummen
		l := int64(binary.BigEndian.Uint32(data[q:]))
		if string(data[q+4:q+8]) == "IDAT" && crc32.ChecksumIEEE(data[q+4:q+8+l]) != binary.BigEndian.Uint32(data[q+8+l:]) {
			return e, nil, false
		}
		q += 12 + l
	}
	e.Offset, e.DataOff, e.DataLen, e.Ext = off, off, p, "png"
	return e, data, true
}

// uriPath macht aus file:///home/anna/Bilder/Urlaub%201.jpg den Pfad /home/anna/Bilder/Urlaub 1.jpg.
func uriPath(u string) string {
	if strings.HasPrefix(u, "file://") {
		if p, err := url.PathUnescape(strings.TrimPrefix(u, "file://")); err == nil {
			return p
		}
	}
	return u
}

// IsPNG meldet, ob b mit der PNG-Signatur beginnt.
func IsPNG(b []byte) bool { return bytes.HasPrefix(b, pngSig) }
