package fsx

import (
	"encoding/binary"
	"errors"
)

// nvList ist eine dekodierte ZFS-Namensliste (XDR-kodiert in den Vdev-Labels).
// Werte: uint64, string, bool, []uint64, nvList, []nvList (andere Typen werden übersprungen).
type nvList map[string]interface{}

func (n nvList) u64(k string) (uint64, bool) {
	v, ok := n[k].(uint64)
	return v, ok
}

func (n nvList) str(k string) string {
	s, _ := n[k].(string)
	return s
}

func (n nvList) list(k string) nvList {
	l, _ := n[k].(nvList)
	return l
}

func (n nvList) lists(k string) []nvList {
	l, _ := n[k].([]nvList)
	return l
}

type xdrReader struct {
	b   []byte
	p   int
	err bool
}

func (x *xdrReader) u32() uint32 {
	if x.err || x.p+4 > len(x.b) {
		x.err = true
		return 0
	}
	v := binary.BigEndian.Uint32(x.b[x.p:])
	x.p += 4
	return v
}

func (x *xdrReader) u64() uint64 {
	if x.err || x.p+8 > len(x.b) {
		x.err = true
		return 0
	}
	v := binary.BigEndian.Uint64(x.b[x.p:])
	x.p += 8
	return v
}

func (x *xdrReader) str() string {
	n := int(x.u32())
	if x.err || n < 0 || n > len(x.b)-x.p {
		x.err = true
		return ""
	}
	s := string(x.b[x.p : x.p+n])
	x.p += (n + 3) &^ 3
	if x.p > len(x.b) {
		x.err = true
	}
	return s
}

// parseNVList dekodiert eine gepackte nvlist (4-Byte-Kopf: Kodierung, Endian, 2 reserviert).
func parseNVList(b []byte) (nvList, error) {
	if len(b) < 8 || b[0] != 1 { // NV_ENCODE_XDR
		return nil, errors.New("ZFS: keine XDR-nvlist")
	}
	x := &xdrReader{b: b, p: 4}
	l := x.nvlist(0)
	if x.err || l == nil {
		return nil, errors.New("ZFS: nvlist beschädigt")
	}
	return l, nil
}

func (x *xdrReader) nvlist(depth int) nvList {
	if depth > 16 {
		x.err = true
		return nil
	}
	x.u32() // Version
	x.u32() // nvflag
	out := nvList{}
	for i := 0; i < 1<<16 && !x.err; i++ {
		start := x.p
		enc := int(x.u32())
		dec := x.u32()
		if enc == 0 && dec == 0 {
			return out
		}
		if enc < 16 || enc > len(x.b)-start {
			x.err = true
			return nil
		}
		name := x.str()
		typ := x.u32()
		nel := int(x.u32())
		if nel < 0 || nel > 1<<20 {
			x.err = true
			return nil
		}
		switch typ {
		case 1: // BOOLEAN (ohne Wert)
			out[name] = true
		case 21: // BOOLEAN_VALUE
			out[name] = x.u32() != 0
		case 2, 3, 4, 5, 6, 22, 23: // BYTE, INT16/32, UINT16/32, INT8, UINT8 (XDR: je 4 Byte)
			out[name] = uint64(x.u32())
		case 7, 8, 18: // INT64, UINT64, HRTIME
			out[name] = x.u64()
		case 9: // STRING
			out[name] = x.str()
		case 15, 16: // INT64_ARRAY, UINT64_ARRAY
			a := make([]uint64, 0, nel)
			for j := 0; j < nel && !x.err; j++ {
				a = append(a, x.u64())
			}
			out[name] = a
		case 19: // NVLIST
			out[name] = x.nvlist(depth + 1)
			continue // eingebettete Listen folgen dem Paar, Größe nicht in enc
		case 20: // NVLIST_ARRAY
			a := make([]nvList, 0, nel)
			for j := 0; j < nel && !x.err; j++ {
				a = append(a, x.nvlist(depth+1))
			}
			out[name] = a
			continue
		}
		x.p = start + enc
	}
	if x.err {
		return nil
	}
	return out
}
