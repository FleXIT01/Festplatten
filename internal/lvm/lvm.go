// Package lvm liest Linux-LVM2-Volumes (auch Synology SHR, QNAP und andere NAS, die LVM über
// md-RAID verwenden): physische Volumes erkennen, Metadaten lesen, logische Volumes
// (linear, gestreift, Spiegel über das erste Abbild) als nur lesbares Gerät bereitstellen.
//
// Quelle in allen Befehlen: lvm:PV1+PV2+…#LVNAME  (PV = Gerät, Image oder andere Quelle,
// z. B. lvm:raid:md:a.img,b.img#volume_1). Ohne #LVNAME: das einzige sichtbare Volume.
package lvm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

// PV ist ein erkanntes physisches Volume.
type PV struct {
	UUID     string // ohne Bindestriche
	DevSize  int64
	Metadata string // Metadatentext (neueste Fassung)
	dev      disk.Device
	name     string
}

const labelMagic = "LABELONE"

// ReadPV erkennt das LVM2-Label (in den ersten vier Sektoren) und liest die Metadaten.
func ReadPV(d disk.Device) (*PV, error) {
	head := make([]byte, 4*512)
	if _, err := d.ReadAt(head, 0); err != nil && err != io.EOF {
		return nil, err
	}
	for s := 0; s < 4; s++ {
		lb := head[s*512 : (s+1)*512]
		if string(lb[:8]) != labelMagic || string(lb[24:32]) != "LVM2 001" {
			continue
		}
		off := num.Len(binary.LittleEndian.Uint32(lb[20:]))
		if off < 32 || off+40 > 512 {
			return nil, errors.New("LVM-Label beschädigt")
		}
		ph := lb[off:]
		pv := &PV{UUID: string(bytes.TrimRight(ph[:32], "\x00")), DevSize: int64(binary.LittleEndian.Uint64(ph[32:])), dev: d}
		// Liste der Datenbereiche, dann Liste der Metadatenbereiche (je mit Null-Eintrag beendet)
		p := ph[40:]
		var mdas [][2]uint64
		for list := 0; list < 2; list++ {
			for len(p) >= 16 {
				o, sz := binary.LittleEndian.Uint64(p), binary.LittleEndian.Uint64(p[8:])
				p = p[16:]
				if o == 0 && sz == 0 {
					break
				}
				if list == 1 {
					mdas = append(mdas, [2]uint64{o, sz})
				}
			}
		}
		for _, m := range mdas {
			if txt, err := readMDA(d, int64(m[0]), int64(m[1])); err == nil && txt != "" {
				pv.Metadata = txt
				break
			}
		}
		if pv.Metadata == "" {
			return pv, errors.New("LVM-PV ohne lesbare Metadaten")
		}
		return pv, nil
	}
	return nil, errors.New("Dieses Laufwerk gehört zu keinem Linux-LVM-Verbund (kein LVM-PV)")
}

const mdaMagic = " LVM2 x[5A%r0N*>"

func readMDA(d disk.Device, off, size int64) (string, error) {
	h := make([]byte, 512)
	if _, err := d.ReadAt(h, off); err != nil {
		return "", err
	}
	if string(h[4:20]) != mdaMagic {
		return "", errors.New("Metadatenkopf fehlt")
	}
	start := int64(binary.LittleEndian.Uint64(h[24:]))
	msize := int64(binary.LittleEndian.Uint64(h[32:]))
	if start != off || msize <= 512 || msize > 1<<30 {
		msize = size
	}
	// erster Eintrag der Ortsliste: aktuelle Metadaten (Offset relativ zum Bereichsanfang)
	lo := int64(binary.LittleEndian.Uint64(h[40:]))
	ls := int64(binary.LittleEndian.Uint64(h[48:]))
	if lo == 0 || ls <= 0 || ls > 64<<20 || lo >= msize {
		return "", errors.New("keine Metadaten im Bereich")
	}
	buf := make([]byte, ls)
	first := ls
	if lo+ls > msize { // Ringpuffer: Rest beginnt nach dem Kopfsektor
		first = msize - lo
	}
	if _, err := d.ReadAt(buf[:first], off+lo); err != nil && err != io.EOF {
		return "", err
	}
	if first < ls {
		if _, err := d.ReadAt(buf[first:], off+512); err != nil && err != io.EOF {
			return "", err
		}
	}
	return string(bytes.TrimRight(buf, "\x00")), nil
}

