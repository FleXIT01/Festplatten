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
	ivStep     uint64 // Schritt der IV-Nummer je Sektor (0 = 1); LUKS2 zählt auch bei 4096er-Sektoren in 512ern
	c          crypt.SectorCipher
	// Für BitLocker: Sonderbehandlung je Sektor
	mapSector func(sec int64, buf []byte) (handled bool, err error)
	// Selbst angelegtes BitLocker: wohin ein Sektor geschrieben wird; false = gehört BitLocker, nicht beschreiben
	mapWrite func(sec int64) (dst int64, ok bool)
	reserve  int64      // so viele Bytes am Anfang muss das Dateisystem freilassen
	holes    [][2]int64 // BitLocker: Bereiche, die ihm gehören (lesen sich als Nullen)
	kind     string
	key      []byte
	slot     int // LUKS: Schlüsselplatz, der geöffnet hat
	Info     string
	Hash     string       // VeraCrypt: Kurzname der erkannten Schlüsselableitung (sha512, …, argon2); sonst leer
	Hidden   bool         // VeraCrypt: verstecktes Volume
	dm       string       // LUKS: Verfahren in der Schreibweise des Kernels, z. B. aes-xts-plain64
	cipher   string       // VeraCrypt, selbst angelegt: Name des Verfahrens
	rw       bool         // selbst angelegter Container (CreateLUKS2): beschreibbar
	mu       sync.RWMutex // exklusiv nur, wenn ein Schreibzugriff Sektoren erst einlesen muss
	bufs     sync.Pool
}

// iv liefert die Sektornummer, mit der Sektor s verschlüsselt ist.
func (v *Volume) iv(s int64) uint64 {
	if v.ivStep > 1 {
		return v.ivOffset + uint64(s)*v.ivStep
	}
	return v.ivOffset + uint64(s)
}

// readSrc/writeSrc: Zugriff auf das Laufwerk. Verschlüsselt wird bei VeraCrypt immer in 512-Byte-Einheiten,
// Laufwerke mit 4096-Byte-Sektoren nehmen aber nur ganze Sektoren.
func (v *Volume) readSrc(b []byte, off int64) error {
	if int64(v.src.SectorSize()) <= v.sectorSize {
		return disk.ReadFull(v.src, b, off)
	}
	r, err := disk.ReadSectors(v.src, off, len(b))
	if err == nil && copy(b, r) < len(b) {
		err = io.ErrUnexpectedEOF
	}
	return err
}

func (v *Volume) writeSrc(b []byte, off int64) error {
	if int64(v.src.SectorSize()) <= v.sectorSize {
		_, err := v.src.WriteAt(b, off)
		return err
	}
	return disk.WriteSectors(v.src, off, b)
}

const volBatch = 256 // Sektoren je Durchgang

