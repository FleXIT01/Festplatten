package app

import (
	"io"
	"sort"

	"github.com/flexit01/festplatten/internal/disk"
)

// overlayDev liest ein Laufwerk, ersetzt aber einzelne Bereiche durch andere Geräte – für Sicherungen
// im laufenden Windows: eingehängte Partitionen kommen aus einer Schattenkopie (eingefrorener Stand),
// der Rest (Partitionstabelle, EFI, Wiederherstellung) direkt vom Laufwerk.
type overlayDev struct {
	disk.Device
	parts []overlayPart
}

type overlayPart struct {
	off, n int64
	dev    disk.Device // liest ab 0 = Beginn des Bereichs
}

func newOverlay(base disk.Device, parts []overlayPart) *overlayDev {
	sort.Slice(parts, func(i, j int) bool { return parts[i].off < parts[j].off })
	return &overlayDev{Device: base, parts: parts}
}

func (o *overlayDev) ReadAt(p []byte, off int64) (int, error) {
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		if pos >= o.Size() {
			return done, io.EOF
		}
		rest := p[done:]
		if pos+int64(len(rest)) > o.Size() {
			rest = rest[:o.Size()-pos]
		}
		src, at := o.Device, pos
		limit := int64(len(rest))
		for _, pt := range o.parts {
			if pos >= pt.off && pos < pt.off+pt.n {
				src, at = pt.dev, pos-pt.off
				if e := pt.off + pt.n - pos; e < limit {
					limit = e
				}
				break
			}
			if pt.off > pos && pt.off-pos < limit {
				limit = pt.off - pos
			}
		}
		n, err := src.ReadAt(rest[:limit], at)
		done += n
		if err != nil && !(err == io.EOF && int64(n) == limit) {
			return done, err
		}
		if int64(n) < limit {
			return done, io.ErrUnexpectedEOF
		}
	}
	return done, nil
}

func (o *overlayDev) Close() error {
	for _, pt := range o.parts {
		pt.dev.Close()
	}
	return o.Device.Close()
}
