package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fpt search findet Text und Hex in einem Image.
func TestSearchCommand(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "s.img")
	buf := make([]byte, 3<<20)
	copy(buf[1<<20:], []byte("VERTRAULICH-2026"))
	copy(buf[2<<20:], []byte{0x50, 0x4b, 0x03, 0x04})
	os.WriteFile(img, buf, 0o644)
	if o := mustOK(t, "search", img, "VERTRAULICH-2026"); !strings.Contains(o, "Fundstellen: 1") || !strings.Contains(o, "1048576") {
		t.Fatalf("Text: %s", o)
	}
	if o := mustOK(t, "search", img, "504b0304", "--hex"); !strings.Contains(o, "2097152") {
		t.Fatalf("Hex: %s", o)
	}
	if o := mustOK(t, "search", img, "vertraulich-2026", "--ignore-case"); !strings.Contains(o, "Fundstellen: 1") {
		t.Fatalf("ignore-case: %s", o)
	}
	if o := mustOK(t, "search", img, "GIBTESNICHT"); !strings.Contains(o, "Keine Fundstelle") {
		t.Fatalf("leer: %s", o)
	}
}

// fpt monitor --once schreibt eine Verlaufszeile.
func TestMonitorOnce(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "v.jsonl")
	o := mustOK(t, "monitor", "sim:ata:hdd", "--once", "--log", log)
	if !strings.Contains(o, "Verlauf") {
		t.Fatalf("%s", o)
	}
	b, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(b), "sim:ata:hdd") {
		t.Fatalf("Verlauf fehlt: %v", err)
	}
}

// fpt config set/get + logo.
func TestConfigCommand(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "c.json")
	t.Setenv("FPT_CONFIG", cfg)
	mustOK(t, "config", "set", "org", "ACME GmbH")
	if o := mustOK(t, "config"); !strings.Contains(o, "ACME GmbH") {
		t.Fatalf("%s", o)
	}
	// 1x1 PNG als Logo
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0xd, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0x90, 0x77, 0x53, 0xde}
	lp := filepath.Join(t.TempDir(), "logo.png")
	os.WriteFile(lp, png, 0o644)
	if o := mustOK(t, "config", "logo", lp); !strings.Contains(o, "Logo") {
		t.Fatalf("%s", o)
	}
}
