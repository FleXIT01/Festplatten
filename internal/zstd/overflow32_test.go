package zstd

import "testing"

// Überspringbarer Rahmen, dessen Länge knapp unter 2³¹ liegt: 8+n lief auf 32 Bit über.
func TestSkippableFrameLength(t *testing.T) {
	for _, hi := range []byte{0x7F, 0xFF} {
		if _, err := Decode([]byte{0x50, 0x2A, 0x4D, 0x18, 0xFC, 0xFF, 0xFF, hi, 1, 2, 3, 4}, 100); err == nil {
			t.Errorf("Länge %#xFFFFFC: kein Fehler", hi)
		}
	}
}
