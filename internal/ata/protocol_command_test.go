package ata

import (
	"encoding/binary"
	"errors"
	"testing"
)

// Werte und Stellen laut winioctl.h und nvme.h.
func TestSelfTestCommandWindows(t *testing.T) {
	const access = 3 // FILE_READ_ACCESS | FILE_WRITE_ACCESS
	if want := 0x2D<<16 | access<<14 | 0x04F0<<2; ioctlStorageProtocolCommand != want {
		t.Fatalf("IOCTL 0x%X, erwartet 0x%X", ioctlStorageProtocolCommand, want)
	}
	for _, code := range []uint32{1, 2, 15} {
		b := selfTestCommand(code)
		if len(b) != 144 {
			t.Fatalf("Länge %d", len(b))
		}
		want := map[int]uint32{0: 1, 4: 84, 8: 3, 12: 0x80000000, 24: 64, 40: 30, 56: 1, 80: 0x14, 84: 0xFFFFFFFF, 120: code}
		for i := 0; i < len(b); i += 4 {
			if got := binary.LittleEndian.Uint32(b[i:]); got != want[i] {
				t.Errorf("Code %d, Stelle %d: 0x%X, erwartet 0x%X", code, i, got, want[i])
			}
		}
	}
}

func TestProtocolResult(t *testing.T) {
	b := selfTestCommand(1)
	if protocolResult(b) == nil {
		t.Error("Status „wartet noch“ gilt als Erfolg")
	}
	binary.LittleEndian.PutUint32(b[16:], 1)
	if err := protocolResult(b); err != nil {
		t.Error(err)
	}
	binary.LittleEndian.PutUint32(b[16:], 0xFF)
	if err := protocolResult(b); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	if protocolResult(b[:20]) == nil {
		t.Error("zu kurze Antwort gilt als Erfolg")
	}
}
