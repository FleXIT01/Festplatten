package fde

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

// LUKSInfo beschreibt einen LUKS-Container, ohne ihn zu öffnen.
type LUKSInfo struct {
	Version  int
	Cipher   string
	Bits     int
	Sector   int64
	Label    string
	UUID     string
	Keyslots []string // Schlüsselableitung je belegtem Platz
}

// InspectLUKS liest den Kopf.
func InspectLUKS(d disk.Device, off int64) (*LUKSInfo, error) {
	h, err := disk.ReadSectors(d, off, 4096)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(h, []byte("LUKS\xba\xbe")) {
		return nil, fmt.Errorf("kein LUKS-Header")
	}
	inf := &LUKSInfo{Version: int(binary.BigEndian.Uint16(h[6:])), UUID: cstr(h[168:208]), Sector: 512}
	if inf.Version == 1 {
		inf.Cipher, inf.Bits = cstr(h[8:40])+"-"+cstr(h[40:72]), num.Len(binary.BigEndian.Uint32(h[108:]))*8
		for i := 0; i < 8; i++ {
			if binary.BigEndian.Uint32(h[208+48*i:]) == 0x00AC71F3 {
				inf.Keyslots = append(inf.Keyslots, "pbkdf2")
			}
		}
		return inf, nil
	}
	if inf.Version != 2 {
		return nil, fmt.Errorf("LUKS-Version %d nicht unterstützt", inf.Version)
	}
	inf.Label = cstr(h[24:72])
	size := int64(binary.BigEndian.Uint64(h[8:]))
	if size < 16384 || size > 4<<20 {
		return nil, fmt.Errorf("unplausible LUKS2-Headergröße")
	}
	raw, err := disk.ReadSectors(d, off+4096, int(size-4096))
	if err != nil {
		return nil, err
	}
	if i := bytes.IndexByte(raw, 0); i >= 0 {
		raw = raw[:i]
	}
	var j luks2JSON
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("LUKS2-Metadaten beschädigt: %v", err)
	}
	ids := make([]string, 0, len(j.Keyslots))
	for k := range j.Keyslots {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, k := range ids {
		inf.Keyslots = append(inf.Keyslots, j.Keyslots[k].KDF.Type)
		inf.Bits = j.Keyslots[k].KeySize * 8
	}
	for _, s := range j.Segments {
		if s.Type == "crypt" {
			inf.Cipher = s.Encryption
			if s.SectorSize > 0 {
				inf.Sector = s.SectorSize
			}
		}
	}
	return inf, nil
}
