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

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Krypto-Löschung einer LUKS2-Partition auf einem GPT-Laufwerk: Schlüsselbereich vernichtet,
// verschlüsselte Daten dahinter unverändert, Kennwort hilft nicht mehr, cryptsetup erkennt nichts.
func TestCryptoEraseLUKS2(t *testing.T) {
	testutil.Need(t, "sfdisk")
	dir := t.TempDir()
	luks := filepath.Join(dir, "luks.bin")
	v, err := fde.CreateLUKS2(luks, []byte("Kennwort-1234"), fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000, MinSize: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	v.WriteAt(bytes.Repeat([]byte("GEHEIM!!"), 512<<10), 0)
	v.Close()
	lb, _ := os.ReadFile(luks)
	img := filepath.Join(dir, "laufwerk.img")
	f, _ := os.Create(img)
	f.Truncate(32 << 20)
	f.Close()
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader("label: gpt\nstart=2048, size=45056, type=CA7D7CCB-63ED-4C53-861C-1742536059CC\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v %s", err, out)
	}
	writeAt(t, img, lb, 1<<20)
	before, _ := os.ReadFile(img)

	cdir := filepath.Join(dir, "zert")
	out := mustOK(t, "crypto-erase", img+"#1", "--cert-dir", cdir)
	if !strings.Contains(out, "LUKS2 vernichtet") {
		t.Fatalf("%s", out)
	}
	after, _ := os.ReadFile(img)
	keyEnd := 1<<20 + 16<<20
	if bytes.Equal(before[1<<20:keyEnd], after[1<<20:keyEnd]) || bytes.Contains(after[1<<20:keyEnd], []byte("LUKS\xba\xbe")) {
		t.Fatal("Schlüsselbereich nicht überschrieben")
	}
	if !bytes.Equal(before[:1<<20], after[:1<<20]) || !bytes.Equal(before[keyEnd:], after[keyEnd:]) {
		t.Fatal("außerhalb des Schlüsselbereichs verändert")
	}
	d, _ := disk.Open(img, disk.OpenOptions{})
	defer d.Close()
	if _, err := fde.OpenLUKS(d, 1<<20, []byte("Kennwort-1234")); err == nil {
		t.Fatal("trotz Krypto-Löschung entschlüsselbar")
	}
	c := certs(t, cdir)
	if len(c) != 1 {
		t.Fatalf("Zertifikate: %d", len(c))
	}
	if pl := c[0]["payload"].(map[string]interface{}); pl["result"] != "ERFOLGREICH" || pl["kind"] != "crypto-erase" {
		t.Fatalf("Zertifikat: %v", pl)
	}
	if code, out := runFpt(t, "crypto-erase", img+"#1"); code == 0 || !strings.Contains(out, "weder LUKS noch BitLocker") {
		t.Fatalf("zweiter Lauf: %s", out)
	}
	if testutil.Has(t, "cryptsetup") {
		p1 := filepath.Join(dir, "p1.img")
		os.WriteFile(p1, after[1<<20:1<<20+45056*512], 0o644)
		if exec.Command("cryptsetup", "isLuks", p1).Run() == nil {
			t.Fatal("cryptsetup erkennt noch LUKS")
		}
	}
}

// LUKS1 (mit cryptsetup angelegt): ganzer Header bis zum Datenbeginn wird vernichtet.
func TestCryptoEraseLUKS1(t *testing.T) {
	testutil.Need(t, "cryptsetup")
	dir := t.TempDir()
	img := filepath.Join(dir, "luks1.img")
	f, _ := os.Create(img)
	f.Truncate(8 << 20)
	f.Close()
	kf := filepath.Join(dir, "kw")
	os.WriteFile(kf, []byte("Kennwort-1234"), 0o600)
	if out, err := exec.Command("cryptsetup", "luksFormat", "--type", "luks1", "--batch-mode", "--pbkdf-force-iterations", "1000", "--key-file", kf, img).CombinedOutput(); err != nil {
		t.Skipf("cryptsetup luksFormat: %v %s", err, out)
	}
	mustOK(t, "crypto-erase", img, "--cert-dir", "")
	if exec.Command("cryptsetup", "isLuks", img).Run() == nil {
		t.Fatal("cryptsetup erkennt noch LUKS1")
	}
}

// BitLocker-Referenzabbilder (nur mit FPT_FVE_DATA): danach weder Metadaten noch Entsperren.
func TestCryptoEraseBitLocker(t *testing.T) {
	dir := os.Getenv("FPT_FVE_DATA")
	if dir == "" {
		t.Skip("FPT_FVE_DATA nicht gesetzt")
	}
	src, err := os.Open(filepath.Join(dir, "bde/aes-xts_128.bin.gz"))
	if err != nil {
		t.Skip(err)
	}
	defer src.Close()
	zr, _ := gzip.NewReader(src)
	b, _ := io.ReadAll(zr)
	img := filepath.Join(t.TempDir(), "bde.img")
	os.WriteFile(img, b, 0o644)
	d, _ := disk.Open(img, disk.OpenOptions{})
	if _, err := fde.OpenBitLocker(d, 0, fde.Credentials{Password: "password12!@"}); err != nil {
		t.Fatalf("vorher nicht entsperrbar: %v", err)
	}
	d.Close()
	out := mustOK(t, "crypto-erase", img, "--cert-dir", "")
	if !strings.Contains(out, "FVE-Metadaten 3") {
		t.Fatalf("%s", out)
	}
	d, _ = disk.Open(img, disk.OpenOptions{})
	defer d.Close()
	if _, err := fde.OpenBitLocker(d, 0, fde.Credentials{Password: "password12!@"}); err == nil {
		t.Fatal("nach Krypto-Löschung noch entsperrbar")
	}
}
