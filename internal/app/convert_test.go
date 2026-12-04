package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func have(t *testing.T, tools ...string) {
	t.Helper()
	for _, x := range tools {
		if _, err := exec.LookPath(x); err != nil {
			t.Skipf("%s nicht installiert", x)
		}
	}
}

func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

// extract kopiert eine Partition (Start/Größe in Sektoren) in eine eigene Datei für fsck.
func extract(t *testing.T, img string, start, size int64) string {
	// nur den Ausschnitt kopieren – das ganze Image im Speicher sprengt im 32-Bit-Lauf den Adressraum
	src, err := os.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	p := filepath.Join(t.TempDir(), fmt.Sprintf("p%d.img", start))
	dst, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if _, err := io.Copy(dst, io.NewSectionReader(src, start*512, size*512)); err != nil {
		t.Fatal(err)
	}
	return p
}

// MBR → GPT → MBR an einem mit sfdisk/mkfs angelegten Laufwerk: Dateisysteme bleiben unversehrt
// (fsck.vfat, e2fsck), Dateien lesbar, Lage aller Partitionen unverändert; sgdisk prüft die GPT.
func TestConvertMBRGPTRoundTrip(t *testing.T) {
	have(t, "sfdisk", "sgdisk", "mkfs.vfat", "mcopy", "mkfs.ext4", "e2fsck", "fsck.vfat")
	dir := t.TempDir()
	img := filepath.Join(dir, "platte.img")
	os.WriteFile(img, make([]byte, 160<<20), 0o644)
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader("label: dos\nstart=2048, size=81920, type=c\nstart=86016, size=163840, type=83\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v %s", err, out)
	}
	fat := extract(t, img, 2048, 81920)
	sh(t, "mkfs.vfat", "-F", "32", "-n", "DATEN", fat)
	os.WriteFile(filepath.Join(dir, "brief.txt"), []byte("Sehr geehrte Damen und Herren"), 0o644)
	sh(t, "mcopy", "-i", fat, filepath.Join(dir, "brief.txt"), "::brief.txt")
	ext := extract(t, img, 86016, 163840)
	sh(t, "mkfs.ext4", "-q", "-F", "-L", "LINUX", ext)
	b, _ := os.ReadFile(img)
	fb, _ := os.ReadFile(fat)
	eb, _ := os.ReadFile(ext)
	copy(b[2048*512:], fb)
	copy(b[86016*512:], eb)
	os.WriteFile(img, b, 0o644)
	before := sh(t, "sfdisk", "-d", img)

	if out := mustOK(t, "part", "convert", img, "gpt", "--dry-run"); !strings.Contains(out, "Umwandlung möglich") {
		t.Fatalf("dry-run:\n%s", out)
	}
	t.Chdir(dir) // Sicherung der alten Tabelle landet hier
	out := mustOK(t, "part", "convert", img, "gpt")
	if !strings.Contains(out, "In GPT umgewandelt") || !strings.Contains(out, "UEFI") {
		t.Fatalf("convert gpt:\n%s", out)
	}
	if v := sh(t, "sgdisk", "-v", img); !strings.Contains(v, "No problems found") {
		t.Fatalf("sgdisk -v:\n%s", v)
	}
	gpt := sh(t, "sfdisk", "-d", img)
	for _, want := range []string{"start=        2048, size=       81920, type=EBD0A0A2", "start=       86016, size=      163840, type=0FC63DAF"} {
		if !strings.Contains(gpt, want) {
			t.Errorf("GPT ohne %q:\n%s", want, gpt)
		}
	}
	sh(t, "fsck.vfat", "-n", extract(t, img, 2048, 81920))
	sh(t, "e2fsck", "-fn", extract(t, img, 86016, 163840))
	if got := sh(t, "mtype", "-i", extract(t, img, 2048, 81920), "::brief.txt"); !strings.Contains(got, "Sehr geehrte") {
		t.Fatalf("Datei nach Umwandlung: %q", got)
	}
	if bk, _ := filepath.Glob(filepath.Join(dir, "fpt-tabelle-vorher-*.json")); len(bk) != 1 {
		t.Fatalf("%d Sicherungen", len(bk))
	}

	mustOK(t, "part", "convert", img, "mbr")
	after := sh(t, "sfdisk", "-d", img)
	norm := func(s string) string { // Kennung (label-id) ändert sich
		var out []string
		for _, l := range strings.Split(s, "\n") {
			if strings.Contains(l, "start=") {
				out = append(out, strings.TrimSpace(l[strings.Index(l, ":")+1:]))
			}
		}
		return strings.Join(out, "\n")
	}
	if norm(after) != norm(before) {
		t.Fatalf("nach MBR → GPT → MBR anders:\n%s\n---\n%s", before, after)
	}
	if b, _ := os.ReadFile(img); !bytes.Equal(b[len(b)-512:len(b)-504], make([]byte, 8)) {
		t.Fatal("Sicherungs-GPT am Ende nicht entfernt")
	}
	sh(t, "e2fsck", "-fn", extract(t, img, 86016, 163840))
}

// Partitionen, die den Platz der GPT belegen, verhindern die Umwandlung.
func TestConvertRefusesOverlap(t *testing.T) {
	have(t, "sfdisk")
	img := filepath.Join(t.TempDir(), "voll.img")
	os.WriteFile(img, make([]byte, 32<<20), 0o644)
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader("label: dos\nstart=2048, type=83\n") // bis zum letzten Sektor
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v %s", err, out)
	}
	if code, out := runFpt(t, "part", "convert", img, "gpt"); code == 0 || !strings.Contains(out, "verkleinern") {
		t.Fatalf("Überlappung nicht erkannt (Exit %d):\n%s", code, out)
	}
}
