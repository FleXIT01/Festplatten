package carve

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/flexit01/festplatten/internal/num"
)

// Musik trägt Titel und Interpret in sich. Gerettete Lieder heißen danach, statt nur nach ihrem Sektor.

const tagHead = 512 << 10 // so weit vorne stehen die Angaben

// foundName ist der Dateiname eines Fundes: Sektor, bei Musik dahinter „Interpret - Titel“. Der Sektor bleibt vorne,
// damit kein Name doppelt vorkommt.
func foundName(r Reader, fd *Found) string {
	name := fileName(fd.Offset)
	if song := songName(r, fd.Offset, fd.Size, fd.Ext); song != "" {
		name += " " + song
	}
	return name + "." + fd.Ext
}

func songName(r Reader, off, size int64, ext string) string {
	var artist, title string
	func() {
		defer func() { _ = recover() }() // Angaben sind nur ein Zusatz: Unsinn darin darf die Rettung nicht stören
		switch ext {
		case "mp3", "aac", "tta", "flac", "ogg", "oga", "opus", "spx", "wma", "m4a", "m4b", "ape", "wv", "mpc", "mp2":
		default:
			return
		}
		b := rd(r, off, int(min64(size, tagHead)))
		switch ext {
		case "flac", "ogg", "oga", "opus", "spx":
			artist, title = vorbisTags(b)
		case "wma":
			artist, title = asfTags(b)
		case "m4a", "m4b":
			if artist, title = mp4Tags(b); title == "" { // Verzeichnis am Ende der Datei
				artist, title = mp4Tags(rd(r, off+size-min64(size, tagHead), int(min64(size, tagHead))))
			}
		default:
			if artist, title = id3Tags(b); title == "" {
				artist, title = trailerTags(rd(r, off+size-min64(size, 64<<10), int(min64(size, 64<<10))))
			}
		}
	}()
	artist, title = safeName(artist), safeName(title)
	switch {
	case title == "":
		return ""
	case artist == "":
		return title
	}
	return artist + " - " + title
}

// safeName macht aus einer Angabe einen Teil eines Dateinamens, der unter Windows, macOS und Linux geht.
func safeName(s string) string {
	if !utf8.ValidString(s) {
		return ""
	}
	s = strings.Map(func(c rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, c) {
			return '_'
		}
		if !unicode.IsPrint(c) || c == utf8.RuneError {
			return -1
		}
		return c
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	for len(s) > 80 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return strings.Trim(s, " .")
}

// ---------- ID3, APEv2 ----------

func id3Tags(b []byte) (artist, title string) {
	size := id3Size(b)
	if size == 0 {
		return "", ""
	}
	if size < int64(len(b)) {
		b = b[:size]
	}
	ver := b[3]
	head, idLen := 10, 4
	if ver == 2 {
		head, idLen = 6, 3
	}
	for p := 10; p+head <= len(b) && b[p] != 0; {
		id := string(b[p : p+idLen])
		var n int
		switch ver {
		case 2:
			n = int(b[p+3])<<16 | int(b[p+4])<<8 | int(b[p+5])
		case 3:
			n = int(binary.BigEndian.Uint32(b[p+4:]) & 0x7FFFFFFF)
		default:
			n = int(b[p+4]&127)<<21 | int(b[p+5]&127)<<14 | int(b[p+6]&127)<<7 | int(b[p+7]&127)
		}
		p += head
		if n <= 0 || n > len(b)-p {
			break
		}
		switch id {
		case "TIT2", "TT2":
			title = id3Text(b[p : p+n])
		case "TPE1", "TP1":
			artist = id3Text(b[p : p+n])
		}
		p += n
	}
	return artist, title
}

// id3Text: erstes Byte nennt die Kodierung.
func id3Text(b []byte) string {
	enc, b := b[0], b[1:]
	switch enc {
	case 0:
		return latin(b)
	case 3:
		return string(bytes.SplitN(b, []byte{0}, 2)[0])
	}
	big := enc == 2
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		big, b = true, b[2:]
	} else if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		big, b = false, b[2:]
	}
	return wide(b, big)
}

func latin(b []byte) string {
	var s []rune
	for _, c := range b {
		if c == 0 {
			break
		}
		s = append(s, rune(c))
	}
	return string(s)
}