// ---------- Metadaten (Textformat) ----------

// node ist ein Abschnitt der Metadaten: Werte und Unterabschnitte.
type node struct {
	vals  map[string]interface{} // string, int64, []interface{}
	kids  map[string]*node
	order []string
}

func newNode() *node { return &node{vals: map[string]interface{}{}, kids: map[string]*node{}} }

func (n *node) str(k string) string { s, _ := n.vals[k].(string); return s }
func (n *node) num(k string) int64  { i, _ := n.vals[k].(int64); return i }
func (n *node) list(k string) []interface{} {
	l, _ := n.vals[k].([]interface{})
	return l
}

type lexer struct {
	s string
	i int
}

func (l *lexer) skip() {
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == '#':
			for l.i < len(l.s) && l.s[l.i] != '\n' {
				l.i++
			}
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			l.i++
		default:
			return
		}
	}
}

func (l *lexer) token() string {
	l.skip()
	if l.i >= len(l.s) {
		return ""
	}
	c := l.s[l.i]
	switch c {
	case '{', '}', '[', ']', '=', ',':
		l.i++
		return string(c)
	case '"':
		j := l.i + 1
		var b strings.Builder
		for j < len(l.s) && l.s[j] != '"' {
			if l.s[j] == '\\' && j+1 < len(l.s) {
				j++
			}
			b.WriteByte(l.s[j])
			j++
		}
		l.i = j + 1
		return "\"" + b.String()
	}
	j := l.i
	for j < len(l.s) && !strings.ContainsRune(" \t\r\n{}[]=,#\"", rune(l.s[j])) {
		j++
	}
	t := l.s[l.i:j]
	l.i = j
	return t
}

func value(t string) interface{} {
	if strings.HasPrefix(t, "\"") {
		return t[1:]
	}
	var n int64
	if _, err := fmt.Sscan(t, &n); err == nil {
		return n
	}
	return t
}

func parseBlock(l *lexer, depth int) (*node, error) {
	n := newNode()
	if depth > 16 {
		return nil, errors.New("LVM-Metadaten zu tief verschachtelt")
	}
	for {
		t := l.token()
		if t == "" || t == "}" {
			return n, nil
		}
		name := strings.TrimPrefix(t, "\"")
		switch op := l.token(); op {
		case "{":
			k, err := parseBlock(l, depth+1)
			if err != nil {
				return nil, err
			}
			n.kids[name] = k
			n.order = append(n.order, name)
		case "=":
			v := l.token()
			if v == "[" {
				var arr []interface{}
				for {
					x := l.token()
					if x == "]" || x == "" {
						break
					}
					if x == "," {
						continue
					}
					arr = append(arr, value(x))
				}
				n.vals[name] = arr
			} else {
				n.vals[name] = value(v)
			}
		default:
			return nil, fmt.Errorf("LVM-Metadaten: unerwartet %q nach %q", op, name)
		}
	}
}

// ---------- Volumegruppe ----------

// Segment ist ein Abschnitt eines logischen Volumes.
type Segment struct {
	Start, Count int64 // in Extents
	Type         string
	StripeSize   int64 // Bytes
	Stripes      []Stripe
	Sub          string // raid1/mirror: Name des gelesenen Abbild-Volumes
}

// Stripe ist ein Teil eines Segments auf einem PV.
type Stripe struct {
	PV     string // pv0, pv1 …
	Extent int64
}

// LV ist ein logisches Volume.
type LV struct {
	Name     string
	ID       string // ohne Bindestriche
	Visible  bool
	Segments []Segment
	Extents  int64
}

// VG ist eine Volumegruppe mit den gefundenen PVs.
type VG struct {
	Name       string
	ID         string // ohne Bindestriche
	ExtentSize int64  // Bytes
	PVs        map[string]*pvInfo
	LVs        map[string]*LV
}

