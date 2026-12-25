// Package vdisk liest virtuelle und forensische Datenträgerformate
// (VHD, VHDX, VMDK, QCOW2, VDI, EnCase E01/Ex01, Apple DMG) als normales Laufwerk.
// Durch Registrierung in internal/disk funktionieren alle fpt-Befehle
// (Undelete, Carving, Partitionssuche, Klonen …) direkt auf diesen Dateien.
package vdisk

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// ErrReadOnly: virtuelle Datenträger werden nur gelesen.
var ErrReadOnly = errors.New("virtuelle Datenträger werden nur gelesen – zuerst mit 'fpt image create' in ein Roh-Image umwandeln")

// impl ist ein Formatleser für den virtuellen Adressraum.
type impl interface {
	readAt(p []byte, off int64) error // liest exakt len(p) Bytes innerhalb von [0, size)
}

// parallelImpl: Leser, die mehrere readAt gleichzeitig vertragen. Wichtig bei komprimierten Formaten, dort
// rechnet sonst nur ein Kern.
type parallelImpl interface{ parallelReads() }

func (*ewf) parallelReads()        {}
func (*ewf2) parallelReads()       {}
func (*dmg) parallelReads()        {}
func (*qcow2) parallelReads()      {}
func (*vmdkSparse) parallelReads() {}

// Device ist ein geöffneter virtueller Datenträger.
type Device struct {
	path   string
	kind   string
	size   int64
	sector int
	r      impl
	files  []io.Closer
	mu     sync.Mutex
	Info   string
}

// Kind liefert das Format (z. B. "VHDX").
func (d *Device) Kind() string { return d.kind }

func (d *Device) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negativer Offset")
	}
	if off >= d.size {
		return 0, io.EOF
	}
	n := len(p)
	var err error
	if off+int64(n) > d.size {
		n = int(d.size - off)
		err = io.EOF
	}
	if _, ok := d.r.(parallelImpl); !ok {
		d.mu.Lock()
		defer d.mu.Unlock()
	}
	rerr := d.r.readAt(p[:n], off)
	if rerr != nil {
		return 0, rerr
	}
	return n, err
}

func (d *Device) WriteAt(p []byte, off int64) (int, error) { return 0, ErrReadOnly }
func (d *Device) Size() int64                              { return d.size }
func (d *Device) SectorSize() int                          { return d.sector }
func (d *Device) PhysicalSectorSize() int                  { return d.sector }
func (d *Device) Sync() error                              { return nil }
func (d *Device) Path() string                             { return d.path }
func (d *Device) IsFile() bool                             { return true }
func (d *Device) Direct() bool                             { return false }
func (d *Device) Fd() uintptr                              { return 0 }
func (d *Device) Close() error {
	for _, f := range d.files {
		f.Close()
	}
	return nil
}

// tableFits: eine Tabelle aus dem Header kann nicht größer als die Datei sein und
// muss in ihr beginnen. So bestimmt die Dateigröße – nicht ein Header-Feld –, wie
// viel Speicher angelegt wird. Das Ende darf fehlen (abgeschnittene Images).
func tableFits(off, n, fsize int64) bool {
	return off >= 0 && n >= 0 && off < fsize && n <= fsize
}

// errCut: Laut Tabelle liegen dort Daten, die Datei ist aber schon zu Ende – etwa halb kopiert.
var errCut = errors.New("Image unvollständig: die Datei endet vor diesen Daten")

// readData liest Daten, die in der Datei stehen müssen. Beginnt der Bereich hinter ihrem Ende, ist das ein Fehler
// und kein Leerraum; nur das letzte Stück darf kürzer sein (manche Programme füllen es nicht auf).
func readData(r io.ReaderAt, p []byte, off int64) error {
	n, err := r.ReadAt(p, off)
	switch {
	case n == len(p):
		return nil
	case err != nil && err != io.EOF:
		return err
	case n == 0:
		return errCut
	}
	zero(p[n:])
	return nil
}

