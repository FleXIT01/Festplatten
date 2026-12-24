package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

const apfsListe = `APFS Containers (2 found)
|
+-- Container disk3 11111111-1111-1111-1111-111111111111
|   ====================================================
|   APFS Container Reference:     disk3
|   |
|   +-< Physical Store disk0s2 22222222-2222-2222-2222-222222222222
|   |
|   +-> Volume disk3s1 33333333-3333-3333-3333-333333333333
|   |   Name:                      Macintosh HD (Case-insensitive)
|   |   FileVault:                 No
|   |
|   +-> Volume disk3s5 44444444-4444-4444-4444-444444444444
|       FileVault:                 Yes (Unlocked)
|
+-- Container disk5 55555555-5555-5555-5555-555555555555
    |
    +-< Physical Store disk4s2 66666666-6666-6666-6666-666666666666
    |
    +-> Volume disk5s1 77777777-7777-7777-7777-777777777777
        FileVault:                 Yes (Locked)
`

func TestFindMacVolume(t *testing.T) {
	for id, want := range map[string]string{"disk4": "disk5s1", "disk4s2": "disk5s1", "disk5": "disk5s1", "disk5s1": "disk5s1",
		"disk0": "disk3s5", "disk3s5": "disk3s5", "disk3s1": "", "disk9": "", "disk4s1": ""} {
		if got, err := findMacVolume(apfsListe, id); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v – erwartet %q", id, got, err, want)
		}
	}
}

func TestMapperName(t *testing.T) {
	for in, want := range map[string]string{"/dev/sdb1": "fpt-sdb1", "/x/Mein Tresor.hc": "fpt-Mein-Tresor-hc", "/x/ä.luks": "fpt-luks"} {
		if got := mapperName(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	for p, want := range map[string]bool{"/media/fpt-sdb1": true, "/media/fpt-x/../../etc": false, "/media/fpt-x/unter": false, "/etc": false} {
		if runtime.GOOS == "linux" && openedDrive(p) != want {
			t.Errorf("openedDrive(%s) != %v", p, want)
		}
	}
}

// Mit --json steht auf stdout nur das Ergebnis, auch wenn beim Entschlüsseln Hinweise anfallen. Die Oberfläche
// konnte die Liste sonst nicht lesen und zeigte bei jedem verschlüsselten Laufwerk 0 Dateien.
func TestCryptListJSON(t *testing.T) {
	t.Setenv("FPT_KEY", "fpt-test-normal")
	t.Setenv("FPT_LANG", "de")
	src := "crypt:" + filepath.Join("..", "fde", "testdata", "veracrypt", "vc-normal.hc")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout, ui.MessagesToStderr, ui.Quiet = old, false, false }()
	code := Run([]string{"undelete", src, "--existing", "--json"})
	w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	var list []struct{ Path string }
	if err := json.Unmarshal(out, &list); err != nil || code != 0 || len(list) != 1 || list[0].Path != "/test.txt" {
		t.Fatalf("Ende %d, %v, Ausgabe: %q", code, err, out)
	}
	dir := filepath.Join(t.TempDir(), "raus")
	if err := copyOut(src, dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "test.txt")); err != nil || string(b) != "Hallo aus VeraCrypt (normal)\n" {
		t.Errorf("herausgeholt: %q, %v", b, err)
	}
}

// Eingeschränkte Rechtestufe: Verschlüsselung entfernen und beschreibbar öffnen bleiben gesperrt.
func TestCryptWriteGuard(t *testing.T) {
	disk.WriteGuard = rightsWriteGuard("retten")
	defer func() { disk.WriteGuard = nil }()
	for name, f := range map[string]func(string) error{"remove": removeEncryption, "windows": mountWindows} {
		if err := f("Q:"); err == nil || !strings.Contains(err.Error(), "Rechtestufe") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
