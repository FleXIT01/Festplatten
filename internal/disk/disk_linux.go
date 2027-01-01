//go:build linux

package disk

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	blkGetSize64 = 0x80081272
	blkSSZGet    = 0x1268
	blkPBSZGet   = 0x127b
	blkFlsBuf    = 0x1261
	blkRRPart    = 0x125f
	blkDiscard   = 0x1277
	blkSecDisc   = 0x127d
	blkZeroOut   = 0x127f
)

func isDevicePath(p string) bool {
	st, err := os.Stat(p)
	if err != nil {
		return strings.HasPrefix(p, "/dev/")
	}
	return st.Mode()&os.ModeDevice != 0
}

func ioctlPtr(fd uintptr, req uintptr, p unsafe.Pointer) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(p))
	if e != 0 {
		return e
	}
	return nil
}

func directFlag() int {
	return syscall.O_DIRECT
}

func openDevice(path string, o OpenOptions) (Device, error) {
	d := &dev{path: path}
	if o.Write && o.PrepareWrite {
		rel, err := prepareWrite(path)
		if err != nil {
			return nil, err
		}
		if rel != nil {
			d.releases = append(d.releases, rel)
		}
	}
	flag := os.O_RDONLY
	if o.Write {
		flag = os.O_RDWR
		if o.Exclusive {
			flag |= os.O_EXCL
		}
	}
	if o.Direct {
		flag |= directFlag()
	}
	f, err := os.OpenFile(path, flag, 0)
	if err != nil && o.Direct {
		f, err = os.OpenFile(path, flag&^directFlag(), 0)
		o.Direct = false
	}
	if err != nil {
		if pe, ok := err.(*os.PathError); ok && pe.Err == syscall.EBUSY {
			return nil, fmt.Errorf("%s ist in Benutzung (eingehängt, LVM/RAID/LUKS aktiv?): %v", path, err)
		}
		return nil, err
	}
	d.f = f
	d.direct = o.Direct
	var size uint64
	if err := ioctlPtr(f.Fd(), blkGetSize64, unsafe.Pointer(&size)); err != nil {
		off, err2 := f.Seek(0, 2)
		if err2 != nil {
			f.Close()
			return nil, err
		}
		size = uint64(off)
	}
	d.size = int64(size)
	var ss, ps int32
	if ioctlPtr(f.Fd(), blkSSZGet, unsafe.Pointer(&ss)) != nil || ss <= 0 {
		ss = 512
	}
	if ioctlPtr(f.Fd(), blkPBSZGet, unsafe.Pointer(&ps)) != nil || ps <= 0 {
		ps = ss
	}
	d.sector, d.phys = int(ss), int(ps)
	d.mark = openMark(f)
	return d, nil
}

// setNoCache aktiviert O_DIRECT nachträglich (für Testdateien).
func setNoCache(f *os.File) bool {
	fl, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_GETFL, 0)
	if e != 0 {
		return false
	}
	_, _, e = syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_SETFL, fl|syscall.O_DIRECT)
	return e == 0
}

// transportOf leitet die Anbindung aus dem Namen und dem sysfs-Pfad ab.
func transportOf(name, sys string) string {
	switch {
	case strings.HasPrefix(name, "nvme"):
		return "nvme"
	case strings.HasPrefix(name, "loop"):
		return "loop"
	case strings.HasPrefix(name, "md"):
		return "raid"
	case strings.HasPrefix(name, "mmcblk"):
		return "mmc"
	case strings.Contains(sys, "/usb"):
		return "usb"
	case strings.HasPrefix(name, "vd") || strings.Contains(sys, "virtio"):
		return "virtio"
	case strings.Contains(sys, "/ata"):
		return "sata"
	case strings.Contains(sys, "/host"):
		return "scsi"
	}
	return "unbekannt"
}

// usbSerial liest die Seriennummer des USB-Geräts, zu dem der sysfs-Pfad gehört. udev legt seine Verweise erst
// kurz nach dem Anstecken an, in kleinen Systemen gar nicht.
func usbSerial(sys string) string {
	for d := sys; strings.Contains(d, "/usb"); d = filepath.Dir(d) {
		if _, err := os.Stat(d + "/idVendor"); err == nil {
			return readStr(d + "/serial")
		}
	}
	return ""
}

// FlushCache verwirft den Puffer-Cache des Block-Devices (für ehrliche Verifikation).
func FlushCache(d Device) error {
	if d.IsFile() {
		dd, ok := d.(*dev)
		if !ok {
			return d.Sync()
		}
		if err := dd.f.Sync(); err != nil {
			return err
		}
		return fadviseDontNeed(dd.f.Fd())
	}
	if d.Fd() == 0 || SimulatedFd(d.Fd()) { // kein echter Gerätedeskriptor (z. B. simuliertes Laufwerk)
		return d.Sync()
	}
	return ioctlPtr(d.Fd(), blkFlsBuf, nil)
}

