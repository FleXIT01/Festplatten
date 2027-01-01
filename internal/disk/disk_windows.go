//go:build windows

package disk

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/flexit01/festplatten/internal/num"
)

const (
	ioctlDiskGetDriveGeometryEx      = 0x000700A0
	ioctlDiskGetLengthInfo           = 0x0007405C
	ioctlDiskUpdateProperties        = 0x00070140
	ioctlStorageQueryProperty        = 0x002D1400
	ioctlStorageGetDeviceNumber      = 0x002D1080
	ioctlVolumeGetVolumeDiskExtents  = 0x00560000
	fsctlLockVolume                  = 0x00090018
	fsctlUnlockVolume                = 0x0009001C
	fsctlDismountVolume              = 0x00090020
	fsctlAllowExtendedDasdIO         = 0x00090083
	ioctlStorageManageDataSetAttribs = 0x002D9404

	fileFlagNoBuffering  = 0x20000000
	fileFlagWriteThrough = 0x80000000
)

var (
	k32                  = syscall.NewLazyDLL("kernel32.dll")
	procFindFirstVolumeW = k32.NewProc("FindFirstVolumeW")
	procFindNextVolumeW  = k32.NewProc("FindNextVolumeW")
	procFindVolumeClose  = k32.NewProc("FindVolumeClose")
	procGetDriveTypeW    = k32.NewProc("GetDriveTypeW")
)

