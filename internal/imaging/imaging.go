// Package imaging klont Laufwerke 1:1, erstellt (komprimierte) Images,
// stellt sie wieder her und verifiziert per SHA-256.
package imaging

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

// Meta wird neben jedem Image als .json gespeichert.
type Meta struct {
	Tool       string    `json:"tool"`
	Created    time.Time `json:"created"`
	Source     string    `json:"source"`
	Model      string    `json:"model,omitempty"`
	Serial     string    `json:"serial,omitempty"`
	Size       int64     `json:"size"`
	SectorSize int       `json:"sector_size"`
	SHA256     string    `json:"sha256"`
	Compressed bool      `json:"compressed"`
	Encrypted  bool      `json:"encrypted,omitempty"` // LUKS2-Container; SHA-256 gilt für den entschlüsselten Inhalt
	ReadErrors int64     `json:"read_errors"`
}

// Options steuern Kopiervorgänge.
type Options struct {
	BlockSize  int
	Compress   bool
	Level      int
	Sparse     bool // Null-Blöcke im Image-Ziel nicht schreiben
	Verify     bool
	SkipErrors bool // Lesefehler mit Nullen füllen statt abzubrechen
	Size       int64
	Progress   *ui.Progress
	Stop       *int32
	// Unused: freie Bereiche der Dateisysteme (absolut, sortiert, zusammengefasst) – werden nicht
	// gelesen; im Ziel bleiben sie frei (Image: Nullen, Laufwerk: alter Inhalt). Prüfsumme und
	// Verifikation werten sie als Nullen.
	Unused [][2]int64
	// ZeroFill: freie Bereiche trotzdem als Nullen schreiben – für Ziele, deren ungeschriebene
	// Bereiche keine Nullen liefern (verschlüsselte Container)
	ZeroFill bool
	// Klonen: gleichzeitige Lese-/Schreibaufträge (0 = automatisch: 4, bei Festplatten 2)
	Workers    int
	Rotational bool
	// BlockSums: Prüfsumme je Block, gleichzeitig auf mehreren Kernen, statt einer über alles. Prüft genauso
	// streng, liefert aber kein SHA256 des ganzen Laufwerks.
	BlockSums bool
	// TableLast: den ersten Block (Partitionstabelle) zuletzt schreiben (nur Laufwerke als Ziel)
	TableLast bool
	// Fortsetzen nach Abbruch: Statusdatei, HMAC-Schlüssel, Kennungen von Quelle und Ziel
	StateFile    string
	StateKey     []byte
	SrcID, DstID string
	Log          func(string)
}

// covered meldet, ob [off, off+n) vollständig in einem freien Bereich liegt.
func covered(rs [][2]int64, off, n int64) bool {
	i := sort.Search(len(rs), func(i int) bool { return rs[i][0]+rs[i][1] > off })
	return i < len(rs) && rs[i][0] <= off && off+n <= rs[i][0]+rs[i][1]
}

// Result eines Kopiervorgangs.
type Result struct {
	Bytes      int64         `json:"bytes"`
	SHA256     string        `json:"sha256"`
	Verified   bool          `json:"verified"`
	VerifyHash string        `json:"verify_sha256,omitempty"`
	ReadErrors int64         `json:"read_errors"`
	Bad        [][2]int64    `json:"bad,omitempty"` // unlesbare Bereiche der Quelle
	Skipped    int64         `json:"skipped_free_bytes,omitempty"`
	Elapsed    time.Duration `json:"elapsed"`
}

