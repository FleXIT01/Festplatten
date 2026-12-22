package ata

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Ein echtes Blockgerät, das keinen dieser Befehle kennt (Loop): Jeder muss mit einem Fehler enden. Ein
// stiller „Erfolg“ hieße, dass fpt eine Löschung bescheinigt, die es nie gab.
func TestLoopRejectsCommands(t *testing.T) {
	path, img := testutil.Loop(t, 1<<20, 512)
	d, err := disk.Open(path, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	want := bytes.Repeat([]byte{0xEE}, 1<<20)
	if _, err := d.WriteAt(want, 0); err != nil {
		t.Fatal(err)
	}
	d.Sync()
	id := &Identify{Sectors: 2048, LBA48: true}
	for name, f := range map[string]func() error{
		"IDENTIFY":          func() error { _, err := IdentifyATA(d); return err },
		"READ NATIVE MAX":   func() error { _, err := ReadNativeMax(d, id); return err },
		"SET MAX":           func() error { return SetMaxSectors(d, id, 2048, false) },
		"DCO IDENTIFY":      func() error { _, _, err := DCOIdentify(d); return err },
		"DCO RESTORE":       func() error { return DCORestore(d) },
		"SET PASSWORD":      func() error { return SecuritySetPassword(d, "fpt", false) },
		"SECURITY ERASE":    func() error { return SecurityErase(d, "fpt", false, false, time.Second) },
		"ATA SANITIZE":      func() error { return ATASanitize(d, "block", 1, 0) },
		"ATA SANITIZE STAT": func() error { _, err := ATASanitizeStatus(d); return err },
		"SCSI SANITIZE":     func() error { return SCSISanitize(d, "block", 1) },
		"SCSI SANITIZE ST":  func() error { _, err := SCSISanitizeProgress(d); return err },
		"SMART":             func() error { _, err := SMARTReadData(d); return err },
		"SMART STATUS":      func() error { _, err := SMARTReturnStatus(d); return err },
		"NVMe IDENTIFY":     func() error { _, err := NVMeIdentifyController(d); return err },
		"NVMe NAMESPACE":    func() error { _, err := NVMeIdentifyNamespace(d, 1); return err },
		"NVMe SMART":        func() error { _, err := NVMeReadSMART(d); return err },
		"NVMe SANITIZE":     func() error { return NVMeSanitize(d, "block", 1) },
		"NVMe SANITIZE ST":  func() error { _, err := NVMeSanitizeStatus(d); return err },
		"NVMe FORMAT":       func() error { return NVMeFormat(d, 1, 0) },
		"NVMe SELFTEST":     func() error { return NVMeSelfTest(d, 1) },
		"NVMe FIRMWARE":     func() error { return NVMeFirmwareUpdate(d, make([]byte, 10), 1, 1, 4096) },
		"direktes Lesen":    func() error { _, err := NewDirect(d, time.Second); return err },
	} {
		if err := f(); err == nil {
			t.Errorf("%s: Erfolg auf einem Gerät, das den Befehl nicht kennt", name)
		}
	}
	if IsNVMe(d) {
		t.Error("Loop-Gerät gilt als NVMe")
	}
	if _, known := SCSISanitizeSupported(d, "block"); known {
		t.Error("Auskunft über SANITIZE ohne Antwort")
	}
	if b, _ := os.ReadFile(img); !bytes.Equal(b, want) {
		t.Error("Inhalt verändert")
	}
}
