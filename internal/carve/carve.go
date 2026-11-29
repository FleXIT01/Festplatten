package carve

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"  // Registrierung
	_ "image/jpeg" // Registrierung
	_ "image/png"  // Registrierung
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Options steuern das Carving.
type Options struct {
	OutDir   string
	Formats  []Format
	Align    int64 // 0 = Sektor; 1 = jede Position
	Start    int64
	End      int64
	NoSkip   bool // eingebettete Dateien (z. B. Vorschaubilder) auch extrahieren
	MinSize  int64
	DryRun   bool
	Progress *ui.Progress
	Stop     *int32
	OnFound  func(Found)
}

// Found ist eine wiederhergestellte Datei.
type Found struct {
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
	Ext    string `json:"ext"`
	Type   string `json:"type"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Health string `json:"health,omitempty"` // "heil", "beschädigt", "teilweise" oder "" (nicht geprüft)
}

// Stats je Typ.
type Stats struct {
	Files    []Found
	PerType  map[string]int
	Bytes    int64
	Scanned  int64
	Elapsed  time.Duration
	Rejected int
}

func validateImage(src Reader, off int64, ext string) bool {
	switch ext {
	case "jpg", "png", "gif":
		b := rd(src, off, 256<<10)
		_, _, err := image.DecodeConfig(bytes.NewReader(b))
		return err == nil
	}
	return true
}

type cand struct {
	off int64
	f   *Format
}

// Run durchsucht src nach Dateien.
func Run(src disk.Device, o Options) (*Stats, error) {
	if len(o.Formats) == 0 {
		o.Formats = Formats
	}
	if o.Align == 0 {
		o.Align = int64(src.SectorSize())
	}
	if o.End <= 0 || o.End > src.Size() {
		o.End = src.Size()
	}
	if !o.DryRun {
		if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
			return nil, err
		}
	}
	st := &Stats{PerType: map[string]int{}}
	ar := disk.NewAlignedReader(src)
	t0 := time.Now()
	const chunk = 16 << 20
	maxMagic := 0
	for _, f := range o.Formats {
		if l := len(f.Magic) + f.MagicAt; l > maxMagic {
			maxMagic = l
		}
	}
	buf := disk.AlignedBuf(chunk + 4096)
	var skipUntil int64
	var manifest [][]string
	for base := o.Start / 512 * 512; base < o.End; base += chunk {
		if o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 {
			break
		}
		n := int64(chunk + 4096)
		if base+n > src.Size() {
			n = src.Size() - base
		}
		b := buf[:n]
		if err := disk.ReadFull(src, b, base); err != nil {
			ss := int64(src.SectorSize())
			for s := int64(0); s+ss <= n; s += ss {
				if disk.ReadFull(src, b[s:s+ss], base+s) != nil {
					for i := s; i < s+ss; i++ {
						b[i] = 0
					}
				}
			}
		}
		lim := int64(chunk)
		if lim > n {
			lim = n
		}
		var cs []cand
		for fi := range o.Formats {
			f := &o.Formats[fi]
			from := 0
			for {
				i := bytes.Index(b[from:], f.Magic)
				if i < 0 {
					break
				}
				pos := int64(from+i) - int64(f.MagicAt)
				from += i + 1
				if pos < 0 || pos >= lim {
					if pos >= lim {
						break
					}
					continue
				}
				abs := base + pos
				if abs%o.Align != 0 || abs < o.Start || abs >= o.End {
					continue
				}
				cs = append(cs, cand{abs, f})
			}
		}
		sort.Slice(cs, func(a, c int) bool { return cs[a].off < cs[c].off })
		for _, c := range cs {
			if !o.NoSkip && c.off < skipUntil {
				continue
			}
			max := c.f.Max
			if c.off+max > src.Size() {
				max = src.Size() - c.off
			}
			l, kind := SafeLength(c.f, ar, c.off, max)
			if l <= 0 || l < o.MinSize || !validateImage(ar, c.off, c.f.Ext) {
				st.Rejected++
				continue
			}
			ext := c.f.Ext
			if kind != "" {
				ext = kind
			}
			if ext == "riff" {
				ext = "avi"
			}
			fd := Found{Offset: c.off, Size: l, Ext: ext, Type: c.f.Name}
			if !o.DryRun {
				dir := filepath.Join(o.OutDir, c.f.Group, ext)
				_ = os.MkdirAll(dir, 0o755)
				fd.Path = filepath.Join(dir, fmt.Sprintf("f%012d.%s", c.off/512, ext))
				h, err := extract(ar, c.off, l, fd.Path)
				if err != nil {
					return st, fmt.Errorf("Schreiben von %s: %v", fd.Path, err)
				}
				fd.SHA256 = h
				fd.Health = checkHealth(fd.Path, ext)
			}
			st.Files = append(st.Files, fd)
			st.PerType[ext]++
			st.Bytes += l
			manifest = append(manifest, []string{strconv.FormatInt(fd.Offset, 10), strconv.FormatInt(fd.Size, 10), fd.Ext, fd.Type, fd.Health, fd.Path, fd.SHA256})
			if o.OnFound != nil {
				o.OnFound(fd)
			}
			if c.off+l > skipUntil {
				skipUntil = c.off + l
			}
		}
		st.Scanned = base + lim - o.Start
		if o.Progress != nil {
			o.Progress.Set(st.Scanned)
			o.Progress.SetExtra(fmt.Sprintf(" | %d Dateien (%s)", len(st.Files), ui.SI(st.Bytes)))
		}
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	st.Elapsed = time.Since(t0)
	if !o.DryRun {
		f, err := os.Create(filepath.Join(o.OutDir, "fpt-carve-bericht.csv"))
		if err == nil {
			w := csv.NewWriter(f)
			_ = w.Write([]string{"offset", "groesse", "endung", "typ", "zustand", "datei", "sha256"})
			_ = w.WriteAll(manifest)
			w.Flush()
			f.Close()
		}
	}
	return st, nil
}

func extract(src Reader, off, l int64, path string) (string, error) {
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	const bs = 4 << 20
	buf := make([]byte, bs)
	for p := int64(0); p < l; p += bs {
		n := int64(bs)
		if l-p < n {
			n = l - p
		}
		k, _ := src.ReadAt(buf[:n], off+p)
		for i := k; i < int(n); i++ {
			buf[i] = 0
		}
		h.Write(buf[:n])
		if _, err := f.Write(buf[:n]); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FormatList liefert eine lesbare Liste der Formate.
func FormatList() []string {
	var out []string
	for _, f := range Formats {
		out = append(out, fmt.Sprintf("%-6s %-10s %s", f.Ext, f.Group, f.Name))
	}
	return out
}

var _ = strings.TrimSpace

// checkHealth prüft eine extrahierte Datei auf Unversehrtheit und liefert
// "heil", "beschädigt" oder "teilweise". Nur für Formate mit billiger Prüfung.
func checkHealth(path, ext string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, _ := f.Stat()
	size := int64(0)
	if st != nil {
		size = st.Size()
	}
	switch ext {
	case "jpg", "png", "gif", "bmp":
		if _, _, err := image.Decode(f); err == nil {
			return "heil"
		}
		f.Seek(0, 0)
		if _, _, err := image.DecodeConfig(f); err == nil {
			return "teilweise" // Kopf lesbar, Bilddaten unvollständig
		}
		return "beschädigt"
	case "zip", "docx", "xlsx", "pptx", "odt", "ods", "jar", "apk", "epub":
		zr, err := zip.NewReader(f, size)
		if err != nil {
			return "beschädigt"
		}
		bad := 0
		for _, zf := range zr.File {
			rc, err := zf.Open()
			if err != nil {
				bad++
				continue
			}
			if _, err := io.Copy(io.Discard, rc); err != nil {
				bad++
			}
			rc.Close()
		}
		if bad == 0 {
			return "heil"
		}
		if bad < len(zr.File) {
			return "teilweise"
		}
		return "beschädigt"
	case "gz":
		zr, err := gzip.NewReader(f)
		if err != nil {
			return "beschädigt"
		}
		defer zr.Close()
		if _, err := io.Copy(io.Discard, zr); err != nil {
			return "teilweise"
		}
		return "heil"
	case "bz2":
		if _, err := io.Copy(io.Discard, bzip2.NewReader(f)); err != nil {
			return "teilweise"
		}
		return "heil"
	case "pdf":
		b := make([]byte, size)
		n, _ := io.ReadFull(f, b)
		if bytes.Contains(b[:n], []byte("%%EOF")) {
			return "heil"
		}
		return "teilweise" // kein %%EOF am Ende: abgeschnitten
	case "sqlite":
		h := make([]byte, 100)
		if _, err := io.ReadFull(f, h); err != nil || string(h[:16]) != "SQLite format 3\x00" {
			return "beschädigt"
		}
		ps := int64(binary.BigEndian.Uint16(h[16:]))
		if ps == 1 {
			ps = 65536
		}
		if ps >= 512 && size >= int64(binary.BigEndian.Uint32(h[28:]))*ps {
			return "heil"
		}
		return "teilweise"
	}
	return ""
}