// RereadPartitions fordert den Kernel auf, die Partitionstabelle neu einzulesen.
// Der Kernel lehnt das ab (EBUSY), solange eine Partition offen ist. Direkt nach dem Schreiben ist das oft
// nur kurz udev, das sich die Partitionen ansieht – darum bis zu zwei Sekunden lang wiederholen.
func RereadPartitions(d Device) error {
	if d.IsFile() {
		return nil
	}
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, d.Fd(), blkRRPart, 0)
		if e == 0 {
			return nil
		}
		if e != syscall.EBUSY || time.Now().After(end) {
			return e
		}
	}
}

// Discard sendet TRIM/UNMAP für einen Bereich (secure=true: BLKSECDISCARD).
func Discard(d Device, off, length int64, secure bool) error {
	if d.IsFile() {
		return fmt.Errorf("TRIM nur auf echten Laufwerken")
	}
	rng := [2]uint64{uint64(off), uint64(length)}
	req := uintptr(blkDiscard)
	if secure {
		req = blkSecDisc
	}
	return ioctlPtr(d.Fd(), req, unsafe.Pointer(&rng))
}

// ZeroOut lässt das Laufwerk einen Bereich selbst nullen (WRITE SAME / Write Zeroes).
func ZeroOut(d Device, off, length int64) error {
	if d.IsFile() {
		return fmt.Errorf("nur auf echten Laufwerken")
	}
	rng := [2]uint64{uint64(off), uint64(length)}
	return ioctlPtr(d.Fd(), blkZeroOut, unsafe.Pointer(&rng))
}

// ---------- Aushängen ----------

func prepareWrite(path string) (func(), error) {
	name := filepath.Base(path)
	mounts := readMounts()
	targets := collectMounts(name, mounts)
	for _, mp := range targets {
		if mp == "[SWAP]" {
			continue
		}
		if err := syscall.Unmount(mp, 0); err != nil {
			if err2 := syscall.Unmount(mp, 2 /*MNT_DETACH*/); err2 != nil {
				return nil, fmt.Errorf("kann %s nicht aushängen: %v", mp, err)
			}
		}
	}
	for _, sw := range swapsOn(name) {
		p, _ := syscall.BytePtrFromString(sw)
		if _, _, e := syscall.Syscall(syscall.SYS_SWAPOFF, uintptr(unsafe.Pointer(p)), 0, 0); e != 0 {
			return nil, fmt.Errorf("swapoff %s fehlgeschlagen: %v", sw, e)
		}
	}
	return nil, nil
}

func swapsOn(disk string) []string {
	var out []string
	f, err := os.Open("/proc/swaps")
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) == 0 || !strings.HasPrefix(fs[0], "/dev/") {
			continue
		}
		real, _ := filepath.EvalSymlinks(fs[0])
		b := filepath.Base(real)
		if onDisk(disk, b) || holdsDevice(disk, b) {
			out = append(out, fs[0])
		}
	}
	return out
}

// onDisk: name ist das Laufwerk (bzw. die Partition) disk selbst oder eine Partition darauf. Nur den
// Anfang des Namens zu vergleichen, träfe auch fremde: sda1 → sda10, sda → sdaa, loop1 → loop10.
func onDisk(disk, name string) bool {
	if name == disk {
		return true
	}
	_, err := os.Stat("/sys/block/" + disk + "/" + name + "/partition")
	return err == nil
}

func holdsDevice(disk, dm string) bool {
	slaves, _ := os.ReadDir("/sys/class/block/" + dm + "/slaves")
	for _, s := range slaves {
		n := s.Name()
		if onDisk(disk, n) || holdsDevice(disk, n) {
			return true
		}
	}
	return false
}

// readMounts liefert Kernelname → Einhängepunkte.
func readMounts() map[string][]string {
	m := map[string][]string{}
	f, err := os.Open("/proc/mounts")
	if err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 2 || !strings.HasPrefix(fs[0], "/dev/") {
				continue
			}
			real, err := filepath.EvalSymlinks(fs[0])
			if err != nil {
				real = fs[0]
			}
			mp := unescapeMount(fs[1])
			b := filepath.Base(real)
			m[b] = append(m[b], mp)
		}
		f.Close()
	}
	if sf, err := os.Open("/proc/swaps"); err == nil {
		sc := bufio.NewScanner(sf)
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) > 0 && strings.HasPrefix(fs[0], "/dev/") {
				real, err := filepath.EvalSymlinks(fs[0])
				if err != nil {
					real = fs[0]
				}
				b := filepath.Base(real)
				m[b] = append(m[b], "[SWAP]")
			}
		}
		sf.Close()
	}
	return m
}

