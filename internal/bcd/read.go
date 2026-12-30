package bcd

import (
	"encoding/binary"
	"errors"
	"strings"

	"github.com/flexit01/festplatten/internal/winreg"
)

// Entry ist ein Eintrag des Startmenüs.
type Entry struct {
	ID, Name, Path, Root string
	Locale               string
	Where                *Partition // nil: anders angegeben (z. B. „boot“ oder eine VHD-Datei)
	Windows              bool       // startet ein Windows, nicht ein anderes Programm
}

// Store ist ein gelesener Startspeicher.
type Store struct {
	Boot    *Partition
	Default string
	Timeout uint64
	Entries []Entry // in der Reihenfolge des Menüs
}

// Read liest einen Startspeicher. Ein Fehler heißt: Damit startet Windows nicht.
func Read(b []byte) (*Store, error) {
	h, err := winreg.Open(b)
	if err != nil {
		return nil, err
	}
	m := h.Key(`Objects\` + bootmgr + `\Elements`)
	if m == nil {
		return nil, errors.New("der Windows-Startmanager fehlt im Startspeicher")
	}
	s := &Store{Boot: where(m, "11000001"), Default: strings.ToLower(text(m, "23000003"))}
	if v, ok := m.Subkey("25000004").Value("Element"); ok && len(v.Data) >= 8 {
		s.Timeout = binary.LittleEndian.Uint64(v.Data)
	}
	ids := strings.Split(text(m, "24000001"), ", ")
	if s.Default != "" {
		ids = append(ids, s.Default)
	}
	seen := map[string]bool{"": true}
	for _, id := range ids {
		id = strings.ToLower(id)
		o := h.Key(`Objects\` + id)
		if seen[id] || o == nil {
			continue
		}
		seen[id] = true
		typ, _ := o.Subkey("Description").Uint("Type")
		e := o.Subkey("Elements")
		s.Entries = append(s.Entries, Entry{ID: id, Name: text(e, "12000004"), Path: text(e, "12000002"), Locale: text(e, "12000005"),
			Root: text(e, "22000002"), Where: where(e, "21000001"), Windows: typ == 0x10200003})
	}
	if len(s.Entries) == 0 {
		return nil, errors.New("im Startspeicher steht kein Windows")
	}
	return s, nil
}

func text(k *winreg.Key, element string) string { return k.Subkey(element).String("Element") }

func where(k *winreg.Key, element string) *Partition {
	v, _ := k.Subkey(element).Value("Element")
	le := binary.LittleEndian
	if len(v.Data) < 0x48 || le.Uint32(v.Data[0x10:]) != 6 {
		return nil
	}
	p := &Partition{}
	switch le.Uint32(v.Data[0x34:]) {
	case 0:
		copy(p.Part[:], v.Data[0x20:])
		copy(p.Disk[:], v.Data[0x38:])
	case 1:
		p.MBR, p.Offset, p.Signature = true, le.Uint64(v.Data[0x20:]), le.Uint32(v.Data[0x38:])
	default:
		return nil
	}
	return p
}

// ParseGUID liest {xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx}, mit oder ohne Klammern.
func ParseGUID(s string) (g GUID, ok bool) {
	s = strings.ReplaceAll(strings.Trim(s, "{}"), "-", "")
	if len(s) != 32 {
		return g, false
	}
	order := [16]int{3, 2, 1, 0, 5, 4, 7, 6, 8, 9, 10, 11, 12, 13, 14, 15}
	for i, at := range order {
		hi, lo := strings.IndexByte("0123456789abcdef", lower(s[2*i])), strings.IndexByte("0123456789abcdef", lower(s[2*i+1]))
		if hi < 0 || lo < 0 {
			return GUID{}, false
		}
		g[at] = byte(hi<<4 | lo)
	}
	return g, true
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}
