package app

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Ziel etwas kleiner als die Quelle (z. B. 500 GB statt 512 GB): Alle Partitionen passen darauf –
// geklont wird bis zum Ende des Ziels, die GPT-Sicherungskopie kommt ans neue Ende.
func TestKlonAufKleinerenDatentraeger(t *testing.T) {
	mk := func(name, size string) (string, []byte) {
		img := filepath.Join(t.TempDir(), name)
		b := make([]byte, 80<<20) // Quelle 80 MB, das simulierte Ziel hat 64 MB
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(img, b, 0o644); err != nil {
			t.Fatal(err)
		}
		mustOK(t, "part", "create-table", img, "gpt")
		mustOK(t, "part", "add", img, "--size", size, "--format", "fat32", "--label", "DATEN")
		b, _ = os.ReadFile(img)
		return img, b
	}
	img, src := mk("passt.img", "40M")
	out := mustOK(t, "clone", img, "sim:ata:klein1", "--verify")
	for _, w := range []string{"kleiner als die Quelle", "Geklont", "Verifikation erfolgreich"} {
		if !strings.Contains(out, w) {
			t.Fatalf("%q fehlt:\n%s", w, out)
		}
	}
	d, _ := openSim("sim:ata:klein1")
	tb, err := part.Read(d)
	if err != nil || tb.Kind != "gpt" || !tb.PrimaryOK || !tb.BackupOK || len(tb.Partitions) != 1 {
		t.Fatalf("Partitionstabelle auf dem Ziel: %v %+v", err, tb)
	}
	p := tb.Partitions[0]
	a, e := int64(p.StartLBA)*512, (int64(p.EndLBA)+1)*512
	got := make([]byte, e-a)
	if _, err := d.ReadAt(got, a); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src[a:e]) {
		t.Fatal("Partition nicht 1:1 geklont")
	}
	if tb.LastUsable*512 > uint64(d.Size()) {
		t.Fatalf("GPT reicht über das Ende des Ziels: %d", tb.LastUsable)
	}

	// passt nicht: verständlicher Hinweis, das Ziel bleibt unverändert
	img2, _ := mk("zugross.img", "70M")
	before := simContent(t, "sim:ata:klein2")
	code, out := runFpt(t, "clone", img2, "sim:ata:klein2")
	if code == 0 || !strings.Contains(out, "letzte Partition der Quelle endet bei") || !strings.Contains(out, "verkleinern") {
		t.Fatalf("erwartet Hinweis aufs Verkleinern (Exit %d):\n%s", code, out)
	}
	if !bytes.Equal(before, simContent(t, "sim:ata:klein2")) {
		t.Fatal("Ziel verändert, obwohl nicht geklont wurde")
	}
}

// Defekte Stelle in einer Datei: Der Klon wird fertig und nennt genau diese Datei.
func TestKlonNenntBeschaedigteDateien(t *testing.T) {
	testutil.Need(t, "mkfs.ext4")
	dir, img := filepath.Join(t.TempDir(), "q"), filepath.Join(t.TempDir(), "fs.img")
	_ = os.MkdirAll(dir, 0o755)
	big := make([]byte, 40<<20) // liegt sicher über der Stelle bei 20 MiB
	_, _ = rand.Read(big)
	for n, b := range map[string][]byte{"gross.bin": big, "klein.txt": []byte("hallo")} {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("mkfs.ext4", "-q", "-F", "-d", dir, img, "64M").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, _ := os.ReadFile(img)
	t.Setenv("FPT_SIM", "1")
	src, _ := openSim("sim:ata:defekt")
	if _, err := src.WriteAt(b, 0); err != nil {
		t.Fatal(err)
	}
	out := mustOK(t, "clone", "sim:ata:defekt", "sim:ata:heil", "--skip-errors", "--resume=false")
	for _, w := range []string{"mit Nullen gefüllt: 2", "Beschädigte Dateien: 1", "/gross.bin", "Verifikation erfolgreich", "Defektes Laufwerk sichern"} {
		if !strings.Contains(out, w) {
			t.Errorf("%q fehlt:\n%s", w, out)
		}
	}
	if strings.Contains(out, "klein.txt") {
		t.Errorf("klein.txt ist heil:\n%s", out)
	}
	if code, out := runFpt(t, "clone", "sim:ata:defekt", "sim:ata:heil", "--resume=false"); code == 0 || !strings.Contains(out, "Lesefehler bei 20971520") {
		t.Errorf("ohne --skip-errors (Exit %d):\n%s", code, out)
	}
}

// Auch nach „Defektes Laufwerk sichern“ stehen die beschädigten Dateien mit Namen da.
func TestRettungNenntBeschaedigteDateien(t *testing.T) {
	testutil.Need(t, "mkfs.ext4")
	tmp := t.TempDir()
	dir, img := filepath.Join(tmp, "q"), filepath.Join(tmp, "fs.img")
	_ = os.MkdirAll(dir, 0o755)
	big := make([]byte, 40<<20)
	_, _ = rand.Read(big)
	_ = os.WriteFile(filepath.Join(dir, "gross.bin"), big, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "klein.txt"), []byte("hallo"), 0o644)
	if out, err := exec.Command("mkfs.ext4", "-q", "-F", "-d", dir, img, "64M").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, _ := os.ReadFile(img)
	t.Setenv("FPT_SIM", "1")
	src, _ := openSim("sim:ata:defekt")
	if _, err := src.WriteAt(b, 0); err != nil {
		t.Fatal(err)
	}
	out := mustOK(t, "rescue", "sim:ata:defekt", filepath.Join(tmp, "z.img"), "--retries", "1")
	for _, w := range []string{"Beschädigte Dateien: 1", "/gross.bin"} {
		if !strings.Contains(out, w) {
			t.Errorf("%q fehlt:\n%s", w, out)
		}
	}
	if strings.Contains(out, "klein.txt") {
		t.Errorf("klein.txt ist heil:\n%s", out)
	}
}

// 512 → 4096 Byte je Sektor: Die Partitionen wären am Ziel nicht auffindbar. Das Ziel bleibt unberührt.
func TestKlonAndereSektorgroesse(t *testing.T) {
	img := filepath.Join(t.TempDir(), "p.img")
	if err := os.WriteFile(img, make([]byte, 64<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "part", "create-table", img, "gpt")
	mustOK(t, "part", "add", img, "--size", "40M", "--format", "fat32", "--label", "DATEN")
	b, _ := os.ReadFile(img)
	src, _ := openSim("sim:ata:quelle512")
	if _, err := src.WriteAt(b, 0); err != nil {
		t.Fatal(err)
	}
	before := simContent(t, "sim:ata:4kn")
	if code, out := runFpt(t, "clone", "sim:ata:quelle512", "sim:ata:4kn"); code == 0 || !strings.Contains(out, "512-Byte-Sektoren") {
		t.Fatalf("Exit %d:\n%s", code, out)
	}
	if !bytes.Equal(before, simContent(t, "sim:ata:4kn")) {
		t.Fatal("Ziel verändert")
	}
}
