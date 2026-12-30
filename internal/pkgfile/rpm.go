package pkgfile

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/num"
)

var rpmLead = []byte{0xed, 0xab, 0xee, 0xdb}

// rpmHeader ist ein Verzeichnis aus Kennzahl und Wert.
type rpmHeader struct {
	raw  []byte // samt Kopf, so wie signiert
	tags map[uint32]rpmTag
	data []byte
}

type rpmTag struct{ typ, off, count uint32 }

// Kennzahlen aus rpmtag.h.
const (
	sigPGP, sigDSA, sigRSA                                      = 1002, 267, 268
	tagName, tagVersion, tagRelease, tagEpoch, tagArch          = 1000, 1001, 1002, 1003, 1022
	tagFileFlags, tagFileUser, tagFileGroup                     = 1037, 1039, 1040
	tagDirIndex, tagBase, tagDirs, tagOldNames, tagCaps         = 1116, 1117, 1118, 1027, 5010
	tagPayloadDigest, tagPayloadAlgo, tagPayloadFmt, fileConfig = 5092, 5093, 1124, 1
)

func readRPMHeader(r io.Reader) (*rpmHeader, error) {
	var h [16]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || !bytes.Equal(h[:4], []byte{0x8e, 0xad, 0xe8, 1}) {
		return nil, ErrFormat
	}
	n, size := binary.BigEndian.Uint32(h[8:]), binary.BigEndian.Uint32(h[12:])
	if n > 1<<16 || size > maxMeta {
		return nil, ErrFormat
	}
	body, err := readAll(io.LimitReader(r, int64(n)*16+int64(size)), maxMeta+16<<16)
	if err != nil {
		return nil, err
	}
	if len(body) != num.Len(n)*16+num.Len(size) {
		return nil, ErrFormat
	}
	hd := &rpmHeader{raw: append(h[:], body...), tags: map[uint32]rpmTag{}, data: body[num.Len(n)*16:]}
	for i := 0; i < num.Len(n); i++ {
		e := body[i*16:]
		t := rpmTag{typ: binary.BigEndian.Uint32(e[4:]), off: binary.BigEndian.Uint32(e[8:]), count: binary.BigEndian.Uint32(e[12:])}
		if t.off > size {
			return nil, ErrFormat
		}
		hd.tags[binary.BigEndian.Uint32(e)] = t
	}
	return hd, nil
}

func (h *rpmHeader) strings(tag uint32) []string {
	t, ok := h.tags[tag]
	if !ok || t.typ != 6 && t.typ != 8 && t.typ != 9 {
		return nil
	}
	b := h.data[t.off:]
	var out []string
	for i := uint32(0); i < t.count; i++ {
		e := bytes.IndexByte(b, 0)
		if e < 0 {
			return nil
		}
		out, b = append(out, string(b[:e])), b[e+1:]
	}
	return out
}

func (h *rpmHeader) string(tag uint32) string {
	if s := h.strings(tag); len(s) > 0 {
		return s[0]
	}
	return ""
}

func (h *rpmHeader) ints(tag uint32) []uint32 {
	t, ok := h.tags[tag]
	if !ok || t.typ != 4 || uint64(t.count)*4 > uint64(len(h.data))-uint64(t.off) {
		return nil
	}
	out := make([]uint32, t.count)
	for i := range out {
		out[i] = binary.BigEndian.Uint32(h.data[num.Len(t.off)+i*4:])
	}
	return out
}

func (h *rpmHeader) bytes(tag uint32) []byte {
	t, ok := h.tags[tag]
	if !ok || t.typ != 7 || uint64(t.count) > uint64(len(h.data))-uint64(t.off) {
		return nil
	}
	return h.data[t.off:][:t.count]
}

