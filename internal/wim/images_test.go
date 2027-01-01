package wim

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func wide(s string) []byte {
	b := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

const twoEditions = `<WIM><TOTALBYTES>1</TOTALBYTES><IMAGE INDEX="1"><NAME>Windows 11 Home</NAME><WINDOWS><ARCH>9</ARCH><EDITIONID>Core</EDITIONID><LANGUAGES><LANGUAGE>de-DE</LANGUAGE><DEFAULT>de-DE</DEFAULT></LANGUAGES><VERSION><MAJOR>10</MAJOR><MINOR>0</MINOR><BUILD>22631</BUILD><SPBUILD>2861</SPBUILD></VERSION></WINDOWS></IMAGE>
<IMAGE INDEX="6"><WINDOWS><ARCH>9</ARCH><EDITIONID>Professional</EDITIONID><VERSION><BUILD>22631</BUILD></VERSION></WINDOWS></IMAGE></WIM>`

func TestImages(t *testing.T) {
	l, err := parseImages(wide(twoEditions))
	if err != nil || len(l) != 2 || l[0].Languages[0] != "de-DE" {
		t.Fatal(l, err)
	}
	if m := Match(l, "professional", 22631, "amd64"); m == nil || m.Index != 6 {
		t.Error(m)
	}
	for _, c := range []struct {
		ed, arch string
		build    int
	}{{"Enterprise", "amd64", 22631}, {"Core", "arm64", 22631}, {"Core", "amd64", 19045}} {
		if m := Match(l, c.ed, c.build, c.arch); m != nil {
			t.Errorf("%+v passt angeblich zu %+v", c, m)
		}
	}
	for _, b := range [][]byte{nil, {0xFF}, []byte(twoEditions), wide("<WIM>"), wide("<WIM></WIM>")} {
		if _, err := parseImages(b); err == nil {
			t.Errorf("angenommen: %.20q", b)
		}
	}
}

func FuzzImages(f *testing.F) {
	f.Add(wide(twoEditions))
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = parseImages(b) })
}

func TestMatchUnnamed(t *testing.T) {
	l := []Image{{Index: 1, Build: 26100, Arch: "amd64"}, {Index: 2, Edition: "Professional", Build: 26100, Arch: "amd64"}}
	if m := Match(l, "Professional", 26200, "amd64"); m == nil || m.Index != 2 {
		t.Errorf("%+v", m)
	}
	if m := Match(l, "Core", 26200, "amd64"); m == nil || m.Index != 1 {
		t.Errorf("%+v", m)
	}
	if m := Match(l, "Core", 22631, "amd64"); m != nil {
		t.Errorf("andere Version angenommen: %+v", m)
	}
	if m := Match([]Image{{Index: 1}}, "", 0, ""); m != nil {
		t.Errorf("unbekanntes Windows angenommen: %+v", m)
	}
}