func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// collectMounts sammelt Einhängepunkte eines Laufwerks inkl. Partitionen und Holder (dm/md).
func collectMounts(name string, mounts map[string][]string) []string {
	seen := map[string]bool{}
	var out []string
	var walk func(n string)
	walk = func(n string) {
		if seen[n] {
			return
		}
		seen[n] = true
		out = append(out, mounts[n]...)
		base := "/sys/class/block/" + n
		hs, _ := os.ReadDir(base + "/holders")
		for _, h := range hs {
			walk(h.Name())
		}
		subs, _ := os.ReadDir("/sys/block/" + n)
		for _, s := range subs {
			if _, err := os.Stat("/sys/block/" + n + "/" + s.Name() + "/partition"); err == nil {
				walk(s.Name())
			}
		}
	}
	walk(name)
	return out
}

func holdersOf(name string) []string {
	var out []string
	add := func(n string) {
		hs, _ := os.ReadDir("/sys/class/block/" + n + "/holders")
		for _, h := range hs {
			out = append(out, h.Name())
		}
	}
	add(name)
	subs, _ := os.ReadDir("/sys/block/" + name)
	for _, s := range subs {
		if _, err := os.Stat("/sys/block/" + name + "/" + s.Name() + "/partition"); err == nil {
			add(s.Name())
		}
	}
	return out
}

// ---------- Aufzählung ----------

func readStr(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readInt(p string) int64 {
	v, _ := strconv.ParseInt(readStr(p), 10, 64)
	return v
}

var systemMounts = map[string]string{
	"/": "Wurzeldateisystem", "/boot": "/boot", "/boot/efi": "EFI-Partition", "/efi": "EFI-Partition",
	"/usr": "/usr", "/var": "/var", "/home": "/home", "[SWAP]": "Auslagerung (Swap)",
	"/run/live/medium": "Live-Bootmedium", "/lib/live/mount/medium": "Live-Bootmedium",
	"/cdrom": "Live-Bootmedium", "/run/initramfs/live": "Live-Bootmedium",
}

// List zählt alle Laufwerke auf.
// skipBlock: Blockgeräte, die keine Laufwerke sind (RAM-Disks, Device-Mapper, Disketten, optische, Netz).
func skipBlock(name string) bool {
	for _, p := range []string{"ram", "zram", "dm-", "fd", "sr", "nbd"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func List() ([]Info, error) {
	ents, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil, err
	}
	mounts := readMounts()
	byID := map[string][]string{}
	if ids, err := os.ReadDir("/dev/disk/by-id"); err == nil {
		for _, id := range ids {
			t, err := filepath.EvalSymlinks("/dev/disk/by-id/" + id.Name())
			if err == nil {
				byID[filepath.Base(t)] = append(byID[filepath.Base(t)], id.Name())
			}
		}
	}
	exeMount := ""
	if exe, err := os.Executable(); err == nil {
		exeMount = longestMountFor(exe, mounts)
	}
	var out []Info
	idx := 0
	for _, e := range ents {
		name := e.Name()
		if skipBlock(name) {
			continue
		}
		sys := "/sys/block/" + name
		size := readInt(sys+"/size") * 512
		if size == 0 {
			continue
		}
		inf := Info{Path: "/dev/" + name, Name: name, Index: idx, Size: size, Instance: instanceOf(name)}
		idx++
		inf.LogicalSector = int(readInt(sys + "/queue/logical_block_size"))
		inf.PhysicalSector = int(readInt(sys + "/queue/physical_block_size"))
		if inf.LogicalSector == 0 {
			inf.LogicalSector = 512
		}
		if inf.PhysicalSector == 0 {
			inf.PhysicalSector = inf.LogicalSector
		}
		if _, err := os.Stat(sys + "/queue/rotational"); err == nil {
			inf.RotationalKnown = true
			inf.Rotational = readInt(sys+"/queue/rotational") == 1
		}
		inf.Removable = readInt(sys+"/removable") == 1
		inf.Model = readStr(sys + "/device/model")
		inf.Vendor = readStr(sys + "/device/vendor")
		inf.Serial = readStr(sys + "/device/serial")
		inf.Firmware = readStr(sys + "/device/firmware_rev")
		if inf.Firmware == "" {
			inf.Firmware = readStr(sys + "/device/rev")
		}
		real, _ := filepath.EvalSymlinks(sys)
		inf.Transport = transportOf(name, real)
		if inf.Transport == "mmc" {
			inf.Model = readStr(sys + "/device/name")
		}
		if m := scsiHostRe.FindStringSubmatch(real); m != nil {
			inf.Driver = readStr("/sys/class/scsi_host/" + m[1] + "/proc_name")
		}
		ids := byID[name]
		sort.Strings(ids)
		if inf.Serial == "" {
			for _, id := range ids {
				if strings.HasPrefix(id, "ata-") || strings.HasPrefix(id, "usb-") || strings.HasPrefix(id, "scsi-S") {
					if i := strings.LastIndex(id, "_"); i > 0 {
						inf.Serial = strings.TrimSuffix(id[i+1:], "-0:0")
						break
					}
				}
			}
		}
		inf.serialWithoutUdev(sys, real)
		if inf.Transport == "loop" {
			inf.Virtual = true
			if inf.Model == "" {
				inf.Model = loopModel(readStr(sys + "/loop/backing_file"))
			}
		}
		subs, _ := os.ReadDir(sys)
		for _, s := range subs {
			pp := sys + "/" + s.Name()
			if _, err := os.Stat(pp + "/partition"); err != nil {
				continue
			}
			pi := PartInfo{Name: s.Name(), Path: "/dev/" + s.Name(), Start: readInt(pp+"/start") * 512, Size: readInt(pp+"/size") * 512}
			pi.Mountpoints = collectMounts(s.Name(), mounts)
			inf.Partitions = append(inf.Partitions, pi)
		}
		sort.Slice(inf.Partitions, func(a, b int) bool { return inf.Partitions[a].Start < inf.Partitions[b].Start })
		inf.Mounts = collectMounts(name, mounts)
		inf.Holders = holdersOf(name)
		inf.markSystem(exeMount)
		out = append(out, inf)
	}
	return out, nil
}

// serialWithoutUdev holt die Seriennummer, wenn /dev/disk/by-id fehlt, zum Beispiel im Live-System.
func (inf *Info) serialWithoutUdev(sys, real string) {
	if inf.Serial == "" && inf.Transport == "usb" {
		inf.Serial = usbSerial(real)
	}
	if inf.Serial == "" {
		page, _ := os.ReadFile(sys + "/device/vpd_pg80")
		inf.Serial = vpdSerial(page)
	}
}

// vpdSerial liest die Seriennummer aus der SCSI-Auskunftsseite 0x80. Der Kernel füllt sie auch für SATA-Laufwerke.
func vpdSerial(page []byte) string {
	if len(page) < 4 || page[1] != 0x80 {
		return ""
	}
	n := int(page[2])<<8 | int(page[3])
	if n > len(page)-4 {
		n = len(page) - 4
	}
	s := strings.Trim(string(page[4:4+n]), " \x00")
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			return ""
		}
	}
	return s
}

