package app

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/sysrepair"
	"github.com/flexit01/festplatten/internal/winreg"
)

// winProgramm baut ein kleinstes Windows-Programm, dessen „Signatur“ die Prüfsumme enthält.
func winProgramm() []byte {
	b := make([]byte, 0x400)
	le := binary.LittleEndian
	copy(b, "MZ")
	le.PutUint32(b[0x3C:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	le.PutUint16(b[0x84:], 0x8664)
	le.PutUint16(b[0x98:], 0x20b)
	dir := 0x98 + 0x90
	h := sha256.New()
	h.Write(b[:0x98+0x40])
	h.Write(b[0x98+0x44 : dir])
	h.Write(b[dir+8:])
	le.PutUint32(b[dir:], uint32(len(b)))
	le.PutUint32(b[dir+4:], 64)
	return append(append(b, make([]byte, 32)...), h.Sum(nil)...)
}

// Die Oberfläche weist nur dann auf den Windows-Reparatur-Stick hin, wenn Systemdateien oder die Registry zerstört sind.
// Aus den Meldungen selbst lässt sich das in sieben Sprachen nicht lesen, deshalb sagt es der Bericht.
func TestWinSystemFiles(t *testing.T) {
	dir := t.TempDir()
	hive, err := winreg.Build(&winreg.Node{Name: "ROOT"}, "SYSTEM", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"winload.efi": winProgramm(), "ntoskrnl.exe": winProgramm(), "hal.dll": winProgramm(), "ntdll.dll": winProgramm(),
		"config/SYSTEM": hive, "config/SOFTWARE": hive}
	for f, b := range files {
		p := filepath.Join(dir, "Windows", "System32", f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	systems := []sysrepair.WinRoot{{Dir: dir}}
	if winSystemFiles(systems, true) {
		t.Errorf("heiles Windows gilt als zerstört: %v", systems[0].KernelFaults(true))
	}
	if winSystemFiles(nil, true) {
		t.Error("ohne Windows gibt es keine Systemdateien")
	}
	for _, f := range []string{"ntoskrnl.exe", "config/SOFTWARE"} {
		p := filepath.Join(dir, "Windows", "System32", f)
		if err := os.WriteFile(p, []byte("kaputt"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !winSystemFiles(systems, true) {
			t.Errorf("zerstörtes %s nicht erkannt", f)
		}
		if err := os.WriteFile(p, files[f], 0o600); err != nil {
			t.Fatal(err)
		}
	}
	line, err := json.Marshal(sysRepairReport{Kind: "windows", State: "stuck", Files: true})
	if err != nil || !strings.Contains(string(line), `"files":true`) {
		t.Errorf("Bericht an die Oberfläche: %s %v", line, err)
	}
}
