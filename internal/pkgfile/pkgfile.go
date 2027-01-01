// Package pkgfile liest Programmpakete von Linux: deb (Debian, Ubuntu), rpm (Fedora, openSUSE), pacman (Arch), apk (Alpine)
// und xbps (Void). Damit kann fpt ein System reparieren, dessen eigene Paketverwaltung nicht mehr läuft.
package pkgfile

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/plist"
	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

// ErrFormat: keine lesbare Paketdatei.
var ErrFormat = errors.New("keine lesbare Paketdatei")

// Type ist die Art eines Eintrags.
type Type byte

// Arten von Einträgen.
const (
	File Type = iota
	Dir
	Symlink
	Hardlink // Link nennt den Pfad eines früheren Eintrags
	CharDev
	BlockDev
	Fifo
)

// Entry ist eine Datei, ein Ordner oder eine Verknüpfung im Paket.
type Entry struct {
	Path         string // ohne führenden Schrägstrich, nie mit „..“
	Type         Type
	Mode         uint32 // Rechte samt setuid, setgid und Sticky-Bit
	UID, GID     int
	User, Group  string // falls das Paket Namen nennt; sie gehen vor
	Link         string
	Size         int64
	ModTime      time.Time
	Caps         string // Dateirechte des Kernels als Text, nur rpm
	Major, Minor int64
}

// Info beschreibt das Paket.
type Info struct {
	Name, Version, Arch string
	Conffiles           []string // Einstellungen: nie ungefragt überschreiben
}

// maxMeta begrenzt, was für Angaben zum Paket in den Speicher geht.
const maxMeta = 64 << 20

// Decompress entpackt einen Strom; das Packverfahren erkennt es an den ersten Bytes.
func Decompress(r io.Reader) (io.ReadCloser, error) { return decompress(r) }

func decompress(r io.Reader) (io.ReadCloser, error) {
	br := bufio.NewReaderSize(r, 1<<16)
	m, err := br.Peek(6)
	if err != nil && len(m) < 2 {
		return nil, ErrFormat
	}
	switch {
	case bytes.HasPrefix(m, []byte("\x1f\x8b")):
		return gzip.NewReader(br)
	case bytes.HasPrefix(m, []byte("\xfd7zXZ\x00")):
		return xz.NewReader(br), nil
	case bytes.HasPrefix(m, []byte("\x28\xb5\x2f\xfd")):
		return zstd.NewReader(br), nil
	case bytes.HasPrefix(m, []byte("BZh")):
		return io.NopCloser(bzip2.NewReader(br)), nil
	case bytes.HasPrefix(m, []byte("\x5d\x00\x00")): // altes LZMA (frühe rpm und deb)
		b, err := readAll(br, 512<<20)
		if err != nil {
			return nil, err
		}
		out, err := xz.DecodeLZMA(b, 2<<30-1)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(bytes.NewReader(out)), nil
	}
	return io.NopCloser(br), nil
}

func readAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: zu groß", ErrFormat)
	}
	return b, err
}

// cleanPath macht aus einem Pfad im Paket einen Pfad unterhalb der Wurzel. Pfade, die hinausführen, sind ein Fehler.
func cleanPath(p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: Pfad %q", ErrFormat, p)
	}
	for _, s := range strings.Split(p, "/") {
		if s == ".." {
			return "", fmt.Errorf("%w: Pfad %q", ErrFormat, p)
		}
	}
	c := strings.TrimPrefix(path.Clean("/"+p), "/")
	return c, nil
}

// walkTar ruft fn für jeden Eintrag auf; skip nennt Einträge, die nur Angaben zum Paket sind.
func walkTar(r io.Reader, skip func(string) bool, fn func(Entry, io.Reader) error) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, r) // bis zum Ende: erst dort steht die Prüfsumme des Packverfahrens
			return err
		}
		if err != nil {
			return err
		}
		if skip != nil && skip(h.Name) {
			continue
		}
		e := Entry{Mode: uint32(h.Mode) & 0o7777, UID: h.Uid, GID: h.Gid, User: h.Uname, Group: h.Gname, Link: h.Linkname,
			ModTime: h.ModTime, Major: h.Devmajor, Minor: h.Devminor}
		if e.Path, err = cleanPath(h.Name); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeReg:
			e.Type, e.Size = File, h.Size
		case tar.TypeDir:
			e.Type = Dir
		case tar.TypeSymlink:
			e.Type = Symlink
		case tar.TypeLink:
			e.Type = Hardlink
			if e.Link, err = cleanPath(h.Linkname); err != nil {
				return err
			}
		case tar.TypeChar:
			e.Type = CharDev
		case tar.TypeBlock:
			e.Type = BlockDev
		case tar.TypeFifo:
			e.Type = Fifo
		default:
			return fmt.Errorf("%w: unbekannter Eintrag %q", ErrFormat, h.Name)
		}
		if e.Path == "" {
			continue // die Wurzel selbst
		}
		if err := fn(e, tr); err != nil {
			return err
		}
	}
}

// Walk erkennt die Art des Pakets, liefert die Angaben und ruft fn für jeden Eintrag in der Reihenfolge des Pakets auf.
// Erst wenn Walk ohne Fehler zurückkommt, war das Paket vollständig. Die Echtheit prüft Walk nicht.
func Walk(r io.Reader, fn func(Entry, io.Reader) error) (*Info, error) {
	br := bufio.NewReaderSize(r, 1<<16)
	m, _ := br.Peek(8)
	switch {
	case string(m) == arMagic:
		return walkDeb(br, fn)
	case bytes.HasPrefix(m, rpmLead):
		return walkRPM(br, fn)
	}
	return walkPacman(br, fn)
}

func walkPacman(r io.Reader, fn func(Entry, io.Reader) error) (*Info, error) {
	d, err := decompress(r)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	info := &Info{}
	err = walkTar(d, nil, func(e Entry, c io.Reader) error {
		if e.Path == ".PKGINFO" {
			b, err := readAll(c, maxMeta)
			if err != nil {
				return err
			}
			for _, l := range strings.Split(string(b), "\n") {
				k, v, _ := strings.Cut(l, " = ")
				switch k {
				case "pkgname":
					info.Name = v
				case "pkgver":
					info.Version = v
				case "arch":
					info.Arch = v
				case "backup":
					info.Conffiles = append(info.Conffiles, v)
				}
			}
			return nil
		}
		switch {
		case e.Path == "props.plist": // Void Linux
			return xbpsInfo(info, c)
		case e.Path == "files.plist" || e.Path == "INSTALL" || e.Path == "REMOVE":
			return nil
		case !strings.Contains(e.Path, "/") && strings.HasPrefix(e.Path, "."):
			return nil // .MTREE, .BUILDINFO, .INSTALL
		}
		return fn(e, c)
	})
	if err == nil && info.Name == "" {
		err = ErrFormat
	}
	return info, err
}

func xbpsInfo(info *Info, c io.Reader) error {
	b, err := readAll(c, maxMeta)
	if err != nil {
		return err
	}
	d, err := plist.Parse(bytes.NewReader(b))
	if err != nil {
		return ErrFormat
	}
	v := d.Str("pkgver")
	if i := strings.LastIndex(v, "-"); i > 0 {
		info.Name, info.Version = v[:i], v[i+1:]
	}
	info.Arch = d.Str("architecture")
	for _, f := range d.Strings("conf_files") {
		info.Conffiles = append(info.Conffiles, strings.TrimPrefix(f, "/"))
	}
	return nil
}
