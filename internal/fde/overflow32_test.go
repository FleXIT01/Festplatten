package fde

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// LUKS1-Kopf mit unplausibler Rundenzahl im Master-Key-Digest: vorher rechnete fpt nach dem
// ersten passenden Schlüsselplatz bis zu 4 Milliarden PBKDF2-Runden (praktisch ein Hänger).
func TestLUKS1DigestIterBound(t *testing.T) {
	d := testutil.NewMemDisk(1 << 20)
	h := d.Data[:592]
	copy(h, "LUKS\xba\xbe")
	binary.BigEndian.PutUint16(h[6:], 1)
	copy(h[8:], "aes")
	copy(h[40:], "xts-plain64")
	copy(h[72:], "sha256")
	binary.BigEndian.PutUint32(h[104:], 4096)
	binary.BigEndian.PutUint32(h[108:], 64)
	binary.BigEndian.PutUint32(h[164:], 0xFFFFFFFF) // Digest-Runden
	s := h[208:]
	binary.BigEndian.PutUint32(s, 0x00AC71F3) // Platz aktiv
	binary.BigEndian.PutUint32(s[4:], 1)
	binary.BigEndian.PutUint32(s[40:], 8)
	binary.BigEndian.PutUint32(s[44:], 1)
	_, err := openLUKS1(d, 0, h, []byte("pw"))
	if err == nil || !strings.Contains(err.Error(), "Rundenzahl") {
		t.Fatalf("erwartet Fehler wegen Rundenzahl, bekommen: %v", err)
	}
}
