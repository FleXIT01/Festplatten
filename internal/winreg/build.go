package winreg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// Node ist ein Schlüssel einer neuen Registry-Datei.
type Node struct {
	Name     string
	Values   []Value
	Children []*Node
}

// Child liefert den Unterschlüssel und legt ihn bei Bedarf an.
func (n *Node) Child(name string) *Node {
	for _, c := range n.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	c := &Node{Name: name}
	n.Children = append(n.Children, c)
	return c
}

// UTF16 kodiert eine Zeichenkette mit abschließender Null.
func UTF16(s string) []byte {
	var b []byte
	for _, u := range append(utf16.Encode([]rune(s)), 0) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

const (
	none     = 0xffffffff
	maxCell  = 16344 // größere Werte bräuchten verteilte Zellen
	binHead  = 32
	pageSize = 4096
)

// builder legt Zellen hintereinander in Blöcken von mindestens 4096 Byte ab.
type builder struct {
	b        []byte // ab dem ersten Block
	bin, end int    // aktueller Block: Beginn und Ende
	pos      int
	ft       uint64
	sk       uint32
	keys     uint32
}

func (w *builder) alloc(n int) (off uint32, cell []byte) {
	n = (n + 4 + 7) &^ 7
	if w.pos+n > w.end {
		w.closeBin()
		size := (n + binHead + pageSize - 1) &^ (pageSize - 1)
		w.bin, w.end = len(w.b), len(w.b)+size
		w.b = append(w.b, make([]byte, size)...)
		h := w.b[w.bin:]
		copy(h, "hbin")
		binary.LittleEndian.PutUint32(h[4:], uint32(w.bin))
		binary.LittleEndian.PutUint32(h[8:], uint32(size))
		if w.bin == 0 {
			binary.LittleEndian.PutUint64(h[20:], w.ft)
		}
		w.pos = w.bin + binHead
	}
	p := w.pos
	binary.LittleEndian.PutUint32(w.b[p:], uint32(-int32(n)))
	w.pos += n
	return uint32(p), w.b[p+4 : p+n]
}

// closeBin macht aus dem Rest des Blocks eine freie Zelle.
func (w *builder) closeBin() {
	if w.pos < w.end {
		binary.LittleEndian.PutUint32(w.b[w.pos:], uint32(w.end-w.pos))
	}
}

func (w *builder) put(data []byte) uint32 {
	off, c := w.alloc(len(data))
	copy(c, data)
	return off
}

func (w *builder) at(off uint32) []byte { return w.b[off+4:] }

func ascii(s string) bool {
	for _, r := range s {
		if r > 126 || r < 32 {
			return false
		}
	}
	return true
}

func hash(name string) uint32 {
	h := uint32(0)
	for _, c := range strings.ToUpper(name) {
		h = h*37 + uint32(c)
	}
	return h
}

func (w *builder) value(v Value) (uint32, error) {
	if !ascii(v.Name) || len(v.Data) > maxCell {
		return 0, fmt.Errorf("Registry: der Wert %q lässt sich nicht schreiben", v.Name)
	}
	le := binary.LittleEndian
	c := make([]byte, 0x14+len(v.Name))
	copy(c, "vk")
	le.PutUint16(c[2:], uint16(len(v.Name)))
	le.PutUint32(c[4:], uint32(len(v.Data)))
	switch {
	case len(v.Data) <= 4:
		le.PutUint32(c[4:], uint32(len(v.Data))|0x80000000)
		copy(c[8:12], v.Data)
	default:
		le.PutUint32(c[8:], w.put(v.Data))
	}
	le.PutUint32(c[12:], v.Type)
	if v.Name != "" {
		le.PutUint16(c[16:], 1)
	}
	copy(c[0x14:], v.Name)
	return w.put(c), nil
}

func (w *builder) key(n *Node, parent uint32, depth int) (uint32, error) {
	if !ascii(n.Name) || n.Name == "" || len(n.Name) > 255 || depth > 64 || len(n.Children) > 1000 {
		return 0, fmt.Errorf("Registry: der Schlüssel %q lässt sich nicht schreiben", n.Name)
	}
	le := binary.LittleEndian
	c := make([]byte, 0x4C+len(n.Name))
	copy(c, "nk")
	flags := uint16(0x20)
	if depth == 0 {
		flags |= 0x0C // Stamm, nicht löschbar
	}
	le.PutUint16(c[2:], flags)
	le.PutUint64(c[4:], w.ft)
	le.PutUint32(c[0x10:], parent)
	for _, o := range []int{0x1C, 0x20, 0x28, 0x30} {
		le.PutUint32(c[o:], none)
	}
	le.PutUint32(c[0x2C:], w.sk)
	le.PutUint16(c[0x48:], uint16(len(n.Name)))
	copy(c[0x4C:], n.Name)
	off := w.put(c)
	w.keys++
	if depth == 0 {
		parent = off
	}

	var vals []byte
	for _, v := range n.Values {
		o, err := w.value(v)
		if err != nil {
			return 0, err
		}
		vals = le.AppendUint32(vals, o)
		maxAt(w.at(off)[0x3C:], 2*len(v.Name))
		maxAt(w.at(off)[0x40:], len(v.Data))
	}
	if len(vals) > 0 {
		list := w.put(vals)
		le.PutUint32(w.at(off)[0x24:], uint32(len(n.Values)))
		le.PutUint32(w.at(off)[0x28:], list)
	}

	kids := append([]*Node(nil), n.Children...) // Windows sucht binär, die Reihenfolge muss stimmen
	sort.Slice(kids, func(i, j int) bool { return strings.ToUpper(kids[i].Name) < strings.ToUpper(kids[j].Name) })
	var subs []byte
	for i, k := range kids {
		if i > 0 && strings.EqualFold(kids[i-1].Name, k.Name) {
			return 0, fmt.Errorf("Registry: der Schlüssel %q ist doppelt", k.Name)
		}
		o, err := w.key(k, off, depth+1)
		if err != nil {
			return 0, err
		}
		subs = le.AppendUint32(le.AppendUint32(subs, o), hash(k.Name))
		maxAt(w.at(off)[0x34:], 2*len(k.Name))
	}
	if len(kids) > 0 {
		list := w.put(append([]byte{'l', 'h', byte(len(kids)), byte(len(kids) >> 8)}, subs...))
		le.PutUint32(w.at(off)[0x14:], uint32(len(kids)))
		le.PutUint32(w.at(off)[0x1C:], list)
	}
	return off, nil
}

func maxAt(b []byte, n int) {
	if uint32(n) > binary.LittleEndian.Uint32(b) {
		binary.LittleEndian.PutUint32(b, uint32(n))
	}
}

// security: Administratoren und das System dürfen alles, sonst niemand etwas. Vererbt auf alle Unterschlüssel.
var security = []byte{
	1, 0, 0x04, 0x80, 0x48, 0, 0, 0, 0x58, 0, 0, 0, 0, 0, 0, 0, 0x14, 0, 0, 0,
	2, 0, 0x34, 0, 2, 0, 0, 0,
	0, 2, 0x18, 0, 0x3F, 0, 0x0F, 0, 1, 2, 0, 0, 0, 0, 0, 5, 0x20, 0, 0, 0, 0x20, 2, 0, 0,
	0, 2, 0x14, 0, 0x3F, 0, 0x0F, 0, 1, 1, 0, 0, 0, 0, 0, 5, 0x12, 0, 0, 0,
	1, 2, 0, 0, 0, 0, 0, 5, 0x20, 0, 0, 0, 0x20, 2, 0, 0,
	1, 1, 0, 0, 0, 0, 0, 5, 0x12, 0, 0, 0,
}

// Build schreibt eine vollständige Registry-Datei.
func Build(root *Node, file string, now time.Time) ([]byte, error) {
	if root == nil {
		return nil, errors.New("Registry: kein Stammschlüssel")
	}
	le := binary.LittleEndian
	w := &builder{ft: uint64(now.UnixNano()/100) + 116444736000000000}
	sk := make([]byte, 0x14+len(security))
	copy(sk, "sk")
	le.PutUint32(sk[0x10:], uint32(len(security)))
	copy(sk[0x14:], security)
	w.sk = w.put(sk)
	le.PutUint32(w.at(w.sk)[4:], w.sk)
	le.PutUint32(w.at(w.sk)[8:], w.sk)
	off, err := w.key(root, none, 0)
	if err != nil {
		return nil, err
	}
	le.PutUint32(w.at(w.sk)[0xC:], w.keys)
	w.closeBin()

	h := make([]byte, pageSize)
	copy(h, "regf")
	le.PutUint32(h[4:], 1)
	le.PutUint32(h[8:], 1)
	le.PutUint64(h[0xC:], w.ft)
	le.PutUint32(h[0x14:], 1)
	le.PutUint32(h[0x18:], 5)
	le.PutUint32(h[0x20:], 1)
	le.PutUint32(h[0x24:], off)
	le.PutUint32(h[0x28:], uint32(len(w.b)))
	le.PutUint32(h[0x2C:], 1)
	copy(h[0x30:0x6E], UTF16(file))
	sum := uint32(0)
	for i := 0; i < 0x1FC; i += 4 {
		sum ^= le.Uint32(h[i:])
	}
	switch sum {
	case 0:
		sum = 1
	case none:
		sum = none - 1
	}
	le.PutUint32(h[0x1FC:], sum)
	return append(h, w.b...), nil
}
