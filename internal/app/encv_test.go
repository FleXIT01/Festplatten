package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/vault"
)

func init() { vault.SetFastKDF(&fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000}) }

// fpt encrypt: neuer Containerfile, danach als crypt: nutzbar.
func TestEncryptFile(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "safe.luks")
	t.Setenv("FPT_KEY", "Container-Kennwort")
	if o := mustOK(t, "encrypt", out, "--size", "20M"); !strings.Contains(o, "Container angelegt") {
		t.Fatalf("%s", o)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal("Container fehlt")
	}
	mustOK(t, "info", "crypt:"+out)
}

// fpt keyshare split/combine über die CLI.
func TestKeyshareCommand(t *testing.T) {
	t.Setenv("FPT_KEY", "Testgeheimnis-XY")
	o := mustOK(t, "keyshare", "split", "-n", "3", "-k", "2")
	var shares []string
	for _, l := range strings.Split(o, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "fpt-share:") {
			shares = append(shares, l)
		}
	}
	if len(shares) != 3 {
		t.Fatalf("%d Teile", len(shares))
	}
}

// fpt vault create/open inkl. verborgenem Tresor.
func TestVaultCommand(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "s")
	os.MkdirAll(src, 0o755)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("Inhalt"), 0o644)
	vfile := filepath.Join(dir, "v.luks")
	t.Setenv("FPT_KEY", "offen-kennwort")
	if o := mustOK(t, "vault", "create", vfile, src); !strings.Contains(o, "erstellt") {
		t.Fatalf("%s", o)
	}
	outd := filepath.Join(dir, "o")
	if o := mustOK(t, "vault", "open", vfile, outd); !strings.Contains(o, "geöffnet") {
		t.Fatalf("%s", o)
	}
	if b, _ := os.ReadFile(filepath.Join(outd, "a.txt")); string(b) != "Inhalt" {
		t.Fatal("Inhalt fehlt")
	}
}
