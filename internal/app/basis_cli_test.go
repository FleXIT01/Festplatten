package app

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/vdisk"
)

// fpt --basis DATEI öffnet eine Snapshot-Kette, deren Basis in einem anderen Ordner liegt;
// FPT_BASIS (aus der Oberfläche) wirkt genauso. Ohne Angabe: Fehler mit Hinweis auf --basis.
func TestBasisFlagOpensChainFromOtherFolder(t *testing.T) {
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img fehlt")
	}
	defer vdisk.SetBases(nil)
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "a"), 0o755)
	os.Mkdir(filepath.Join(root, "b"), 0o755)
	raw := filepath.Join(root, "x.raw")
	os.WriteFile(raw, append(bytes.Repeat([]byte{0}, 0x200), bytes.Repeat([]byte("BASISDATEN!"), 400)...), 0o644)
	base, snap := filepath.Join(root, "a", "basis.qcow2"), filepath.Join(root, "b", "snap.qcow2")
	for _, a := range [][]string{{"convert", "-f", "raw", "-O", "qcow2", raw, base}, {"create", "-f", "qcow2", "-F", "qcow2", "-b", base, snap}} {
		if out, err := exec.Command("qemu-img", a...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	t.Setenv("FPT_BASIS", "")
	if code, out := runFpt(t, "hex", snap, "--offset", "512", "--length", "64"); code == 0 || !strings.Contains(out, "--basis") {
		t.Fatalf("ohne --basis: code %d, Ausgabe:\n%s", code, out)
	}
	code, out := runFpt(t, "--basis", base, "hex", snap, "--offset", "512", "--length", "64")
	if code != 0 || !strings.Contains(out, "BASISDATEN!") {
		t.Fatalf("mit --basis: code %d, Ausgabe:\n%s", code, out)
	}
	vdisk.SetBases(nil)
	t.Setenv("FPT_BASIS", base)
	if code, out := runFpt(t, "hex", snap, "--offset", "512", "--length", "64"); code != 0 || !strings.Contains(out, "BASISDATEN!") {
		t.Fatalf("mit FPT_BASIS: code %d, Ausgabe:\n%s", code, out)
	}
	if _, err := jobEnvVars(map[string]string{"FPT_BASIS": base}); err != nil {
		t.Fatalf("Oberfläche darf FPT_BASIS übergeben: %v", err)
	}
}