func isDevicePath(p string) bool {
	return strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\\?\`)
}

func openHandle(path string, access uint32, flags uint32) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, flags, 0)
}

func ioctl(h syscall.Handle, code uint32, in []byte, out []byte) (uint32, error) {
	var ret uint32
	var ip, op *byte
	if len(in) > 0 {
		ip = &in[0]
	}
	if len(out) > 0 {
		op = &out[0]
	}
	err := syscall.DeviceIoControl(h, code, ip, uint32(len(in)), op, uint32(len(out)), &ret, nil)
	return ret, err
}

// IOCTL liefert Zugriff auf DeviceIoControl für andere Pakete (Pass-Through).
func IOCTL(fd uintptr, code uint32, in, out []byte) (uint32, error) {
	return ioctl(syscall.Handle(fd), code, in, out)
}

func setNoCache(f *os.File) bool { return false }

func openDevice(path string, o OpenOptions) (Device, error) {
	d := &dev{path: path}
	var lk *winLock
	if o.Write && o.PrepareWrite {
		rel, err := prepareWrite(path)
		if err != nil {
			return nil, err
		}
		lk = &winLock{rel: rel}
		key := strings.ToLower(path)
		d.releases = append(d.releases, func() {
			lockMu.Lock()
			if locks[key] == lk {
				delete(locks, key)
			}
			lockMu.Unlock()
			lk.rel()
		})
	}
	access := uint32(syscall.GENERIC_READ)
	if o.Write {
		access |= syscall.GENERIC_WRITE
	}
	flags := uint32(0)
	if o.Direct {
		flags |= fileFlagNoBuffering
		if !o.NoWriteThrough {
			flags |= fileFlagWriteThrough
		}
	}
	h, err := openHandle(path, access, flags)
	if err != nil {
		for _, r := range d.releases {
			r()
		}
		return nil, fmt.Errorf("%s öffnen: %v (als Administrator ausführen?)", path, err)
	}
	d.direct = o.Direct
	// Zugriff auf Bereiche außerhalb von Volumes erlauben (bei Volume-Handles)
	_, _ = ioctl(h, fsctlAllowExtendedDasdIO, nil, nil)
	geo := make([]byte, 256)
	if _, err := ioctl(h, ioctlDiskGetDriveGeometryEx, nil, geo); err == nil {
		d.sector = num.Len(binary.LittleEndian.Uint32(geo[20:]))
		d.size = int64(binary.LittleEndian.Uint64(geo[24:]))
	}
	li := make([]byte, 8)
	if _, err := ioctl(h, ioctlDiskGetLengthInfo, nil, li); err == nil {
		d.size = int64(binary.LittleEndian.Uint64(li))
	}
	if d.sector <= 0 {
		d.sector = 512
	}
	d.phys = d.sector
	if al := queryProperty(h, 6, 32); al != nil && len(al) >= 24 {
		if ps := num.Len(binary.LittleEndian.Uint32(al[20:])); ps > 0 {
			d.phys = ps
		}
	}
	d.f = os.NewFile(uintptr(h), path)
	if o.Write {
		// nach dem Schließen (der eigene Griff ist dann zu) die Tabelle von Windows neu lesen lassen
		d.releases = append([]func(){func() { rereadPath(path) }}, d.releases...)
	}
	if lk != nil {
		lockMu.Lock()
		locks[strings.ToLower(path)] = lk
		lockMu.Unlock()
	}
	return d, nil
}

// winLock hält die Volume-Sperren eines zum Schreiben geöffneten Laufwerks.
type winLock struct{ rel func() }

var (
	lockMu sync.Mutex
	locks  = map[string]*winLock{}
)

func init() { suspendWrite, retryWrite = winSuspend, winRetryWrite }

// winRetryWrite: Windows bindet neue Volumes nebenläufig ein, manchmal erst nach dem Sperren. In deren Bereich verweigert es
// dann das Schreiben. Hält fpt die Sperren des Laufwerks, sperrt es das neue Volume mit und schreibt noch einmal.
func winRetryWrite(d *dev, p []byte, off int64, n int, err error) (int, error) {
	lockMu.Lock()
	held := locks[strings.ToLower(d.path)] != nil
	lockMu.Unlock()
	var lockErr error
	for i := 0; held && i < 5 && errors.Is(err, syscall.ERROR_ACCESS_DENIED); i++ {
		lockErr = relock(d.path) // scheitert es (Volume kommt oder geht gerade), hilft oft der nächste Versuch
		n, err = d.f.WriteAt(p, off)
	}
	if err != nil && lockErr != nil {
		err = fmt.Errorf("%w (%v)", err, lockErr)
	}
	return n, err
}

// rereadPath: IOCTL_DISK_UPDATE_PROPERTIES über einen eigenen Griff.
func rereadPath(path string) {
	h, err := openHandle(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0)
	if err != nil {
		return
	}
	_, _ = ioctl(h, ioctlDiskUpdateProperties, nil, nil)
	syscall.CloseHandle(h)
}

func winSuspend(path string) func() error {
	lockMu.Lock()
	lk := locks[strings.ToLower(path)]
	lockMu.Unlock()
	if lk == nil {
		rereadPath(path)
		return func() error { return nil }
	}
	lk.rel()
	lk.rel = func() {}
	rereadPath(path)
	return func() error {
		rereadPath(path)
		return relock(path)
	}
}

// FlushCache: mit FILE_FLAG_NO_BUFFERING nicht nötig.
func FlushCache(d Device) error { return d.Sync() }

// RereadPartitions aktualisiert die Partitionsansicht von Windows.
func RereadPartitions(d Device) error {
	if d.IsFile() {
		return nil
	}
	_, err := ioctl(syscall.Handle(d.Fd()), ioctlDiskUpdateProperties, nil, nil)
	if err != nil {
		return err
	}
	return relock(d.Path())
}

// relock: Nach einer geänderten Partitionstabelle bindet Windows verschobene oder vergrößerte Partitionen
// als neue Volumes ein. Die alten Sperren gelten dann nicht mehr, und Schreiben in den Bereich eines
// frisch eingebundenen Volumes verweigert Windows („Access is denied“). Darum: alte Sperren lösen und die
// jetzt vorhandenen Volumes des Laufwerks neu sperren.
func relock(path string) error {
	lockMu.Lock()
	lk := locks[strings.ToLower(path)]
	lockMu.Unlock()
	if lk == nil {
		return nil
	}
	lk.rel()
	lk.rel = func() {}
	rel, err := lockVolumes(path, 5)
	if err != nil {
		return err
	}
	lk.rel = rel
	return nil
}

// Discard sendet TRIM über IOCTL_STORAGE_MANAGE_DATA_SET_ATTRIBUTES.
func Discard(d Device, off, length int64, secure bool) error {
	if d.IsFile() {
		return fmt.Errorf("TRIM nur auf echten Laufwerken")
	}
	// DEVICE_MANAGE_DATA_SET_ATTRIBUTES (28 Byte) + DEVICE_DATA_SET_RANGE (16 Byte)
	in := make([]byte, 32+16)
	binary.LittleEndian.PutUint32(in[0:], 28)  // Size
	binary.LittleEndian.PutUint32(in[4:], 1)   // Action = DeviceDsmAction_Trim
	binary.LittleEndian.PutUint32(in[8:], 0)   // Flags
	binary.LittleEndian.PutUint32(in[12:], 0)  // ParameterBlockOffset
	binary.LittleEndian.PutUint32(in[16:], 0)  // ParameterBlockLength
	binary.LittleEndian.PutUint32(in[20:], 32) // DataSetRangesOffset
	binary.LittleEndian.PutUint32(in[24:], 16) // DataSetRangesLength
	binary.LittleEndian.PutUint64(in[32:], uint64(off))
	binary.LittleEndian.PutUint64(in[40:], uint64(length))
	_, err := ioctl(syscall.Handle(d.Fd()), ioctlStorageManageDataSetAttribs, in, nil)
	return err
}

// ZeroOut ist unter Windows nicht als Einzelbefehl verfügbar.
func ZeroOut(d Device, off, length int64) error {
	return fmt.Errorf("Write-Zeroes wird unter Windows nicht unterstützt")
}

// ---------- Volumes sperren ----------

type volume struct {
	path    string // \\.\C: oder \\?\Volume{...}
	letter  string
	disks   []int
	offsets []int64
}

func listVolumes() []volume {
	var vols []volume
	buf := make([]uint16, 512)
	h, _, _ := procFindFirstVolumeW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if syscall.Handle(h) == syscall.InvalidHandle {
		return vols
	}
	defer procFindVolumeClose.Call(h)
	for {
		name := syscall.UTF16ToString(buf)
		vols = append(vols, volume{path: strings.TrimSuffix(name, `\`)})
		r, _, _ := procFindNextVolumeW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if r == 0 {
			break
		}
	}
	// Laufwerksbuchstaben zuordnen
	gvn := k32.NewProc("GetVolumeNameForVolumeMountPointW")
	letters := map[string]string{}
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		rp, _ := syscall.UTF16PtrFromString(root)
		out := make([]uint16, 128)
		r, _, _ := gvn.Call(uintptr(unsafe.Pointer(rp)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)))
		if r != 0 {
			letters[strings.TrimSuffix(syscall.UTF16ToString(out), `\`)] = string(c) + ":"
		}
	}
	for i := range vols {
		vols[i].letter = letters[vols[i].path]
		h, err := openHandle(vols[i].path, 0, 0)
		if err != nil {
			continue
		}
		out := make([]byte, 8+24*16)
		if _, err := ioctl(h, ioctlVolumeGetVolumeDiskExtents, nil, out); err == nil {
			n := num.Len(binary.LittleEndian.Uint32(out))
			for j := 0; j < n && 8+24*j+24 <= len(out); j++ {
				e := out[8+24*j:]
				vols[i].disks = append(vols[i].disks, num.Len(binary.LittleEndian.Uint32(e)))
				vols[i].offsets = append(vols[i].offsets, int64(binary.LittleEndian.Uint64(e[8:])))
			}
		}
		syscall.CloseHandle(h)
	}
	return vols
}

func diskNumberFromPath(path string) int {
	lp := strings.ToLower(path)
	i := strings.Index(lp, "physicaldrive")
	if i < 0 {
		return -1
	}
	n := 0
	digits := lp[i+len("physicaldrive"):]
	if digits == "" {
		return -1
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func prepareWrite(path string) (func(), error) { return lockVolumes(path, 0) }

// lockVolumes sperrt alle Volumes des Laufwerks. Mit settle > 0 schaut es danach alle 300 ms nach, ob Windows noch weitere
// einbindet, bis settle Mal hintereinander keines dazugekommen ist.
func lockVolumes(path string, settle int) (func(), error) {
	num := diskNumberFromPath(path)
	if num < 0 {
		return func() {}, nil
	}
	var locked []syscall.Handle
	release := func() {
		for _, h := range locked {
			_, _ = ioctl(h, fsctlUnlockVolume, nil, nil)
			syscall.CloseHandle(h)
		}
	}
	have := map[string]bool{}
	lockNew := func() (bool, error) {
		found := false
		for _, v := range listVolumes() {
			on := false
			for _, dn := range v.disks {
				on = on || dn == num
			}
			if !on || have[v.path] {
				continue
			}
			h, err := openHandle(v.path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0)
			if err != nil {
				return found, fmt.Errorf("Volume %s %s nicht öffnbar: %v", v.letter, v.path, err)
			}
			if h, err = lockVolume(h, v.path); err != nil {
				return found, fmt.Errorf("Volume %s ist in Benutzung und kann nicht gesperrt werden (Programme schließen): %v", v.letter+" "+v.path, err)
			}
			_, _ = ioctl(h, fsctlDismountVolume, nil, nil)
			locked, have[v.path], found = append(locked, h), true, true
		}
		return found, nil
	}
	if _, err := lockNew(); err != nil {
		release()
		return nil, err
	}
	for quiet := 0; quiet < settle; quiet++ {
		time.Sleep(300 * time.Millisecond)
		if found, err := lockNew(); err != nil {
			release()
			return nil, err
		} else if found {
			quiet = -1
		}
	}
	return release, nil
}

// lockVolume sperrt ein Volume. Direkt nach dem Schreiben halten Virenscanner oder die Windows-Suche oft
// noch kurz Dateien offen: fpt versucht es einige Sekunden lang; gelingt es dann nicht, hängt es das Volume
// erzwungen aus (offene Dateien anderer Programme werden damit ungültig – der Benutzer hat bestätigt) und
// sperrt mit einem frischen Griff.
func lockVolume(h syscall.Handle, path string) (syscall.Handle, error) {
	var err error
	for i := 0; i < 25; i++ {
		if _, err = ioctl(h, fsctlLockVolume, nil, nil); err == nil {
			return h, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	_, _ = ioctl(h, fsctlDismountVolume, nil, nil)
	syscall.CloseHandle(h)
	h2, oerr := openHandle(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0)
	if oerr != nil {
		return 0, err
	}
	for i := 0; i < 10; i++ {
		if _, err = ioctl(h2, fsctlLockVolume, nil, nil); err == nil {
			return h2, nil
		}
		_, _ = ioctl(h2, fsctlDismountVolume, nil, nil)
		time.Sleep(200 * time.Millisecond)
	}
	syscall.CloseHandle(h2)
	return 0, err
}

// ---------- Aufzählung ----------

func queryProperty(h syscall.Handle, propID uint32, outSize int) []byte {
	in := make([]byte, 12)
	binary.LittleEndian.PutUint32(in[0:], propID)
	out := make([]byte, outSize)
	n, err := ioctl(h, ioctlStorageQueryProperty, in, out)
	if err != nil {
		return nil
	}
	return out[:n]
}

func cstrAt(b []byte, off uint32) string {
	if off == 0 || int(off) >= len(b) {
		return ""
	}
	end := int(off)
	for end < len(b) && b[end] != 0 {
		end++
	}
	return strings.TrimSpace(string(b[off:end]))
}

var busTypes = map[uint32]string{1: "scsi", 2: "atapi", 3: "ata", 4: "firewire", 5: "ssa", 6: "fibre", 7: "usb", 8: "raid",
	9: "iscsi", 10: "sas", 11: "sata", 12: "sd", 13: "mmc", 14: "virtual", 15: "vhd", 16: "spaces", 17: "nvme", 18: "scm", 19: "ufs"}

// List zählt alle physischen Laufwerke auf.
func List() ([]Info, error) {
	vols := listVolumes()
	sysDrive := strings.ToUpper(os.Getenv("SystemDrive"))
	if sysDrive == "" {
		sysDrive = "C:"
	}
	exeDrive := ""
	if exe, err := os.Executable(); err == nil {
		exeDrive = strings.ToUpper(filepath.VolumeName(exe))
	}
	var out []Info
	since := arrivals()
	misses := 0
	for n := 0; n < 128 && misses < 16; n++ {
		path := fmt.Sprintf(`\\.\PhysicalDrive%d`, n)
		h, err := openHandle(path, 0, 0)
		if err != nil {
			misses++
			continue
		}
		misses = 0
		inf := Info{Path: path, Name: fmt.Sprintf("PhysicalDrive%d", n), Index: n, LogicalSector: 512, Instance: since[n]}
		if desc := queryProperty(h, 0, 1024); len(desc) >= 36 {
			inf.Removable = desc[10] != 0
			inf.Vendor = cstrAt(desc, binary.LittleEndian.Uint32(desc[12:]))
			inf.Model = cstrAt(desc, binary.LittleEndian.Uint32(desc[16:]))
			inf.Firmware = cstrAt(desc, binary.LittleEndian.Uint32(desc[20:]))
			inf.Serial = cstrAt(desc, binary.LittleEndian.Uint32(desc[24:]))
			inf.Transport = busTypes[binary.LittleEndian.Uint32(desc[28:])]
			if inf.Vendor != "" && !strings.HasPrefix(inf.Model, inf.Vendor) {
				inf.Model = inf.Vendor + " " + inf.Model
			}
		}
		if inf.Transport == "" {
			inf.Transport = "unbekannt"
		}
		if inf.Transport == "ata" {
			inf.Transport = "sata"
		}
		inf.Virtual = inf.Transport == "vhd" // eingehängte VHD/VHDX-Datei
		if sp := queryProperty(h, 7, 16); len(sp) >= 9 {
			inf.RotationalKnown = true
			inf.Rotational = sp[8] != 0
		}
		geo := make([]byte, 256)
		if _, err := ioctl(h, ioctlDiskGetDriveGeometryEx, nil, geo); err == nil {
			inf.LogicalSector = num.Len(binary.LittleEndian.Uint32(geo[20:]))
			inf.Size = int64(binary.LittleEndian.Uint64(geo[24:]))
		}
		inf.PhysicalSector = inf.LogicalSector
		if al := queryProperty(h, 6, 32); len(al) >= 24 {
			if ps := num.Len(binary.LittleEndian.Uint32(al[20:])); ps > 0 {
				inf.PhysicalSector = ps
			}
		}
		syscall.CloseHandle(h)
		for _, v := range vols {
			for j, dn := range v.disks {
				if dn != n {
					continue
				}
				mp := v.letter
				if mp == "" {
					mp = v.path
				}
				inf.Mounts = append(inf.Mounts, mp)
				inf.Partitions = append(inf.Partitions, PartInfo{Name: mp, Path: v.path, Start: v.offsets[j], Mountpoints: []string{mp}})
				if strings.EqualFold(v.letter, sysDrive) {
					inf.System = true
					inf.SystemReason = "Windows-Systemlaufwerk " + sysDrive
				} else if exeDrive != "" && strings.EqualFold(v.letter, exeDrive) && !inf.System {
					inf.System = true
					inf.SystemReason = "Medium, von dem dieses Programm läuft (" + exeDrive + ")"
				}
			}
		}
		out = append(out, inf)
	}
	return out, nil
}

// IsMountedPath ist unter Windows über Volumesperren abgedeckt.
func IsMountedPath(path string) bool { return false }

func syncDev(d *dev) error { return d.f.Sync() }

// MountedVolume: ein eingehängtes Windows-Volume auf einem physischen Laufwerk.
type MountedVolume struct {
	Letter string // „C:“ (leer ohne Buchstabe)
	Path   string // \\?\Volume{…}
	Offset int64  // Beginn auf dem Laufwerk
}

// MountedVolumes liefert die Volumes (mit Laufwerksbuchstaben) auf dem physischen Laufwerk path.
func MountedVolumes(path string) []MountedVolume {
	n := diskNumberFromPath(path)
	if n < 0 {
		return nil
	}
	var out []MountedVolume
	for _, v := range listVolumes() {
		if len(v.disks) == 1 && v.disks[0] == n && v.letter != "" {
			out = append(out, MountedVolume{Letter: v.letter, Path: v.path, Offset: v.offsets[0]})
		}
	}
	return out
}

// DiskVolume ist ein Volume, wie Windows es sieht, mit oder ohne Laufwerksbuchstaben.
type DiskVolume struct {
	Letter string // „C:“ (leer ohne Buchstabe)
	Path   string // \\?\Volume{…}
	Disk   int    // Nummer in \\.\PhysicalDriveN
	Offset int64
}

// DiskVolumes nennt alle Volumes, die auf genau einem Laufwerk liegen.
func DiskVolumes() (out []DiskVolume) {
	for _, v := range listVolumes() {
		if len(v.disks) == 1 {
			out = append(out, DiskVolume{Letter: v.letter, Path: v.path, Disk: v.disks[0], Offset: v.offsets[0]})
		}
	}
	return out
}
