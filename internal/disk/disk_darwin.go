//go:build darwin

package disk

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	dkiocGetBlockSize         = 0x40046418
	dkiocGetBlockCount        = 0x40086419
	dkiocGetPhysicalBlockSize = 0x4004644D
	dkiocSynchronize          = 0x20006416
	dkiocUnmap                = 0x8010641F
	fNoCache                  = 48
)

func isDevicePath(p string) bool { return strings.HasPrefix(p, "/dev/") }

func ioctlPtr(fd uintptr, req uintptr, p unsafe.Pointer) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(p))
	if e != 0 {
		return e
	}
	return nil
}

func setNoCache(f *os.File) bool {
	_, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), fNoCache, 1)
	return e == 0
}

// rawPath wandelt /dev/diskN in /dev/rdiskN (ungepuffert, schneller).
func rawPath(p string) string {
	if strings.HasPrefix(p, "/dev/disk") {
		return "/dev/r" + strings.TrimPrefix(p, "/dev/")
	}
	return p
}

func openDevice(path string, o OpenOptions) (Device, error) {
	d := &dev{path: path}
	if o.Write && o.PrepareWrite {
		if err := unmountDisk(path); err != nil {
			return nil, err
		}
	}
	flag := os.O_RDONLY
	if o.Write {
		flag = os.O_RDWR
	}
	rp := rawPath(path)
	f, err := os.OpenFile(rp, flag, 0)
	if err != nil {
		f, err = os.OpenFile(path, flag, 0)
		if err != nil {
			return nil, fmt.Errorf("%s öffnen: %v (mit sudo ausführen?)", path, err)
		}
	}
	d.f = f
	d.direct = true // rdisk ist ungepuffert
	var bs, pbs uint32
	var cnt uint64
	if ioctlPtr(f.Fd(), dkiocGetBlockSize, unsafe.Pointer(&bs)) != nil || bs == 0 {
		bs = 512
	}
	if ioctlPtr(f.Fd(), dkiocGetBlockCount, unsafe.Pointer(&cnt)) != nil {
		off, _ := f.Seek(0, 2)
		cnt = uint64(off) / uint64(bs)
	}
	if ioctlPtr(f.Fd(), dkiocGetPhysicalBlockSize, unsafe.Pointer(&pbs)) != nil || pbs == 0 {
		pbs = bs
	}
	d.sector, d.phys, d.size = int(bs), int(pbs), int64(cnt)*int64(bs)
	if o.Write && o.PrepareWrite {
		key := path
		lockMu.Lock()
		openW[key] = &darwinOpen{d: d, path: f.Name(), flag: flag}
		lockMu.Unlock()
		d.releases = append(d.releases, func() {
			lockMu.Lock()
			if w := openW[key]; w != nil && w.d == d {
				delete(openW, key)
			}
			lockMu.Unlock()
		})
	}
	return d, nil
}

// darwinOpen merkt sich ein zum Schreiben geöffnetes Laufwerk, damit SuspendWrite es kurz schließen kann.
type darwinOpen struct {
	d    *dev
	path string
	flag int
}

var (
	lockMu sync.Mutex
	openW  = map[string]*darwinOpen{}
)

func init() { suspendWrite = darwinSuspend }

// darwinSuspend schließt das Laufwerk kurz: macOS liest die Partitionstabelle neu ein, wenn der letzte
// schreibende Zugriff endet – danach sehen diskutil & Co. die neue Lage. resume hängt wieder aus und öffnet neu.
func darwinSuspend(path string) func() error {
	lockMu.Lock()
	w := openW[path]
	lockMu.Unlock()
	if w == nil {
		return func() error { return nil }
	}
	w.d.f.Sync()
	before := nodeInstance(path)
	w.d.f.Close()
	return func() error {
		if err := unmountDisk(path); err != nil {
			return err
		}
		f, err := os.OpenFile(w.path, w.flag, 0)
		if err != nil {
			return fmt.Errorf("%s wieder öffnen: %v", path, err)
		}
		if nodeInstance(path) != before { // inzwischen um- oder neu angesteckt
			f.Close()
			return fmt.Errorf("%s wurde ab- und wieder angesteckt – es wird nichts mehr geschrieben", path)
		}
		w.d.f = f
		return nil
	}
}