// openRPM liest bis vor die Nutzdaten.
func openRPM(r io.Reader) (sig, hd *rpmHeader, err error) {
	var lead [96]byte
	if _, err := io.ReadFull(r, lead[:]); err != nil || !bytes.HasPrefix(lead[:], rpmLead) {
		return nil, nil, ErrFormat
	}
	if sig, err = readRPMHeader(r); err != nil {
		return nil, nil, err
	}
	if _, err := io.CopyN(io.Discard, r, int64(-len(sig.raw)&7)); err != nil {
		return nil, nil, ErrFormat
	}
	hd, err = readRPMHeader(r)
	return sig, hd, err
}

// RPMSignature ist, was in einem rpm signiert ist.
type RPMSignature struct {
	Sig    []byte // OpenPGP-Signatur
	Header []byte // die signierten Daten; bei Whole gehören die Nutzdaten dahinter
	Whole  bool   // sehr alte Pakete: Signatur über Kopf und Nutzdaten
}

// ReadRPMSignature liefert Signatur und signierten Teil. Ist nur der Kopf signiert, muss er die Prüfsumme der Nutzdaten
// enthalten; Walk vergleicht sie. Ohne beides ist das Paket nicht prüfbar.
func ReadRPMSignature(r io.Reader) (*RPMSignature, error) {
	sig, hd, err := openRPM(r)
	if err != nil {
		return nil, err
	}
	if hd.string(tagPayloadDigest) != "" {
		for _, t := range []uint32{sigRSA, sigDSA} {
			if b := sig.bytes(t); b != nil {
				return &RPMSignature{Sig: b, Header: hd.raw}, nil
			}
		}
	}
	if b := sig.bytes(sigPGP); b != nil {
		return &RPMSignature{Sig: b, Header: hd.raw, Whole: true}, nil
	}
	return nil, fmt.Errorf("das Paket ist nicht prüfbar signiert")
}

// fileNames liefert alle Pfade ohne führenden Schrägstrich.
func (h *rpmHeader) fileNames() []string {
	names := h.strings(tagOldNames)
	if names == nil {
		dirs, idx := h.strings(tagDirs), h.ints(tagDirIndex)
		for i, b := range h.strings(tagBase) {
			if i < len(idx) && uint64(idx[i]) < uint64(len(dirs)) {
				b = dirs[idx[i]] + b
			}
			names = append(names, b)
		}
	}
	for i := range names {
		names[i] = strings.TrimPrefix(names[i], "/")
	}
	return names
}

func (h *rpmHeader) info() (*Info, map[string]fileMeta) {
	info := &Info{Name: h.string(tagName), Version: h.string(tagVersion) + "-" + h.string(tagRelease), Arch: h.string(tagArch)}
	if e := h.ints(tagEpoch); len(e) == 1 && e[0] != 0 {
		info.Version = strconv.FormatUint(uint64(e[0]), 10) + ":" + info.Version
	}
	names := h.fileNames()
	flags, users, groups, caps := h.ints(tagFileFlags), h.strings(tagFileUser), h.strings(tagFileGroup), h.strings(tagCaps)
	at := func(l []string, i int) string {
		if i < len(l) {
			return l[i]
		}
		return ""
	}
	meta := make(map[string]fileMeta, len(names))
	for i, n := range names {
		meta[n] = fileMeta{at(users, i), at(groups, i), at(caps, i)}
		if i < len(flags) && flags[i]&fileConfig != 0 {
			info.Conffiles = append(info.Conffiles, n)
		}
	}
	return info, meta
}

type fileMeta struct{ user, group, caps string }

// digestReader rechnet die Prüfsumme der Nutzdaten beim Lesen mit.
type digestReader struct {
	r io.Reader
	h hash.Hash
}

func (d *digestReader) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	d.h.Write(p[:n])
	return n, err
}

