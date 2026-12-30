package sysrepair

import (
	"crypto/sha256"
	"io"
	"os"
	"testing"
)

func fileSum(t *testing.T, p string) [32]byte {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// TestScanAndMount hängt das Laufwerk aus FPT_ABBILD ein: nur lesend darf sich kein Byte ändern.
func TestScanAndMount(t *testing.T) {
	img := os.Getenv("FPT_ABBILD")
	if img == "" || os.Getuid() != 0 {
		t.Skip("FPT_ABBILD nicht gesetzt oder nicht root")
	}
	before := fileSum(t, img)
	vs, err := Scan([]string{img}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer vs.Close()
	cs, err := FindSystems(vs, t.TempDir())
	if err != nil || len(cs) != 1 {
		t.Fatalf("%v %v", cs, err)
	}
	m, err := Mount(cs[0], vs, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	for d, v := range m.Where {
		t.Logf("%s: %+v", d, v.Ident)
	}
	b, _ := readFile(m.Root, "/etc/fstab")
	t.Logf("%s, Hinweise %q, fstab %v", cs[0].Name, m.Notes, CheckFstab(b, m.Idents(), vs.idents()))
	if m.Where["/boot/efi"] == nil {
		t.Error("EFI fehlt")
	}
	if err := m.Close(); err != nil {
		t.Error(err)
	}
	if err := vs.Close(); err != nil {
		t.Error(err)
	}
	if fileSum(t, img) != before {
		t.Error("nur lesend eingehängt, trotzdem verändert")
	}
}
