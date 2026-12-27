package photos

// Aufnahmedatum von Videos (MP4, MOV).

import (
	"encoding/binary"
	"io"
	"strings"
	"time"
)

// zeit1904 ist der Nullpunkt der Zeitangaben in MP4 und MOV, in Sekunden vor 1970.
const zeit1904 = 2082844800

// movieTime liest den Erstellzeitpunkt aus dem Filmkopf (mvhd, in UTC). 0 heißt: nicht gesetzt.
func movieTime(r io.ReaderAt, moov box) (time.Time, bool) {
	mvhd, ok := findBox(r, moov.body, moov.end, "mvhd")
	if !ok {
		return time.Time{}, false
	}
	f := &fields{b: mvhd.content(r, 12)}
	version := f.uint(1)
	f.uint(3)
	width := 4
	if version == 1 {
		width = 8
	}
	secs := f.uint(width)
	if f.bad || secs == 0 || secs > 1<<40 {
		return time.Time{}, false
	}
	t := time.Unix(int64(secs)-zeit1904, 0) // Ordner nach der Ortszeit dieses Rechners
	return t, plausible(t)
}

// appleTime liest „com.apple.quicktime.creationdate“: die Uhrzeit am Aufnahmeort samt Zeitzone.
func appleTime(r io.ReaderAt, moov box) (time.Time, bool) {
	meta, ok := findBox(r, moov.body, moov.end, "meta")
	if !ok { // ffmpeg und manche Programme legen sie unter „udta“ ab
		if udta, found := findBox(r, moov.body, moov.end, "udta"); found {
			meta, ok = findBox(r, udta.body, udta.end, "meta")
		}
	}
	if !ok {
		return time.Time{}, false
	}
	// In QuickTime beginnt meta sofort mit den Unterboxen, in MP4 stehen Version und Flags davor.
	start := meta.body
	if string(readRange(r, start+4, 4, meta.end-start-4)) != "hdlr" {
		start += 4
	}
	keys, ok1 := findBox(r, start, meta.end, "keys")
	ilst, ok2 := findBox(r, start, meta.end, "ilst")
	if !ok1 || !ok2 {
		return time.Time{}, false
	}
	nr := keyNumber(keys.content(r, maxIndex), "com.apple.quicktime.creationdate")
	if nr == 0 {
		return time.Time{}, false
	}
	var value string
	walkBoxes(r, ilst.body, ilst.end, func(item box) bool {
		if binary.BigEndian.Uint32([]byte(item.typ)) != nr {
			return true
		}
		if data, ok := findBox(r, item.body, item.end, "data"); ok {
			if b := data.content(r, 64); len(b) > 8 { // Art und Sprache, dann der Wert
				value = strings.TrimRight(string(b[8:]), "\x00 ")
			}
		}
		return false
	})
	for _, layout := range []string{"2006-01-02T15:04:05-0700", time.RFC3339} {
		if t, err := time.Parse(layout, value); err == nil && plausible(t) {
			return t, true
		}
	}
	return time.Time{}, false
}

// keyNumber liefert die Nummer (ab 1) des Schlüssels name in der Box „keys“, sonst 0.
func keyNumber(keys []byte, name string) uint32 {
	f := &fields{b: keys}
	f.uint(4) // Version und Flags
	count := f.uint(4)
	for i := uint64(1); i <= count && !f.bad; i++ {
		size := f.uint(4)
		f.uint(4) // Namensraum (mdta)
		if f.bad || size < 8 || size-8 > uint64(len(f.b)) {
			break
		}
		if string(f.b[:int(size-8)]) == name {
			return uint32(i)
		}
		f.b = f.b[int(size-8):]
	}
	return 0
}
