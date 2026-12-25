package vdisk

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// VMDK: monolithicSparse, streamOptimized (komprimiert), twoGbMaxExtent*,
// monolithicFlat sowie Snapshots (Eltern über parentFileNameHint).

type vmdkSparse struct {
	f          io.ReaderAt
	capacity   int64 // Bytes
	grain      int64 // Bytes
	gtes       int64
	gd         []uint32
	gtMu       sync.Mutex
	gtCache    map[uint32][]uint32
	compressed bool
	cache      *blockCache
	parent     io.ReaderAt // für Snapshots (Basis-Extent)
	parentOff  int64
}

func parseVMDKSparse(f io.ReaderAt, fsize int64) (*vmdkSparse, []byte, error) {
	h := make([]byte, 512)
	if err := readFull(f, h, 0); err != nil || string(h[:4]) != "KDMV" {
		return nil, nil, fmt.Errorf("kein VMDK-Sparse-Extent")
	}
	gdOff := le64(h, 56)
	if gdOff == 0xFFFFFFFFFFFFFFFF && fsize >= 1536 {
		// streamOptimized: gültiger Header in der Fußzeile
		ft := make([]byte, 512)
		if readFull(f, ft, fsize-1024) == nil && string(ft[:4]) == "KDMV" {
			h = ft
			gdOff = le64(h, 56)
		}
	}
	s := &vmdkSparse{f: f, capacity: int64(le64(h, 12)) * 512, grain: int64(le64(h, 20)) * 512,
		gtes: int64(le32(h, 44)), gtCache: map[uint32][]uint32{}, cache: newCache(16)}
	s.compressed = le32(h, 8)&(1<<16) != 0
	if s.grain < 512 || s.grain > 64<<20 || s.gtes <= 0 || s.gtes > 1<<20 || s.capacity <= 0 {
		return nil, nil, fmt.Errorf("unplausible VMDK-Parameter")
	}
	ngt := (s.capacity/s.grain + s.gtes - 1) / s.gtes
	if ngt > 1<<24 {
		return nil, nil, fmt.Errorf("VMDK zu groß/beschädigt")
	}
	if gdOff > uint64(fsize)/512 || !tableFits(int64(gdOff)*512, 4*ngt, fsize) {
		return nil, nil, fmt.Errorf("VMDK-Verzeichnis liegt außerhalb der Datei (beschädigt)")
	}
	raw := make([]byte, 4*ngt)
	if err := readFull(f, raw, int64(gdOff)*512); err != nil {
		return nil, nil, err
	}
	s.gd = make([]uint32, ngt)
	for i := range s.gd {
		s.gd[i] = le32(raw, 4*i)
	}
	var desc []byte
	if dOff, dSize := int64(le64(h, 28)), int64(le64(h, 36)); dOff > 0 && dSize > 0 && dSize < 2048 {
		desc = make([]byte, dSize*512)
		if err := readFull(f, desc, dOff*512); err != nil { // sonst fehlte ein Hinweis auf das Basis-Image
			return nil, nil, err
		}
		if i := bytes.IndexByte(desc, 0); i >= 0 {
			desc = desc[:i]
		}
	}
	return s, desc, nil
}

func (s *vmdkSparse) gt(i int64) ([]uint32, error) {
	if i >= int64(len(s.gd)) || s.gd[i] == 0 {
		return nil, nil
	}
	s.gtMu.Lock()
	defer s.gtMu.Unlock()
	if t, ok := s.gtCache[uint32(i)]; ok {
		return t, nil
	}
	raw := make([]byte, 4*s.gtes)
	if err := readData(s.f, raw, int64(s.gd[i])*512); err != nil {
		return nil, err
	}
	t := make([]uint32, s.gtes)
	for k := range t {
		t[k] = le32(raw, 4*k)
	}
	if len(s.gtCache) > 4096 {
		s.gtCache = map[uint32][]uint32{}
	}
	s.gtCache[uint32(i)] = t
	return t, nil
}

func (s *vmdkSparse) readAt(p []byte, off int64) error {
	return splitBlocks(p, off, s.grain, func(g, in int64, q []byte) error {
		t, err := s.gt(g / s.gtes)
		if err != nil {
			return err
		}
		var sec uint32
		if t != nil {
			sec = t[g%s.gtes]
		}
		switch {
		case sec == 0:
			if s.parent != nil {
				return readFull(s.parent, q, s.parentOff+g*s.grain+in)
			}
			zero(q)
			return nil
		case sec == 1:
			zero(q)
			return nil
		}
		if !s.compressed {
			return readData(s.f, q, int64(sec)*512+in)
		}
		data := s.cache.get(g)
		if data == nil {
			hdr := make([]byte, 12)
			if err := readData(s.f, hdr, int64(sec)*512); err != nil {
				return err
			}
			clen := int64(le32(hdr, 8))
			if clen <= 0 || clen > 2*s.grain+4096 {
				return fmt.Errorf("VMDK: beschädigter komprimierter Grain bei Sektor %d", sec)
			}
			comp := make([]byte, clen)
			if err := readData(s.f, comp, int64(sec)*512+12); err != nil {
				return err
			}
			data = make([]byte, s.grain)
			if err := inflateAll(comp, data); err != nil {
				return fmt.Errorf("VMDK: beschädigter komprimierter Grain bei Sektor %d: %v", sec, err)
			}
			s.cache.put(g, data)
		}
		copy(q, data[in:])
		return nil
	})
}

