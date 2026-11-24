// Package fde entschlüsselt Datenträgerverschlüsselungen (LUKS1, LUKS2,
// BitLocker) lesend – als virtuelles Laufwerk für alle fpt-Funktionen.
package fde

import (
	"fmt"
	"io"
	"sync"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// Volume ist ein entschlüsseltes Volume (nur lesend).
type Volume struct {
	src        disk.Device
	off        int64 // Beginn der verschlüsselten Daten
	size       int64
	sectorSize int64
	ivOffset   uint64 // Sektornummer des ersten Sektors für den IV
	c          crypt.SectorCipher
	// Für BitLocker: Sonderbehandlung je Sektor
	mapSector func(sec int64, buf []byte) (handled bool, err error)
	kind      string
	key       []byte
	Info      string
	mu        sync.Mutex
	buf       []byte
}

func (v *Volume) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= v.size {
		return 0, io.EOF
	}
	n := len(p)
	var eof error
	if off+int64(n) > v.size {
		n = int(v.size - off)
		eof = io.EOF
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	ss := v.sectorSize
	first := off / ss
	last := (off + int64(n) - 1) / ss
	const batch = 256
	done := 0
	for s := first; s <= last; s += batch {
		cnt := last - s + 1
		if cnt > batch {
			cnt = batch
		}
		need := int(cnt * ss)
		if cap(v.buf) < need {
			v.buf = make([]byte, need)
		}
		b := v.buf[:need]
		if err := disk.ReadFull(v.src, b, v.off+s*ss); err != nil {
			return done, err
		}
		for k := int64(0); k < cnt; k++ {
			sec := b[k*ss : (k+1)*ss]
			if v.mapSector != nil {
				h, err := v.mapSector(s+k, sec)
				if err != nil {
					return done, err
				}
				if h {
					continue
				}
			}
			v.c.DecryptSector(sec, v.ivOffset+uint64(s+k))
		}
		// in Ausgabe kopieren
		bs := s * ss
		from := int64(0)
		if off > bs {
			from = off - bs
		}
		to := int64(need)
		if bs+to > off+int64(n) {
			to = off + int64(n) - bs
		}
		done += copy(p[bs+from-off:], b[from:to])
	}
	return n, eof
}

func (v *Volume) WriteAt(p []byte, off int64) (int, error) {
	return 0, fmt.Errorf("entschlüsselte Volumes sind nur lesbar – Inhalt mit 'fpt image create' sichern")
}
func (v *Volume) Size() int64             { return v.size }
func (v *Volume) SectorSize() int         { return int(v.sectorSize) }
func (v *Volume) PhysicalSectorSize() int { return int(v.sectorSize) }
func (v *Volume) Sync() error             { return nil }
func (v *Volume) Path() string            { return v.kind + ":" + v.src.Path() }
func (v *Volume) IsFile() bool            { return true }
func (v *Volume) Direct() bool            { return false }
func (v *Volume) Fd() uintptr             { return 0 }
func (v *Volume) Close() error            { return v.src.Close() }

// Kind liefert "LUKS1", "LUKS2" oder "BitLocker".
func (v *Volume) Kind() string { return v.kind }
