package vdisk

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Ein winziges Image darf über Header-Felder keine riesige Tabelle anfordern:
// die Tabelle muss in die Datei passen, sonst Abbruch vor der Speicheranlage.
func TestHeaderTableMustFitFile(t *testing.T) {
	dir := t.TempDir()

	// QCOW2 v2: 64 KiB Cluster, 2^51 Byte groß, L1 mit 2^22 Einträgen (32 MiB) bei Offset 4096.
	q := make([]byte, 4096)
	copy(q, "QFI\xfb")
	binary.BigEndian.PutUint32(q[4:], 2)
	binary.BigEndian.PutUint32(q[20:], 16)
	binary.BigEndian.PutUint64(q[24:], 1<<51)
	binary.BigEndian.PutUint32(q[36:], 1<<22)
	binary.BigEndian.PutUint64(q[40:], 4096)
	qp := filepath.Join(dir, "x.qcow2")
	os.WriteFile(qp, q, 0o600)
	if d, _, err := Open(qp); err == nil {
		d.Close()
		t.Fatal("QCOW2 mit 32-MiB-L1-Tabelle in 4-KiB-Datei wurde geöffnet")
	} else if !strings.Contains(err.Error(), "außerhalb der Datei") {
		t.Fatalf("falscher Fehler: %v", err)
	}

	// VDI: 2^24 Blöcke (64-MiB-Tabelle) in einer 1-KiB-Datei.
	v := make([]byte, 1024)
	copy(v[0x40:], []byte{0x7f, 0x10, 0xda, 0xbe})
	binary.LittleEndian.PutUint32(v[0x44:], 0x00010001)
	binary.LittleEndian.PutUint32(v[0x154:], 512)
	binary.LittleEndian.PutUint32(v[0x158:], 1024)
	binary.LittleEndian.PutUint64(v[0x170:], 1<<44)
	binary.LittleEndian.PutUint32(v[0x178:], 1<<20)
	binary.LittleEndian.PutUint32(v[0x180:], 1<<24)
	vp := filepath.Join(dir, "x.vdi")
	os.WriteFile(vp, v, 0o600)
	if d, _, err := Open(vp); err == nil {
		d.Close()
		t.Fatal("VDI mit 64-MiB-Tabelle in 1-KiB-Datei wurde geöffnet")
	}
}
