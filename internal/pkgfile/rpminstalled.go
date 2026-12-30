package pkgfile

import (
	"bytes"
	"encoding/binary"
)

// InstalledRPM ist ein Paket aus der Datenbank von rpm.
type InstalledRPM struct {
	Info
	Files []RPMFile
}

// RPMFile ist eine Datei, wie sie ein rpm angelegt hat.
type RPMFile struct {
	Path   string // ohne führenden Schrägstrich
	Mode   uint32 // samt Dateiart
	Size   int64
	Digest string // leer: keine gewöhnliche Datei
	Algo   uint32 // OpenPGP-Nummer: 1 MD5, 2 SHA-1, 8 SHA-256, 10 SHA-512
	Link   string
	Config bool
	Ghost  bool // gehört dazu, liegt aber nicht im Paket
	Doc    bool
	Absent bool // absichtlich nicht installiert (z. B. ohne Dokumentation)
	Varies bool // der Inhalt darf sich laut Paket ändern
}

// ReadInstalledRPM liest einen Eintrag der Datenbank: ein Paketkopf ohne die einleitenden Kennzeichen.
func ReadInstalledRPM(b []byte) (*InstalledRPM, error) {
	h, err := readRPMHeader(bytes.NewReader(append([]byte{0x8e, 0xad, 0xe8, 1, 0, 0, 0, 0}, b...)))
	if err != nil {
		return nil, err
	}
	info, _ := h.info()
	if info.Name == "" {
		return nil, ErrFormat
	}
	out := &InstalledRPM{Info: *info}
	names := h.fileNames()
	modes, sizes, digests, links := h.shorts(tagModes), h.sizes(), h.strings(1035), h.strings(tagLinks)
	flags, states := h.ints(tagFileFlags), h.chars(1029)
	verify := h.ints(1045)
	algo := uint32(1)
	if a := h.ints(5011); len(a) == 1 {
		algo = a[0]
	}
	for i, n := range names {
		f := RPMFile{Path: n, Algo: algo}
		if i < len(modes) {
			f.Mode = uint32(modes[i])
		}
		if i < len(sizes) {
			f.Size = int64(sizes[i])
		}
		if i < len(digests) {
			f.Digest = digests[i]
		}
		if i < len(links) {
			f.Link = links[i]
		}
		if i < len(flags) {
			f.Config, f.Doc, f.Ghost = flags[i]&1 != 0, flags[i]&2 != 0, flags[i]&64 != 0
		}
		if i < len(verify) {
			f.Varies = verify[i]&1 == 0
		}
		if i < len(states) {
			f.Absent = states[i] != 0
		}
		out.Files = append(out.Files, f)
	}
	return out, nil
}

func (h *rpmHeader) shorts(tag uint32) []uint16 {
	t, ok := h.tags[tag]
	if !ok || t.typ != 3 || uint64(t.count)*2 > uint64(len(h.data))-uint64(t.off) {
		return nil
	}
	b := h.data[t.off:]
	out := make([]uint16, t.count)
	for i := range out {
		out[i] = binary.BigEndian.Uint16(b[i*2:])
	}
	return out
}

func (h *rpmHeader) chars(tag uint32) []byte {
	t, ok := h.tags[tag]
	if !ok || t.typ != 1 && t.typ != 2 || uint64(t.count) > uint64(len(h.data))-uint64(t.off) {
		return nil
	}
	return h.data[t.off:][:t.count]
}