func openVMDKSparseFile(path string, f *os.File, fsize int64) (*Device, error) {
	s, desc, err := parseVMDKSparse(f, fsize)
	if err != nil {
		return nil, err
	}
	d := &Device{kind: "VMDK", size: s.capacity, r: s, Info: "VMDK sparse"}
	if s.compressed {
		d.Info = "VMDK streamOptimized (komprimiert)"
	}
	if hint := descValue(string(desc), "parentFileNameHint"); hint != "" {
		p, err := openParent(path, hint)
		if err != nil {
			return nil, fmt.Errorf("VMDK-Snapshot: %v", err)
		}
		s.parent = p
		d.files = append(d.files, p)
		d.Info += " Snapshot (Basis: " + p.Path() + ")"
	}
	return d, nil
}

func descValue(desc, key string) string {
	re := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(key) + `\s*=\s*"?([^"\r\n]*)"?`)
	if m := re.FindStringSubmatch(desc); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// extent ist ein Abschnitt eines aus mehreren Dateien bestehenden VMDK.
type extent struct {
	start, size int64 // virtuelle Bytes
	kind        string
	r           io.ReaderAt
	off         int64
}

type multiExtent struct{ ex []extent }

func (m *multiExtent) readAt(p []byte, off int64) error {
	for len(p) > 0 {
		var e *extent
		for i := range m.ex {
			if off >= m.ex[i].start && off < m.ex[i].start+m.ex[i].size {
				e = &m.ex[i]
				break
			}
		}
		if e == nil {
			zero(p)
			return nil
		}
		n := e.start + e.size - off
		if n > int64(len(p)) {
			n = int64(len(p))
		}
		q := p[:n]
		if e.r == nil {
			zero(q)
		} else if err := readData(e.r, q, e.off+off-e.start); err != nil {
			return err
		}
		p = p[n:]
		off += n
	}
	return nil
}

var extentRe = regexp.MustCompile(`^(RW|RDONLY|NOACCESS)\s+(\d+)\s+(\w+)(?:\s+"([^"]+)")?(?:\s+(\d+))?`)

func openVMDKDescriptor(path string, f *os.File, fsize int64) (*Device, error) {
	if fsize > 1<<20 {
		return nil, fmt.Errorf("VMDK-Deskriptor zu groß")
	}
	raw := make([]byte, fsize)
	if err := readFull(f, raw, 0); err != nil {
		return nil, err
	}
	desc := string(raw)
	m := &multiExtent{}
	d := &Device{kind: "VMDK", r: m}
	var parent disk.Device
	if hint := descValue(desc, "parentFileNameHint"); hint != "" {
		p, err := openParent(path, hint)
		if err != nil {
			return nil, fmt.Errorf("VMDK-Snapshot: %v", err)
		}
		parent = p
		d.files = append(d.files, p)
	}
	var pos int64
	sc := bufio.NewScanner(strings.NewReader(desc))
	for sc.Scan() {
		mm := extentRe.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if mm == nil {
			continue
		}
		secs, _ := strconv.ParseInt(mm[2], 10, 64)
		e := extent{start: pos, size: secs * 512, kind: strings.ToUpper(mm[3])}
		file := mm[4]
		if file != "" {
			f2, err := siblingFile(path, file)
			if err != nil {
				return nil, fmt.Errorf("Extent %s: %v (Extent-Dateien müssen im selben Ordner wie die .vmdk liegen)", mm[4], err)
			}
			file = f2
		}
		switch e.kind {
		case "FLAT", "VMFS", "VMFSRAW", "VMFSRDM":
			ef, err := os.Open(file)
			if err != nil {
				return nil, fmt.Errorf("Extent %s: %v", mm[4], err)
			}
			d.files = append(d.files, ef)
			e.r = ef
			if mm[5] != "" {
				o, _ := strconv.ParseInt(mm[5], 10, 64)
				e.off = o * 512
			}
		case "SPARSE", "VMFSSPARSE", "SESPARSE":
			ef, err := os.Open(file)
			if err != nil {
				return nil, fmt.Errorf("Extent %s: %v", mm[4], err)
			}
			d.files = append(d.files, ef)
			st, _ := ef.Stat()
			sp, _, err := parseVMDKSparse(ef, st.Size())
			if err != nil {
				return nil, fmt.Errorf("Extent %s: %v (Format %s)", mm[4], err, e.kind)
			}
			if parent != nil {
				sp.parent, sp.parentOff = parent, pos
			}
			e.r = readerFunc(sp.readAt)
		case "ZERO":
		default:
			return nil, fmt.Errorf("VMDK-Extenttyp %s nicht unterstützt", e.kind)
		}
		m.ex = append(m.ex, e)
		pos += e.size
	}
	if len(m.ex) == 0 {
		return nil, fmt.Errorf("VMDK-Deskriptor ohne Extents")
	}
	d.size = pos
	d.Info = fmt.Sprintf("VMDK (%s, %d Extent(s))", descValue(desc, "createType"), len(m.ex))
	return d, nil
}

// readerFunc macht aus einer readAt-Funktion einen io.ReaderAt.
type readerFunc func(p []byte, off int64) error

func (f readerFunc) ReadAt(p []byte, off int64) (int, error) {
	if err := f(p, off); err != nil {
		return 0, err
	}
	return len(p), nil
}
