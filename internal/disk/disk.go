// Package disk kapselt den plattformübergreifenden Rohzugriff auf Laufwerke
// (Block-Devices, PhysicalDrive-Handles, /dev/rdisk) sowie Image-Dateien.
package disk

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"unsafe"
)

// PartInfo beschreibt eine Partition, wie sie das Betriebssystem sieht.
type PartInfo struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Start       int64    `json:"start"`
	Size        int64    `json:"size"`
	Mountpoints []string `json:"mountpoints,omitempty"`
}

// Info beschreibt ein physisches Laufwerk.
type Info struct {
	Path            string     `json:"path"`
	RawPath         string     `json:"raw_path,omitempty"`
	Name            string     `json:"name"`
	Index           int        `json:"index"`
	Model           string     `json:"model"`
	Vendor          string     `json:"vendor,omitempty"`
	Serial          string     `json:"serial,omitempty"`
	Firmware        string     `json:"firmware,omitempty"`
	Size            int64      `json:"size"`
	LogicalSector   int        `json:"logical_sector"`
	PhysicalSector  int        `json:"physical_sector"`
	Transport       string     `json:"transport"`
	Rotational      bool       `json:"rotational"`
	RotationalKnown bool       `json:"rotational_known"`
	Removable       bool       `json:"removable"`
	System          bool       `json:"system"`
	SystemReason    string     `json:"system_reason,omitempty"`
	Partitions      []PartInfo `json:"partitions,omitempty"`
	Mounts          []string   `json:"mounts,omitempty"`
	Holders         []string   `json:"holders,omitempty"`
	// Virtual: kein eigenes Gerät, sondern eine eingebundene Datei – unter Linux Loop-Geräte (z. B. jedes
	// installierte Snap-Paket), unter Windows eingehängte VHD/VHDX, unter macOS eingehängte Abbilder (DMG).
	// Solche Einträge blendet die Übersicht standardmäßig aus (siehe Visible).
	Virtual bool `json:"virtual,omitempty"`
	// Driver: Treiber des Speicher-Controllers (Linux: proc_name des SCSI-Hosts, z. B. megaraid_sas).
	Driver string `json:"driver,omitempty"`
	// Instance: Kennung dieses einen Ansteckens. Sie ändert sich, sobald das Laufwerk ab- und wieder angesteckt
	// wird – so lassen sich auch baugleiche Sticks ohne Seriennummer nicht verwechseln. Leer, wenn unbekannt.
	Instance string `json:"instance,omitempty"`
}

// Visible liefert die anzuzeigenden Laufwerke: echte Laufwerke immer, virtuelle (Loop/Snap, eingehängte
// Abbilder) nur mit all – und dann hinter den echten. hidden zählt die ausgeblendeten Einträge.
// Die Reihenfolge innerhalb beider Gruppen bleibt erhalten.
func Visible(list []Info, all bool) (shown []Info, hidden int) {
	shown = make([]Info, 0, len(list))
	var virt []Info
	for _, d := range list {
		if d.Virtual {
			virt = append(virt, d)
			continue
		}
		shown = append(shown, d)
	}
	if !all {
		return shown, len(virt)
	}
	return append(shown, virt...), 0
}

// MediaType gibt eine lesbare Medienart zurück.
func (i *Info) MediaType() string {
	switch {
	case i.Transport == "nvme":
		return "NVMe-SSD"
	case i.Transport == "file":
		return "Image-Datei"
	case i.Virtual, i.Transport == "virtual":
		return "virtuell"
	case i.RotationalKnown && i.Rotational:
		return "HDD"
	case i.RotationalKnown && !i.Rotational:
		if i.Transport == "usb" || i.Transport == "mmc" || i.Removable {
			return "Flash"
		}
		return "SSD"
	}
	return "unbekannt"
}

// IsSSD liefert true für Flash-basierte Medien.
func (i *Info) IsSSD() bool {
	m := i.MediaType()
	return m == "SSD" || m == "NVMe-SSD" || m == "Flash"
}

