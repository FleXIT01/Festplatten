package app

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Verschlüsseltes Image: erstellen, prüfen, zurückspielen, mit cryptsetup gegenprüfen;
// falsches Kennwort und zu kurzes Kennwort werden abgelehnt.
func TestEncryptedImage(t *testing.T) {
	src := randomFile(t, "quelle.img", 5<<20+512*3) // bewusst kein Vielfaches von 4 KiB
	dir := t.TempDir()
	img := filepath.Join(dir, "sicherung.luks")
	t.Setenv("FPT_KEY", "kurz")
	if code, out := runFpt(t, "image", "create", src, img); code == 0 || !strings.Contains(out, "mindestens 8") {
		t.Fatalf("kurzes Kennwort angenommen: %s", out)
	}
	t.Setenv("FPT_KEY", "Sicherungs-Kennwort 2026")
	out := mustOK(t, "image", "create", src, img)
	if !strings.Contains(out, "Verschlüsseltes Image erstellt") {
		t.Fatalf("%s", out)
	}
	raw, _ := os.ReadFile(img)
	plain, _ := os.ReadFile(src)
	if !bytes.HasPrefix(raw, []byte("LUKS\xba\xbe")) || bytes.Contains(raw, plain[1<<20:1<<20+64]) {
		t.Fatal("Image ist nicht verschlüsselt")
	}
	if out := mustOK(t, "image", "verify", img); !strings.Contains(out, "unversehrt") {
		t.Fatalf("%s", out)
	}
	back := filepath.Join(dir, "zurueck.img")
	mustOK(t, "image", "restore", img, back)
	got, _ := os.ReadFile(back)
	if !bytes.Equal(got, plain) {
		t.Fatalf("zurückgespielt %d Bytes, erwartet %d – Inhalt weicht ab", len(got), len(plain))
	}
	// auch als Quelle für andere Befehle nutzbar
	mustOK(t, "info", "crypt:"+img)
	t.Setenv("FPT_KEY", "falsches Kennwort")
	if code, _ := runFpt(t, "image", "verify", img); code == 0 {
		t.Fatal("falsches Kennwort angenommen")
	}
	if testutil.Has(t, "cryptsetup") {
		kf := filepath.Join(dir, "kw")
		os.WriteFile(kf, []byte("Sicherungs-Kennwort 2026"), 0o600)
		if out, err := exec.Command("cryptsetup", "open", "--test-passphrase", "--key-file", kf, img).CombinedOutput(); err != nil {
			t.Fatalf("cryptsetup: %v %s", err, out)
		}
	}
}

// Nur belegte Bereiche verschlüsselt sichern: freie Bereiche müssen als Nullen im Container stehen,
// sonst stimmt die vollständige Prüfung nicht.
func TestEncryptedImageUsedOnly(t *testing.T) {
	testutil.Need(t, "mkfs.vfat")
	dir := t.TempDir()
	src := filepath.Join(dir, "fat.img")
	f, _ := os.Create(src)
	f.Truncate(16 << 20)
	f.Close()
	sh(t, "mkfs.vfat", src)
	t.Setenv("FPT_KEY", "Sicherungs-Kennwort 2026")
	img := filepath.Join(dir, "fat.luks")
	mustOK(t, "image", "create", src, img, "--used-only")
	if out := mustOK(t, "image", "verify", img); !strings.Contains(out, "unversehrt") {
		t.Fatalf("%s", out)
	}
}
