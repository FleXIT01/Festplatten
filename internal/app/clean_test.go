package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// fpt clean überschreibt einen „infizierten“ Datenträger vollständig und legt ein
// frisches Dateisystem an – Schadcode-Reste verschwinden, das Ergebnis ist lesbar.
func TestCleanDisinfect(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "platte.img")
	buf := make([]byte, 48<<20)
	copy(buf[0:], []byte("VIRUS-MBR-BOOT"))
	copy(buf[1<<20:], []byte("VIRUS-AUTORUN-PAYLOAD"))
	copy(buf[20<<20:], []byte("VIRUS-AUTORUN-PAYLOAD"))
	os.WriteFile(img, buf, 0o644)

	out := mustOK(t, "clean", img, "--fs", "fat32", "--fs-label", "SAUBER", "--proof", "--cert-dir", dir)
	if !bytes.Contains([]byte(out), []byte("sauber")) {
		t.Fatalf("clean nicht abgeschlossen: %s", out)
	}
	raw, _ := os.ReadFile(img)
	if !bytes.Contains([]byte(out), []byte("Gegenprobe bestanden")) {
		t.Fatalf("Gegenprobe nicht bestanden: %s", out)
	}
	if bytes.Contains(raw, []byte("VIRUS")) {
		t.Fatal("Schadcode-Reste nach dem Reinigen noch vorhanden")
	}
	// Frisches FAT-Dateisystem muss les-/einhängbar sein.
	d, err := disk.Open(img, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := fsx.OpenAny(disk.NewAlignedReader(d), 1<<20); err != nil {
		t.Fatalf("neues Dateisystem nicht lesbar: %v", err)
	}
	// Zertifikat vorhanden und gültig
	if r := certResult(t, dir); r != "ERFOLGREICH" {
		t.Fatalf("Zertifikat: %s", r)
	}
}
