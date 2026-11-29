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