func walkRPM(r io.Reader, fn func(Entry, io.Reader) error) (*Info, error) {
	_, hd, err := openRPM(r)
	if err != nil {
		return nil, err
	}
	info, meta := hd.info()
	if f := hd.string(tagPayloadFmt); info.Name == "" || f != "" && f != "cpio" {
		return nil, ErrFormat
	}
	want := hd.string(tagPayloadDigest)
	dr := &digestReader{r, sha256.New()}
	if a := hd.ints(tagPayloadAlgo); want != "" && len(a) == 1 && a[0] == 10 {
		dr.h = sha512.New()
	}
	d, err := decompress(dr)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if err := walkCPIO(bufio.NewReaderSize(d, 1<<16), meta, fn); err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, dr); err != nil {
		return nil, err
	}
	if want != "" && !strings.EqualFold(want, hex.EncodeToString(dr.h.Sum(nil))) {
		return nil, fmt.Errorf("%w: Prüfsumme der Nutzdaten stimmt nicht", ErrFormat)
	}
	return info, nil
}

// walkCPIO liest das Format „newc“. Bei harten Verknüpfungen stehen die Daten erst beim letzten Namen; die anderen kommen
// deshalb danach.
func walkCPIO(r io.Reader, meta map[string]fileMeta, fn func(Entry, io.Reader) error) error {
	pending := map[[3]int64][]Entry{}
	for {
		var h [110]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return fmt.Errorf("%w: Ende fehlt", ErrFormat)
		}
		if m := string(h[:6]); m != "070701" && m != "070702" {
			return fmt.Errorf("%w: Archivart %q", ErrFormat, m)
		}
		var v [13]int64
		for i := range v {
			x, err := strconv.ParseUint(string(h[6+i*8:14+i*8]), 16, 32)
			if err != nil {
				return ErrFormat
			}
			v[i] = int64(x)
		}
		ino, mode, nlink, size, nameLen := v[0], v[1], v[4], v[6], v[11]
		if nameLen == 0 || nameLen > 1<<16 {
			return ErrFormat
		}
		name := make([]byte, nameLen+(4-(110+nameLen)%4)%4)
		if _, err := io.ReadFull(r, name); err != nil {
			return ErrFormat
		}
		n := string(name[:nameLen-1])
		if n == "TRAILER!!!" {
			if len(pending) > 0 {
				return fmt.Errorf("%w: Verknüpfung ohne Daten", ErrFormat)
			}
			_, err := io.Copy(io.Discard, r)
			return err
		}
		e := Entry{Mode: uint32(mode) & 0o7777, UID: int(v[2]), GID: int(v[3]), Size: size, ModTime: time.Unix(v[5], 0), Major: v[9], Minor: v[10]}
		var err error
		if e.Path, err = cleanPath(n); err != nil {
			return err
		}
		m := meta[e.Path]
		e.User, e.Group, e.Caps = m.user, m.group, m.caps
		body := &io.LimitedReader{R: r, N: size}
		if err := cpioEntry(e, mode, nlink, [3]int64{v[7], v[8], ino}, body, pending, fn); err != nil {
			return err
		}
		if _, err := io.CopyN(io.Discard, r, body.N+(4-size%4)%4); err != nil {
			return ErrFormat
		}
	}
}

func cpioEntry(e Entry, mode, nlink int64, id [3]int64, body *io.LimitedReader, pending map[[3]int64][]Entry, fn func(Entry, io.Reader) error) error {
	switch mode & 0o170000 {
	case 0o100000:
		if nlink > 1 && e.Size == 0 && len(pending[id]) < int(nlink)-1 {
			pending[id] = append(pending[id], e)
			return nil
		}
	case 0o040000:
		e.Type = Dir
	case 0o120000:
		b, err := readAll(body, 1<<16)
		if err != nil {
			return err
		}
		e.Type, e.Link = Symlink, string(b)
	case 0o020000:
		e.Type = CharDev
	case 0o060000:
		e.Type = BlockDev
	case 0o010000:
		e.Type = Fifo
	default:
		return fmt.Errorf("%w: unbekannter Eintrag %q", ErrFormat, e.Path)
	}
	if e.Path == "" {
		return nil
	}
	if err := fn(e, body); err != nil {
		return err
	}
	if e.Type != File {
		return nil
	}
	for _, l := range pending[id] {
		l.Type, l.Link, l.Size = Hardlink, e.Path, 0
		if err := fn(l, bytes.NewReader(nil)); err != nil {
			return err
		}
	}
	delete(pending, id)
	return nil
}
