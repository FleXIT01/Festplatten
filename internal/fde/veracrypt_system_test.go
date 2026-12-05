package fde

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Boot-Rundenzahlen laut VeraCrypt get_pkcs5_iteration_count (bBoot = TRUE).
func TestVeraCryptBootIterations(t *testing.T) {
	byKey := map[string]vcPRF{}
	for _, p := range vcPRFList {
		byKey[p.key] = p
	}
	for _, c := range []struct {
		key  string
		pim  int
		boot bool
		want int
	}{
		{"sha256", 0, true, 200000}, {"sha256", 5, true, 10240}, {"blake2s", 0, true, 200000},
		{"streebog", 0, true, 200000}, {"streebog", 3, true, 6144},
		{"sha512", 0, true, 500000}, {"sha512", 5, true, 20000}, {"whirlpool", 0, true, 500000},
		{"sha256", 0, false, 500000}, {"sha256", 5, false, 20000},
	} {
		if got, _ := vcIterations(byKey[c.key], c.pim, c.boot); got != c.want {
			t.Errorf("%s PIM %d boot=%v: %d, erwartet %d", c.key, c.pim, c.boot, got, c.want)
		}
	}
	if _, err := (VeraCryptOptions{System: true, Hash: "argon2"}).prfs(); err == nil {
		t.Error("Argon2id bei Systemverschlüsselung angenommen")
	}
	l, _ := VeraCryptOptions{System: true}.prfs()
	for _, p := range l {
		if p.argon {
			t.Error("Argon2id in der Systemliste")
		}
	}
}

// mkSystemDisk baut ein Bootlaufwerk wie VeraCrypt: MBR, Kopf in Sektor 62 (SHA-256, Boot-Runden
// über PIM), verschlüsselt ist [encStart, encStart+encLen) mit der absoluten Sektornummer als
// XTS-Dateneinheit. VolumeSize volSize > encLen bildet eine noch laufende Verschlüsselung nach.
// Liefert das verschlüsselte Laufwerk und den erwarteten Klartext.
func mkSystemDisk(t *testing.T, pw []byte, pim int, flags uint32, encStart, encLen, volSize int64) (*testutil.MemDisk, []byte) {
	t.Helper()
	const size = 4 << 20
	plain := make([]byte, size)
	rand.Read(plain)
	plain[510], plain[511] = 0x55, 0xAA
	for i := 446; i < 510; i++ {
		plain[i] = 0
	}
	plain[446+4] = 0x07 // eine NTFS-Partition ab 1 MiB über 2 MiB
	binary.LittleEndian.PutUint32(plain[446+8:], 2048)
	binary.LittleEndian.PutUint32(plain[446+12:], 4096)
	ea, _ := vcEAByName("AES")
	mk := make([]byte, 2*ea.keySize())
	rand.Read(mk)
	dc, err := ea.fromKey(mk)
	if err != nil {
		t.Fatal(err)
	}
	d := testutil.NewMemDisk(size)
	copy(d.Data, plain)
	for pos := encStart; pos < encStart+encLen; pos += 512 {
		dc.EncryptSector(d.Data[pos:pos+512], uint64(pos/512))
	}
	h := make([]byte, vcEncHeaderSize)
	copy(h, "VERA")
	binary.BigEndian.PutUint16(h[4:], 5)
	binary.BigEndian.PutUint16(h[6:], 0x10b)
	binary.BigEndian.PutUint64(h[36:], uint64(volSize))
	binary.BigEndian.PutUint64(h[44:], uint64(encStart))
	binary.BigEndian.PutUint64(h[52:], uint64(encLen))
	binary.BigEndian.PutUint32(h[60:], flags)
	binary.BigEndian.PutUint32(h[64:], 512)
	copy(h[192:], mk)
	binary.BigEndian.PutUint32(h[8:], crc32.ChecksumIEEE(h[192:448]))
	binary.BigEndian.PutUint32(h[188:], crc32.ChecksumIEEE(h[0:188]))
	salt := make([]byte, vcSaltSize)
	rand.Read(salt)
	p, _ := VeraCryptOptions{Hash: "sha256"}.prfs()
	iter, _ := vcIterations(p[0], pim, true)
	hk := crypt.PBKDF2(sha256.New, pw, salt, iter, 2*ea.keySize())
	x, _ := ea.fromKey(hk)
	x.EncryptSector(h, 0)
	copy(d.Data[vcSysHeaderOffset:], salt)
	copy(d.Data[vcSysHeaderOffset+vcSaltSize:], h)
	copy(plain[vcSysHeaderOffset:vcSysHeaderOffset+512], d.Data[vcSysHeaderOffset:]) // Kopf liegt unverschlüsselt im Klartextbild
	return d, plain
}

