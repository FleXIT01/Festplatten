package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Schreibschutz an einem echten Blockgerät (Loop-Gerät, braucht root): gesetzt → Schreiben scheitert,
// blockdev bestätigt; aufgehoben → wieder schreibbar.
func TestWriteBlockLoop(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		t.Skip("braucht Linux und root")
	}
	have(t, "losetup", "blockdev")
	img := filepath.Join(t.TempDir(), "wb.img")
	os.WriteFile(img, make([]byte, 8<<20), 0o644)
	out, err := exec.Command("losetup", "-f", "--show", img).Output()
	if err != nil {
		t.Skipf("losetup: %v", err)
	}
	loop := strings.TrimSpace(string(out))
	defer exec.Command("losetup", "-d", loop).Run()
	if o := mustOK(t, "writeblock", loop); !strings.Contains(o, "Schreibschutz aktiv") {
		t.Fatalf("%s", o)
	}
	if ro := strings.TrimSpace(sh(t, "blockdev", "--getro", loop)); ro != "1" {
		t.Fatalf("blockdev --getro: %s", ro)
	}
	f, err := os.OpenFile(loop, os.O_WRONLY, 0)
	if err == nil {
		_, err = f.Write(make([]byte, 512))
		f.Close()
	}
	if err == nil {
		t.Fatal("trotz Schreibschutz geschrieben")
	}
	if o := mustOK(t, "writeblock", loop, "--status"); !strings.Contains(o, "schreibgeschützt") {
		t.Fatalf("%s", o)
	}
	mustOK(t, "writeblock", loop, "--off")
	if ro := strings.TrimSpace(sh(t, "blockdev", "--getro", loop)); ro != "0" {
		t.Fatalf("nach --off: %s", ro)
	}
	if code, _ := runFpt(t, "writeblock", img); code == 0 {
		t.Fatal("Datei als Laufwerk angenommen")
	}
}
