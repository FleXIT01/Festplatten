package fsx

import (
	"bytes"
	"strings"
)

// Dateianfänge bekannter Typen. Passt der Anfang einer gelöschten Datei nicht zu ihrer Endung, wurden
// ihre Cluster inzwischen von anderen Daten belegt – die Wiederherstellung brächte nur Fremddaten.
type sig struct {
	at    int
	magic []byte
}

var extSigs = func() map[string][]sig {
	s := func(at int, m string) sig { return sig{at, []byte(m)} }
	jpg := []sig{s(0, "\xFF\xD8\xFF")}
	zip := []sig{s(0, "PK\x03\x04"), s(0, "PK\x05\x06")}
	ole := []sig{s(0, "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")}
	tif := []sig{s(0, "II*\x00"), s(0, "MM\x00*")}
	iso := []sig{s(4, "ftyp"), s(4, "moov"), s(4, "mdat"), s(4, "free"), s(4, "wide"), s(4, "skip")}
	riff := []sig{s(0, "RIFF")}
	return map[string][]sig{
		"jpg": jpg, "jpeg": jpg, "jpe": jpg,
		"png": {s(0, "\x89PNG")}, "gif": {s(0, "GIF8")}, "bmp": {s(0, "BM")},
		"tif": tif, "tiff": tif, "cr2": tif, "nef": tif, "arw": tif, "dng": tif,
		"pdf": {s(0, "%PDF")}, "psd": {s(0, "8BPS")},
		"zip": zip, "docx": zip, "xlsx": zip, "pptx": zip, "odt": zip, "ods": zip, "odp": zip, "jar": zip, "apk": zip, "epub": zip,
		"doc": ole, "xls": ole, "ppt": ole, "msg": ole,
		"rar": {s(0, "Rar!")}, "7z": {s(0, "7z\xBC\xAF\x27\x1C")}, "gz": {s(0, "\x1F\x8B")}, "bz2": {s(0, "BZh")}, "xz": {s(0, "\xFD7zXZ\x00")},
		"mp4": iso, "m4a": iso, "m4v": iso, "mov": iso, "3gp": iso, "heic": iso, "heif": iso,
		"avi": riff, "wav": riff, "webp": riff,
		"mkv": {s(0, "\x1A\x45\xDF\xA3")}, "webm": {s(0, "\x1A\x45\xDF\xA3")},
		"flac": {s(0, "fLaC")}, "ogg": {s(0, "OggS")},
		"exe": {s(0, "MZ")}, "dll": {s(0, "MZ")},
		"sqlite": {s(0, "SQLite format 3\x00")}, "db": {s(0, "SQLite format 3\x00")},
		"pst": {s(0, "!BDN")},
	}
}()

// CheckContent prüft bei gelöschten Dateien, ob der Dateianfang zur Endung passt. Wenn nicht, wird die
// Chance auf „überschrieben“ gesetzt. Rückgabe true, wenn abgestuft wurde. Verschlüsselte und
// unbekannte Typen werden nicht beurteilt.
func CheckContent(f *FileEntry) bool {
	if f == nil || !f.Deleted || f.Dir || f.fs == nil || f.Size < 16 || strings.HasPrefix(f.Chance, "überschrieben") {
		return false
	}
	if strings.Contains(f.Note, "verschlüsselt") {
		return false
	}
	if _, known := extSigs[extOf(f.Name)]; !known {
		return false
	}
	var head bytes.Buffer
	_ = f.fs.Recover(f, &limitWriter{w: &head, n: 32}) // errLimit ist hier der Normalfall
	b := head.Bytes()
	if len(b) < 8 {
		return false
	}
	if _, match := HeadMatches(f.Name, b); match {
		return false
	}
	f.Chance = "überschrieben"
	if f.Note != "" {
		f.Note += "; "
	}
	if bytes.Count(b, []byte{0}) == len(b) {
		f.Note += "Inhalt nur Nullen – auf SSDs typisch nach TRIM, sonst überschrieben"
	} else {
		f.Note += "Dateianfang passt nicht zum Typ – Inhalt vermutlich überschrieben"
	}
	return true
}

func extOf(name string) string {
	ext := strings.ToLower(name)
	if i := strings.LastIndexByte(ext, '.'); i >= 0 {
		return ext[i+1:]
	}
	return ""
}

// HeadMatches prüft, ob ein Dateianfang (mindestens 16 Byte) zur Endung des Namens passt.
// known=false: Typ ohne bekannte Signatur – dann ist keine Aussage möglich.
func HeadMatches(name string, head []byte) (known, match bool) {
	sigs, ok := extSigs[extOf(name)]
	if !ok {
		return false, false
	}
	for _, s := range sigs {
		if s.at+len(s.magic) <= len(head) && bytes.Equal(head[s.at:s.at+len(s.magic)], s.magic) {
			return true, true
		}
	}
	return true, false
}
