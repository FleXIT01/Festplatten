// Package winreg liest Windows-Registry-Dateien (regf, z. B. Windows\System32\config\SOFTWARE)
// nur lesend: Schlüssel per Pfad suchen, Zeichenketten- und Zahlenwerte holen. Die Eingabe gilt als
// nicht vertrauenswürdig – jeder Zugriff ist begrenzt, Schleifen haben Obergrenzen.
package winreg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/num"
)

const hbinStart = 0x1000

// Hive ist eine eingelesene Registry-Datei.
type Hive struct {
	b    []byte
	root uint32
}

// Key ist ein Registry-Schlüssel (nk-Zelle).
type Key struct {
	h   *Hive
	off uint32
}

// Open prüft den Dateikopf und liefert die Registry.
func Open(b []byte) (*Hive, error) {
	if len(b) < hbinStart+32 || string(b[:4]) != "regf" {
		return nil, errors.New("keine Registry-Datei (regf)")
	}
	h := &Hive{b: b, root: binary.LittleEndian.Uint32(b[0x24:])}
	if h.nk(h.root) == nil {
		return nil, errors.New("Registry: Stammschlüssel nicht lesbar")
	}
	return h, nil
}

// cell liefert den Inhalt einer Zelle (ohne Größenfeld) oder nil.
func (h *Hive) cell(off uint32) []byte {
	p := int64(hbinStart) + int64(off)
	if off == 0xffffffff || p+4 > int64(len(h.b)) {
		return nil
	}
	size := int32(binary.LittleEndian.Uint32(h.b[p:]))
	if size < 0 {
		size = -size
	}
	if size < 8 || p+int64(size) > int64(len(h.b)) {
		return nil
	}
	return h.b[p+4 : p+int64(size)]
}

func (h *Hive) nk(off uint32) []byte {
	c := h.cell(off)
	if len(c) < 0x4C || string(c[:2]) != "nk" {
		return nil
	}
	n := int(binary.LittleEndian.Uint16(c[0x48:]))
	if 0x4C+n > len(c) {
		return nil
	}
	return c
}

// Root liefert den Stammschlüssel.
func (h *Hive) Root() *Key { return &Key{h: h, off: h.root} }

// Name des Schlüssels.
func (k *Key) Name() string {
	if k == nil {
		return ""
	}
	c := k.h.nk(k.off)
	if c == nil {
		return ""
	}
	n := int(binary.LittleEndian.Uint16(c[0x48:]))
	return decodeName(c[0x4C:0x4C+n], binary.LittleEndian.Uint16(c[2:])&0x20 != 0)
}

func decodeName(b []byte, ascii bool) string {
	if ascii {
		return string(b) // Latin-1; Schlüsselnamen von Windows sind praktisch immer ASCII
	}
	return utf16le(b)
}

