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
	Patch     int // Stand der Updates (die Zahl hinter dem Punkt, z. B. 22631.2861), 0 = unbekannt
}

// Images liest, welche Ausgaben von Windows in der Datei stecken. Bei einer geteilten (install.swm, install2.swm …) steht
// das im ersten Teil.
func Images(r ReaderAt, size int64) ([]Image, error) {
	h, err := readN(r, 0, headerSize)
	if err != nil {
		return nil, err
	}
	if string(h[:8]) != "MSWIM\x00\x00\x00" {
		return nil, errors.New("keine WIM-Datei")
	}
	x := parseRes(h[72:])
	if x.size > maxXML || x.off > uint64(size) || x.size > uint64(size)-x.off {
		return nil, errors.New("WIM-XML-Daten unplausibel")
	}
	b, err := readN(r, int64(x.off), int(x.size))
	if err != nil {
		return nil, err
	}
	return parseImages(b)
}

// baseBuild: Manche Jahresversionen schaltet Microsoft nur frei, ihre Systemdateien sind dieselben. Die ISO nennt dann die
// Nummer der Grundlage, das installierte Windows seine eigene.
func baseBuild(n int) int {
	switch {
	case n >= 19041 && n <= 19045:
		return 19041
	case n == 18363:
		return 18362
	case n == 22631:
		return 22621
	case n == 26200:
		return 26100
	}
	return n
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
				Patch     int      `xml:"VERSION>SPBUILD"`
			} `xml:"WINDOWS"`
		} `xml:"IMAGE"`
	}
	if err := xml.Unmarshal([]byte(string(utf16.Decode(u))), &d); err != nil {
		return nil, bad
	}
	var out []Image
	for _, i := range d.Image {
		if i.Index > 0 {
			out = append(out, Image{i.Index, i.Windows.Edition, i.Windows.Build, map[int]string{0: "386", 9: "amd64", 12: "arm64"}[i.Windows.Arch], i.Windows.Languages, i.Windows.Patch})
		}
	}
	if len(out) == 0 {
		return nil, bad
	}
	return out, nil
}

// Match sucht das Windows, aus dem sich ein installiertes reparieren lässt: dieselbe Ausgabe, derselbe Prozessor und
// dieselbe Versionsnummer. Mit einer anderen Version lehnt Windows die Dateien ab. Ein selbst aufgenommenes Abbild nennt
// oft keine Ausgabe, es kommt infrage, wenn sonst nichts passt. nil: keines passt.
func Match(l []Image, edition string, build int, arch string) *Image {
	for _, want := range []string{edition, ""} {
		for i := range l {
			if strings.EqualFold(l[i].Edition, want) && build > 0 && baseBuild(l[i].Build) == baseBuild(build) && l[i].Arch == arch {
				return &l[i]
			}
		}
	}
	return nil
}
