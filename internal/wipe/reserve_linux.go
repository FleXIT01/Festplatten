package wipe

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"unsafe"
)

const (
	ext4Magic = 0xEF53
	xfsMagic  = 0x58465342
)

// fillReserve überschreibt auf dem schon vollen ext4 auch den Platz, den es sogar root vorenthält
// (reserved_clusters, bis 2 %). Die Reserve sichert ext4 beim verzögerten Schreiben ab; darum ist sie nur
// kurz aufgehoben und wird mit sofort geschriebenen Blöcken gefüllt. Ohne root passiert nichts. Bei XFS
// bleibt die Reserve unangetastet: Ohne sie kann das Dateisystem nicht mehr zuverlässig schreiben.
func fillReserve(dir, workDir string, block []byte) (written int64) {
	var st syscall.Statfs_t
	var s syscall.Stat_t
	if syscall.Statfs(dir, &st) != nil || uint32(st.Type) != ext4Magic || syscall.Stat(dir, &s) != nil {
		return 0
	}
	major, minor := uint64(s.Dev)>>8&0xfff, uint64(s.Dev)&0xff|uint64(s.Dev)>>12&0xfff00
	real, err := filepath.EvalSymlinks("/sys/dev/block/" + strconv.FormatUint(major, 10) + ":" + strconv.FormatUint(minor, 10))
	if err != nil {
		return 0
	}
	p := "/sys/fs/ext4/" + filepath.Base(real) + "/reserved_clusters"
	old, err := os.ReadFile(p)
	if err != nil {
		return 0
	}
	f, err := os.OpenFile(filepath.Join(workDir, "reserve.bin"), os.O_CREATE|os.O_WRONLY|syscall.O_DSYNC, 0o600)
	if err != nil {
		return 0
	}
	defer f.Close()
	if os.WriteFile(p, []byte("0"), 0) != nil {
		return 0
	}
	defer func() { _ = os.WriteFile(p, old, 0) }()
	for {
		n, err := f.Write(block)
		written += int64(n)
		if err != nil || n == 0 {
			break
		}
	}
	// Auch Verzeichnis- und Verwaltungsblöcke der Füllung liegen auf früher belegtem Platz. Sie stehen
	// zunächst nur im Journal; würden sie vorher wieder frei, bliebe dort der alte Inhalt. Deshalb das
	// Journal jetzt ausschreiben (EXT4_IOC_CHECKPOINT, ab Linux 5.14).
	var flags uint32
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0x4004662B, uintptr(unsafe.Pointer(&flags)))
	return written
}

// hiddenReserve: Reserve, die statfs verschweigt (XFS_IOC_GET_RESBLKS).
func hiddenReserve(dir string, st *syscall.Statfs_t) int64 {
	if uint32(st.Type) != xfsMagic {
		return 0
	}
	f, err := os.Open(dir)
	if err != nil {
		return 0
	}
	defer f.Close()
	var r struct{ blocks, avail uint64 }
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0x80105873, uintptr(unsafe.Pointer(&r))); e != 0 {
		return 0
	}
	return int64(r.avail) * int64(st.Bsize)
}
