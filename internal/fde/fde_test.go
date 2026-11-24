package fde

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Externe Referenz-Testimages (nicht im Repo, Lizenz): FPT_FVE_DATA=/pfad/zu/_data
func fveData(t *testing.T) string {
	d := os.Getenv("FPT_FVE_DATA")
	if d == "" {
		t.Skip("FPT_FVE_DATA nicht gesetzt")
	}
	return d
}

func loadGz(t *testing.T, p string) *testutil.MemDisk {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	d := testutil.NewMemDisk(0)
	d.Data = b
	return d
}

func TestLUKSReferenceImages(t *testing.T) {
	dir := fveData(t)
	cases := []struct{ file, pw string }{
		{"luks1/aes-ecb.bin.gz", "password"}, {"luks1/sha1.bin.gz", "password"},
		{"luks2/aes-cbc-plain.bin.gz", "password"}, {"luks2/aes-cbc-essiv.bin.gz", "password"},
		{"luks2/aes-ecb-pbkdf2.bin.gz", "password"}, {"luks2/aes-xts-plain64.bin.gz", "password"},
		{"luks2/multiple-slots.bin.gz", "password"}, {"luks2/multiple-slots.bin.gz", "another"},
		{"luks2/aes-ecb-binary-passphrase.bin.gz", "\x00\x01\x02\x03KUSJESVANSRT\x03\x02\x01\x00"},
	}
	for _, c := range cases {
		d := loadGz(t, filepath.Join(dir, c.file))
		if _, err := OpenLUKS(d, 0, []byte("falsch")); err != ErrWrongKey {
			t.Errorf("%s: falsches Passwort nicht erkannt: %v", c.file, err)
		}
		v, err := OpenLUKS(d, 0, []byte(c.pw))
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		buf := make([]byte, 512)
		for i := 0; i < 4; i++ {
			v.ReadAt(buf, int64(i)*512)
			if !bytes.Equal(buf, bytes.Repeat([]byte{byte(i)}, 512)) {
				t.Errorf("%s: Sektor %d falsch entschlüsselt (%s)", c.file, i, v.Info)
				break
			}
		}
	}
}

// Mit cryptsetup erzeugte Header: unser Volume-Key muss dem von cryptsetup entsprechen.
func TestLUKSAgainstCryptsetup(t *testing.T) {
	if _, err := exec.LookPath("cryptsetup"); err != nil {
		t.Skip("cryptsetup fehlt")
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"--type", "luks1", "--cipher", "aes-xts-plain64", "--key-size", "512", "--hash", "sha256", "--iter-time", "10"},
		{"--type", "luks1", "--cipher", "aes-cbc-essiv:sha256", "--key-size", "256", "--iter-time", "10"},
		{"--type", "luks2", "--pbkdf", "argon2id", "--pbkdf-memory", "4096", "--pbkdf-force-iterations", "4", "--pbkdf-parallel", "2"},
		{"--type", "luks2", "--pbkdf", "argon2i", "--pbkdf-memory", "2048", "--pbkdf-force-iterations", "4", "--sector-size", "4096"},
		{"--type", "luks2", "--pbkdf", "pbkdf2", "--iter-time", "10", "--cipher", "aes-cbc-essiv:sha256", "--key-size", "256"},
	} {
		img := filepath.Join(dir, "c.img")
		os.WriteFile(img, make([]byte, 24<<20), 0o644)
		cmd := exec.Command("cryptsetup", append([]string{"luksFormat", "-q", "--key-file", "-"}, append(args, img)...)...)
		cmd.Stdin = strings.NewReader("Geheim!123")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("luksFormat %v: %v %s", args, err, out)
		}
		cmd = exec.Command("cryptsetup", "luksDump", "--dump-volume-key", "-q", "--key-file", "-", img)
		cmd.Stdin = strings.NewReader("Geheim!123")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("luksDump: %v %s", err, out)
		}
		hexKey := strings.Join(regexp.MustCompile(`(?:[0-9a-f]{2} ){2,}[0-9a-f]{2}`).FindAllString(string(out), -1), " ")
		hexKey = strings.ReplaceAll(hexKey, " ", "")
		d, _ := disk.OpenRaw(img, disk.OpenOptions{})
		v, err := OpenLUKS(d, 0, []byte("Geheim!123"))
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		_ = v
		gotKey := volumeKeyHex(v)
		if gotKey != hexKey {
			t.Fatalf("%v: Volume-Key weicht ab\n fpt:  %s\n luks: %s", args, gotKey, hexKey)
		}
		d.Close()
	}
}