func utf16le(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

// Subkeys liefert die direkten Unterschlüssel.
func (k *Key) Subkeys() []*Key {
	if k == nil {
		return nil
	}
	c := k.h.nk(k.off)
	if c == nil {
		return nil
	}
	n := binary.LittleEndian.Uint32(c[0x14:])
	if n == 0 {
		return nil
	}
	var out []*Key
	k.h.collect(binary.LittleEndian.Uint32(c[0x1C:]), &out, 0)
	return out
}

// collect folgt lf/lh/li/ri-Listen (ri verweist auf weitere Listen).
func (h *Hive) collect(off uint32, out *[]*Key, depth int) {
	c := h.cell(off)
	if c == nil || depth > 4 || len(c) < 4 || len(*out) > 1<<20 {
		return
	}
	cnt := int(binary.LittleEndian.Uint16(c[2:]))
	switch string(c[:2]) {
	case "lf", "lh":
		for i := 0; i < cnt && 4+8*i+4 <= len(c); i++ {
			*out = append(*out, &Key{h: h, off: binary.LittleEndian.Uint32(c[4+8*i:])})
		}
	case "li":
		for i := 0; i < cnt && 4+4*i+4 <= len(c); i++ {
			*out = append(*out, &Key{h: h, off: binary.LittleEndian.Uint32(c[4+4*i:])})
		}
	case "ri":
		for i := 0; i < cnt && 4+4*i+4 <= len(c); i++ {
			h.collect(binary.LittleEndian.Uint32(c[4+4*i:]), out, depth+1)
		}
	}
}

// Subkey sucht einen direkten Unterschlüssel (Groß-/Kleinschreibung egal).
func (k *Key) Subkey(name string) *Key {
	for _, s := range k.Subkeys() {
		if strings.EqualFold(s.Name(), name) {
			return s
		}
	}
	return nil
}

// Key sucht einen Schlüssel per Pfad („Microsoft\Windows NT\CurrentVersion“), nil wenn nicht vorhanden.
func (h *Hive) Key(path string) *Key {
	k := h.Root()
	for _, p := range strings.FieldsFunc(path, func(r rune) bool { return r == '\\' || r == '/' }) {
		if k = k.Subkey(p); k == nil {
			return nil
		}
	}
	return k
}

// Value ist ein Registry-Wert.
type Value struct {
	Name string
	Type uint32
	Data []byte
}

// Werttypen.
const (
	RegSZ       = 1
	RegExpandSZ = 2
	RegBinary   = 3
	RegDWORD    = 4
	RegMultiSZ  = 7
	RegQWORD    = 11
)

// Values liefert alle Werte des Schlüssels.
func (k *Key) Values() []Value {
	if k == nil {
		return nil
	}
	c := k.h.nk(k.off)
	if c == nil {
		return nil
	}
	n := num.Len(binary.LittleEndian.Uint32(c[0x24:]))
	list := k.h.cell(binary.LittleEndian.Uint32(c[0x28:]))
	if n > 1<<16 || list == nil {
		return nil
	}
	var out []Value
	for i := 0; i < n && 4*i+4 <= len(list); i++ {
		if v, ok := k.h.vk(binary.LittleEndian.Uint32(list[4*i:])); ok {
			out = append(out, v)
		}
	}
	return out
}

func (h *Hive) vk(off uint32) (Value, bool) {
	c := h.cell(off)
	if len(c) < 0x14 || string(c[:2]) != "vk" {
		return Value{}, false
	}
	nl := int(binary.LittleEndian.Uint16(c[2:]))
	size := binary.LittleEndian.Uint32(c[4:])
	doff := binary.LittleEndian.Uint32(c[8:])
	typ := binary.LittleEndian.Uint32(c[0x0C:])
	flags := binary.LittleEndian.Uint16(c[0x10:])
	if 0x14+nl > len(c) {
		return Value{}, false
	}
	v := Value{Name: decodeName(c[0x14:0x14+nl], flags&1 != 0), Type: typ}
	switch {
	case size&0x80000000 != 0: // Daten stehen direkt im Offset-Feld (≤ 4 Byte)
		n := int(size &^ 0x80000000)
		if n > 4 {
			n = 4
		}
		v.Data = append([]byte(nil), c[8:8+n]...)
	default:
		d := h.cell(doff)
		if d == nil {
			return v, true
		}
		if len(d) >= 8 && string(d[:2]) == "db" { // große Werte in Blöcken
			v.Data = h.bigData(d, int(size))
		} else {
			if int(size) < len(d) {
				d = d[:size]
			}
			v.Data = append([]byte(nil), d...)
		}
	}
	return v, true
}

func (h *Hive) bigData(d []byte, size int) []byte {
	n := int(binary.LittleEndian.Uint16(d[2:]))
	list := h.cell(binary.LittleEndian.Uint32(d[4:]))
	var out []byte
	for i := 0; i < n && list != nil && 4*i+4 <= len(list) && len(out) < size; i++ {
		seg := h.cell(binary.LittleEndian.Uint32(list[4*i:]))
		if seg == nil {
			break
		}
		if len(seg) > 16344 {
			seg = seg[:16344]
		}
		out = append(out, seg...)
	}
	if len(out) > size {
		out = out[:size]
	}
	return out
}

// Value sucht einen Wert per Namen (Groß-/Kleinschreibung egal).
func (k *Key) Value(name string) (Value, bool) {
	for _, v := range k.Values() {
		if strings.EqualFold(v.Name, name) {
			return v, true
		}
	}
	return Value{}, false
}

// String liefert einen Zeichenketten- oder Zahlenwert als Text ("" wenn nicht vorhanden).
func (k *Key) String(name string) string {
	v, ok := k.Value(name)
	if !ok {
		return ""
	}
	return v.String()
}

// String formatiert den Wert lesbar.
func (v Value) String() string {
	switch v.Type {
	case RegSZ, RegExpandSZ:
		return strings.TrimSpace(utf16le(v.Data))
	case RegMultiSZ:
		u := make([]uint16, len(v.Data)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(v.Data[2*i:])
		}
		var parts []string
		for _, p := range strings.Split(string(utf16.Decode(u)), "\x00") {
			if p != "" {
				parts = append(parts, p)
			}
		}
		return strings.Join(parts, ", ")
	case RegDWORD:
		if len(v.Data) >= 4 {
			return fmt.Sprint(binary.LittleEndian.Uint32(v.Data))
		}
	case RegQWORD:
		if len(v.Data) >= 8 {
			return fmt.Sprint(binary.LittleEndian.Uint64(v.Data))
		}
	}
	return string(bytes.TrimRight(v.Data, "\x00"))
}

// Uint liefert einen DWORD/QWORD-Wert.
func (k *Key) Uint(name string) (uint64, bool) {
	v, ok := k.Value(name)
	if !ok {
		return 0, false
	}
	switch {
	case v.Type == RegDWORD && len(v.Data) >= 4:
		return uint64(binary.LittleEndian.Uint32(v.Data)), true
	case v.Type == RegQWORD && len(v.Data) >= 8:
		return binary.LittleEndian.Uint64(v.Data), true
	}
	return 0, false
}
