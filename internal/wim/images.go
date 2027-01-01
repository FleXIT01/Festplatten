package wim

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"strings"
	"unicode/utf16"
)

// Image ist ein Windows in der Abbild-Datei, z. B. „Home“ oder „Pro“.
type Image struct {
	Index     int
	Edition   string // Kennung wie in der Registry, z. B. Core oder Professional
	Build     int    // z. B. 22631
	Arch      string // amd64, arm64, 386
	Languages []string
}

// Images liest, welche Ausgaben von Windows in der Datei stecken.
func Images(r ReaderAt, size int64) ([]Image, error) {
	w, err := open(r, size)
	if err != nil {
		return nil, err
	}
	return parseImages(w.xml)
}

func parseImages(b []byte) ([]Image, error) {
	bad := errors.New("WIM-XML-Daten unplausibel")
	if len(b) < 2 || b[0] != 0xFF || b[1] != 0xFE {
		return nil, bad
	}
	u := make([]uint16, 0, len(b)/2)
	for b = b[2:]; len(b) >= 2; b = b[2:] {
		u = append(u, binary.LittleEndian.Uint16(b))
	}
	var d struct {
		Image []struct {
			Index   int `xml:"INDEX,attr"`
			Windows struct {
				Arch      int      `xml:"ARCH"`
				Edition   string   `xml:"EDITIONID"`
				Languages []string `xml:"LANGUAGES>LANGUAGE"`
				Build     int      `xml:"VERSION>BUILD"`
			} `xml:"WINDOWS"`
		} `xml:"IMAGE"`
	}
	if err := xml.Unmarshal([]byte(string(utf16.Decode(u))), &d); err != nil {
		return nil, bad
	}
	var out []Image
	for _, i := range d.Image {
		if i.Index > 0 {
			out = append(out, Image{i.Index, i.Windows.Edition, i.Windows.Build, map[int]string{0: "386", 9: "amd64", 12: "arm64"}[i.Windows.Arch], i.Windows.Languages})
		}
	}
	if len(out) == 0 {
		return nil, bad
	}
	return out, nil
}

// Match sucht das Windows, aus dem sich ein installiertes reparieren lässt: dieselbe Ausgabe, derselbe Prozessor und
// dieselbe Versionsnummer. Mit einer anderen Version lehnt Windows die Dateien ab. nil: keines passt.
func Match(l []Image, edition string, build int, arch string) *Image {
	for i := range l {
		if strings.EqualFold(l[i].Edition, edition) && l[i].Build == build && l[i].Arch == arch {
			return &l[i]
		}
	}
	return nil
}