func TestVeraCryptSystemSynthetic(t *testing.T) {
	pw := []byte("Vorstart-Passwort 1")
	o := VeraCryptOptions{PIM: 1, Hash: "sha256"} // PIM 1 = 2048 Runden: schneller Test
	for _, c := range []struct {
		name                     string
		encStart, encLen, volLen int64
	}{
		{"Partition", 1 << 20, 2 << 20, 2 << 20},
		{"ganzes Laufwerk ab Sektor 63", 63 * 512, 4<<20 - 63*512, 4<<20 - 63*512},
		{"Verschlüsselung erst zur Hälfte", 1 << 20, 1 << 20, 2 << 20},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, plain := mkSystemDisk(t, pw, 1, vcFlagSystem, c.encStart, c.encLen, c.volLen)
			v, err := OpenVeraCryptSystem(d, pw, o)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]byte, len(plain))
			if _, err := v.ReadAt(got, 0); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatal("entschlüsseltes Laufwerk weicht vom Klartext ab")
			}
			// Unausgerichtete Lesezugriffe über die Bereichsgrenzen
			for _, at := range []int64{c.encStart - 100, c.encStart + c.encLen - 300, 31744 - 7} {
				n := int64(1000)
				if at+n > int64(len(plain)) { // nicht über das Laufwerksende hinaus
					n = int64(len(plain)) - at
				}
				b := make([]byte, n)
				if _, err := v.ReadAt(b, at); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(b, plain[at:at+n]) {
					t.Fatalf("Lesen ab %d weicht ab", at)
				}
			}
			if tb, err := part.Read(v); err != nil || len(tb.Partitions) != 1 || tb.Partitions[0].StartLBA != 2048 {
				t.Fatalf("Partitionstabelle über das entschlüsselte Laufwerk: %v %+v", err, tb)
			}
		})
	}
	d, _ := mkSystemDisk(t, pw, 1, vcFlagSystem, 1<<20, 2<<20, 2<<20)
	if _, err := OpenVeraCryptSystem(d, []byte("falsch"), o); err != ErrNoVeraCrypt {
		t.Fatalf("falsches Passwort: %v", err)
	}
	d, _ = mkSystemDisk(t, pw, 1, 0, 1<<20, 2<<20, 2<<20)
	if _, err := OpenVeraCryptSystem(d, pw, o); err == nil {
		t.Fatal("Kopf ohne System-Flag als Systemverschlüsselung angenommen")
	}
	// Über das automatische Entsperren (crypt:-Schema, fpt crypt) mit allen Hashes
	d, plain := mkSystemDisk(t, pw, 1, vcFlagSystem, 1<<20, 2<<20, 2<<20)
	t.Setenv("FPT_KEY", string(pw))
	t.Setenv("FPT_PIM", "1")
	v, err := Unlock(d, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4096)
	v.ReadAt(b, 1<<20)
	if !bytes.Equal(b, plain[1<<20:1<<20+4096]) || v.Kind() != "veracrypt-system" {
		t.Fatalf("Unlock lieferte nicht die Systemverschlüsselung (%s)", v.Kind())
	}
}

// TestVeraCryptSystemReference: Abbilder echter, mit VeraCrypt systemverschlüsselter Laufwerke aus
// der Testsammlung von cryptsetup (tests/tcrypt-images.tar.xz: BIOS/MBR mit SHA-256 – nur die
// Systempartition bzw. das ganze Laufwerk – und EFI/GPT mit SHA-512). Passwort und Erwartung wie
// in cryptsetups tcrypt-compat-test: Das Dateisystem der Systempartition trägt die Kennung DEAD-BABE.
// Die Abbilder stehen unter cryptsetups Lizenz und liegen deshalb nicht im Repository:
// scripts/vc-system-refcheck.sh lädt sie und startet diesen Test (sonst übersprungen).
func TestVeraCryptSystemReference(t *testing.T) {
	dir := os.Getenv("FPT_TCRYPT_IMAGES")
	if dir == "" {
		t.Skip("FPT_TCRYPT_IMAGES nicht gesetzt – scripts/vc-system-refcheck.sh")
	}
	want := map[string]int{"sys_vc_1_mbr_part-sha256-xts-aes": 1, "sys_vc_1_mbr_full-sha256-xts-aes": 1, "sys_vc_1_gpt_part-sha512-xts-aes": 3}
	for name, partIdx := range want {
		t.Run(name, func(t *testing.T) {
			d, err := disk.Open(filepath.Join(dir, name), disk.OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			v, err := OpenVeraCryptSystem(d, []byte("aaaaaaaaaaaa"), VeraCryptOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := OpenVeraCryptSystem(d, []byte("aaaaaaaaaaab"), VeraCryptOptions{}); err == nil {
				t.Fatal("falsches Passwort angenommen")
			}
			tb, err := part.Read(v)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range tb.Partitions {
				if p.Index != partIdx {
					continue
				}
				b := make([]byte, 512)
				if _, err := v.ReadAt(b, int64(p.StartLBA)*512); err != nil {
					t.Fatal(err)
				}
				if string(b[3:11]) != "MSDOS5.0" || b[510] != 0x55 || b[511] != 0xAA || binary.LittleEndian.Uint32(b[0x27:]) != 0xDEADBABE {
					t.Fatalf("Systempartition nicht korrekt entschlüsselt: OEM %q, Kennung %08X", b[3:11], binary.LittleEndian.Uint32(b[0x27:]))
				}
				t.Logf("%s: %s", name, v.Info)
				return
			}
			t.Fatalf("Partition %d fehlt", partIdx)
		})
	}
}
