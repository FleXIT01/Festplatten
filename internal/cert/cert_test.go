package cert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignVerifyTamper(t *testing.T) {
	dir := t.TempDir()
	os.Setenv("FPT_KEY_DIR", filepath.Join(dir, "key"))
	p := NewPayload("disk-wipe", "fpt", "test")
	p.Device = &DeviceSection{Model: "TestDisk", Serial: "SN123", Size: 1000}
	p.Standard = "NIST"
	p.Result = "ERFOLGREICH"
	files, err := Write(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Verify(files[0], ""); err != nil {
		t.Fatalf("gültiges Zertifikat abgelehnt: %v", err)
	}
	b, _ := os.ReadFile(files[0])
	bad := strings.Replace(string(b), "SN123", "SN999", 1)
	os.WriteFile(files[0], []byte(bad), 0o644)
	if _, _, err := Verify(files[0], ""); err == nil {
		t.Fatal("manipuliertes Zertifikat nicht erkannt")
	}
	h, _ := os.ReadFile(files[1])
	if !strings.Contains(string(h), "ERFOLGREICH") {
		t.Fatal("HTML ohne Ergebnis")
	}
}
