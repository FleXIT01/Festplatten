package carve

// MPEG-Transportstrom: Pakete zu 188 Byte, jedes beginnt mit 0x47 (.ts). Camcorder (AVCHD, .mts) und
// Blu-ray (.m2ts) stellen jedem Paket 4 Byte mit dem Ankunftszeitpunkt voran (192 Byte).
// Am Anfang steht die Programmliste (PAT), manchmal hinter der Senderliste (SDT); ihre Prüfsummen müssen
// stimmen. Die Länge reicht so weit, wie die Pakete lückenlos aufeinander folgen.

const (
	tsSync   = 0x47
	tsPacket = 188
	tsMin    = 8         // weniger Pakete sind keine Aufnahme
	tsJump   = 135000000 // 5 s in 27-MHz-Takten
)

func tsLen(r Reader, off, max int64) (int64, string)  { return mpegTSLen(r, off, max, 0), "" }
func mtsLen(r Reader, off, max int64) (int64, string) { return mpegTSLen(r, off, max, 4), "" }

// mpegTSLen: head ist die Zahl der Bytes vor jedem Paket (0 oder 4).
func mpegTSLen(r Reader, off, max, head int64) int64 {
	size := head + tsPacket
	if !startsTS(r, off, size, head) {
		return 0
	}
	var n int64
	var clock tsClock
	chunk := size * 5000
	for n+size <= max {
		b := rd(r, off+n, int(min64(chunk, max-n)))
		at := int64(0)
		for ; at+size <= int64(len(b)); at += size {
			p := b[at+head:]
			if p[0] != tsSync {
				break
			}
			if head == 4 && clock.newRecording(b[at:at+4], isPAT(p)) && n+at > 0 {
				return (n + at) / size * size
			}
		}
		n += at
		if at+size <= int64(len(b)) || int64(len(b)) < chunk {
			break
		}
	}
	if n < tsMin*size {
		return 0
	}
	return n
}

// tsClock verfolgt die Ankunftszeiten. Eine neue Aufnahme direkt dahinter beginnt mit einer Programmliste und
// eigener Zeitzählung; erkannt wird das nur, wenn die Zeiten davor regelmäßig liefen (nicht jedes Programm
// schreibt sie brauchbar).
type tsClock struct {
	last   uint32
	steady int
}

func (c *tsClock) newRecording(stamp []byte, pat bool) bool {
	now := uint32(stamp[0])<<24 | uint32(stamp[1])<<16 | uint32(stamp[2])<<8 | uint32(stamp[3])
	jump := (now-c.last)&0x3FFFFFFF > tsJump
	c.last = now
	if !jump {
		c.steady++
		return false
	}
	was := c.steady
	c.steady = 0
	return pat && was >= 32
}

// startsTS: PAT im ersten Paket, oder SDT und kurz danach die PAT.
func startsTS(r Reader, off, size, head int64) bool {
	b := rd(r, off, int(4*size))
	if int64(len(b)) < size {
		return false
	}
	if validSection(b[head:size], 0, 0) {
		return true
	}
	if !validSection(b[head:size], 0x11, 0x42) {
		return false
	}
	for at := size; at+size <= int64(len(b)); at += size {
		if validSection(b[at+head:at+size], 0, 0) {
			return true
		}
	}
	return false
}

// isPAT: Paket mit dem Anfang der Programmliste (PID 0).
func isPAT(p []byte) bool { return p[0] == tsSync && p[1] == 0x40 && p[2] == 0 }

// validSection: Paket mit dem Anfang der Tabelle table auf der Kennung pid, samt Prüfsumme.
func validSection(p []byte, pid, table byte) bool {
	if len(p) < tsPacket || p[0] != tsSync || p[1] != 0x40 || p[2] != pid || p[3]&0x10 == 0 {
		return false
	}
	at := 4
	if p[3]&0x20 != 0 { // vor den Daten steht ein Zusatzfeld
		at += 1 + int(p[4])
	}
	if at >= tsPacket {
		return false
	}
	at += 1 + int(p[at]) // Zeiger auf den Abschnitt
	if at+3 > tsPacket || p[at] != table || p[at+1]&0x80 == 0 {
		return false
	}
	n := 3 + (int(p[at+1]&0x0F)<<8 | int(p[at+2]))
	return n >= 12 && at+n <= tsPacket && mpegCRC(p[at:at+n]) == 0
}

// mpegCRC ist die CRC-32 der MPEG-Tabellen (nicht gespiegelt); samt angehängter Prüfsumme ergibt sie 0.
func mpegCRC(b []byte) uint32 {
	crc := ^uint32(0)
	for _, c := range b {
		crc ^= uint32(c) << 24
		for i := 0; i < 8; i++ {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04C11DB7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
