package app

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/keyfind"
)

// fpt crack findet ein schwaches LUKS2-Kennwort aus einer Wortliste.
func TestCrackLUKS(t *testing.T) {
	dir := t.TempDir()
	luks := filepath.Join(dir, "c.luks")
	v, err := fde.CreateLUKS2(luks, []byte("sommer2024"), fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000, MinSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	wl := filepath.Join(dir, "woerter.txt")
	os.WriteFile(wl, []byte("winter\nfruehling\nsommer\nherbst\n"), 0o644)
	// „sommer2024“ entsteht aus „sommer“ + Regel (Jahr anhängen)
	out := mustOK(t, "crack", luks, "--wordlist", wl, "--rules", "--jobs", "2")
	if !strings.Contains(out, "sommer2024") || !strings.Contains(out, "gefunden") {
		t.Fatalf("Kennwort nicht gefunden: %s", out)
	}
	// falsche Wortliste → kein Treffer
	os.WriteFile(wl, []byte("abc\nxyz\n"), 0o644)
	if code, _ := runFpt(t, "crack", luks, "--wordlist", wl); code == 0 {
		t.Fatal("falsche Wortliste lieferte Erfolg")
	}
}

// fpt findkey findet einen in ein Speicherabbild eingebetteten AES-256-Schlüssel.
func TestFindkeyCommand(t *testing.T) {
	dir := t.TempDir()
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	mem := make([]byte, 1<<20)
	for i := range mem {
		mem[i] = byte(i)
	}
	copy(mem[1<<19:], keyfind.ExpandForTest(key))
	img := filepath.Join(dir, "ram.bin")
	os.WriteFile(img, mem, 0o644)
	out := mustOK(t, "findkey", img, "--256")
	if !strings.Contains(out, hex.EncodeToString(key)) {
		t.Fatalf("Schlüssel nicht gefunden: %s", out)
	}
}

// fpt decrypt wandelt ein LUKS2-Image dauerhaft in ein offenes Image um.
func TestDecryptCommand(t *testing.T) {
	dir := t.TempDir()
	luks := filepath.Join(dir, "v.luks")
	v, err := fde.CreateLUKS2(luks, []byte("kennwort123"), fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000, MinSize: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	marker := []byte("KLARTEXT-INHALT-123")
	v.WriteAt(marker, 4096)
	v.Sync()
	v.Close()
	out := filepath.Join(dir, "offen.img")
	t.Setenv("FPT_KEY", "kennwort123")
	if o := mustOK(t, "decrypt", luks, out); !strings.Contains(o, "Entschlüsselt") {
		t.Fatalf("%s", o)
	}
	b, _ := os.ReadFile(out)
	t.Logf("out size=%d at4096=%q", len(b), b[4096:4096+len(marker)])
	if len(b) < 4096+len(marker) || string(b[4096:4096+len(marker)]) != string(marker) {
		t.Fatalf("entschlüsselter Inhalt fehlt (size=%d)", len(b))
	}
}

// vcTestdata kopiert einen echten VeraCrypt-Testcontainer in ein Temp-Verzeichnis.
func vcCopy(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "fde", "testdata", "veracrypt", name))
	if err != nil {
		t.Skipf("Testcontainer fehlt: %v", err)
	}
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// fpt crack findet das Kennwort eines echten VeraCrypt-Containers (normal + versteckt).
func TestCrackVeraCrypt(t *testing.T) {
	dir := t.TempDir()
	wl := filepath.Join(dir, "wl.txt")
	os.WriteFile(wl, []byte("falsch1\nfpt-test-normal\nfalsch2\n"), 0o644)
	out := mustOK(t, "crack", vcCopy(t, "vc-normal.hc"), "--veracrypt", "--wordlist", wl)
	if !strings.Contains(out, "fpt-test-normal") || !strings.Contains(out, "gefunden") {
		t.Fatalf("normales Volume: %s", out)
	}
	os.WriteFile(wl, []byte("fpt-test-innen\n"), 0o644)
	out = mustOK(t, "crack", vcCopy(t, "vc-hidden.hc"), "--veracrypt", "--hidden", "--wordlist", wl)
	if !strings.Contains(out, "fpt-test-innen") {
		t.Fatalf("verstecktes Volume: %s", out)
	}
	// falsches Kennwort → kein Treffer
	os.WriteFile(wl, []byte("abc\nxyz\n"), 0o644)
	if code, _ := runFpt(t, "crack", vcCopy(t, "vc-normal.hc"), "--veracrypt", "--wordlist", wl); code == 0 {
		t.Fatal("falsche Wortliste lieferte Erfolg")
	}
}

// fpt crypto-erase --veracrypt macht einen echten VeraCrypt-Container unlesbar.
func TestCryptoEraseVeraCrypt(t *testing.T) {
	c := vcCopy(t, "vc-normal.hc")
	t.Setenv("FPT_KEY", "fpt-test-normal")
	out := mustOK(t, "crypto-erase", c, "--veracrypt", "--cert-dir", t.TempDir())
	if !strings.Contains(out, "vernichtet") {
		t.Fatalf("crypto-erase: %s", out)
	}
	// danach nicht mehr entschlüsselbar
	if code, _ := runFpt(t, "unlock", c, "--out", filepath.Join(t.TempDir(), "x.img")); code == 0 {
		t.Fatal("Container nach Krypto-Löschung noch lesbar")
	}
}
