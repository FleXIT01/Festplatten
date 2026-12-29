package fde

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/flexit01/festplatten/internal/disk"
)

// Krypto-Löschung: Statt das ganze Laufwerk zu überschreiben, werden nur die Bereiche vernichtet,
// in denen der (verschlüsselte) Datenschlüssel liegt – bei LUKS Header und Schlüsselplätze, bei
// BitLocker die drei FVE-Metadatenblöcke. Ohne sie ist der Rest nur noch Zufall, auch mit Kennwort
// oder Wiederherstellungsschlüssel. Dauert Sekunden statt Stunden.

// KeyArea ist ein Bereich mit Schlüsselmaterial (absolut auf dem Laufwerk).
type KeyArea struct {
	Off, Len int64
	What     string
}

// KeyAreas ermittelt Art und Schlüsselbereiche eines LUKS- oder BitLocker-Volumes bei off.
func KeyAreas(d disk.Device, off int64) (string, []KeyArea, error) {
	switch {
	case IsLUKS(d, off):
		return luksKeyAreas(d, off)
	case IsBitLocker(d, off):
		m, err := readBDEMeta(d, off)
		if err != nil {
			return "", nil, err
		}
		var a []KeyArea
		for i, mo := range m.metaOffsets {
			if mo > 0 && off+mo+64<<10 <= d.Size() {
				a = append(a, KeyArea{off + mo, 64 << 10, fmt.Sprintf("FVE-Metadaten %d (Schlüsselschutz und Datenschlüssel)", i+1)})
			}
		}
		if len(a) == 0 {
			return "", nil, fmt.Errorf("BitLocker-Metadaten nicht gefunden")
		}
		a = append(a, KeyArea{off, 512, "BitLocker-Startsektor (Verweise auf die Metadaten)"})
		return fmt.Sprintf("BitLocker (Version %d)", m.version), a, nil
	}
	return "", nil, fmt.Errorf("Hier ist keine Verschlüsselung, die fpt kennt (weder LUKS noch BitLocker bei Offset %d)", off)
}

func luksKeyAreas(d disk.Device, off int64) (string, []KeyArea, error) {
	h, err := disk.ReadSectors(d, off, 4096)
	if err != nil {
		return "", nil, err
	}
	switch binary.BigEndian.Uint16(h[6:]) {
	case 1:
		payload := int64(binary.BigEndian.Uint32(h[104:])) * 512
		if payload <= 0 || off+payload > d.Size() {
			payload = 2 << 20
		}
		return "LUKS1", []KeyArea{{off, payload, "LUKS1-Header und alle Schlüsselplätze"}}, nil
	case 2:
		hdr := int64(binary.BigEndian.Uint64(h[8:]))
		if hdr < 16384 || hdr > 4<<20 {
			return "", nil, fmt.Errorf("unplausible LUKS2-Headergröße")
		}
		end := int64(16 << 20)
		if raw, err := disk.ReadSectors(d, off+4096, int(hdr-4096)); err == nil {
			if i := bytes.IndexByte(raw, 0); i >= 0 {
				raw = raw[:i]
			}
			var j struct {
				Segments map[string]struct {
					Offset string `json:"offset"`
				} `json:"segments"`
				Config struct {
					KeyslotsSize string `json:"keyslots_size"`
				} `json:"config"`
			}
			if json.Unmarshal(raw, &j) == nil {
				first := int64(-1)
				for _, s := range j.Segments {
					if v, err := strconv.ParseInt(s.Offset, 10, 64); err == nil && (first < 0 || v < first) {
						first = v
					}
				}
				if ks, err := strconv.ParseInt(j.Config.KeyslotsSize, 10, 64); err == nil && ks > 0 && 2*hdr+ks > end {
					end = 2*hdr + ks
				}
				if first > 0 {
					end = first
				}
			}
		}
		if off+end > d.Size() {
			end = d.Size() - off
		}
		return "LUKS2", []KeyArea{{off, end, "LUKS2-Header (beide Kopien) und alle Schlüsselplätze"}}, nil
	}
	return "", nil, fmt.Errorf("unbekannte LUKS-Version")
}
