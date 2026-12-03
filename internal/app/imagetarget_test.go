package app

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// image create darf die Quelle nie beschädigen (auch nicht über eine Verknüpfung oder bei komprimiertem
// Ziel), nur Dateien als Ziel anlegen und eine vorhandene Zieldatei erst nach Erfolg ersetzen.
func TestImageCreateProtectsSourceAndTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	data := make([]byte, 2<<20)
	rand.Read(data)
	os.WriteFile(src, data, 0o644)
	targets := []string{src, src + ""}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "alias.img")
		os.Symlink(src, link)
		targets = append(targets, link)
	}
	for _, dst := range targets {
		for _, d := range []string{dst, dst + ".gz"} {
			if d != dst && d != src+".gz" {
				continue
			}
			code, out := runFpt(t, "image", "create", src, d)
			if got, _ := os.ReadFile(src); !bytes.Equal(got, data) {
				t.Fatalf("Ziel %s: Quelle beschädigt (%d Byte)\n%s", d, len(got), out)
			}
			if d == src && code == 0 {
				t.Fatalf("Quelle = Ziel (%s) angenommen", d)
			}
		}
	}
	// über einen Alias als Quelle auf die Datei selbst
	if runtime.GOOS != "windows" {
		if code, _ := runFpt(t, "image", "create", filepath.Join(dir, "alias.img"), src); code == 0 {
			t.Fatal("Alias → Original angenommen")
		}
		if code, _ := runFpt(t, "image", "create", src, "/dev/null"); code == 0 {
			t.Fatal("Gerät als Image-Ziel angenommen")
		}
	}
	// vorhandenes Ziel wird ersetzt, keine Zwischendatei bleibt liegen
	out := filepath.Join(dir, "sicherung.img")
	os.WriteFile(out, []byte("alt"), 0o644)
	if code, o := runFpt(t, "image", "create", src, out); code != 0 {
		t.Fatal(o)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, data) {
		t.Fatal("Ziel nicht ersetzt")
	}
	if _, err := os.Stat(out + ".fpt-neu"); err == nil {
		t.Fatal("Zwischendatei liegt noch da")
	}
}
