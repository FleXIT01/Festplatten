package app

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/testutil"
)

// gptDisk baut ein 64-MiB-Laufwerk mit GPT und einer Partition ab 1 MiB, darin ein FAT-Dateisystem
// mit der Datei brief.txt (Inhalt fs). Liefert Laufwerk und FAT-Image.
func gptDisk(t *testing.T, dir string) (string, string) {
	t.Helper()
	testutil.Need(t, "sfdisk", "mkfs.vfat", "mcopy")
	fat := filepath.Join(dir, "fat.img")
	f, _ := os.Create(fat)
	f.Truncate(32 << 20)
	f.Close()
	sh(t, "mkfs.vfat", "-n", "DATEN", fat)
	txt := filepath.Join(dir, "brief.txt")
	os.WriteFile(txt, []byte(strings.Repeat("Sehr geehrte Damen und Herren\n", 300)), 0o644)
	sh(t, "mcopy", "-i", fat, txt, "::brief.txt")
	img := filepath.Join(dir, "gpt.img")
	f, _ = os.Create(img)
	f.Truncate(64 << 20)
	f.Close()
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader("label: gpt\nstart=2048, size=81920, type=EBD0A0A2-B9E5-4433-87C0-68B6B72699C7\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v %s", err, out)
	}
	return img, fat
}

func writeAt(t *testing.T, path string, data []byte, off int64) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt(data, off)
	f.Close()
}

// Gelöschte Dateien suchen auf GPT-Laufwerken: normale Partition, gelöschte Partition (GPT ohne
// Einträge), überschriebenes Dateisystem, verschlüsselte Partition, falsche Partitionsnummer.
func TestUndeleteGPTCases(t *testing.T) {
	dir := t.TempDir()
	img, fat := gptDisk(t, dir)
	fb, _ := os.ReadFile(fat)
	writeAt(t, img, fb, 1<<20)
	if out := mustOK(t, "undelete", img, "--all"); !strings.Contains(out, "BRIEF.TXT") && !strings.Contains(out, "brief.txt") {
		t.Fatalf("Datei auf normaler Partition nicht gefunden:\n%s", out)
	}
	if code, out := runFpt(t, "undelete", img, "--part", "7"); code == 0 || !strings.Contains(out, "vorhanden: 1") {
		t.Fatalf("falsche Partitionsnummer: %s", out)
	}

	// Partition gelöscht (leere GPT), Dateisystem noch da → Schnellsuche findet es
	del := filepath.Join(dir, "geloescht.img")
	b, _ := os.ReadFile(img)
	os.WriteFile(del, b, 0o644)
	cmd := exec.Command("sfdisk", "-q", "--delete", del, "1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk --delete: %v %s", err, out)
	}
	out := mustOK(t, "undelete", del, "--all")
	if (!strings.Contains(out, "verlorene") && !strings.Contains(out, "Gefunden")) || !strings.Contains(strings.ToLower(out), "brief.txt") {
		t.Fatalf("gelöschte Partition nicht wiedergefunden:\n%s", out)
	}
	if strings.Contains(out, "GPT-Laufwerk nicht unterstützt") {
		t.Fatal("alte Fehlermeldung")
	}

	// Dateisystem überschrieben → verständliche Meldung mit Weg zum Carving
	wiped := filepath.Join(dir, "ueberschrieben.img")
	os.WriteFile(wiped, b, 0o644)
	writeAt(t, wiped, make([]byte, 40<<20), 1<<20)
	code, out := runFpt(t, "undelete", wiped)
	if code == 0 || !strings.Contains(out, "kein bekanntes Dateisystem") || !strings.Contains(out, "fpt carve") {
		t.Fatalf("überschriebenes Dateisystem: Exit %d\n%s", code, out)
	}

	// LUKS-verschlüsselte Partition: mit Kennwort automatisch entsperrt
	luks := filepath.Join(dir, "luks.bin")
	v, err := fde.CreateLUKS2(luks, []byte("Kennwort-1234"), fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000, MinSize: int64(len(fb))})
	if err != nil {
		t.Fatal(err)
	}
	v.WriteAt(fb, 0)
	v.Close()
	lb, _ := os.ReadFile(luks)
	enc := filepath.Join(dir, "verschluesselt.img")
	f, _ := os.Create(enc)
	f.Truncate(96 << 20)
	f.Close()
	cmd = exec.Command("sfdisk", "-q", enc)
	cmd.Stdin = strings.NewReader("label: gpt\nstart=2048, size=110592, type=CA7D7CCB-63ED-4C53-861C-1742536059CC\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v %s", err, out)
	}
	writeAt(t, enc, lb, 1<<20)
	t.Setenv("FPT_KEY", "Kennwort-1234")
	if out := mustOK(t, "undelete", enc, "--all"); !strings.Contains(strings.ToLower(out), "brief.txt") || !strings.Contains(out, "entsperrt") {
		t.Fatalf("verschlüsselte Partition:\n%s", out)
	}
	// Partitionstabelle ganz weg (genullt): das Dateisystem dahinter und die verschlüsselte Partition finden sich trotzdem
	noTable := func(from string) string {
		b, _ := os.ReadFile(from)
		copy(b[:34*512], make([]byte, 34*512))
		copy(b[len(b)-34*512:], make([]byte, 34*512))
		to := from + ".leer"
		os.WriteFile(to, b, 0o644)
		return to
	}
	if out := mustOK(t, "undelete", noTable(img), "--all"); !strings.Contains(strings.ToLower(out), "brief.txt") {
		t.Fatalf("ohne Partitionstabelle:\n%s", out)
	}
	if out := mustOK(t, "undelete", noTable(enc), "--all"); !strings.Contains(strings.ToLower(out), "brief.txt") || !strings.Contains(out, "entsperrt") {
		t.Fatalf("verschlüsselt ohne Partitionstabelle:\n%s", out)
	}
	t.Setenv("FPT_KEY", "")
	if code, out := runFpt(t, "undelete", noTable(enc)); code == 0 || !strings.Contains(out, "Kennwort angeben") {
		t.Fatalf("Kennwort fehlt: %s", out)
	}
	t.Setenv("FPT_KEY", "falsch-falsch")
	if code, out := runFpt(t, "undelete", enc); code == 0 || !strings.Contains(out, "Partition 1") {
		t.Fatalf("falsches Kennwort: %s", out)
	}
}

// Das Abbild endet mitten in einer Datei: Sie wird trotzdem gerettet, fpt sagt aber, dass etwas fehlt.
func TestUndeleteReportsGaps(t *testing.T) {
	f, err := os.Open("../fsx/testdata/luecken-ext2.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, bytes.Repeat([]byte{'C'}, 5000))
	if i < 0 {
		t.Fatal("Testdatei nicht im Abbild")
	}
	dir := t.TempDir()
	img, out := filepath.Join(dir, "halb.img"), filepath.Join(dir, "ziel")
	if err := os.WriteFile(img, b[:i+1024], 0o644); err != nil {
		t.Fatal(err)
	}
	txt := mustOK(t, "undelete", img, "--all", "--filter", "luecke.bin", "--out", out)
	if !strings.Contains(txt, "stehen Nullen") || !strings.Contains(txt, "1 davon mit Lücken") {
		t.Errorf("Lücke nicht gemeldet:\n%s", txt)
	}
	got, err := os.ReadFile(filepath.Join(out, "luecke.bin"))
	if err != nil || len(got) != 1<<20 || got[0] != 'A' || got[900<<10] != 'C' || got[900<<10+4000] != 0 {
		t.Errorf("Datei falsch: %d Bytes, %v", len(got), err)
	}
}