// markSystem sperrt, worauf das laufende System oder dieses Programm liegt.
func (inf *Info) markSystem(exeMount string) {
	for _, mp := range inf.Mounts {
		if r, ok := systemMounts[mp]; ok {
			inf.System, inf.SystemReason = true, r+" ("+mp+")"
			return
		}
		if exeMount != "" && mp == exeMount {
			inf.System, inf.SystemReason = true, "Medium, von dem dieses Programm läuft ("+mp+")"
			return
		}
	}
}

// loopModel beschreibt ein Loop-Gerät nach seiner Datei – Snap-Pakete eigens benannt, denn jedes
// installierte Snap belegt ein eigenes Loop-Gerät.
func loopModel(backing string) string {
	backing = strings.TrimSuffix(backing, " (deleted)")
	base := filepath.Base(backing)
	switch {
	case backing == "":
		return "Loop-Gerät (ohne Datei)"
	case strings.HasSuffix(base, ".snap"):
		return "Snap-Paket " + strings.TrimSuffix(base, ".snap")
	}
	return "Loop: " + backing
}

func longestMountFor(path string, mounts map[string][]string) string {
	best := ""
	for _, mps := range mounts {
		for _, mp := range mps {
			if mp == "[SWAP]" || mp == "/" {
				continue
			}
			if strings.HasPrefix(path, mp+"/") && len(mp) > len(best) {
				best = mp
			}
		}
	}
	return best
}

// IsMountedPath meldet, ob ein Pfad/Partition aktuell eingehängt ist.
func IsMountedPath(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = path
	}
	return len(collectMounts(filepath.Base(real), readMounts())) > 0
}

func syncDev(d *dev) error { return d.f.Sync() }

var scsiHostRe = regexp.MustCompile(`/(host\d+)/`)
