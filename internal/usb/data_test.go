package usb

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// fakeLive ist der Anfang eines Abbilds mit Startcode und zwei belegten Einträgen wie bei fpt-live.iso.
func fakeLive(fill byte) []byte {
	b := bytes.Repeat([]byte{fill}, 3<<20)
	for i := 446; i < 510; i++ {
		b[i] = 0
	}
	binary.LittleEndian.PutUint32(b[446+12:], 6000)
	b[462+4] = 0xEF
	binary.LittleEndian.PutUint32(b[462+12:], 100)
	b[510], b[511] = 0x55, 0xAA
	return b
}

func sparse(t *testing.T, size int64) disk.Device {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stick.img")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, size); err != nil {
		t.Skip(err)
	}
	d, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestDataArea(t *testing.T) {
	d, iso := sparse(t, 4<<30), fakeLive(0x11)
	if _, err := d.WriteAt(iso, 0); err != nil {
		t.Fatal(err)
	}
	if DataArea(d) {
		t.Fatal("Bereich gefunden, bevor es ihn gibt")
	}
	size, err := AddData(d, int64(len(iso)))
	if err != nil || size < 2<<30 || !DataArea(d) {
		t.Fatalf("%d %v", size, err)
	}
	got, _ := disk.ReadSectors(d, 0, 4096)
	if !bytes.Equal(got[:446], iso[:446]) || !bytes.Equal(got[446:478], iso[446:478]) {
		t.Error("Startcode oder Einträge des Live-Systems verändert")
	}
	// Aktualisieren: neuer Startcode, der Eintrag bleibt
	neu := fakeLive(0x22)
	src, err := KeepData(bytes.NewReader(neu), int64(len(neu)), d)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(neu))
	if _, err := src.ReadAt(buf, 0); err != nil {
		t.Fatal(err)
	}
	if buf[0] != 0x22 || !bytes.Equal(buf[512:], neu[512:]) {
		t.Error("Inhalt des neuen Live-Systems verändert")
	}
	if _, err := d.WriteAt(buf, 0); err != nil || !DataArea(d) {
		t.Errorf("Bereich nach dem Aktualisieren weg: %v", err)
	}
	if _, err := KeepData(bytes.NewReader(neu), DataStart+1, d); err == nil {
		t.Error("zu großes Live-System angenommen")
	}
}

func TestDataAreaSmallStick(t *testing.T) {
	d := sparse(t, 1<<30)
	iso := fakeLive(1)
	_, _ = d.WriteAt(iso, 0)
	if n, err := AddData(d, int64(len(iso))); n != 0 || err != nil || DataArea(d) {
		t.Errorf("kleiner Stick: %d %v", n, err)
	}
	if src, err := KeepData(bytes.NewReader(iso), 1, d); err != nil || src == nil {
		t.Errorf("Stick ohne Bereich: %v", err)
	}
}
