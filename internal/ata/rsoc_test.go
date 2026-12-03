package ata

import "testing"

func TestRSOCSupport(t *testing.T) {
	cases := []struct {
		b               []byte
		supported, know bool
	}{
		{[]byte{0, 0x03, 0, 12}, true, true},  // unterstützt nach Norm
		{[]byte{0, 0x05, 0, 12}, true, true},  // unterstützt, herstellerspezifisch
		{[]byte{0, 0x01, 0, 0}, false, true},  // nicht unterstützt
		{[]byte{0, 0x00, 0, 0}, false, false}, // keine Auskunft
		{[]byte{0, 0x83, 0, 12}, true, true},  // CTDP-Bit gesetzt, SUPPORT = 011
		{[]byte{0}, false, false},             // zu kurz
	}
	for _, c := range cases {
		s, k := rsocSupport(c.b)
		if s != c.supported || k != c.know {
			t.Errorf("%x: unterstützt=%v bekannt=%v, erwartet %v/%v", c.b, s, k, c.supported, c.know)
		}
	}
}
