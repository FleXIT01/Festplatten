package vdisk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Ein Image darf über Extent-/Elternnamen keine Datei außerhalb seines Ordners
// öffnen (absoluter Pfad, ../, Gerätedatei).
func TestExtentAndParentStayInImageDir(t *testing.T) {
	root := t.TempDir()
	imgDir := filepath.Join(root, "fall")
	os.Mkdir(imgDir, 0o755)
	secret := filepath.Join(root, "geheim.bin")
	os.WriteFile(secret, make([]byte, 4096), 0o600)

	for _, ref := range []string{secret, "../geheim.bin", "..\\geheim.bin"} {
		desc := "# Disk DescriptorFile\nversion=1\ncreateType=\"monolithicFlat\"\nRW 8 FLAT \"" + ref + "\" 0\n"
		p := filepath.Join(imgDir, "x.vmdk")
		os.WriteFile(p, []byte(desc), 0o600)
		d, _, err := Open(p)
		if err == nil {
			d.Close()
			t.Errorf("VMDK-Extent %q außerhalb des Image-Ordners wurde geöffnet", ref)
		}
		if _, err := openParent(p, ref); err == nil {
			t.Errorf("Elterndatei %q außerhalb des Image-Ordners wurde geöffnet", ref)
		}
	}

	// Liegt die Datei mit gleichem Namen neben dem Image, wird diese genommen.
	os.WriteFile(filepath.Join(imgDir, "geheim.bin"), make([]byte, 4096), 0o600)
	desc := "# Disk DescriptorFile\nversion=1\ncreateType=\"monolithicFlat\"\nRW 8 FLAT \"" + secret + "\" 0\n"
	p := filepath.Join(imgDir, "x.vmdk")
	os.WriteFile(p, []byte(desc), 0o600)
	d, _, err := Open(p)
	if err != nil {
		t.Fatalf("Extent neben dem Image: %v", err)
	}
	d.Close()

	// Gerätedateien sind nie Extents/Eltern.
	if _, err := os.Stat("/dev/null"); err == nil {
		if _, err := siblingFile("/dev/x.vmdk", "null"); err == nil || !strings.Contains(err.Error(), "keine normale Datei") {
			t.Errorf("Gerätedatei als Extent akzeptiert: %v", err)
		}
	}
}
