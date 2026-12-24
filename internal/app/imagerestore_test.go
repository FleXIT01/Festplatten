package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fde"
)

// Zurückgespielt wird immer der Inhalt, nie die Containerdatei selbst.
func TestImageRestoreContent(t *testing.T) {
	src := randomFile(t, "quelle.img", 5<<20)
	want := mustRead(t, src)
	for _, c := range []struct {
		name string
		args []string
	}{{"a.img", nil}, {"a.img.gz", nil}, {"a.vhd", nil}, {"fest.vhd", []string{"--fixed"}}, {"a.E01", nil}, {"teile.E01", []string{"--segment-size", "2M"}}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			img, back := filepath.Join(dir, c.name), filepath.Join(dir, "zurueck.img")
			mustOK(t, append([]string{"image", "create", src, img}, c.args...)...)
			mustOK(t, "image", "verify", img)
			mustOK(t, "image", "restore", img, back)
			if got := mustRead(t, back); !bytes.Equal(got, want) {
				t.Fatalf("zurückgespielt %d Bytes, erwartet %d – Inhalt weicht ab", len(got), len(want))
			}
		})
	}
}

// Beim Prüfen einer VHD muss dieselbe Prüfsumme erscheinen wie beim Erstellen.
func TestImageVerifyVHDHash(t *testing.T) {
	src, img := randomFile(t, "quelle.img", 3<<20), filepath.Join(t.TempDir(), "a.vhd")
	out := mustOK(t, "image", "create", src, img)
	_, hash, ok := strings.Cut(out, "SHA-256 des Inhalts: ")
	if !ok || len(hash) < 64 {
		t.Fatalf("keine Prüfsumme: %s", out)
	}
	if out := mustOK(t, "image", "verify", img); !strings.Contains(out, hash[:64]) {
		t.Fatalf("andere Prüfsumme als beim Erstellen (%s): %s", hash[:64], out)
	}
}

// Ein roh gesichertes LUKS-Laufwerk kommt verschlüsselt zurück, genau wie es war – ohne Kennwort.
func TestImageRestoreRawLUKS(t *testing.T) {
	dir := t.TempDir()
	src, img, back := filepath.Join(dir, "stick.img"), filepath.Join(dir, "s.img"), filepath.Join(dir, "zurueck.img")
	v, err := fde.CreateLUKS2(src, []byte("Kennwort 2026"), fde.CreateOptions{MinSize: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	t.Setenv("FPT_KEY", "Kennwort 2026")
	mustOK(t, "image", "create", src, img)
	if out := mustOK(t, "image", "verify", img); !strings.Contains(out, "unversehrt") {
		t.Fatalf("%s", out)
	}
	mustOK(t, "image", "restore", img, back)
	if !bytes.Equal(mustRead(t, back), mustRead(t, src)) {
		t.Fatal("LUKS-Laufwerk wurde nicht unverändert zurückgespielt")
	}
}

// Ein beschädigter Container darf das Ziel nicht verändern.
func TestImageRestoreBrokenContainer(t *testing.T) {
	src, dir := randomFile(t, "quelle.img", 3<<20), t.TempDir()
	img, target := filepath.Join(dir, "a.vhd"), filepath.Join(dir, "ziel.img")
	mustOK(t, "image", "create", src, img)
	b := mustRead(t, img)
	for i := 16; i < 512; i++ { // Kopf hinter der Kennung zerstören
		b[i] = 0xFF
	}
	copy(b[len(b)-512:], b[:512])
	if err := os.WriteFile(img, b, 0o600); err != nil {
		t.Fatal(err)
	}
	before := bytes.Repeat([]byte{0xA5}, 4<<20)
	if err := os.WriteFile(target, before, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := runFpt(t, "image", "restore", img, target); code == 0 {
		t.Fatalf("beschädigte VHD angenommen: %s", out)
	}
	if !bytes.Equal(mustRead(t, target), before) {
		t.Fatal("Ziel wurde trotz beschädigter VHD verändert")
	}
}
