package ata

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestOpalTokensAndPacket(t *testing.T) {
	var tk tokens
	tk.uint(5)
	tk.uint(105)
	tk.uint(0x1234)
	tk.bytes(uidAdminSP)
	tk.bytes(bytes.Repeat([]byte("A"), 32))
	want := []byte{0x05, 0x81, 105, 0x82, 0x12, 0x34, 0xA8, 0, 0, 2, 5, 0, 0, 0, 1, 0xD0, 32}
	if !bytes.Equal(tk[:len(want)], want) {
		t.Fatalf("Kodierung % x", tk[:len(want)])
	}
	a := decodeTokens(tk)
	if len(a) != 5 || a[1].num != 105 || a[2].num != 0x1234 || !bytes.Equal(a[3].bytes, uidAdminSP) || len(a[4].bytes) != 32 {
		t.Fatalf("Dekodierung: %+v", a)
	}
	call := methodCall(uidSMU, uidStartSession, func(t *tokens) { t.uint(1) })
	p := packet(0x07FE, 0, 0, call)
	if len(p)%512 != 0 || binary.BigEndian.Uint16(p[4:]) != 0x07FE {
		t.Fatal("ComPacket falsch")
	}
	_, _, pl, _, err := unpack(p)
	if err != nil || !bytes.Equal(pl, call) {
		t.Fatalf("Packet-Rundreise: %v", err)
	}
	// Antwort mit Status 0
	if st, err := statusOf(decodeTokens(call)); err != nil || st != 0 {
		t.Fatal("Status")
	}
}

func TestDiscoveryParse(t *testing.T) {
	b := make([]byte, 256)
	feats := []byte{
		0x00, 0x02, 0x10, 0x0C, 0x0F, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, // Locking: unterstützt, aktiv, gesperrt, verschlüsselt
		0x02, 0x03, 0x10, 0x10, 0x07, 0xFE, 0x00, 0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, // Opal 2.0, ComID 0x07FE
	}
	copy(b[48:], feats)
	binary.BigEndian.PutUint32(b, uint32(44+len(feats)))
	inf, err := ParseDiscovery(b)
	if err != nil || inf.BaseComID != 0x07FE || !inf.Locked || !inf.LockingEnabled || inf.SSC[0] != "Opal 2.0" {
		t.Fatalf("%+v %v", inf, err)
	}
}
