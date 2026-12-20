package backup

import (
	"container/list"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// Device stellt einen Stand als nur lesbares Laufwerk bereit.
type Device struct {
	r    *Repo
	s    *Snapshot
	name string

	mu    sync.Mutex
	cache map[int]*list.Element
	lru   *list.List
	max   int
}

type cacheEnt struct {
	idx int
	b   []byte
}

// OpenDevice öffnet einen Stand.
func (r *Repo) OpenDevice(s *Snapshot) *Device {
	return &Device{r: r, s: s, name: "sicherung:" + r.Dir + "@" + s.Name, cache: map[int]*list.Element{}, lru: list.New(), max: 16}
}

// Snapshot liefert den Stand hinter dem Laufwerk.
func (d *Device) Snapshot() *Snapshot { return d.s }

func (d *Device) chunk(idx int) ([]byte, error) {
	d.mu.Lock()
	if e, ok := d.cache[idx]; ok {
		d.lru.MoveToFront(e)
		b := e.Value.(*cacheEnt).b
		d.mu.Unlock()
		return b, nil
	}
	d.mu.Unlock()
	cs := int64(d.s.ChunkSize)
	ln := cs
	if off := int64(idx) * cs; off+ln > d.s.Size {
		ln = d.s.Size - off
	}
	var b []byte
	switch id := d.s.Blocks[idx]; id {
	case FreeID, ZeroID:
		return nil, nil // Nullen
	default:
		var err error
		if b, err = d.r.Get(id, int(cs)); err != nil {
			return nil, err
		}
		if int64(len(b)) != ln {
			return nil, fmt.Errorf("Block %d hat die falsche Länge", idx)
		}
	}
	d.mu.Lock()
	d.cache[idx] = d.lru.PushFront(&cacheEnt{idx, b})
	for d.lru.Len() > d.max {
		e := d.lru.Back()
		d.lru.Remove(e)
		delete(d.cache, e.Value.(*cacheEnt).idx)
	}
	d.mu.Unlock()
	return b, nil
}

func (d *Device) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negativer Offset")
	}
	if off >= d.s.Size {
		return 0, io.EOF
	}
	n := 0
	cs := int64(d.s.ChunkSize)
	for n < len(p) && off < d.s.Size {
		idx := int(off / cs)
		in := off % cs
		b, err := d.chunk(idx)
		if err != nil {
			return n, err
		}
		ln := cs
		if base := int64(idx) * cs; base+ln > d.s.Size {
			ln = d.s.Size - base
		}
		want := int64(len(p) - n)
		if want > ln-in {
			want = ln - in
		}
		if b == nil {
			zeroFill(p[n : n+int(want)])
		} else {
			copy(p[n:n+int(want)], b[in:in+want])
		}
		n += int(want)
		off += want
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func zeroFill(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func (d *Device) WriteAt([]byte, int64) (int, error) {
	return 0, errors.New("Sicherungsstände sind nur lesbar")
}
func (d *Device) Size() int64             { return d.s.Size }
func (d *Device) SectorSize() int         { return d.s.SectorSize }
func (d *Device) PhysicalSectorSize() int { return d.s.SectorSize }
func (d *Device) Sync() error             { return nil }
func (d *Device) Close() error            { return nil }
func (d *Device) Path() string            { return d.name }
func (d *Device) IsFile() bool            { return true }
func (d *Device) Direct() bool            { return false }
func (d *Device) Fd() uintptr             { return 0 }

// UnusedRanges: nicht gesicherte (freie) Bereiche – beim Zurückspielen werden sie nicht geschrieben.
func (d *Device) UnusedRanges() [][2]int64 {
	var out [][2]int64
	cs := int64(d.s.ChunkSize)
	for i, id := range d.s.Blocks {
		if id != FreeID {
			continue
		}
		off, ln := int64(i)*cs, cs
		if off+ln > d.s.Size {
			ln = d.s.Size - off
		}
		if k := len(out) - 1; k >= 0 && out[k][0]+out[k][1] == off {
			out[k][1] += ln
		} else {
			out = append(out, [2]int64{off, ln})
		}
	}
	return out
}

// ParseSpec zerlegt „sicherung:ORDNER[@STAND]“ (auch „backup:“).
func ParseSpec(spec string) (dir, sel string, ok bool) {
	for _, pre := range []string{"sicherung:", "backup:"} {
		if strings.HasPrefix(spec, pre) {
			s := strings.TrimPrefix(spec, pre)
			if i := strings.LastIndex(s, "@"); i >= 0 {
				return s[:i], s[i+1:], true
			}
			return s, "", true
		}
	}
	return "", "", false
}

// Password liefert das Kennwort für verschlüsselte Ordner (FPT_KEY, FPT_KEYFILE oder Abfrage).
var Password = func() string {
	if v := os.Getenv("FPT_KEY"); v != "" {
		return v
	}
	if f := os.Getenv("FPT_KEYFILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			return strings.TrimRight(string(b), "\r\n")
		}
	}
	return ""
}

// AskPassword fragt interaktiv (von app gesetzt).
var AskPassword func(prompt string) string

// OpenWithPassword öffnet den Ordner, fragt bei Bedarf nach dem Kennwort.
func OpenWithPassword(dir string) (*Repo, error) {
	r, err := Open(dir, Password())
	if err == ErrPassword && Password() == "" && AskPassword != nil {
		if pw := AskPassword("Kennwort der Sicherung: "); pw != "" {
			return Open(dir, pw)
		}
	}
	return r, err
}

func init() {
	open := func(spec string, o disk.OpenOptions) (disk.Device, error) {
		dir, sel, _ := ParseSpec(spec)
		r, err := OpenWithPassword(dir)
		if err != nil {
			return nil, err
		}
		s, err := r.Find(sel)
		if err != nil {
			return nil, err
		}
		return r.OpenDevice(s), nil
	}
	disk.RegisterScheme("sicherung:", open)
	disk.RegisterScheme("backup:", open)
}
