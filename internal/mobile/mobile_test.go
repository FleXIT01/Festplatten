package mobile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// stubADB legt ein nachgebildetes adb an, das ein verschlüsseltes Pixel meldet.
func stubADB(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Stub nur unter Linux")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "adb")
	script := `#!/bin/sh
# nachgebildetes adb für Tests
last=""
for a in "$@"; do last="$a"; done
if [ "$1" = devices ]; then
  echo "List of devices attached"
  printf 'ABC123XYZ\tdevice model:Pixel_7 transport_id:1\n'
  exit 0
fi
# ab hier: -s ID ...  → $3 ist der Unterbefehl
sub="$3"
if [ "$sub" = shell ]; then
  case "$4 $5" in
    "getprop ro.product.manufacturer") echo Google;;
    "getprop ro.product.model") echo "Pixel 7";;
    "getprop ro.build.version.release") echo 14;;
    "getprop ro.serialno") echo ABC123XYZ;;
    "getprop ro.crypto.state") echo encrypted;;
    "service call") echo "Result: Parcel("; echo "  0x00000000: 0000000f 00350033 00320031 00340033 '....3.5.1.2.3.4.'";;
    "dumpsys account") echo "  Account {name=max@gmail.com, type=com.google}";;
    "ls -d") echo "/sdcard/DCIM";;
    "am broadcast") echo "Broadcasting: Intent { act=FACTORY_RESET }"; echo "Broadcast completed: result=0";;
    *) echo "";;
  esac
  exit 0
fi
if [ "$sub" = pull ]; then
  mkdir -p "$last/DCIM"
  echo "FOTODATEN" > "$last/DCIM/IMG_0001.jpg"
  echo "1 file pulled"
  exit 0
fi
exit 0
`
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func withStub(t *testing.T) {
	t.Helper()
	ADB = stubADB(t)
	IDeviceID = filepath.Join(t.TempDir(), "idevice_id-fehlt") // nicht vorhanden
	t.Cleanup(func() { ADB, IDeviceID = "adb", "idevice_id" })
}

func TestDetectAndInfo(t *testing.T) {
	withStub(t)
	ps, err := Detect()
	if err != nil || len(ps) != 1 {
		t.Fatalf("Detect: %v %+v", err, ps)
	}
	p := ps[0]
	if p.Platform != "android" || p.ID != "ABC123XYZ" || p.Model != "Pixel 7" {
		t.Fatalf("Gerät falsch erkannt: %+v", p)
	}
	if err := Info(&p); err != nil {
		t.Fatal(err)
	}
	if p.Vendor != "Google" || p.OSVersion != "Android 14" || p.Encrypted != "ja" {
		t.Fatalf("Info falsch: %+v", p)
	}
	if len(p.Accounts) != 1 || p.Accounts[0] != "max@gmail.com" {
		t.Fatalf("Konten: %v", p.Accounts)
	}
}

func TestWipeAndBackup(t *testing.T) {
	withStub(t)
	p := &Phone{Platform: "android", ID: "ABC123XYZ", Encrypted: "ja"}
	r, err := Wipe(p)
	if err != nil || !r.Issued || !r.Encrypted {
		t.Fatalf("Wipe: %v %+v", err, r)
	}
	dir := t.TempDir()
	b, err := Backup(p, dir)
	if err != nil || b.Files == 0 {
		t.Fatalf("Backup: %v %+v", err, b)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "DCIM", "IMG_0001.jpg")); !strings.Contains(string(got), "FOTODATEN") {
		t.Fatalf("Datei nicht gesichert")
	}
}

func TestMissingTools(t *testing.T) {
	ADB, IDeviceID = filepath.Join(t.TempDir(), "nix"), filepath.Join(t.TempDir(), "nix2")
	defer func() { ADB, IDeviceID = "adb", "idevice_id" }()
	if m := MissingTools("android"); len(m) != 1 || !strings.Contains(m[0], "adb") {
		t.Fatalf("MissingTools android: %v", m)
	}
}