func unmountDisk(path string) error {
	out, err := exec.Command("diskutil", "unmountDisk", "force", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("diskutil unmountDisk %s: %v: %s", path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// FlushCache synchronisiert den Gerätecache.
func FlushCache(d Device) error {
	if d.IsFile() {
		if err := d.Sync(); err != nil {
			return err
		}
		if dd, ok := d.(*dev); ok {
			return dropCache(dd.f)
		}
		return nil
	}
	if d.Fd() == 0 || SimulatedFd(d.Fd()) {
		return d.Sync()
	}
	_ = d.Sync()
	return ioctlPtr(d.Fd(), dkiocSynchronize, nil)
}

// RereadPartitions: macOS liest Tabellen beim Neuanschluss neu ein.
func RereadPartitions(d Device) error { return nil }

// Discard sendet UNMAP (DKIOCUNMAP).
func Discard(d Device, off, length int64, secure bool) error {
	if d.IsFile() {
		return fmt.Errorf("TRIM nur auf echten Laufwerken")
	}
	ext := [2]uint64{uint64(off), uint64(length)}
	// dk_unmap_t: extents*, extentsCount, options (+ padding)
	type dkUnmap struct {
		extents      uintptr
		extentsCount uint32
		options      uint32
	}
	u := dkUnmap{extents: uintptr(unsafe.Pointer(&ext)), extentsCount: 1}
	return ioctlPtr(d.Fd(), dkiocUnmap, unsafe.Pointer(&u))
}

// ZeroOut ist unter macOS nicht verfügbar.
func ZeroOut(d Device, off, length int64) error {
	return fmt.Errorf("Write-Zeroes wird unter macOS nicht unterstützt")
}

func diskutilPlist(args ...string) map[string]interface{} {
	out, err := exec.Command("diskutil", append(args[:1:1], append([]string{"-plist"}, args[1:]...)...)...).Output()
	if err != nil {
		return nil
	}
	v, err := ParsePlist(out)
	if err != nil {
		return nil
	}
	m, _ := v.(map[string]interface{})
	return m
}

var wholeRe = regexp.MustCompile(`^(disk\d+)`)

// diskutilSure fragt bis zu einer Sekunde lang nach: Gleich nach dem An- oder Abstecken antwortet diskutil manchmal
// nicht oder mit einer leeren Liste. ok sagt, ob die Antwort brauchbar ist.
func diskutilSure(ok func(map[string]interface{}) bool, args ...string) map[string]interface{} {
	for i := 0; ; i++ {
		if m := diskutilPlist(args...); m != nil && ok(m) {
			return m
		}
		if i == 4 {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// bootDisk liefert das Laufwerk mit dem laufenden System, notfalls die übliche Nummer: Es ist nie ungeschützt.
func bootDisk() map[string]string {
	parent := func(m map[string]interface{}) bool { return PlistString(m, "ParentWholeDisk") != "" }
	if root := diskutilSure(parent, "info", "/"); root != nil {
		return map[string]string{PlistString(root, "ParentWholeDisk"): "macOS-Startvolume (/)"}
	}
	return map[string]string{"disk0": "vermutlich Startlaufwerk (disk0)"}
}

// diskParts liest die Partitionen eines Eintrags aus „diskutil list“ und wo sie eingehängt sind.
func diskParts(m map[string]interface{}) (out []PartInfo, mounts []string) {
	parts, _ := m["Partitions"].([]interface{})
	for _, p := range parts {
		pm, _ := p.(map[string]interface{})
		if pm == nil {
			continue
		}
		pi := PartInfo{Name: PlistString(pm, "DeviceIdentifier"), Path: "/dev/" + PlistString(pm, "DeviceIdentifier"), Size: PlistInt(pm, "Size")}
		if mp := PlistString(pm, "MountPoint"); mp != "" {
			pi.Mountpoints = []string{mp}
			mounts = append(mounts, mp)
		}
		out = append(out, pi)
	}
	return out, mounts
}

// List zählt Laufwerke über diskutil (Teil von macOS) auf.
func List() ([]Info, error) {
	lst := diskutilSure(func(m map[string]interface{}) bool {
		l, _ := m["AllDisksAndPartitions"].([]interface{})
		return len(l) > 0
	}, "list")
	if lst == nil {
		return listFallback()
	}
	// Systemlaufwerk ermitteln
	sysDisks := bootDisk()
	all, _ := lst["AllDisksAndPartitions"].([]interface{})
	stores := map[string][]string{} // Container-Disk → physische Speicher
	entries := map[string]map[string]interface{}{}
	for _, e := range all {
		m, _ := e.(map[string]interface{})
		if m == nil {
			continue
		}
		id := PlistString(m, "DeviceIdentifier")
		entries[id] = m
		if ps, ok := m["APFSPhysicalStores"].([]interface{}); ok {
			for _, p := range ps {
				if pm, ok := p.(map[string]interface{}); ok {
					if w := wholeRe.FindString(PlistString(pm, "DeviceIdentifier")); w != "" {
						stores[id] = append(stores[id], w)
					}
				}
			}
		}
	}
	for d, reason := range sysDisks {
		for _, s := range stores[d] {
			sysDisks[s] = reason
		}
	}
	exeDisk := ""
	if exe, err := os.Executable(); err == nil {
		if m := diskutilPlist("info", exe); m != nil {
			exeDisk = PlistString(m, "ParentWholeDisk")
			for _, s := range stores[exeDisk] {
				exeDisk = s
			}
		}
	}
	var out []Info
	ids := make([]string, 0, len(entries))
	for id := range entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for i, id := range ids {
		m := entries[id]
		info := diskutilSure(func(map[string]interface{}) bool { return true }, "info", id)
		if nodeInstance("/dev/"+id) == "" {
			continue // inzwischen abgesteckt
		}
		if info == nil { // lieber mit wenigen Angaben zeigen als verschweigen: Die Löschstation schützt, was hier steht
			info = map[string]interface{}{"TotalSize": m["Size"]}
		}
		// APFS-Container u. Ä. sind nur eine Sicht auf ein anderes Laufwerk. Eingehängte Abbilder meldet
		// macOS auch als „Virtual“ – die gehören in die Liste.
		if len(stores[id]) > 0 || PlistString(info, "VirtualOrPhysical") == "Virtual" && !strings.EqualFold(PlistString(info, "BusProtocol"), "Disk Image") {
			continue
		}
		inf := Info{Path: "/dev/" + id, RawPath: "/dev/r" + id, Name: id, Index: i, Instance: nodeInstance("/dev/" + id)}
		inf.Model = PlistString(info, "MediaName")
		if inf.Model == "" {
			inf.Model = PlistString(info, "IORegistryEntryName")
		}
		inf.Size = PlistInt(info, "TotalSize")
		if inf.Size == 0 {
			inf.Size = PlistInt(info, "Size")
		}
		inf.LogicalSector = int(PlistInt(info, "DeviceBlockSize"))
		if inf.LogicalSector == 0 {
			inf.LogicalSector = 512
		}
		inf.PhysicalSector = inf.LogicalSector
		if ss, ok := PlistBool(info, "SolidState"); ok {
			inf.RotationalKnown = true
			inf.Rotational = !ss
		}
		if r, ok := PlistBool(info, "RemovableMedia"); ok {
			inf.Removable = r
		}
		if r, ok := PlistBool(info, "Ejectable"); ok && r {
			inf.Removable = true
		}
		inf.Transport = strings.ToLower(PlistString(info, "BusProtocol"))
		switch inf.Transport {
		case "pci-express", "pci":
			inf.Transport = "nvme"
		case "":
			inf.Transport = "unbekannt"
		}
		inf.Virtual = inf.Transport == "disk image" // eingehängtes DMG/ISO
		inf.Partitions, inf.Mounts = diskParts(m)
		if r, ok := sysDisks[id]; ok {
			inf.System, inf.SystemReason = true, r
		} else if id == exeDisk {
			inf.System, inf.SystemReason = true, "Medium, von dem dieses Programm läuft"
		}
		out = append(out, inf)
	}
	return out, nil
}

func listFallback() ([]Info, error) {
	ents, err := os.ReadDir("/dev")
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(`^disk\d+$`)
	var out []Info
	for i, e := range ents {
		if !re.MatchString(e.Name()) {
			continue
		}
		inf := Info{Path: "/dev/" + e.Name(), RawPath: "/dev/r" + e.Name(), Name: e.Name(), Index: i, Transport: "unbekannt", LogicalSector: 512, PhysicalSector: 512, Instance: nodeInstance("/dev/" + e.Name())}
		if d, err := openDevice(inf.Path, OpenOptions{}); err == nil {
			inf.Size = d.Size()
			inf.LogicalSector = d.SectorSize()
			d.Close()
		}
		if e.Name() == "disk0" {
			inf.System, inf.SystemReason = true, "vermutlich Startlaufwerk (disk0)"
		}
		out = append(out, inf)
	}
	return out, nil
}

// IsMountedPath meldet eingehängte Partitionen.
func IsMountedPath(path string) bool {
	m := diskutilPlist("info", path)
	return m != nil && PlistString(m, "MountPoint") != ""
}

// syncDev: fsync (F_FULLFSYNC) gibt es auf Rohgeräten (/dev/rdiskN) nicht – dort den Gerätecache mit
// DKIOCSYNCHRONIZE leeren.
func syncDev(d *dev) error {
	err := d.f.Sync()
	if err == nil || d.isFile {
		return err
	}
	if e := ioctlPtr(d.f.Fd(), dkiocSynchronize, nil); e == nil {
		return nil
	}
	return err
}