// Device ist ein geöffnetes Laufwerk oder Image.
type Device interface {
	ReadAt(p []byte, off int64) (int, error)
	WriteAt(p []byte, off int64) (int, error)
	Size() int64
	SectorSize() int
	PhysicalSectorSize() int
	Sync() error
	Close() error
	Path() string
	IsFile() bool
	Direct() bool
	// Fd liefert das native Handle (für Pass-Through-Befehle); 0 bei Images.
	Fd() uintptr
}

// OpenOptions steuern das Öffnen.
type OpenOptions struct {
	Write bool
	// Direct umgeht den Seitencache (O_DIRECT / NO_BUFFERING / F_NOCACHE).
	Direct bool
	// Create legt Image-Dateien an.
	Create bool
	// Exclusive verhindert paralleles Öffnen (Linux O_EXCL bei Block-Devices).
	Exclusive bool
	// PrepareWrite hängt Dateisysteme aus bzw. sperrt Volumes (Windows).
	PrepareWrite bool
	// Raw: Containerformate (VHD, VMDK …) nicht interpretieren.
	Raw bool
	// NoWriteThrough (Windows, mit Direct): ohne FILE_FLAG_WRITE_THROUGH öffnen – jeder Schreibauftrag
	// wartet dann nicht auf den Laufwerkscache; der Aufrufer muss mit Sync() sichern (Klonen).
	NoWriteThrough bool
}

type dev struct {
	f        *os.File
	path     string
	size     int64
	sector   int
	phys     int
	isFile   bool
	direct   bool
	mark     uint64 // Linux: welches Anstecken hinter dem Griff steckt (openMark)
	releases []func()
	watch    bool // nur lesend geöffnet: ein Abstecken wird vermerkt
	waiting  brake
}

// Lost meldet, ob das geöffnete Laufwerk abgesteckt oder die Karte getauscht wurde. Der Griff zeigt dann ins
// Leere; ein unter demselben Namen neu angestecktes Laufwerk wird über ihn nie beschrieben.
func Lost(d Device) bool {
	if l, ok := d.(interface{ Lost() bool }); ok {
		return l.Lost()
	}
	return false
}

func (d *dev) Lost() bool { return !d.isFile && d.lost() }

func (d *dev) ReadAt(p []byte, off int64) (int, error) {
	n, err := d.f.ReadAt(p, off)
	if err != nil && err != io.EOF {
		d.trouble()
		if d.watch && d.Lost() {
			NoteLost(d.path)
		}
	}
	return n, err
}
func (d *dev) WriteAt(p []byte, off int64) (int, error) {
	n, err := d.f.WriteAt(p, off)
	if err != nil && retryWrite != nil {
		n, err = retryWrite(d, p, off, n, err)
	}
	if err == nil {
		err = d.brake(n)
	}
	if err != nil && !errors.Is(err, os.ErrPermission) { // verweigert hat das System, nicht das Laufwerk
		d.trouble()
	}
	return n, err
}
func (d *dev) Size() int64             { return d.size }
func (d *dev) SectorSize() int         { return d.sector }
func (d *dev) PhysicalSectorSize() int { return d.phys }
func (d *dev) Path() string            { return d.path }
func (d *dev) IsFile() bool            { return d.isFile }
func (d *dev) Direct() bool            { return d.direct }

// SimulatedFd meldet, ob ein Gerätedeskriptor zu einem simulierten Laufwerk gehört (FPT_SIM, Tests);
// das ata-Paket trägt seine Simulatoren ein. Solche Deskriptoren dürfen nie an den Kernel gehen.
var SimulatedFd = func(uintptr) bool { return false }

func (d *dev) Fd() uintptr {
	if d.isFile {
		return 0
	}
	return d.f.Fd()
}
func (d *dev) Sync() error {
	err := syncDev(d)
	if err != nil {
		d.trouble()
	}
	return err
}

var ioTrouble atomic.Value // Pfad des Laufwerks, das zuletzt einen Lese- oder Schreibfehler gemeldet hat

func (d *dev) trouble() {
	if !d.isFile {
		NoteTrouble(d.path)
	}
}

// NoteTrouble merkt sich, dass ein Laufwerk Daten nicht richtig gelesen oder gespeichert hat.
func NoteTrouble(path string) { ioTrouble.Store(path) }

