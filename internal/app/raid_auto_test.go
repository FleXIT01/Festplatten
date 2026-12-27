package app

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mdMember schreibt einen minimalen md-1.2-Superblock (bei Offset 4096) in ein Image.
func mdMember(t *testing.T, path string, uuid [16]byte, level, raidDisks, devNum, role uint32) {
	t.Helper()
	b := make([]byte, 12<<20)
	sb := b[4096:]
	binary.LittleEndian.PutUint32(sb[0:], 0xa92b4efc) // magic
	binary.LittleEndian.PutUint32(sb[4:], 1)          // major version
	copy(sb[16:32], uuid[:])
	copy(sb[32:64], []byte("meinraid"))
	binary.LittleEndian.PutUint32(sb[72:], level)
	binary.LittleEndian.PutUint32(sb[88:], 128) // chunk in 512er = 64 KiB
	binary.LittleEndian.PutUint32(sb[92:], raidDisks)
	binary.LittleEndian.PutUint64(sb[128:], 16) // data offset
	binary.LittleEndian.PutUint32(sb[160:], devNum)
	binary.LittleEndian.PutUint32(sb[220:], raidDisks+2) // max_dev
	binary.LittleEndian.PutUint16(sb[256+2*devNum:], uint16(role))
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// raid auto gruppiert zwei md-Mitglieder und meldet Vollständigkeit; fehlt eins, warnt es.
func TestRaidAuto(t *testing.T) {
	dir := t.TempDir()
	var uuid [16]byte
	for i := range uuid {
		uuid[i] = byte(i + 1)
	}
	a := filepath.Join(dir, "a.img")
	b := filepath.Join(dir, "b.img")
	mdMember(t, a, uuid, 1, 2, 0, 0)
	mdMember(t, b, uuid, 1, 2, 1, 1)
	out := mustOK(t, "raid", "auto", a, b)
	if !strings.Contains(out, "RAID 1") || !strings.Contains(out, "Vollständig") || !strings.Contains(out, "raid:md:") {
		t.Fatalf("auto: %s", out)
	}
	if !strings.Contains(out, a) || !strings.Contains(out, b) {
		t.Fatalf("Mitglieder fehlen: %s", out)
	}
	// nur ein Mitglied eines RAID 5 (3 Platten) → nicht rekonstruierbar
	var u2 [16]byte
	u2[0] = 0x99
	c := filepath.Join(dir, "c.img")
	mdMember(t, c, u2, 5, 3, 0, 0)
	out = mustOK(t, "raid", "auto", c)
	if !strings.Contains(out, "Fehlende Mitglieder: 2") {
		t.Fatalf("RAID5 degradiert: %s", out)
	}
}