func wide(b []byte, big bool) string {
	var u []uint16
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i:])
		if big {
			c = binary.BigEndian.Uint16(b[i:])
		}
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

// trailerTags liest die Angaben am Dateiende: APEv2, sonst ID3v1.
func trailerTags(b []byte) (artist, title string) {
	if i := bytes.LastIndex(b, []byte("APETAGEX")); i >= 0 {
		from := bytes.Index(b, []byte("APETAGEX"))
		for p := from; p+9 < len(b); p++ { // Eintrag: Länge, Merkmale, Name, 0, Wert
			for _, k := range []string{"Title\x00", "Artist\x00"} {
				if p < 8 || !bytes.EqualFold(b[p:minInt(p+len(k), len(b))], []byte(k)) {
					continue
				}
				n := int(binary.LittleEndian.Uint32(b[p-8:]) & 0xFFFF)
				if v := p + len(k); n > 0 && n <= len(b)-v {
					if k[0] == 'T' {
						title = string(b[v : v+n])
					} else {
						artist = string(b[v : v+n])
					}
				}
			}
		}
	}
	if title == "" && len(b) >= 128 && string(b[len(b)-128:len(b)-125]) == "TAG" {
		t := b[len(b)-125:]
		return strings.TrimSpace(latin(t[30:60])), strings.TrimSpace(latin(t[:30]))
	}
	return artist, title
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---------- Vorbis (FLAC, Ogg), Windows Media, MP4 ----------

func vorbisTags(b []byte) (artist, title string) {
	field := func(key string) string {
		low := lowerASCII(b)
		for p := 0; ; {
			i := bytes.Index(low[p:], []byte(key))
			if i < 0 {
				return ""
			}
			if i += p; i >= 4 {
				n := int(binary.LittleEndian.Uint32(b[i-4:]) & 0xFFFFFF)
				if n >= len(key) && n <= len(b)-i && n < 2000 {
					return string(b[i+len(key) : i+n])
				}
			}
			p = i + 1
		}
	}
	return field("artist="), field("title=")
}

var asfContent = []byte{0x33, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}

func asfTags(b []byte) (artist, title string) {
	i := bytes.Index(b, asfContent)
	if i < 0 || i+34 > len(b) {
		return "", ""
	}
	t, a := int(binary.LittleEndian.Uint16(b[i+24:])), int(binary.LittleEndian.Uint16(b[i+26:]))
	if b = b[i+34:]; t+a > len(b) {
		return "", ""
	}
	return wide(b[t:t+a], false), wide(b[:t], false)
}

func mp4Tags(b []byte) (artist, title string) {
	field := func(key string) string {
		i := bytes.Index(b, []byte(key))
		if i < 0 || i+20 > len(b) || string(b[i+8:i+12]) != "data" {
			return ""
		}
		n := num.Len(binary.BigEndian.Uint32(b[i+4:]))
		if n <= 16 || n > len(b)-i-4 || n > 2000 {
			return ""
		}
		return string(b[i+20 : i+4+n])
	}
	return field("\xA9ART"), field("\xA9nam")
}

// audioHealth geht die Aufnahme noch einmal durch: Fehlt mittendrin etwas oder das Ende, ist sie nur teilweise da.
func audioHealth(f io.ReaderAt, size int64, ext string) string {
	verdict := func(whole bool, frames int) string {
		switch {
		case frames == 0:
			return "beschädigt"
		case whole:
			return "heil"
		}
		return "teilweise"
	}
	if b := rd(f, 0, 4); string(b) == "OggS" {
		s := scanOgg(f, 0, size)
		return verdict(s.closed && s.gaps == 0, s.pages)
	} else if string(b) == "fLaC" {
		s := scanFlac(f, 0, size)
		return verdict(s.whole && s.gaps == 0, s.frames)
	}
	first := int64(0)
	parse := frameParser(ac3Frame)
	if ext != "ac3" && ext != "eac3" {
		if first, parse = firstFrame(f, id3Size(rd(f, 0, 10)), size); first < 0 {
			return "beschädigt"
		}
	}
	want, _ := mpegCount(f, first)
	if ext == "aac" || parse == nil {
		want = 0
	}
	s := scanFrames(f, first, size, want, parse)
	return verdict(s.gaps == 0 && s.frames >= want, s.frames)
}