// Trouble liefert das Laufwerk mit dem letzten solchen Fehler („“: keines).
func Trouble() string {
	p, _ := ioTrouble.Load().(string)
	return p
}
func (d *dev) Close() error {
	err := d.f.Close()
	for i := len(d.releases) - 1; i >= 0; i-- {
		d.releases[i]()
	}
	d.releases = nil
	return err
}

// SuspendWrite gibt die Sperren eines zum Schreiben geöffneten Laufwerks vorübergehend frei und lässt das
// System die Partitionstabelle neu lesen, damit seine eigenen Werkzeuge (Windows: Resize-Partition) an die
// Volumes kommen. resume sperrt wieder. Ohne offenes Laufwerk bzw. auf anderen Systemen tut es nichts.
func SuspendWrite(path string) (resume func() error) {
	if suspendWrite == nil {
		return func() error { return nil }
	}
	return suspendWrite(path)
}

var suspendWrite func(path string) func() error

// retryWrite (Windows): Schreiben wiederholen, wenn das System mittendrin ein Volume eingebunden hat.
var retryWrite func(d *dev, p []byte, off int64, n int, err error) (int, error)

// ErrSystemDisk wird gemeldet, wenn ein Systemlaufwerk beschrieben werden soll.
var ErrSystemDisk = errors.New("Ziel ist das laufende System- oder Bootlaufwerk")

// SchemeOpener öffnet virtuelle Quellen wie „raid:…“, „luks:…“ oder „fpt://…“.
type SchemeOpener func(spec string, o OpenOptions) (Device, error)

var schemes = map[string]SchemeOpener{}

// RegisterScheme meldet ein Präfix (z. B. "raid:") an.
func RegisterScheme(prefix string, f SchemeOpener) { schemes[prefix] = f }

// Open öffnet ein Laufwerk (Gerätepfad) oder eine Image-Datei.
func Open(path string, o OpenOptions) (Device, error) {
	for pre, f := range schemes {
		if strings.HasPrefix(path, pre) {
			if o.Write {
				return nil, fmt.Errorf("%s-Quellen sind nur lesbar", strings.TrimSuffix(pre, ":"))
			}
			return f(path, o)
		}
	}
	path = ResolvePath(path)
	if isDevicePath(path) {
		if o.Write && WriteGuard != nil {
			return nil, WriteGuard(path)
		}
		d, err := openDevice(path, o)
		if x, ok := d.(*dev); ok && !o.Write {
			x.watch = true
		}
		return d, err
	}
	if o.Write && WriteGuard != nil && isDeviceFile(path) { // z. B. Verknüpfung auf ein Gerät (macOS)
		return nil, WriteGuard(path)
	}
	return openFile(path, o)
}

// Opener erkennt Containerformate (VHD, VMDK, QCOW2, E01 …) und liefert
// ein virtuelles Gerät. ok=false: Format nicht erkannt.
type Opener func(path string, f *os.File, size int64) (d Device, ok bool, err error)

var openers []Opener

// RegisterOpener meldet einen Formaterkenner an (z. B. aus internal/vdisk).
func RegisterOpener(o Opener) { openers = append(openers, o) }

// OpenRaw öffnet eine Datei ohne Formaterkennung (rohe Bytes).
func OpenRaw(path string, o OpenOptions) (Device, error) {
	o.Raw = true
	return Open(path, o)
}

func openFile(path string, o OpenOptions) (Device, error) {
	if !o.Write && !o.Raw && len(openers) > 0 {
		if f, err := os.Open(path); err == nil {
			st, _ := f.Stat()
			var size int64
			if st != nil {
				size = st.Size()
			}
			for _, op := range openers {
				d, ok, err := op(path, f, size)
				if err != nil {
					f.Close()
					return nil, err
				}
				if ok {
					return d, nil
				}
			}
			f.Close()
		}
	}
	flag := os.O_RDONLY
	if o.Write {
		flag = os.O_RDWR
		if o.Create {
			flag |= os.O_CREATE
		}
	}
	f, err := os.OpenFile(path, flag, 0o644)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	d := &dev{f: f, path: path, size: st.Size(), sector: 512, phys: 512, isFile: true}
	if o.Direct && st.Size()%4096 == 0 { // bei krummer Größe ließe sich das Ende nicht direkt lesen
		d.direct = setNoCache(f)
	}
	return d, nil
}

