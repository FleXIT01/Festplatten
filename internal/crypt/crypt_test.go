package crypt

import (
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"strings"
	"testing"
)

func TestBlake2b(t *testing.T) {
	// RFC 7693 Anhang A
	got := hex.EncodeToString(Blake2bSum(64, []byte("abc")))
	want := "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d17d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923"
	if got != want {
		t.Fatalf("BLAKE2b falsch: %s", got)
	}
	long := make([]byte, 1000)
	if hex.EncodeToString(Blake2bSum(32, long)) == hex.EncodeToString(Blake2bSum(32, long[:999])) {
		t.Fatal("Länge ignoriert")
	}
}

func TestPBKDF2(t *testing.T) {
	// RFC 6070
	got := hex.EncodeToString(PBKDF2(func() hashH { return sha1New() }, []byte("password"), []byte("salt"), 4096, 20))
	if got != "4b007901b765489abead49d926f721d065a429c1" {
		t.Fatalf("PBKDF2 falsch: %s", got)
	}
	_ = sha256.New
}

// Vergleich mit der Referenzimplementierung argon2-cffi (falls installiert).
func TestArgon2Reference(t *testing.T) {
	cases := []struct {
		typ          int
		name         string
		tm, mem, par uint32
		n            int
	}{
		{Argon2id, "ID", 3, 64, 1, 32}, {Argon2i, "I", 2, 256, 2, 32}, {Argon2id, "ID", 1, 1024, 4, 64}, {Argon2d, "D", 2, 32, 1, 16},
	}
	for _, c := range cases {
		script := "import argon2,sys;from argon2.low_level import hash_secret_raw,Type;" +
			"print(hash_secret_raw(b'passwort',b'saltsaltsalt',time_cost=" + itoa(c.tm) + ",memory_cost=" + itoa(c.mem) + ",parallelism=" + itoa(c.par) +
			",hash_len=" + itoa(uint32(c.n)) + ",type=Type." + c.name + ").hex())"
		out, err := exec.Command("python3", "-c", script).Output()
		if err != nil {
			t.Skip("argon2-cffi nicht verfügbar")
		}
		got, err := Argon2(c.typ, []byte("passwort"), []byte("saltsaltsalt"), c.tm, c.mem, c.par, c.n)
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(got) != strings.TrimSpace(string(out)) {
			t.Fatalf("Argon2%s t=%d m=%d p=%d: %x ≠ %s", c.name, c.tm, c.mem, c.par, got, out)
		}
	}
}

func itoa(v uint32) string {
	return strings.TrimSpace(strings.Replace(hex.EncodeToString(nil)+fmtUint(v), " ", "", -1))
}

func TestDiffuserRoundtrip(t *testing.T) {
	d := make([]uint32, 128)
	for i := range d {
		d[i] = uint32(i) * 2654435761
	}
	orig := append([]uint32(nil), d...)
	DiffuserAEncrypt(d)
	DiffuserBEncrypt(d)
	DiffuserBDecrypt(d)
	DiffuserADecrypt(d)
	for i := range d {
		if d[i] != orig[i] {
			t.Fatal("Diffuser nicht umkehrbar")
		}
	}
}

func TestXTSAgainstVector(t *testing.T) {
	// IEEE 1619 Vektor 1: Schlüssel 0, Tweak 0, Klartext 0 (32 Byte)
	c, _ := NewXTS(make([]byte, 32))
	d := make([]byte, 32)
	c.EncryptSector(d, 0)
	if hex.EncodeToString(d) != "917cf69ebd68b2ec9b9fe9a3eadda692cd43d2f59598ed858c02c2652fbf922e" {
		t.Fatalf("XTS falsch: %x", d)
	}
	c.DecryptSector(d, 0)
	for _, b := range d {
		if b != 0 {
			t.Fatal("XTS-Rückrichtung falsch")
		}
	}
}

// Sollwerte aus der Referenzbibliothek (argon2-cffi). Große Matrizen werden auf 32 Bit wiederverwendet: Reste des vorigen Laufs dürfen das Ergebnis nicht verändern.
func TestArgon2BigReuse(t *testing.T) {
	want := map[string]string{"eins": "f6338ace738903c4f8c696d55811ea412ddd583afa0a8307ce2766ba42d8da3c", "zwei": "83d60dcc3517acb13c06290ca224b0e1fa84e8731f4eeb4d544806262def05c3"}
	for i, pw := range []string{"eins", "zwei", "eins", "zwei"} {
		mem := uint32(argonBigKiB)
		if pw == "zwei" {
			mem += 8192 // andere Größe: Matrix wächst bzw. wird nur zum Teil benutzt
		}
		k, err := Argon2(Argon2id, []byte(pw), []byte("saltsaltsalt"), 2, mem, 2, 32)
		if err != nil {
			t.Fatal(err)
		}
		if got := hex.EncodeToString(k); got != want[pw] {
			t.Errorf("Lauf %d (%s): %s ≠ %s", i, pw, got, want[pw])
		}
	}
}
