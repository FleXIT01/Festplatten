package ata

import (
	"encoding/binary"
	"testing"
)

func putATAString(b []byte, s string) {
	for len(s) < len(b) {
		s += " "
	}
	for i := 0; i+1 < len(b); i += 2 {
		b[i], b[i+1] = s[i+1], s[i]
	}
}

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