// Grow vergrößert eine Image-Datei (sparse), für Klon-/Rettungsziele.
func Grow(d Device, size int64) error {
	if d.Size() >= size {
		return nil
	}
	if g, ok := d.(interface{ Grow(int64) error }); ok {
		return g.Grow(size)
	}
	dd, ok := d.(*dev)
	if !ok || !dd.isFile {
		return fmt.Errorf("nur Image-Dateien können vergrößert werden")
	}
	if dd.size >= size {
		return nil
	}
	if err := dd.f.Truncate(size); err != nil {
		return err
	}
	dd.size = size
	return nil
}

// Window zeigt nur den Bereich ab off mit size Bytes eines Laufwerks (z. B. eine Partition). Close lässt das Laufwerk offen.
func Window(d Device, off, size int64) Device { return &window{d, off, size} }

// Unwindow liefert das Laufwerk hinter einem Window (sonst d selbst).
func Unwindow(d Device) Device {
	if w, ok := d.(*window); ok {
		return w.Device
	}
	return d
}

type window struct {
	Device
	off, size int64
}

func (w *window) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= w.size {
		return 0, io.EOF
	}
	if int64(len(p)) > w.size-off {
		n, err := w.Device.ReadAt(p[:w.size-off], w.off+off)
		if err == nil {
			err = io.EOF
		}
		return n, err
	}
	return w.Device.ReadAt(p, w.off+off)
}

func (w *window) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || int64(len(p)) > w.size-off {
		return 0, fmt.Errorf("Schreiben außerhalb der Partition (%d+%d)", off, len(p))
	}
	return w.Device.WriteAt(p, w.off+off)
}

func (w *window) Size() int64  { return w.size }
func (w *window) Close() error { return nil }

// AlignedBuf liefert einen an 4096 Byte ausgerichteten Puffer (für Direct-I/O).
func AlignedBuf(n int) []byte {
	const align = 4096
	b := make([]byte, n+align)
	addr := uintptr(unsafe.Pointer(&b[0]))
	off := 0
	if r := int(addr & (align - 1)); r != 0 {
		off = align - r
	}
	return b[off : off+n : off+n]
}

// WriteGuard ist gesetzt, wenn der Prozess mit eingeschränkten Rechten läuft (Oberfläche mit Stufe
// „lesen“ oder „retten“): Dann wird kein Laufwerk zum Schreiben geöffnet – gleich, wie der Pfad
// geschrieben ist (Kurzform, Verknüpfung, Geräteknoten). Die Funktion liefert die Ablehnung.
var WriteGuard func(path string) error

// IsDeviceTarget meldet, ob ein Schreibzugriff auf p (so wie Open ihn auflöst) ein Laufwerk träfe.
func IsDeviceTarget(p string) bool {
	if p == "" {
		return false
	}
	return isDeviceFile(p) || isDeviceFile(ResolvePath(p))
}

// isDeviceFile: Gerätepfad nach Systemregeln oder ein Geräteknoten (Verknüpfungen werden verfolgt).
func isDeviceFile(p string) bool {
	if isDevicePath(p) {
		return true
	}
	st, err := os.Stat(p)
	return err == nil && st.Mode()&os.ModeDevice != 0
}

// GuardOutput prüft ein Ausgabeziel, das direkt als Datei angelegt wird (Bericht, CSV, Image), gegen
// WriteGuard. Normale Dateien sind immer erlaubt; Laufwerke nur ohne eingeschränkte Rechte.
func GuardOutput(p string) error {
	if WriteGuard == nil || p == "" || !isDeviceFile(p) {
		return nil
	}
	return WriteGuard(p)
}

