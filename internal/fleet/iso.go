package fleet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ReadISOFile liest eine Datei (z. B. "boot/vmlinuz") aus einem ISO-9660-Abbild –
// damit die Zentrale die Startdateien direkt aus fpt-live.iso liefern kann.
func ReadISOFile(isoPath, name string) ([]byte, error) {
	f, err := os.Open(isoPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadISOFileAt(f, name)
}

// ReadISOFileAt liest eine Datei aus einem ISO-9660-Abbild auf einem beliebigen Datenträger
// (z. B. einem Live-Stick, auf den die ISO 1:1 geschrieben wurde).
func ReadISOFileAt(f io.ReaderAt, name string) ([]byte, error) {
	pvd := make([]byte, 2048)
	if _, err := f.ReadAt(pvd, 16*2048); err != nil || pvd[0] != 1 || string(pvd[1:6]) != "CD001" {
		return nil, errors.New("kein ISO-9660-Abbild")
	}
	lba := int64(binary.LittleEndian.Uint32(pvd[156+2:]))
	size := int64(binary.LittleEndian.Uint32(pvd[156+10:]))
	parts := strings.Split(strings.Trim(name, "/"), "/")
	for i, p := range parts {
		if size <= 0 || size > 64<<20 {
			return nil, errors.New("Verzeichnis unplausibel")
		}
		dir := make([]byte, size)
		if _, err := f.ReadAt(dir, lba*2048); err != nil && err != io.EOF {
			return nil, err
		}
		found := false
		for off := 0; off < len(dir); {
			l := int(dir[off])
			if l == 0 { // Rest des Sektors ungenutzt
				off = (off/2048 + 1) * 2048
				continue
			}
			if off+33 > len(dir) || off+l > len(dir) {
				break
			}
			nl := int(dir[off+32])
			if off+33+nl > len(dir) {
				break
			}
			n := strings.TrimSuffix(strings.SplitN(string(dir[off+33:off+33+nl]), ";", 2)[0], ".")
			// ISO-9660-Namen ohne Rock Ridge: „fpt-live.id“ steht als „FPT_LIVE.ID;1“ im Verzeichnis
			if strings.EqualFold(n, p) || strings.EqualFold(n, strings.ReplaceAll(p, "-", "_")) {
				isDir := dir[off+25]&2 != 0
				if isDir != (i < len(parts)-1) {
					return nil, fmt.Errorf("%s: falscher Typ", p)
				}
				lba = int64(binary.LittleEndian.Uint32(dir[off+2:]))
				size = int64(binary.LittleEndian.Uint32(dir[off+10:]))
				found = true
				break
			}
			off += l
		}
		if !found {
			return nil, fmt.Errorf("%s nicht im ISO gefunden", name)
		}
	}
	if size > 2<<30 {
		return nil, errors.New("Datei zu groß")
	}
	b := make([]byte, size)
	if _, err := f.ReadAt(b, lba*2048); err != nil && err != io.EOF {
		return nil, err
	}
	return b, nil
}
