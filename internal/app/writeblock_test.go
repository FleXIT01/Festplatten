package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Schreibschutz an einem echten Blockgerät (Loop-Gerät, braucht root): gesetzt → Schreiben scheitert,
// blockdev bestätigt; aufgehoben → wieder schreibbar.
func TestWriteBlockLoop(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		t.Skip("braucht Linux und root")
	}
	testutil.Need(t, "losetup", "blockdev")
	img := filepath.Join(t.TempDir(), "wb.img")
	os.WriteFile(img, make([]byte, 8<<20), 0o644)
	out, err := exec.Command("losetup", "-f", "--show", img).Output()
	if err != nil {
		t.Skipf("losetup: %v", err)
	}
	loop := strings.TrimSpace(string(out))
	defer exec.Command("losetup", "-d", loop).Run()
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	certs := t.TempDir()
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
	if o := mustOK(t, "writeblock", loop, "--off", "--cert-dir", certs); !strings.Contains(o, "unverändert") {
		t.Fatalf("kein Protokoll „unverändert“:\n%s", o)
	}
	if ro := strings.TrimSpace(sh(t, "blockdev", "--getro", loop)); ro != "0" {
		t.Fatalf("nach --off: %s", ro)
	}
	if code, _ := runFpt(t, "writeblock", img); code == 0 {
		t.Fatal("Datei als Laufwerk angenommen")
	}
	b, _ := filepath.Glob(filepath.Join(certs, "*.json"))
	var protos []string
	for _, f := range b {
		if !strings.Contains(f, "kette") {
			protos = append(protos, f)
		}
	}
	if len(protos) != 1 {
		t.Fatalf("%d Schreibschutz-Protokolle: %v", len(protos), b)
	}
	if o := mustOK(t, "cert", "verify", protos[0]); !strings.Contains(o, "UNVERÄNDERT") {
		t.Fatalf("Protokoll nicht gültig oder ohne Ergebnis:\n%s", o)
	}

	// Verändert sich das Laufwerk am Schutz vorbei, steht das im Protokoll – und der Befehl scheitert.
	mustOK(t, "writeblock", loop)
	sh(t, "blockdev", "--setrw", loop)
	f2, err := os.OpenFile(loop, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f2.WriteAt([]byte("verändert"), 4096)
	f2.Sync()
	f2.Close()
	sh(t, "blockdev", "--flushbufs", loop)
	sh(t, "blockdev", "--setro", loop)
	if code, o := runFpt(t, "writeblock", loop, "--off", "--cert-dir", certs); code == 0 || !strings.Contains(o, "verändert") {
		t.Fatalf("Veränderung nicht erkannt (Exit %d):\n%s", code, o)
	}
}
