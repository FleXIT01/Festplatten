// Package thumbcache liest Vorschaubild-Speicher: den des Windows-Explorers (thumbcache_*.db,
// Windows Vista bis 11) und den von Linux-Oberflächen (freedesktop.org, siehe freedesktop.go).
// Windows legt von jedem im Explorer angesehenen Bild, Video oder Dokument ein Vorschaubild
// ab – bis 2560 Pixel breit. Es bleibt oft erhalten, wenn die Originaldatei längst gelöscht
// und überschrieben ist.
//
// Gesucht wird nicht nur entlang der Dateistruktur, sondern nach jedem Eintrag („CMMM“):
// so werden auch alte Einträge im freien Bereich der Datei gefunden, Reste gelöschter
// Cache-Dateien und Einträge direkt auf einem Laufwerk ohne Dateisystem.
//
// Format: libwtcdb, „Windows Explorer Thumbnail Cache database format“ (J. B. Metz).
package thumbcache

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/num"
)

var le = binary.LittleEndian

// Entry ist ein Vorschaubild.
type Entry struct {
	Offset  int64     // Beginn des Eintrags („CMMM“) in der Quelle
	Version int       // 20 Vista, 21 Windows 7, 30 Windows 8 bis 11, 0 Linux (freedesktop.org)
	Hash    uint64    // Kennung des Originals (ThumbnailCacheId)
	ID      string    // Windows: Kennung des Originals; Linux: dessen Pfad
	MTime   time.Time // Linux: Änderungszeit des Originals
	DataOff int64
	DataLen int64
	Ext     string // jpg, png, bmp
	Width   int
	Height  int
}

const (
	maxData = 64 << 20
	maxID   = 4096
	maxPad  = 1 << 20
)

// layouts: Kopfgröße und Stelle der drei Größenfelder je Format-Version.
var layouts = []struct{ hdr, at, ver int }{
	{56, 16, 30}, // Windows 8, 8.1, 10, 11
	{48, 16, 21}, // Windows 7
	{56, 24, 20}, // Windows Vista (mit Dateiendung im Kopf)
}

// parse prüft, ob bei b (ab „CMMM“, mind. 64 Byte) ein Eintrag beginnt.
func parse(h []byte) (hdr, ids, pad, data int64, ver int, ok bool) {
	size := int64(le.Uint32(h[4:]))
	for _, l := range layouts {
		ids = int64(le.Uint32(h[l.at:]))
		pad = int64(le.Uint32(h[l.at+4:]))
		data = int64(le.Uint32(h[l.at+8:]))
		hdr = int64(l.hdr)
		if ids%2 != 0 || ids > maxID || pad > maxPad || data > maxData {
			continue
		}
		if size == hdr+ids+pad+data && size > hdr {
			return hdr, ids, pad, data, l.ver, true
		}
	}
	return 0, 0, 0, 0, 0, false
}

func imageKind(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "jpg"
	case len(b) >= 8 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case len(b) >= 26 && b[0] == 'B' && b[1] == 'M':
		return "bmp"
	}
	return ""
}

// size liefert Breite und Höhe aus dem Bildkopf (ohne das Bild zu dekodieren).
func size(kind string, b []byte) (w, h int) {
	switch kind {
	case "bmp":
		if len(b) >= 26 {
			w, h = int(int32(le.Uint32(b[18:]))), int(int32(le.Uint32(b[22:])))
			if h < 0 {
				h = -h // von oben nach unten gespeichert
			}
		}
	case "png":
		if len(b) >= 24 {
			w, h = num.Len(binary.BigEndian.Uint32(b[16:])), num.Len(binary.BigEndian.Uint32(b[20:]))
		}
	case "jpg":
		for p := 2; p+9 < len(b); {
			if b[p] != 0xFF {
				return
			}
			m := b[p+1]
			l := int(binary.BigEndian.Uint16(b[p+2:]))
			if m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC {
				return int(binary.BigEndian.Uint16(b[p+7:])), int(binary.BigEndian.Uint16(b[p+5:]))
			}
			p += 2 + l
		}
	}
	return
}

func utf16String(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le.Uint16(b[2*i:])
	}
	s := string(utf16.Decode(u))
	return strings.TrimRight(s, "\x00")
}

