package pkgfile

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

const arMagic = "!<arch>\n"

// walkDeb: ein ar-Archiv aus debian-binary, control.tar.* und data.tar.*.
func walkDeb(r io.Reader, fn func(Entry, io.Reader) error) (*Info, error) {
	if _, err := io.CopyN(io.Discard, r, int64(len(arMagic))); err != nil {
		return nil, ErrFormat
	}
	var info *Info
	for {
		var h [60]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, fmt.Errorf("%w: Dateien fehlen", ErrFormat)
		}
		size, err := strconv.ParseInt(strings.TrimSpace(string(h[48:58])), 10, 64)
		if err != nil || size < 0 || string(h[58:]) != "`\n" {
			return nil, ErrFormat
		}
		name := strings.TrimSuffix(strings.TrimSpace(string(h[:16])), "/")
		body := &io.LimitedReader{R: r, N: size}
		switch {
		case strings.HasPrefix(name, "control.tar"):
			if info, err = debControl(body); err != nil {
				return nil, err
			}
		case strings.HasPrefix(name, "data.tar"):
			if info == nil {
				return nil, ErrFormat
			}
			d, err := decompress(body)
			if err != nil {
				return nil, err
			}
			defer d.Close()
			if err := walkTar(d, nil, fn); err != nil {
				return nil, err
			}
			if body.N != 0 {
				return nil, fmt.Errorf("%w: Daten nach dem Ende", ErrFormat)
			}
			return info, nil
		}
		if _, err := io.CopyN(io.Discard, r, body.N+size&1); err != nil {
			return nil, ErrFormat
		}
	}
}

func debControl(r io.Reader) (*Info, error) {
	d, err := decompress(r)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	info := &Info{}
	err = walkTar(d, nil, func(e Entry, c io.Reader) error {
		if e.Path != "control" && e.Path != "conffiles" {
			return nil
		}
		b, err := readAll(c, maxMeta)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(string(b), "\n") {
			if e.Path == "conffiles" {
				if f := strings.Fields(l); len(f) > 0 { // „remove-on-upgrade PFAD“ kommt auch vor
					info.Conffiles = append(info.Conffiles, strings.TrimPrefix(f[len(f)-1], "/"))
				}
				continue
			}
			k, v, _ := strings.Cut(l, ":")
			switch v = strings.TrimSpace(v); k {
			case "Package":
				info.Name = v
			case "Version":
				info.Version = v
			case "Architecture":
				info.Arch = v
			}
		}
		return nil
	})
	if err == nil && info.Name == "" {
		err = ErrFormat
	}
	return info, err
}