func checkNTFS(t *testing.T, name string, v *Volume) {
	b := make([]byte, 512)
	v.ReadAt(b, 0)
	if string(b[3:11]) != "NTFS    " {
		t.Errorf("%s: entschlüsselter Bootsektor ist kein NTFS (% x)", name, b[:16])
		return
	}
	// Die Referenzimages enthalten bei 0x2000 einen MFT-Datensatz (außerhalb
	// des Vista-Klartextbereichs und des virtualisierten Bootbereichs)
	r := make([]byte, 8)
	v.ReadAt(r, 0x2000)
	if string(r) != "FILE0\x00\x03\x00" {
		t.Errorf("%s: Datensektor nicht korrekt entschlüsselt (% x)", name, r)
	}
}

func TestBitLockerReferenceImages(t *testing.T) {
	dir := fveData(t)
	cases := []struct {
		file string
		cr   Credentials
	}{
		{"bde/aes_128.bin.gz", Credentials{Password: "password12!@"}},
		{"bde/aes_256.bin.gz", Credentials{Password: "password12!@"}},
		{"bde/aes_128_diffuser.bin.gz", Credentials{Password: "password12!@"}},
		{"bde/aes_256_diffuser.bin.gz", Credentials{Password: "password12!@"}},
		{"bde/aes-xts_128.bin.gz", Credentials{Password: "password12!@"}},
		{"bde/aes-xts_256.bin.gz", Credentials{Password: "password12!@"}},
		{"bde/recovery_password.bin.gz", Credentials{RecoveryPassword: "284867-596541-514998-422114-660297-261613-215424-199408"}},
		{"bde/recovery_key.bin.gz", Credentials{BEKFile: filepath.Join(dir, "bde/recovery_key.bek")}},
		{"bde/startup_key.bin.gz", Credentials{BEKFile: filepath.Join(dir, "bde/startup_key.bek")}},
		{"bde/suspended.bin.gz", Credentials{}},
	}
	for _, c := range cases {
		d := loadGz(t, filepath.Join(dir, c.file))
		if c.cr.Password != "" {
			if _, err := OpenBitLocker(d, 0, Credentials{Password: "falsch"}); err == nil {
				t.Errorf("%s: falsches Kennwort akzeptiert", c.file)
			}
		}
		v, err := OpenBitLocker(d, 0, c.cr)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		checkNTFS(t, c.file+" ("+v.Info+")", v)
	}
}

func TestBitLockerSpecialStates(t *testing.T) {
	dir := fveData(t)
	d := loadGz(t, filepath.Join(dir, "bde/decrypted.bin.gz"))
	v, err := OpenBitLocker(d, 0, Credentials{})
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 512)
	v.ReadAt(b, 0)
	if string(b[3:11]) != "NTFS    " {
		t.Fatalf("entschlüsseltes Volume: % x", b[:16])
	}
	vd := loadGz(t, filepath.Join(dir, "bde/vista.bin.gz"))
	vv, err := OpenBitLocker(vd, 0, Credentials{RecoveryPassword: "517506-503998-044583-576191-587004-635965-501270-087802"})
	if err != nil {
		t.Fatal(err)
	}
	vv.ReadAt(b, 0)
	want := append([]byte(nil), vd.Data[:512]...)
	copy(want[3:11], "NTFS    ")
	m, _ := readBDEMeta(vd, 0)
	for i := 0; i < 8; i++ {
		want[0x38+i] = byte(m.mft2 >> (8 * i))
	}
	if string(b) != string(want) {
		t.Fatal("Vista-Bootsektor falsch wiederhergestellt")
	}
}
