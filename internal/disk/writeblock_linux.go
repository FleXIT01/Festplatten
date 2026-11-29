package disk

import (
	"os"
	"path/filepath"
	"unsafe"
)

const (
	blkROSet = 0x125D
	blkROGet = 0x125E
)

// SetReadOnly setzt den Schreibschutz des Kernels für das Laufwerk und alle seine Partitionen
// (BLKROSET) – Software-Schreibschutz für forensische Sicherungen. Gilt bis zum Zurücksetzen
// oder Neuanschließen; auch das Betriebssystem kann dann nicht mehr schreiben (kein Journal-Replay).
func SetReadOnly(path string, ro bool) ([]string, error) {
	path = ResolvePath(path)
	targets := []string{path}
	if ms, _ := filepath.Glob(filepath.Join("/sys/block", filepath.Base(path), filepath.Base(path)+"*")); len(ms) > 0 {
		for _, m := range ms {
			targets = append(targets, "/dev/"+filepath.Base(m))
		}
	}
	v := int32(0)
	if ro {
		v = 1
	}
	var done []string
	for _, t := range targets {
		f, err := os.OpenFile(t, os.O_RDONLY, 0)
		if err != nil {
			if t == path {
				return done, err
			}
			continue
		}
		err = ioctlPtr(f.Fd(), blkROSet, unsafe.Pointer(&v))
		f.Close()
		if err != nil {
			return done, err
		}
		done = append(done, t)
	}
	return done, nil
}

// IsReadOnly meldet den Kernel-Schreibschutz (BLKROGET).
func IsReadOnly(path string) (bool, error) {
	f, err := os.OpenFile(ResolvePath(path), os.O_RDONLY, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var v int32
	if err := ioctlPtr(f.Fd(), blkROGet, unsafe.Pointer(&v)); err != nil {
		return false, err
	}
	return v != 0, nil
}