// Scan sucht in r (Länge n) alle Vorschaubilder und ruft fn für jedes mit seinen Bilddaten auf.
// progress (optional) erhält die bereits durchsuchte Länge.
func Scan(r io.ReaderAt, n int64, fn func(Entry, []byte) error, progress func(int64) error) error {
	const chunk = 16 << 20
	sig := []byte("CMMM")
	buf := make([]byte, chunk+64)
	nextC, nextP := -1, -1 // nächste Fundstelle je Signatur im aktuellen Block (-1: neu suchen)
	head := make([]byte, 64)
	for base := int64(0); base < n; base += chunk {
		k := int64(len(buf))
		if base+k > n {
			k = n - base
		}
		got, _ := r.ReadAt(buf[:k], base)
		b := buf[:got]
		lim := int64(got)
		if lim > chunk {
			lim = chunk
		}
		nextC, nextP = -1, -1
		for from := 0; ; {
			if nextC < from && nextC != -2 {
				if nextC = bytes.Index(b[from:], sig); nextC >= 0 {
					nextC += from
				} else {
					nextC = -2 // keine mehr in diesem Block
				}
			}
			if nextP < from && nextP != -2 {
				if nextP = bytes.Index(b[from:], pngSig); nextP >= 0 {
					nextP += from
				} else {
					nextP = -2
				}
			}
			i := nextC
			if i < 0 || (nextP >= 0 && nextP < i) {
				i = nextP
			}
			if i < 0 || int64(i) >= lim {
				break
			}
			off := base + int64(i)
			from = i + 1
			if i == nextP {
				e, data, ok := pngThumb(r, off, n)
				if !ok {
					continue
				}
				if err := fn(e, data); err != nil {
					return err
				}
				if end := e.DataOff + e.DataLen - base; end > int64(from) && end <= int64(len(b)) {
					from = int(end)
				}
				continue
			}
			var h []byte
			if from-1+64 <= len(b) {
				h = b[from-1 : from-1+64]
			} else if m, _ := r.ReadAt(head, off); m == 64 {
				h = head
			} else {
				continue
			}
			hdr, ids, pad, dl, ver, ok := parse(h)
			if !ok || dl == 0 || off+hdr+ids+pad+dl > n {
				continue
			}
			idb := make([]byte, ids)
			if _, err := r.ReadAt(idb, off+hdr); err != nil && err != io.EOF {
				continue
			}
			data := make([]byte, dl)
			if m, _ := r.ReadAt(data, off+hdr+ids+pad); int64(m) != dl {
				continue
			}
			kind := imageKind(data)
			if kind == "" {
				continue
			}
			e := Entry{Offset: off, Version: ver, Hash: le.Uint64(h[8:]), ID: utf16String(idb),
				DataOff: off + hdr + ids + pad, DataLen: dl, Ext: kind}
			e.Width, e.Height = size(kind, data)
			if err := fn(e, data); err != nil {
				return err
			}
			if end := e.DataOff + dl - base; end > int64(from) && end <= int64(len(b)) {
				from = int(end) // nicht innerhalb der Bilddaten weitersuchen
			}
		}
		if progress != nil {
			if err := progress(base + lim); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsCacheFile meldet, ob b der Anfang einer thumbcache-Datei ist.
func IsCacheFile(b []byte) bool {
	return len(b) >= 24 && string(b[:4]) == "CMMM" && le.Uint32(b[4:]) >= 20 && le.Uint32(b[4:]) <= 40
}

// Name schlägt einen Dateinamen vor: Kennung des Originals, Größe, Endung.
func (e Entry) Name() string {
	id := strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, e.ID)
	if e.Version == 0 && e.ID != "" { // Linux: Name des Originals
		id = strings.Map(func(r rune) rune {
			if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
				return '_'
			}
			return r
		}, path.Base(e.ID))
		if len(id) > 120 {
			id = strings.ToValidUTF8(id[:120], "")
		}
		return fmt.Sprintf("%s_%dx%d.%s", id, e.Width, e.Height, e.Ext)
	}
	if id == "" || len(id) > 40 {
		id = fmt.Sprintf("%016x", e.Hash)
	}
	return fmt.Sprintf("%s_%dx%d.%s", id, e.Width, e.Height, e.Ext)
}
