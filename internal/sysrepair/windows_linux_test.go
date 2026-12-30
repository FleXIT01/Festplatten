package sysrepair

import (
	"bytes"
	"testing"
)

func TestMBR(t *testing.T) {
	s := make([]byte, 512)
	copy(s[440:], "\x78\x56\x34\x12")
	s[446+4], s[446+16+4], s[446+16] = 7, 7, 0x80
	s[510], s[511] = 0x55, 0xAA
	if mbrFault(s, 1) == "" {
		t.Error("leerer Startcode nicht erkannt")
	}
	f := fixMBR(s, 1)
	if mbrFault(f, 1) != "" || !bytes.Equal(f[:440], mbrCode) || f[446] != 0x80 || f[446+16] != 0 || !bytes.Equal(f[440:446], s[440:446]) || f[510] != 0x55 {
		t.Errorf("% x", f[440:])
	}
	g := append([]byte(nil), s...)
	copy(g[0x180:], "GRUB \x00Geom")
	if h := fixMBR(g, 1); !bytes.Equal(h[:440], g[:440]) || h[446] != 0x80 {
		t.Error("GRUB überschrieben")
	}
	if len(mbrCode) != 440 {
		t.Error(len(mbrCode))
	}
}
