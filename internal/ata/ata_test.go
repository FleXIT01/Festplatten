package ata

import (
	"encoding/binary"
	"testing"
)

func TestParseIdentify(t *testing.T) {
	b := make([]byte, 512)
	w := func(n int, v uint16) { binary.LittleEndian.PutUint16(b[n*2:], v) }
	putATAString(b[20:40], "S3Z9NB0K123456")
	putATAString(b[46:54], "RVT02B6Q")
	putATAString(b[54:94], "Samsung SSD 860 EVO 500GB")
	w(83, 1<<10|1<<11) // LBA48, DCO
	w(82, 1|1<<10)     // SMART, HPA
	w(85, 1)
	w(100, 0x6030)
	w(101, 0x3A38) // 976773168
	w(128, 1|8|32) // Security unterstützt, frozen, enhanced
	w(89, 2)
	w(90, 2)
	w(217, 1)
	w(169, 1)
	w(59, 1<<12|1<<15)
	id := ParseIdentify(b)
	if id.Model != "Samsung SSD 860 EVO 500GB" || id.Serial != "S3Z9NB0K123456" || id.Firmware != "RVT02B6Q" {
		t.Fatalf("Strings: %q %q %q", id.Model, id.Serial, id.Firmware)
	}
	if id.Sectors != 976773168 || !id.LBA48 || !id.HPASupported || !id.DCOSupported || id.RotationRate != 1 || !id.TRIM {
		t.Fatalf("Felder: %+v", id)
	}
	if !id.Security.Supported || !id.Security.Frozen || !id.Security.EnhancedSupported || id.Security.NormalEraseMin != 4 {
		t.Fatalf("Security: %+v", id.Security)
	}
	if !id.Sanitize.Supported || !id.Sanitize.Block || id.Sanitize.Crypto {
		t.Fatalf("Sanitize: %+v", id.Sanitize)
	}
}

func TestSATAndSense(t *testing.T) {
	r := &Regs{Command: 0x27, Device: 0x40}
	cdb := buildSAT16(r, true, DirNone, 0, true, false)
	if cdb[0] != 0x85 || cdb[1] != (3<<1|1) || cdb[2] != 1<<5 || cdb[14] != 0x27 {
		t.Fatalf("CDB % x", cdb)
	}
	// Descriptor-Sense mit ATA-Status-Rückgabe: LBA 0x0000_3A38_6D2F
	sb := make([]byte, 22)
	sb[0], sb[7] = 0x72, 14
	d := sb[8:]
	d[0], d[1] = 0x09, 0x0c
	d[2] = 1
	d[11], d[9], d[7] = 0x38, 0x6D, 0x2F // high, mid, low (7:0)
	d[10], d[8], d[6] = 0x00, 0x00, 0x3A // 15:8
	d[13] = 0x50
	var out Regs
	if !parseATAReturn(sb, &out) {
		t.Fatal("nicht erkannt")
	}
	if out.LBA != 0x3A386D2F || out.Status != 0x50 {
		t.Fatalf("LBA %x Status %x", out.LBA, out.Status)
	}
}

func TestNVMeSMARTParse(t *testing.T) {
	b := make([]byte, 512)
	binary.LittleEndian.PutUint16(b[1:], 273+42)
	b[3], b[4], b[5] = 100, 10, 7
	binary.LittleEndian.PutUint64(b[48:], 1000)
	binary.LittleEndian.PutUint64(b[128:], 12345)
	s := ParseNVMeSMART(b)
	if s.TemperatureC != 42 || s.PercentageUsed != 7 || s.PowerOnHours.Int64() != 12345 || s.DataUnitsWritten.Int64() != 1000 {
		t.Fatalf("%+v", s)
	}
}

// Gegenprobe zum Review-Fund: Nur eine fehlerfreie REQUEST-SENSE-Antwort darf als „Sanitize fertig“
// gelten – NOT READY ohne Medium, Medien-/Hardwarefehler oder Müll dürfen nie 100 % melden.
func TestSCSISanitizeState(t *testing.T) {
	fixed := func(key, asc, ascq byte, prog uint16) []byte {
		b := make([]byte, 252)
		b[0], b[2], b[7], b[12], b[13] = 0x70, key, 10, asc, ascq
		if prog != 0 {
			b[15] = 0x80
			b[16], b[17] = byte(prog>>8), byte(prog)
		}
		return b
	}
	desc := func(key, asc, ascq byte, prog uint16) []byte {
		b := make([]byte, 252)
		b[0], b[1], b[2], b[3], b[7] = 0x72, key, asc, ascq, 8
		b[8], b[9], b[12] = 0x02, 6, 0x80
		b[13], b[14] = byte(prog>>8), byte(prog)
		return b
	}
	for _, c := range []struct {
		name              string
		buf               []byte
		done, run, failed bool
		err               bool
		pct               float64
	}{
		{"läuft fixed 50%", fixed(2, 0x04, 0x1b, 0x8000), false, true, false, false, 50},
		{"läuft descriptor 25%", desc(2, 0x04, 0x1b, 0x4000), false, true, false, false, 25},
		{"wird bereit", fixed(2, 0x04, 0x01, 0), false, true, false, false, 0},
		{"fertig NO SENSE", fixed(0, 0, 0, 0), true, false, false, false, 100},
		{"fertig UNIT ATTENTION", fixed(6, 0x29, 0, 0), true, false, false, false, 100},
		{"fehlgeschlagen", fixed(3, 0x31, 0x03, 0), false, false, true, false, 0},
		{"kein Medium", fixed(2, 0x3a, 0, 0), false, false, false, true, 0},
		{"Medienfehler", fixed(3, 0x11, 0, 0), false, false, false, true, 0},
		{"Hardwarefehler", fixed(4, 0x44, 0, 0), false, false, false, true, 0},
		{"leere Antwort", make([]byte, 252), false, false, false, true, 0},
		{"zu kurz", []byte{0x70}, false, false, false, true, 0},
	} {
		p, err := scsiSanitizeState(c.buf)
		if (err != nil) != c.err || p.Completed != c.done || p.InProgress != c.run || p.Failed != c.failed || p.Percent != c.pct {
			t.Errorf("%s: %+v err=%v", c.name, p, err)
		}
	}
}

func TestParseIdentifyKurz(t *testing.T) {
	for _, n := range []int{0, 1, 40, 100, 511} {
		id := ParseIdentify(make([]byte, n))
		if id == nil || id.Security.Supported || id.LBA48 {
			t.Errorf("%d Byte: %+v", n, id)
		}
	}
}
