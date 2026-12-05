// Package testutil stellt simulierte Laufwerke für Tests bereit.
package testutil

import (
	"errors"
	"sync"
)

// ErrIO simuliert einen Lesefehler (defekter Sektor).
var ErrIO = errors.New("simulierter E/A-Fehler")

// MemDisk ist ein Laufwerk im Speicher mit optionalen Fehlern.
type MemDisk struct {
	SyncErr error // Fehlerinjektion: Sync (und damit Cache-Leeren) schlägt fehl
	mu      sync.Mutex
	Data    []byte
	SS      int
	// BadRead: Sektoren (Offset/SS), deren Lesen fehlschlägt
	BadRead map[int64]bool
	// DropWrite: Sektoren, deren Schreiben stillschweigend ignoriert wird
	DropWrite map[int64]bool
	// RealSize > 0 simuliert einen gefälschten Stick (Adressen werden umgebrochen)
	RealSize int64
	Name     string
}

// NewMemDisk erzeugt ein leeres Laufwerk.
func NewMemDisk(size int64) *MemDisk {
	return &MemDisk{Data: make([]byte, size), SS: 512, BadRead: map[int64]bool{}, DropWrite: map[int64]bool{}, Name: "memdisk"}
}

func (m *MemDisk) phys(off int64) int64 {
	if m.RealSize > 0 {
		return off % m.RealSize
	}
	return off
}

func (m *MemDisk) ReadAt(p []byte, off int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if off >= int64(len(m.Data)) {
		return 0, errors.New("EOF")
	}
	if len(m.BadRead) > 0 {
		for s := off / int64(m.SS); s*int64(m.SS) < off+int64(len(p)); s++ {
			if m.BadRead[s] {
				return 0, ErrIO
			}
		}
	}
	if m.RealSize <= 0 { // Normalfall ohne Adressumbruch: am Stück kopieren (byteweise war es v. a. auf 32 Bit sehr langsam)
		return copy(p, m.Data[off:]), nil
	}
	n := 0
	for n < len(p) && off+int64(n) < int64(len(m.Data)) {
		p[n] = m.Data[m.phys(off+int64(n))]
		n++
	}
	return n, nil
}

func (m *MemDisk) WriteAt(p []byte, off int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.RealSize <= 0 && len(m.DropWrite) == 0 { // Normalfall: am Stück
		if off >= int64(len(m.Data)) {
			return 0, errors.New("hinter Ende")
		}
		n := copy(m.Data[off:], p)
		if n < len(p) {
			return n, errors.New("hinter Ende")
		}
		return n, nil
	}
	for i := 0; i < len(p); i++ {
		o := off + int64(i)
		if o >= int64(len(m.Data)) {
			return i, errors.New("hinter Ende")
		}
		if m.DropWrite[o/int64(m.SS)] {
			continue
		}
		m.Data[m.phys(o)] = p[i]
	}
	return len(p), nil
}

func (m *MemDisk) Size() int64             { return int64(len(m.Data)) }
func (m *MemDisk) SectorSize() int         { return m.SS }
func (m *MemDisk) PhysicalSectorSize() int { return m.SS }
func (m *MemDisk) Sync() error             { return m.SyncErr }
func (m *MemDisk) Close() error            { return nil }
func (m *MemDisk) Path() string            { return m.Name }
func (m *MemDisk) IsFile() bool            { return true }
func (m *MemDisk) Direct() bool            { return false }
func (m *MemDisk) Fd() uintptr             { return 0 }