// ResolvePath wandelt Kurzformen in echte Pfade um:
// "sda" → /dev/sda, "1"/"PhysicalDrive1" → \\.\PhysicalDrive1, "disk2" → /dev/disk2.
func ResolvePath(p string) string {
	// Verknüpfung auf ein Gerät (/dev/disk/by-id/…, /dev/mapper/…): das Gerät selbst nehmen. Sonst gälte z. B. die
	// Systemplatte über die Verknüpfung als Image-Datei und wäre nicht geschützt.
	if runtime.GOOS != "windows" {
		if st, err := os.Lstat(p); err == nil && st.Mode()&os.ModeSymlink != 0 {
			if real, err := filepath.EvalSymlinks(p); err == nil && isDeviceFile(real) {
				return real
			}
		}
	}
	if _, err := os.Stat(p); err == nil && !strings.HasPrefix(p, `\\.\`) {
		if runtime.GOOS != "windows" || !isAllDigits(p) {
			return p
		}
	}
	switch runtime.GOOS {
	case "windows":
		lp := strings.ToLower(p)
		if isAllDigits(p) {
			return `\\.\PhysicalDrive` + p
		}
		if strings.HasPrefix(lp, "physicaldrive") {
			return `\\.\` + p
		}
		if len(p) == 2 && p[1] == ':' {
			return `\\.\` + p
		}
	case "darwin":
		if strings.HasPrefix(p, "disk") || strings.HasPrefix(p, "rdisk") {
			return "/dev/" + p
		}
	default:
		if !strings.Contains(p, "/") {
			if _, err := os.Stat("/dev/" + p); err == nil {
				return "/dev/" + p
			}
		}
	}
	return p
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// FindInfo sucht ein Laufwerk in der Liste anhand des Pfades.
func FindInfo(path string) *Info {
	path = ResolvePath(path)
	list, err := List()
	if err != nil {
		return nil
	}
	if inf := findInfoIn(list, path); inf != nil {
		return inf
	}
	return mappedInfo(list, path)
}

func findInfoIn(list []Info, path string) *Info {
	for i := range list {
		if list[i].Path == path || list[i].RawPath == path {
			return &list[i]
		}
	}
	// Partition eines Laufwerks: erbt Modell, Seriennummer und den Systemschutz
	for i := range list {
		parent := list[i]
		for _, p := range parent.Partitions {
			match := p.Path == path || "/dev/r"+strings.TrimPrefix(p.Path, "/dev/") == path
			for _, mp := range p.Mountpoints { // Windows: \\.\D: ↔ Laufwerksbuchstabe
				if len(mp) == 2 && mp[1] == ':' && strings.EqualFold(`\\.\`+mp, path) {
					match = true
				}
			}
			if !match {
				continue
			}
			inf := parent
			inf.Path, inf.RawPath, inf.Name = path, "", p.Name
			if p.Size > 0 {
				inf.Size = p.Size
			}
			inf.Partitions = nil
			inf.Mounts = p.Mountpoints
			inf.Model = parent.Model + " (Partition)"
			if parent.System {
				inf.SystemReason = "Partition auf dem Systemlaufwerk " + parent.Path + ": " + parent.SystemReason
			}
			return &inf
		}
	}
	return nil
}

// InfoFor liefert Laufwerksinfos oder eine Pseudo-Info für Image-Dateien.
func InfoFor(path string) *Info {
	for pre := range schemes {
		if strings.HasPrefix(path, pre) {
			return &Info{Path: path, Name: path, Model: strings.TrimSuffix(pre, ":"), Transport: "virtual", LogicalSector: 512, PhysicalSector: 512}
		}
	}
	path = ResolvePath(path)
	if inf := FindInfo(path); inf != nil {
		return inf
	}
	st, err := os.Stat(path)
	inf := &Info{Path: path, Name: path, Model: "Image-Datei", Transport: "file", LogicalSector: 512, PhysicalSector: 512}
	if err == nil {
		inf.Size = st.Size()
	}
	return inf
}

// CheckWritable prüft Schutzregeln, bevor auf ein Ziel geschrieben wird.
func CheckWritable(path string, allowSystem bool) (*Info, error) {
	inf := InfoFor(path)
	if runtime.GOOS == "windows" && len(inf.Path) == 6 && strings.HasPrefix(inf.Path, `\\.\`) && inf.Path[5] == ':' {
		sys := os.Getenv("SystemDrive")
		if sys == "" {
			sys = "C:"
		}
		if strings.EqualFold(inf.Path[4:6], sys) {
			inf.System, inf.SystemReason = true, "Windows-Systemvolume "+sys
		}
	}
	if inf.System && !allowSystem {
		return inf, fmt.Errorf("%w (%s): %s – Abbruch. (Nur mit --force-system, z. B. von einem Live-Stick)", ErrSystemDisk, inf.Path, inf.SystemReason)
	}
	return inf, nil
}

// ReadFull liest exakt len(p) Bytes ab off.
func ReadFull(d Device, p []byte, off int64) error {
	for len(p) > 0 {
		n, err := d.ReadAt(p, off)
		if n > 0 {
			p = p[n:]
			off += int64(n)
		}
		if err != nil {
			if len(p) == 0 {
				return nil
			}
			return err
		}
		if n == 0 {
			return fmt.Errorf("kurzer Lesevorgang bei Offset %d", off)
		}
	}
	return nil
}

// ReadSectors liest Bytes an beliebiger Position, auch wenn das Gerät
// Direct-I/O mit Ausrichtung verlangt.
func ReadSectors(d Device, off int64, n int) ([]byte, error) {
	if off < 0 || n < 0 { // nie Speicher für einen unmöglichen Lesezugriff anfordern
		return nil, fmt.Errorf("ungültiger Lesebereich (Offset %d, Länge %d)", off, n)
	}
	ss := int64(d.SectorSize())
	if ss <= 0 {
		ss = 512
	}
	start := off / ss * ss
	end := (off + int64(n) + ss - 1) / ss * ss
	if size := d.Size(); size > 0 && end > size {
		// Erst in 64 Bit prüfen, dann umwandeln: int(end-off) wäre auf 32-Bit-Systemen bei einem
		// Offset weit hinter dem Ende abgeschnitten und konnte positiv werden (Gigabyte-Anforderung).
		if off >= size {
			return nil, fmt.Errorf("Offset %d hinter Laufwerksende", off)
		}
		end = size
		if rem := end - off; rem < int64(n) {
			n = int(rem)
		}
	}
	buf := AlignedBuf(int(end - start))
	if err := ReadFull(d, buf, start); err != nil {
		return nil, err
	}
	return buf[off-start : off-start+int64(n)], nil
}

// WriteSectors schreibt ausgerichtet (liest bei Bedarf vorher die Ränder).
func WriteSectors(d Device, off int64, data []byte) error {
	ss := int64(d.SectorSize())
	start := off / ss * ss
	end := (off + int64(len(data)) + ss - 1) / ss * ss
	buf := AlignedBuf(int(end - start))
	if start != off || end != off+int64(len(data)) {
		if err := ReadFull(d, buf, start); err != nil {
			return err
		}
	}
	copy(buf[off-start:], data)
	_, err := d.WriteAt(buf, start)
	return err
}

// alignedReader erlaubt ReadAt an beliebigen Positionen auch auf Geräten,
// die sektor-ausgerichtete Zugriffe verlangen.
type alignedReader struct{ d Device }

func (a alignedReader) ReadAt(p []byte, off int64) (int, error) {
	ss := int64(a.d.SectorSize())
	if ss <= 0 {
		ss = 512
	}
	if a.d.IsFile() && !a.d.Direct() {
		return a.d.ReadAt(p, off)
	}
	if off >= a.d.Size() {
		return 0, fmt.Errorf("Offset hinter Laufwerksende")
	}
	n := len(p)
	if off+int64(n) > a.d.Size() {
		n = int(a.d.Size() - off)
	}
	b, err := ReadSectors(a.d, off, n)
	if err != nil {
		return 0, err
	}
	return copy(p, b), nil
}

// NewAlignedReader liefert einen ReaderAt ohne Ausrichtungsanforderungen.
func NewAlignedReader(d Device) interface {
	ReadAt(p []byte, off int64) (int, error)
} {
	return alignedReader{d}
}