func (v *Volume) getBuf() *[]byte {
	if b, ok := v.bufs.Get().(*[]byte); ok {
		return b
	}
	b := disk.AlignedBuf(int(volBatch * v.sectorSize))
	return &b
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
	v.mu.RLock()
	defer v.mu.RUnlock()
	ss := v.sectorSize
	first := off / ss
	last := (off + int64(n) - 1) / ss
	buf := v.getBuf()
	defer v.bufs.Put(buf)
	done := 0
	for s := first; s <= last; s += volBatch {
		cnt := last - s + 1
		if cnt > volBatch {
			cnt = volBatch
		}
		need := int(cnt * ss)
		b := (*buf)[:need]
		if err := v.readSrc(b, v.off+s*ss); err != nil {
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
			v.c.DecryptSector(sec, v.iv(s+k))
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
	if !v.rw {
		return 0, fmt.Errorf("entschlüsselte Volumes sind nur lesbar – Inhalt mit 'fpt image create' sichern")
	}
	if off < 0 || off+int64(len(p)) > v.size {
		return 0, fmt.Errorf("Schreiben außerhalb des Containers (%d+%d > %d)", off, len(p), v.size)
	}
	if len(p) == 0 {
		return 0, nil
	}
	ss := v.sectorSize
	// Ganze Sektoren dürfen mehrere gleichzeitig schreiben. Angeschnittene werden gelesen, ergänzt und zurück-
	// geschrieben; dazwischen darf niemand sonst ran.
	unit := ss
	if n := int64(v.src.SectorSize()); n > unit {
		unit = n
	}
	if (v.off+off)%unit == 0 && int64(len(p))%unit == 0 && off%ss == 0 {
		v.mu.RLock()
		defer v.mu.RUnlock()
	} else {
		v.mu.Lock()
		defer v.mu.Unlock()
	}
	buf := v.getBuf()
	defer v.bufs.Put(buf)
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		s := pos / ss
		cnt := (pos+int64(len(p)-done)-1)/ss - s + 1
		if cnt > volBatch {
			cnt = volBatch
		}
		need := int(cnt * ss)
		b := (*buf)[:need]
		from := int(pos - s*ss)
		n := copy(b[from:], p[done:])
		// angeschnittene Sektoren am Rand: bisherigen Inhalt einlesen
		for _, k := range []int64{0, cnt - 1} {
			lo, hi := int(k*ss), int((k+1)*ss)
			if from > lo || from+n < hi {
				sec := make([]byte, ss)
				if err := v.readSrc(sec, v.off+(s+k)*ss); err != nil {
					return done, err
				}
				h := false
				if v.mapSector != nil {
					var err error
					if h, err = v.mapSector(s+k, sec); err != nil {
						return done, err
					}
				}
				if !h {
					v.c.DecryptSector(sec, v.iv(s+k))
				}
				if k == 0 {
					copy(b[lo:from], sec[:from-lo])
				}
				if e := from + n; e < hi && e >= lo {
					copy(b[e:hi], sec[e-lo:])
				}
			}
		}
		run := int64(0) // ab hier noch nicht geschrieben
		flush := func(to int64) error {
			if to == run {
				return nil
			}
			return v.writeSrc(b[run*ss:to*ss], v.off+(s+run)*ss)
		}
		for k := int64(0); k < cnt; k++ {
			sec := b[k*ss : (k+1)*ss]
			if v.mapWrite != nil {
				if dst, ok := v.mapWrite(s + k); !ok || dst != s+k {
					if err := flush(k); err != nil {
						return done, err
					}
					run = k + 1
					if ok {
						v.c.EncryptSector(sec, v.iv(dst))
						if err := v.writeSrc(sec, v.off+dst*ss); err != nil {
							return done, err
						}
					}
					continue
				}
			}
			v.c.EncryptSector(sec, v.iv(s+k))
		}
		if err := flush(cnt); err != nil {
			return done, err
		}
		done += n
	}
	return done, nil
}

// Grow vergrößert einen beschreibbaren Container (für disk.Grow).
func (v *Volume) Grow(size int64) error {
	if !v.rw {
		return fmt.Errorf("Volume ist nur lesbar")
	}
	size = (size + v.sectorSize - 1) / v.sectorSize * v.sectorSize
	if size <= v.size {
		return nil
	}
	if err := disk.Grow(v.src, v.off+size); err != nil {
		return err
	}
	v.size = size
	return nil
}

// FSArea: So viel muss ein Dateisystem am Anfang freilassen, und so groß darf es sein.
func (v *Volume) FSArea() (reserve, size int64) { return v.reserve, v.size }

func (v *Volume) Size() int64             { return v.size }
func (v *Volume) SectorSize() int         { return int(v.sectorSize) }
func (v *Volume) PhysicalSectorSize() int { return int(v.sectorSize) }
func (v *Volume) Sync() error {
	if v.rw {
		return v.src.Sync()
	}
	return nil
}
func (v *Volume) Path() string { return v.kind + ":" + v.src.Path() }
func (v *Volume) IsFile() bool { return true }
func (v *Volume) Direct() bool { return false }
func (v *Volume) Fd() uintptr  { return 0 }
func (v *Volume) Close() error { return v.src.Close() }

// Kind liefert "LUKS1", "LUKS2" oder "BitLocker".
func (v *Volume) Kind() string { return v.kind }