type pvInfo struct {
	ID      string
	PEStart int64 // Bytes
	PECount int64
	dev     disk.Device
	name    string
}

// Open liest die PVs (Geräte bzw. Images) und setzt die Volumegruppe zusammen.
func Open(devs []disk.Device, names []string) (*VG, error) {
	var newest *node
	var newestSeq int64 = -1
	byUUID := map[string]int{}
	for i, d := range devs {
		pv, err := ReadPV(d)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", names[i], err)
		}
		byUUID[pv.UUID] = i
		root, err := parseBlock(&lexer{s: pv.Metadata}, 0)
		if err != nil {
			return nil, err
		}
		for _, k := range root.order {
			if vg := root.kids[k]; vg.vals["extent_size"] != nil && vg.num("seqno") > newestSeq {
				vg.vals["_name"] = k
				newest, newestSeq = vg, vg.num("seqno")
			}
		}
	}
	if newest == nil {
		return nil, errors.New("keine Volumegruppe in den LVM-Metadaten")
	}
	vg := &VG{Name: newest.str("_name"), ID: strings.ReplaceAll(newest.str("id"), "-", ""), ExtentSize: newest.num("extent_size") * 512, PVs: map[string]*pvInfo{}, LVs: map[string]*LV{}}
	if vg.ExtentSize <= 0 {
		return nil, errors.New("LVM: ungültige Extent-Größe")
	}
	if pvs := newest.kids["physical_volumes"]; pvs != nil {
		for _, k := range pvs.order {
			p := pvs.kids[k]
			pi := &pvInfo{ID: strings.ReplaceAll(p.str("id"), "-", ""), PEStart: p.num("pe_start") * 512, PECount: p.num("pe_count")}
			if i, ok := byUUID[pi.ID]; ok {
				pi.dev, pi.name = devs[i], names[i]
			}
			vg.PVs[k] = pi
		}
	}
	if lvs := newest.kids["logical_volumes"]; lvs != nil {
		for _, k := range lvs.order {
			n := lvs.kids[k]
			lv := &LV{Name: k, ID: strings.ReplaceAll(n.str("id"), "-", "")}
			for _, s := range n.list("status") {
				if s == "VISIBLE" {
					lv.Visible = true
				}
			}
			for i := int64(1); i <= n.num("segment_count"); i++ {
				sn := n.kids[fmt.Sprintf("segment%d", i)]
				if sn == nil {
					return nil, fmt.Errorf("LVM: %s ohne segment%d", k, i)
				}
				seg := Segment{Start: sn.num("start_extent"), Count: sn.num("extent_count"), Type: sn.str("type"), StripeSize: sn.num("stripe_size") * 512}
				st := sn.list("stripes")
				for j := 0; j+1 < len(st); j += 2 {
					pv, _ := st[j].(string)
					ext, _ := st[j+1].(int64)
					seg.Stripes = append(seg.Stripes, Stripe{PV: pv, Extent: ext})
				}
				switch seg.Type {
				case "raid1": // raids = [rmeta_0, rimage_0, rmeta_1, rimage_1 …]
					if r := sn.list("raids"); len(r) >= 2 {
						seg.Sub, _ = r[1].(string)
					}
				case "mirror":
					if r := sn.list("mirrors"); len(r) >= 1 {
						seg.Sub, _ = r[0].(string)
					}
				}
				if e := seg.Start + seg.Count; e > lv.Extents {
					lv.Extents = e
				}
				lv.Segments = append(lv.Segments, seg)
			}
			vg.LVs[k] = lv
		}
	}
	return vg, nil
}

