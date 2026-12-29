// Package ata implementiert direkte Laufwerksbefehle (ATA, NVMe, SCSI)
// ohne externe Werkzeuge: IDENTIFY, SMART, Security Erase, Sanitize,
// HPA/DCO, NVMe Format/Sanitize/Logs/Firmware.
package ata

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Dir ist die Datenrichtung eines Befehls.
type Dir int

const (
	DirNone Dir = iota
	DirIn
	DirOut
)

// ErrUnsupported: Plattform oder Gerät unterstützt den Befehl nicht.
var ErrUnsupported = errors.New("auf dieser Plattform/diesem Gerät nicht unterstützt")

// Regs sind ATA-Taskfile-Register (48-Bit-fähig).
type Regs struct {
	Feature uint16
	Count   uint16
	LBA     uint64
	Device  byte
	Command byte
	// Rückgabe
	Status byte
	Error  byte
}

// ATAError beschreibt einen vom Gerät abgewiesenen Befehl.
type ATAError struct {
	Cmd    byte
	Status byte
	Err    byte
}

func (e *ATAError) Error() string {
	if e.Err&0x04 != 0 {
		return fmt.Sprintf("Das Laufwerk kennt diesen Befehl nicht oder hat ihn gesperrt (ATA 0x%02X, Status 0x%02X, Fehler 0x%02X, ABRT)", e.Cmd, e.Status, e.Err)
	}
	return fmt.Sprintf("ATA-Befehl 0x%02X abgewiesen (Status 0x%02X, Fehler 0x%02X)", e.Cmd, e.Status, e.Err)
}

// SCSIError enthält Sense-Daten.
type SCSIError struct {
	Status   byte
	Key      byte
	ASC      byte
	ASCQ     byte
	HostInfo string
}

func (e *SCSIError) Error() string {
	return fmt.Sprintf("SCSI-Fehler: Status 0x%02X, Sense-Key 0x%X, ASC/ASCQ 0x%02X/0x%02X %s%s", e.Status, e.Key, e.ASC, e.ASCQ, senseText(e.Key, e.ASC, e.ASCQ), e.HostInfo)
}

func senseText(k, asc, ascq byte) string {
	switch {
	case k == 0x5 && asc == 0x20:
		return "(Befehl unbekannt)"
	case k == 0x5 && asc == 0x24:
		return "(ungültiges Feld im CDB)"
	case k == 0x2 && asc == 0x04:
		return "(Gerät nicht bereit / Operation läuft)"
	case k == 0x7:
		return "(Daten geschützt)"
	}
	return ""
}

// parseSense extrahiert Sense-Key/ASC/ASCQ (fixed und descriptor format).
func parseSense(sb []byte) (key, asc, ascq byte) {
	if len(sb) < 3 {
		return
	}
	rc := sb[0] & 0x7f
	if rc == 0x72 || rc == 0x73 {
		if len(sb) >= 4 {
			return sb[1] & 0xf, sb[2], sb[3]
		}
		return
	}
	if len(sb) >= 14 {
		return sb[2] & 0xf, sb[12], sb[13]
	}
	return sb[2] & 0xf, 0, 0
}

// parseATAReturn liest ATA-Register aus Descriptor-Sense (ATA Status Return 0x09).
func parseATAReturn(sb []byte, r *Regs) bool {
	if len(sb) < 8 {
		return false
	}
	rc := sb[0] & 0x7f
	if rc == 0x72 || rc == 0x73 {
		addl := int(sb[7])
		d := sb[8:]
		if len(d) > addl {
			d = d[:addl]
		}
		for len(d) >= 2 {
			code, l := d[0], int(d[1])
			if len(d) < l+2 {
				break
			}
			if code == 0x09 && l >= 12 {
				r.Error = d[3]
				r.Count = uint16(d[4])<<8 | uint16(d[5])
				r.LBA = uint64(d[7]) | uint64(d[9])<<8 | uint64(d[11])<<16 | uint64(d[6])<<24 | uint64(d[8])<<32 | uint64(d[10])<<40
				r.Device = d[12]
				r.Status = d[13]
				return true
			}
			d = d[l+2:]
		}
		return false
	}
	// Fixed format (ck_cond ohne D_SENSE): eingeschränkt
	if rc == 0x70 || rc == 0x71 {
		if len(sb) >= 18 {
			r.Error = sb[3]
			r.Status = sb[4]
			r.Device = sb[5]
			r.Count = uint16(sb[6])
			r.LBA = uint64(sb[9]) | uint64(sb[10])<<8 | uint64(sb[11])<<16
			return true
		}
	}
	return false
}

// buildSAT16 erzeugt ein ATA PASS-THROUGH(16)-CDB (SAT).
func buildSAT16(r *Regs, ext bool, dir Dir, sectors int, ckCond bool, dma bool) []byte {
	cdb := make([]byte, 16)
	cdb[0] = 0x85
	proto := byte(3) // Non-data
	if dir == DirIn {
		proto = 4
	} else if dir == DirOut {
		proto = 5
	}
	if dma && dir != DirNone {
		proto = 6
	}
	cdb[1] = proto << 1
	if ext {
		cdb[1] |= 1
	}
	var b2 byte
	if ckCond {
		b2 |= 1 << 5
	}
	if dir != DirNone {
		b2 |= 1 << 2 // BYTE_BLOCK: Blöcke
		b2 |= 2      // T_LENGTH: im Sector-Count-Feld
		if dir == DirIn {
			b2 |= 1 << 3
		}
	}
	cdb[2] = b2
	cdb[3] = byte(r.Feature >> 8)
	cdb[4] = byte(r.Feature)
	cdb[5] = byte(r.Count >> 8)
	cdb[6] = byte(r.Count)
	cdb[7] = byte(r.LBA >> 24)
	cdb[8] = byte(r.LBA)
	cdb[9] = byte(r.LBA >> 32)
	cdb[10] = byte(r.LBA >> 8)
	cdb[11] = byte(r.LBA >> 40)
	cdb[12] = byte(r.LBA >> 16)
	cdb[13] = r.Device
	if !ext {
		cdb[13] |= byte(r.LBA>>24) & 0x0f
	}
	cdb[14] = r.Command
	_ = sectors
	return cdb
}

// ataString dekodiert byte-vertauschte ATA-Zeichenketten.
func ataString(b []byte) string {
	out := make([]byte, len(b))
	for i := 0; i+1 < len(b); i += 2 {
		out[i], out[i+1] = b[i+1], b[i]
	}
	return strings.TrimSpace(strings.TrimRight(string(out), "\x00"))
}

func word(b []byte, w int) uint16 { return binary.LittleEndian.Uint16(b[w*2:]) }

const (
	shortTimeout = 15 * time.Second
	longTimeout  = 24 * time.Hour
)