// readFull liest Verwaltungsdaten; Bereiche hinter dem Dateiende sind Null.
func readFull(r io.ReaderAt, p []byte, off int64) error {
	n, err := r.ReadAt(p, off)
	if n == len(p) {
		return nil
	}
	if err == io.EOF || err == nil {
		for i := n; i < len(p); i++ {
			p[i] = 0
		}
		return nil
	}
	return err
}

func zero(p []byte) {
	for i := range p {
		p[i] = 0
	}
}

// Open öffnet eine Datei als virtuellen Datenträger (nil, false, nil wenn unbekannt).
func Open(path string) (disk.Device, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, false, err
	}
	d, ok, err := detect(path, f, st.Size())
	if !ok || err != nil {
		f.Close()
	}
	return d, ok, err
}

func detect(path string, f *os.File, size int64) (disk.Device, bool, error) {
	head := make([]byte, 512)
	n, _ := f.ReadAt(head, 0)
	head = head[:n]
	var dev *Device
	var err error
	switch {
	case n >= 8 && string(head[:8]) == "vhdxfile":
		dev, err = openVHDX(path, f, size)
	case n >= 4 && string(head[:4]) == "QFI\xfb":
		dev, err = openQCOW2(path, f, size)
	case n >= 4 && string(head[:4]) == "KDMV":
		dev, err = openVMDKSparseFile(path, f, size)
	case n >= 21 && strings.HasPrefix(string(head), "# Disk DescriptorFile"):
		dev, err = openVMDKDescriptor(path, f, size)
	case n >= 0x48 && head[0x40] == 0x7F && head[0x41] == 0x10 && head[0x42] == 0xDA && head[0x43] == 0xBE:
		dev, err = openVDI(path, f, size)
	case n >= 8 && string(head[:8]) == "EVF2\r\n\x81\x00":
		dev, err = openEWF2(path, f, size)
	case n >= 8 && string(head[:8]) == "EVF\x09\x0d\x0a\xff\x00":
		dev, err = openEWF(path, f, size)
	case n >= 8 && string(head[:8]) == "conectix":
		dev, err = openVHD(path, f, size) // dynamische VHD (Fußzeilenkopie am Anfang)
	default:
		if size >= 512 {
			tail := make([]byte, 512)
			if k, _ := f.ReadAt(tail, size-512); k == 512 && string(tail[:8]) == "conectix" {
				dev, err = openVHD(path, f, size)
				break
			}
			if isDMG(f, size) {
				dev, err = openDMG(path, f, size)
				break
			}
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%s: %v", filepath.Base(path), err)
	}
	if dev.size <= 0 || dev.size > 1<<56 {
		dev.Close()
		return nil, false, fmt.Errorf("%s: unplausible virtuelle Größe %d (beschädigter Header)", filepath.Base(path), dev.size)
	}
	if dev.sector == 0 {
		dev.sector = 512
	}
	dev.path = path
	dev.files = append([]io.Closer{f}, dev.files...)
	return dev, true, nil
}

func init() {
	disk.RegisterOpener(func(path string, f *os.File, size int64) (disk.Device, bool, error) {
		return detect(path, f, size)
	})
}

// bases sind ausdrücklich angegebene Basis-/Elterndateien (fpt --basis DATEI, auch mehrfach;
// in Unterprozessen über FPT_BASIS). Sie gelten nur, weil der Benutzer sie selbst gewählt hat –
// Pfade aus Image-Headern bleiben auf den Ordner des Images beschränkt.
var (
	basesMu sync.Mutex
	bases   []string
)

// SetBases legt die ausdrücklich angegebenen Basisdateien fest. Erlaubt sind nur normale Dateien.
func SetBases(paths []string) error {
	var ok []string
	for _, p := range paths {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		st, err := os.Stat(p)
		if err != nil {
			return fmt.Errorf("Basisdatei %s: %v", p, err)
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("Basisdatei %s ist keine normale Datei", p)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		ok = append(ok, abs)
	}
	basesMu.Lock()
	bases = ok
	basesMu.Unlock()
	return nil
}

// explicitBase wählt aus den angegebenen Basisdateien die passende für child: zuerst nach dem
// Dateinamen im Header, sonst – wenn genau eine Basis angegeben ist – diese (aber nie child selbst).
func explicitBase(child string, names []string) string {
	basesMu.Lock()
	list := append([]string(nil), bases...)
	basesMu.Unlock()
	if len(list) == 0 {
		return ""
	}
	cst, _ := os.Stat(child)
	usable := list[:0:0]
	for _, b := range list {
		if bst, err := os.Stat(b); err == nil && (cst == nil || !os.SameFile(cst, bst)) {
			usable = append(usable, b)
		}
	}
	for _, n := range names {
		n = strings.ReplaceAll(n, "\\", "/")
		if i := strings.LastIndex(n, "/"); i >= 0 {
			n = n[i+1:]
		}
		for _, b := range usable {
			if n != "" && strings.EqualFold(filepath.Base(b), n) {
				return b
			}
		}
	}
	if len(list) == 1 && len(usable) == 1 {
		return usable[0]
	}
	return ""
}

// openParent öffnet einen Eltern-/Basisdatenträger: eine ausdrücklich angegebene Basisdatei
// (--basis) oder eine gleichnamige Datei im Ordner des Kindes.
func openParent(child string, names ...string) (disk.Device, error) {
	if b := explicitBase(child, names); b != "" {
		return disk.Open(b, disk.OpenOptions{})
	}
	for _, n := range names {
		if n == "" {
			continue
		}
		if c, err := siblingFile(child, n); err == nil {
			return disk.Open(c, disk.OpenOptions{})
		}
	}
	return nil, fmt.Errorf("Basis-/Elterndatei nicht gefunden – sie muss im selben Ordner wie %s liegen oder mit --basis DATEI angegeben werden (gesucht: %s)", filepath.Base(child), strings.Join(names, ", "))
}

// siblingFile löst einen Dateinamen aus einem Image-Header (Extent, Eltern-/
// Basisdatei) auf. Erlaubt ist nur eine normale Datei direkt im Ordner des
// Images: Verzeichnisanteile (absolut, ../, Windows-Pfade) werden verworfen,
// Gerätedateien und Ordner abgelehnt. Ein manipuliertes Image kann so weder
// /dev/sda noch fremde Dateien in den Lesezugriff ziehen.
func siblingFile(child, name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if len(name) >= 2 && name[1] == ':' { // „C:basis.vhd“
		name = name[2:]
	}
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("ungültiger Dateiname %q", name)
	}
	dir := filepath.Dir(child)
	p := filepath.Join(dir, name)
	if r, err := filepath.Rel(dir, p); err != nil || r != name {
		return "", fmt.Errorf("Datei %q liegt nicht im Ordner des Images", name)
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s ist keine normale Datei", p)
	}
	return p, nil
}

// blockCache hält zuletzt entpackte Blöcke (für komprimierte Formate).
type blockCache struct {
	mu   sync.Mutex
	keys []int64
	vals map[int64][]byte
	max  int
}

func newCache(n int) *blockCache { return &blockCache{vals: map[int64][]byte{}, max: n} }

func (c *blockCache) get(k int64) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.vals[k]
}

func (c *blockCache) put(k int64, v []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.vals[k]; ok {
		return
	}
	if len(c.keys) >= c.max {
		delete(c.vals, c.keys[0])
		c.keys = c.keys[1:]
	}
	c.keys = append(c.keys, k)
	c.vals[k] = v
}

// splitBlocks ruft fn für jeden Block-Abschnitt von [off, off+len(p)) auf.
func splitBlocks(p []byte, off int64, bs int64, fn func(blk int64, inBlk int64, q []byte) error) error {
	if bs <= 0 { // beschädigte/unplausible Blockgröße – nicht rechnen (Division/negative Länge)
		return fmt.Errorf("ungültige Blockgröße %d", bs)
	}
	for len(p) > 0 {
		blk := off / bs
		in := off % bs
		n := bs - in
		if n > int64(len(p)) {
			n = int64(len(p))
		}
		if err := fn(blk, in, p[:n]); err != nil {
			return err
		}
		p = p[n:]
		off += n
	}
	return nil
}
