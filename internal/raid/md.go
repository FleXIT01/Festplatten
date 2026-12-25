package raid

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

// MDInfo ist ein ausgewerteter Linux-md-Superblock (mdadm, auch Synology/QNAP-NAS).
type MDInfo struct {
	Version    string
	UUID       string
	Name       string
	Level      int
	Layout     int
	Chunk      int64
	RaidDisks  int
	Role       int // Position im Verbund (-1 = Ersatz/defekt)
	DataOffset int64
	DataSize   int64
	Events     uint64
}

const mdMagic = 0xa92b4efc

// mdMaxDisks ist die größte Mitgliederzahl, die ein md-Superblock überhaupt beschreiben kann:
// Die Rollentabelle beginnt bei Byte 256 des 4-KiB-Superblocks (2 Byte je Gerät).
const mdMaxDisks = (4096 - 256) / 2

// ReadMD sucht md-Superblöcke (0.90, 1.0, 1.1, 1.2) auf einem Laufwerk.
func ReadMD(d disk.Device) (*MDInfo, error) {
	size := d.Size()
	try := func(off int64, v string) *MDInfo {
		if off < 0 || off+4096 > size {
			return nil
		}
		b, err := disk.ReadSectors(d, off, 4096)
		if err != nil || binary.LittleEndian.Uint32(b) != mdMagic {
			return nil
		}
		var m *MDInfo
		if v == "0.90" {
			m = parseMD090(b)
		} else if m = parseMD1(b); m != nil {
			m.Version = v
		}
		// Unplausible Werte (beschädigt oder manipuliert) nicht übernehmen: Die Mitgliederzahl
		// bestimmt später die Größe von Listen, negative Offsets/Größen ergeben sinnlose Lesezugriffe.
		if m == nil || m.RaidDisks < 1 || m.RaidDisks > mdMaxDisks || m.Chunk < 0 || m.DataOffset < 0 || m.DataSize < 0 {
			return nil
		}
		return m
	}
	if m := try(4096, "1.2"); m != nil {
		return m, nil
	}
	if m := try(0, "1.1"); m != nil {
		return m, nil
	}
	if m := try((size-8192)&^4095, "1.0"); m != nil {
		return m, nil
	}
	if m := try((size&^65535)-65536, "0.90"); m != nil {
		return m, nil
	}
	return nil, fmt.Errorf("kein md-Superblock gefunden")
}

func parseMD1(b []byte) *MDInfo {
	le32 := func(o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }
	le64 := func(o int) uint64 { return binary.LittleEndian.Uint64(b[o:]) }
	if le32(4) != 1 {
		return nil
	}
	m := &MDInfo{UUID: hex.EncodeToString(b[16:32]), Name: strings.TrimRight(string(b[32:64]), "\x00"),
		Level: int(int32(le32(72))), Layout: num.Len(le32(76)), Chunk: int64(le32(88)) * 512, RaidDisks: num.Len(le32(92)),
		DataOffset: int64(le64(128)) * 512, DataSize: int64(le64(136)) * 512, Events: le64(200)}
	devNum := num.Len(le32(160))
	maxDev := num.Len(le32(220))
	m.Role = -1
	// Ohne Rechnen gegen die Tabellenlänge prüfen: auf 32 Bit wird int(uint32) ab 2³¹ negativ und
	// 2*devNum läuft schon ab 2³⁰ über (vom 32-Bit-Fuzzing gefunden).
	if devNum >= 0 && devNum < maxDev && devNum < (len(b)-256)/2 {
		r := binary.LittleEndian.Uint16(b[256+2*devNum:])
		if r < 0xFFFE {
			m.Role = int(r)
		}
	}
	if m.Level == -1 {
		m.Level = -1
	}
	return m
}

func parseMD090(b []byte) *MDInfo {
	w := func(i int) uint32 { return binary.LittleEndian.Uint32(b[4*i:]) }
	m := &MDInfo{Version: "0.90", Level: int(int32(w(7))), RaidDisks: int(w(10)), Layout: int(w(64)), Chunk: int64(w(65)),
		DataSize: int64(w(8)) * 1024, Events: uint64(w(40))<<32 | uint64(w(39))}
	m.UUID = fmt.Sprintf("%08x%08x%08x%08x", w(5), w(13), w(14), w(15))
	m.Role = int(w(992 + 3))
	return m
}