func isZero(b []byte) bool {
	for len(b) >= 8 {
		if b[0]|b[1]|b[2]|b[3]|b[4]|b[5]|b[6]|b[7] != 0 {
			return false
		}
		b = b[8:]
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func stopped(p *int32) bool { return p != nil && atomic.LoadInt32(p) != 0 }

// ---------- komprimierte Images (parallel, gzip-Multi-Member) ----------

// CreateImage schreibt src als (komprimiertes) Image nach path. Geschrieben wird in eine Zwischendatei
// neben dem Ziel; erst wenn alles (samt Verifikation) geklappt hat, ersetzt sie das Ziel. Eine vorhandene
// Datei gleichen Namens – oder die Quelle selbst – wird so nie vorzeitig gekürzt.
func CreateImage(src disk.Device, path string, o Options, meta *Meta) (*Result, error) {
	if st, err := os.Stat(path); err == nil && !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s ist keine normale Datei – Images werden nur als Datei angelegt", path)
	}
	if ss, err := os.Stat(src.Path()); err == nil {
		if ds, err := os.Stat(path); err == nil && os.SameFile(ss, ds) {
			return nil, fmt.Errorf("Quelle und Ziel sind dieselbe Datei")
		}
	}
	var res *Result
	err := atomicfile.Create(path, func(tmp string) (err error) {
		res, err = createImageTo(src, tmp, o)
		return err
	})
	if err != nil {
		return res, err
	}
	if meta != nil {
		meta.SHA256, meta.ReadErrors, meta.Size, meta.Compressed = res.SHA256, res.ReadErrors, res.Bytes, o.Compress
		if err := WriteMeta(path, meta); err != nil {
			return res, err
		}
	}
	return res, nil
}

func createImageTo(src disk.Device, path string, o Options) (*Result, error) {
	if !o.Compress {
		dst, err := disk.Open(path, disk.OpenOptions{Write: true, Create: true})
		if err != nil {
			return nil, err
		}
		o.Sparse = true
		res, err := Clone(src, dst, o)
		if cerr := dst.Close(); err == nil && cerr != nil {
			err = cerr
		}
		return res, err
	}
	return createCompressed(src, path, o)
}

func fileSize(f *os.File) int64 {
	st, err := f.Stat()
	if err != nil {
		return 0
	}
	return st.Size()
}

// WriteMeta speichert die Metadaten neben dem Image (DATEI.json).
func WriteMeta(path string, m *Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err == nil {
		err = atomicfile.Write(path+".json", b, 0o644)
	}
	if err != nil {
		return fmt.Errorf("das Image ist fertig, aber die Metadaten mit der Prüfsumme (%s.json) ließen sich nicht schreiben: %v", path, err)
	}
	return nil
}

// ReadMeta lädt Metadaten eines Images.
func ReadMeta(path string) *Meta {
	b, err := os.ReadFile(path + ".json")
	if err != nil {
		return nil
	}
	var m Meta
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

// OpenImageStream öffnet ein Image als Datenstrom (gzip, xz, zstd und bzip2 werden am
// Inhalt erkannt und beim Lesen entpackt – auch Abbilder größer als der Arbeitsspeicher).
func OpenImageStream(path string) (io.ReadCloser, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	r, kind, err := Decompress(f)
	if err != nil {
		f.Close()
		return nil, kind != "", err
	}
	return r, kind != "", nil
}

// Decompress erkennt die Kompression am Anfang von src (gzip, xz, zstd, bzip2) und liefert
// den entpackten Strom; kind ist dann "gz", "xz", "zst" bzw. "bz2", sonst leer (Daten
// unverändert). Close schließt auch src, falls es ein io.Closer ist.
func Decompress(src io.Reader) (io.ReadCloser, string, error) {
	br := bufio.NewReaderSize(src, 4<<20)
	magic, _ := br.Peek(6)
	closeSrc := func() error {
		if c, ok := src.(io.Closer); ok {
			return c.Close()
		}
		return nil
	}
	type rc struct {
		io.Reader
		io.Closer
	}
	switch kind := CompressionKind(magic); kind {
	case "gz":
		zr, err := newGzipReader(br)
		if err != nil {
			return nil, kind, err
		}
		return rc{zr, closerFunc(func() error { return zr.stop(closeSrc) })}, kind, nil
	case "xz":
		xr := xz.NewReader(br)
		return rc{xr, closerFunc(func() error { xr.Close(); return closeSrc() })}, kind, nil
	case "zst":
		zr := zstd.NewReader(br)
		return rc{zr, closerFunc(func() error { zr.Close(); return closeSrc() })}, kind, nil
	case "bz2":
		return rc{wholeReader{bzip2.NewReader(br)}, closerFunc(closeSrc)}, kind, nil
	}
	return rc{br, closerFunc(closeSrc)}, "", nil
}

// CompressionKind ordnet die ersten Bytes einer Datei einer Kompression zu ("" = keine).
func CompressionKind(magic []byte) string {
	switch {
	case len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		return "gz"
	case len(magic) >= 6 && bytes.Equal(magic[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}):
		return "xz"
	case len(magic) >= 4 && bytes.Equal(magic[:4], []byte{0x28, 0xB5, 0x2F, 0xFD}):
		return "zst"
	case len(magic) >= 4 && magic[0] == 'B' && magic[1] == 'Z' && magic[2] == 'h' && magic[3] >= '1' && magic[3] <= '9':
		return "bz2"
	}
	return ""
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// UncompressedSize liefert die Größe des entpackten Inhalts, wenn sie ohne Entpacken sicher
// bekannt ist (unkomprimiert: Dateigröße; xz: aus dem Index). ok=false: unbekannt.
func UncompressedSize(path string) (int64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, false
	}
	var magic [6]byte
	n, _ := io.ReadFull(f, magic[:])
	switch CompressionKind(magic[:n]) {
	case "":
		return st.Size(), true
	case "xz":
		if sz, err := xz.Size(f, st.Size()); err == nil {
			return sz, true
		}
	}
	return 0, false
}

// HashImage hasht den (entpackten) Inhalt eines Images.
func HashImage(path string, p *ui.Progress, stop *int32) (string, int64, error) {
	r, _, err := OpenImageStream(path)
	if err != nil {
		return "", 0, err
	}
	defer r.Close()
	h := sha256.New()
	n, err := copyProgress(h, r, p, stop)
	if p != nil {
		p.Finish()
	}
	return hex.EncodeToString(h.Sum(nil)), n, err
}

func copyProgress(w io.Writer, r io.Reader, p *ui.Progress, stop *int32) (int64, error) {
	buf := make([]byte, 4<<20)
	var n int64
	for {
		if stopped(stop) {
			return n, ErrStopped
		}
		k, err := io.ReadFull(r, buf)
		if k > 0 {
			if _, werr := w.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
			if p != nil {
				p.Set(n)
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// Restore schreibt ein Image auf ein Gerät/eine Datei.
func Restore(path string, dst disk.Device, o Options) (*Result, error) {
	r, _, err := OpenImageStream(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	size := int64(-1)
	if m := ReadMeta(path); m != nil {
		size = m.Size
	} else if sz, ok := UncompressedSize(path); ok {
		size = sz
	}
	if size > 0 && !dst.IsFile() && dst.Size() < size {
		return nil, fmt.Errorf("Ziel (%s) kleiner als Image (%s)", ui.SI(dst.Size()), ui.SI(size))
	}
	if size > 0 && dst.IsFile() {
		_ = disk.Grow(dst, size)
	}
	if o.BlockSize <= 0 {
		o.BlockSize = 4 << 20
	}
	if o.Progress != nil && size > 0 {
		o.Progress.Reset("Wiederherstellung", size)
	}
	t0 := time.Now()
	h := sha256.New()
	buf := disk.AlignedBuf(o.BlockSize)
	ss := dst.SectorSize()
	var off int64
	for {
		if stopped(o.Stop) {
			return nil, fmt.Errorf("abgebrochen")
		}
		k, rerr := io.ReadFull(r, buf)
		if k > 0 {
			h.Write(buf[:k])
			w := k
			if !dst.IsFile() && w%ss != 0 {
				w = (w + ss - 1) / ss * ss
				for i := k; i < w; i++ {
					buf[i] = 0
				}
			}
			if _, err := dst.WriteAt(buf[:w], off); err != nil {
				return nil, fmt.Errorf("Schreibfehler bei %d: %v", off, err)
			}
			off += int64(k)
			if o.Progress != nil {
				o.Progress.Set(off)
			}
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("Image lesen: %v", rerr)
		}
	}
	if err := dst.Sync(); err != nil {
		return nil, err
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res := &Result{Bytes: off, SHA256: hex.EncodeToString(h.Sum(nil)), Elapsed: time.Since(t0)}
	if m := ReadMeta(path); m != nil && m.SHA256 != "" && !strings.EqualFold(m.SHA256, res.SHA256) {
		return res, fmt.Errorf("Image beschädigt: Prüfsumme %s ≠ erwartet %s", res.SHA256, m.SHA256)
	}
	if o.Verify {
		if err := disk.FlushCache(dst); err != nil {
			return res, fmt.Errorf("Cache vor der Verifikation nicht geleert (%v) – die Verifikation wäre nicht aussagekräftig", err)
		}
		if o.Progress != nil {
			o.Progress.Reset("Verifikation", off)
		}
		vh, err := HashDevice(dst, off, o.BlockSize, o.Progress, o.Stop)
		if err != nil {
			return res, err
		}
		res.VerifyHash, res.Verified = vh, vh == res.SHA256
		if !res.Verified {
			return res, fmt.Errorf("VERIFIKATION FEHLGESCHLAGEN")
		}
	}
	return res, nil
}

var _ hash.Hash = sha256.New()