// Visible liefert die Namen der sichtbaren Volumes, sortiert.
func (vg *VG) Visible() []string {
	var out []string
	for n, lv := range vg.LVs {
		if lv.Visible {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// Missing liefert die PVs der Gruppe, die nicht angegeben wurden.
func (vg *VG) Missing() []string {
	var out []string
	for k, p := range vg.PVs {
		if p.dev == nil {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// DMTable beschreibt ein Volume so, wie es dmsetup unter Linux braucht, samt der Kennung, an der LVM es erkennt. Geht nur
// bei Volumes, die einfach auf den Laufwerken liegen.
func (vg *VG) DMTable(name string) (table, id string, err error) {
	if _, err := vg.Volume(name); err != nil {
		return "", "", err
	}
	lv := vg.LVs[name]
	ext := vg.ExtentSize / 512
	at := func(s Stripe) string {
		p := vg.PVs[s.PV]
		return fmt.Sprintf("%s %d", p.name, p.PEStart/512+s.Extent*ext)
	}
	next := int64(0)
	segs := append([]Segment(nil), lv.Segments...)
	sort.Slice(segs, func(i, j int) bool { return segs[i].Start < segs[j].Start })
	for _, s := range segs {
		if s.Type != "striped" && s.Type != "linear" || s.Start != next {
			return "", "", fmt.Errorf("LVM: Segmenttyp %q von %s wird nicht unterstützt (linear, striped, raid1, mirror)", s.Type, name)
		}
		next += s.Count
		table += fmt.Sprintf("%d %d ", s.Start*ext, s.Count*ext)
		if len(s.Stripes) == 1 {
			table += "linear " + at(s.Stripes[0]) + "\n"
			continue
		}
		table += fmt.Sprintf("striped %d %d", len(s.Stripes), s.StripeSize/512)
		for _, x := range s.Stripes {
			table += " " + at(x)
		}
		table += "\n"
	}
	return table, "LVM-" + vg.ID + lv.ID, nil
}

// Volume öffnet ein logisches Volume als nur lesbares Gerät.
func (vg *VG) Volume(name string) (*Volume, error) {
	lv := vg.LVs[name]
	if lv == nil {
		return nil, fmt.Errorf("logisches Volume %q nicht gefunden (vorhanden: %s)", name, strings.Join(vg.Visible(), ", "))
	}
	for _, s := range lv.Segments {
		switch s.Type {
		case "striped", "linear":
			if len(s.Stripes) == 0 || (len(s.Stripes) > 1 && s.StripeSize <= 0) {
				return nil, fmt.Errorf("LVM: Segment von %s unvollständig", name)
			}
			for _, st := range s.Stripes {
				p := vg.PVs[st.PV]
				if p == nil || p.dev == nil {
					return nil, fmt.Errorf("LVM: %s braucht das fehlende PV %s – alle PVs der Gruppe angeben (fehlend: %s)", name, st.PV, strings.Join(vg.Missing(), ", "))
				}
			}
		case "raid1", "mirror":
			if _, err := vg.Volume(s.Sub); err != nil {
				return nil, fmt.Errorf("LVM-Spiegel %s: %v", name, err)
			}
		case "thin", "thin-pool":
			return nil, fmt.Errorf("LVM: %s ist ein Thin-Volume – wird (noch) nicht unterstützt", name)
		default:
			return nil, fmt.Errorf("LVM: Segmenttyp %q von %s wird nicht unterstützt (linear, striped, raid1, mirror)", s.Type, name)
		}
	}
	return &Volume{vg: vg, lv: lv, size: lv.Extents * vg.ExtentSize}, nil
}

// Volume ist ein geöffnetes logisches Volume.
type Volume struct {
	vg   *VG
	lv   *LV
	size int64
	devs []disk.Device // zum Schließen (nur bei Open über das Schema)
}

func (v *Volume) ReadAt(p []byte, off int64) (int, error) {
	if off >= v.size {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && off < v.size {
		k, err := v.readOnce(p[n:], off)
		n += k
		off += int64(k)
		if err != nil {
			return n, err
		}
		if k == 0 {
			break
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// readOnce liest bis zur nächsten Grenze (Segment bzw. Streifen).
func (v *Volume) readOnce(p []byte, off int64) (int, error) {
	es := v.vg.ExtentSize
	ext := off / es
	for _, s := range v.lv.Segments {
		if ext < s.Start || ext >= s.Start+s.Count {
			continue
		}
		in := off - s.Start*es // Offset im Segment
		segEnd := s.Count * es
		if s.Type == "raid1" || s.Type == "mirror" {
			sub, err := v.vg.Volume(s.Sub)
			if err != nil {
				return 0, err
			}
			l := min64(int64(len(p)), segEnd-in)
			return sub.ReadAt(p[:l], in)
		}
		var st Stripe
		var pos, l int64
		if len(s.Stripes) == 1 {
			st, pos, l = s.Stripes[0], in, segEnd-in
		} else {
			n := int64(len(s.Stripes))
			chunk := in / s.StripeSize
			st = s.Stripes[chunk%n]
			pos = (chunk/n)*s.StripeSize + in%s.StripeSize
			l = s.StripeSize - in%s.StripeSize
		}
		l = min64(l, int64(len(p)))
		pv := v.vg.PVs[st.PV]
		k, err := pv.dev.ReadAt(p[:l], pv.PEStart+st.Extent*es+pos)
		if err == io.EOF && int64(k) == l {
			err = nil
		}
		return k, err
	}
	return 0, fmt.Errorf("LVM: Extent %d von %s ist keinem Segment zugeordnet", ext, v.lv.Name)
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func (v *Volume) WriteAt([]byte, int64) (int, error) {
	return 0, errors.New("LVM-Volumes sind nur lesbar – Inhalt mit 'fpt image create' sichern")
}
func (v *Volume) Size() int64             { return v.size }
func (v *Volume) SectorSize() int         { return 512 }
func (v *Volume) PhysicalSectorSize() int { return 512 }
func (v *Volume) Sync() error             { return nil }
func (v *Volume) Path() string            { return "lvm:" + v.vg.Name + "/" + v.lv.Name }
func (v *Volume) IsFile() bool            { return true }
func (v *Volume) Direct() bool            { return false }
func (v *Volume) Fd() uintptr             { return 0 }
func (v *Volume) Close() error {
	for _, d := range v.devs {
		d.Close()
	}
	v.devs = nil
	return nil
}

// ParseSpec zerlegt „lvm:PV1+PV2#LV“ in Mitglieder und Volume-Namen.
func ParseSpec(spec string) (members []string, lv string, err error) {
	s := strings.TrimPrefix(spec, "lvm:")
	if i := strings.LastIndex(s, "#"); i >= 0 {
		s, lv = s[:i], s[i+1:]
	}
	for _, m := range strings.Split(s, "+") {
		if m = strings.TrimSpace(m); m != "" {
			members = append(members, m)
		}
	}
	if len(members) == 0 {
		return nil, "", errors.New("LVM-Angabe: lvm:PV1+PV2…#VOLUME")
	}
	return members, lv, nil
}

// OpenSpec öffnet eine Quelle „lvm:…“.
func OpenSpec(spec string, open func(string) (disk.Device, error)) (*Volume, *VG, error) {
	members, name, err := ParseSpec(spec)
	if err != nil {
		return nil, nil, err
	}
	var devs []disk.Device
	closeAll := func() {
		for _, d := range devs {
			d.Close()
		}
	}
	for _, m := range members {
		d, err := open(m)
		if err != nil {
			closeAll()
			return nil, nil, err
		}
		devs = append(devs, d)
	}
	vg, err := Open(devs, members)
	if err != nil {
		closeAll()
		return nil, nil, err
	}
	if name == "" {
		vis := vg.Visible()
		if len(vis) != 1 {
			closeAll()
			return nil, vg, fmt.Errorf("Volumegruppe %s hat %d Volumes – eines mit #NAME wählen: %s", vg.Name, len(vis), strings.Join(vis, ", "))
		}
		name = vis[0]
	}
	v, err := vg.Volume(name)
	if err != nil {
		closeAll()
		return nil, vg, err
	}
	v.devs = devs
	return v, vg, nil
}

func init() {
	disk.RegisterScheme("lvm:", func(spec string, o disk.OpenOptions) (disk.Device, error) {
		v, _, err := OpenSpec(spec, func(p string) (disk.Device, error) { return disk.Open(p, disk.OpenOptions{}) })
		return v, err
	})
}