// AssembleMD setzt ein RAID anhand der md-Superblöcke der Mitglieder zusammen.
func AssembleMD(devs []disk.Device, names []string) (*Config, []*MDInfo, error) {
	var infos []*MDInfo
	var ref *MDInfo
	for i, d := range devs {
		m, err := ReadMD(d)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %v", names[i], err)
		}
		infos = append(infos, m)
		if ref == nil || m.Events > ref.Events {
			ref = m
		}
	}
	c := &Config{Level: ref.Level, Layout: ref.Layout, Chunk: ref.Chunk, Members: make([]disk.Device, ref.RaidDisks),
		DataOffset: make([]int64, ref.RaidDisks), Names: make([]string, ref.RaidDisks)}
	if c.Level == -1 {
		c.Level = -1
	}
	for i, m := range infos {
		if m.UUID != ref.UUID {
			return nil, infos, fmt.Errorf("%s gehört zu einem anderen Verbund (UUID %s)", names[i], m.UUID)
		}
		if m.Role < 0 || m.Role >= ref.RaidDisks {
			continue // Ersatzplatte
		}
		if m.Events+2 < ref.Events {
			// veraltetes Mitglied (früher ausgefallen) – nicht verwenden, sonst inkonsistente Daten
			continue
		}
		c.Members[m.Role] = devs[i]
		c.DataOffset[m.Role] = m.DataOffset
		c.Names[m.Role] = names[i]
		if m.DataSize > 0 && (c.MemberSize == 0 || m.DataSize < c.MemberSize) {
			c.MemberSize = m.DataSize
		}
	}
	for i := range c.Names {
		if c.Names[i] == "" {
			c.Names[i] = "fehlt"
		}
	}
	return c, infos, nil
}

// ParseSpec liest „raid:5,64K,ls:/dev/sdb,/dev/sdc,missing“ bzw. „raid:md:/dev/sdb,/dev/sdc“.
// Teile vor dem letzten Doppelpunkt: Level, Chunk, Layout, off=Datenoffset.
func ParseSpec(spec string, open func(string) (disk.Device, error)) (*Config, error) {
	s := strings.TrimPrefix(spec, "raid:")
	i := strings.Index(s, ":")
	if i < 0 {
		return nil, fmt.Errorf("RAID-Angabe: raid:LEVEL,CHUNK,LAYOUT:GERÄT1,GERÄT2,… (fehlend: 'missing')")
	}
	opts, list := s[:i], s[i+1:]
	// Windows-Pfade (C:\…) enthalten Doppelpunkte: nur ersten Teil als Optionen nehmen
	var names []string
	for _, n := range strings.Split(list, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	devs := make([]disk.Device, len(names))
	for k, n := range names {
		if n == "missing" || n == "fehlt" {
			continue
		}
		d, err := open(n)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", n, err)
		}
		devs[k] = d
	}
	if opts == "md" || opts == "auto" {
		var ok []disk.Device
		var okn []string
		for k, d := range devs {
			if d != nil {
				ok, okn = append(ok, d), append(okn, names[k])
			}
		}
		c, _, err := AssembleMD(ok, okn)
		return c, err
	}
	c := &Config{Level: 5, Chunk: 64 << 10, Layout: LeftSymmetric, Members: devs, Names: names}
	for _, o := range strings.Split(opts, ",") {
		o = strings.ToLower(strings.TrimSpace(o))
		switch {
		case o == "":
		case o == "jbod" || o == "linear":
			c.Level = -1
		case strings.HasPrefix(o, "off="):
			v, err := parseSize(o[4:])
			if err != nil {
				return nil, err
			}
			for k := range devs {
				c.DataOffset = append(c.DataOffset, v)
				_ = k
			}
		case LayoutNames[o] != 0 || o == "la" || o == "left-asymmetric":
			c.Layout = LayoutNames[o]
		case strings.HasPrefix(o, "n") && len(o) == 2 || strings.HasPrefix(o, "f") && len(o) == 2 || strings.HasPrefix(o, "o") && len(o) == 2:
			k, _ := strconv.Atoi(o[1:])
			switch o[0] {
			case 'n':
				c.Layout = 0x100 | k
			case 'f':
				c.Layout = k<<8 | 1
			case 'o':
				c.Layout = 0x10000 | k<<8 | 1
			}
		default:
			if lv, err := strconv.Atoi(o); err == nil && (lv == 0 || lv == 1 || lv == 4 || lv == 5 || lv == 6 || lv == 10) {
				c.Level = lv
				continue
			}
			v, err := parseSize(o)
			if err != nil {
				return nil, fmt.Errorf("unbekannte RAID-Option %q", o)
			}
			c.Chunk = v
		}
	}
	return c, nil
}

func parseSize(s string) (int64, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mult, s = 1<<10, s[:len(s)-1]
	case strings.HasSuffix(s, "M"):
		mult, s = 1<<20, s[:len(s)-1]
	case strings.HasSuffix(s, "S"):
		mult, s = 512, s[:len(s)-1]
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return v * mult, err
}

// Members sortiert Laufwerksnamen stabil (Hilfsfunktion für die Ausgabe).
func sortedKeys(m map[string]int) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func init() {
	disk.RegisterScheme("raid:", func(spec string, o disk.OpenOptions) (disk.Device, error) {
		c, err := ParseSpec(spec, func(p string) (disk.Device, error) { return disk.Open(p, disk.OpenOptions{}) })
		if err != nil {
			return nil, err
		}
		return New(c)
	})
}
