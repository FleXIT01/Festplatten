package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math/bits"
	"strings"
)

// HashByName liefert eine Hashfunktion (sha1, sha256, sha512, …).
func HashByName(name string) (func() hash.Hash, error) {
	switch strings.ToLower(strings.ReplaceAll(name, "-", "")) {
	case "sha1":
		return sha1.New, nil
	case "sha256":
		return sha256.New, nil
	case "sha512":
		return sha512.New, nil
	case "sha384":
		return sha512.New384, nil
	case "sha224":
		return sha256.New224, nil
	}
	return nil, fmt.Errorf("Hashverfahren %q nicht unterstützt", name)
}

// PBKDF2 nach RFC 8018.
func PBKDF2(h func() hash.Hash, password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(h, password)
	hl := prf.Size()
	n := (keyLen + hl - 1) / hl
	out := make([]byte, 0, n*hl)
	buf := make([]byte, 4)
	for i := 1; i <= n; i++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(buf, uint32(i))
		prf.Write(buf)
		u := prf.Sum(nil)
		t := append([]byte(nil), u...)
		for k := 1; k < iter; k++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for x := range t {
				t[x] ^= u[x]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

// SectorCipher entschlüsselt Sektoren (Daten in-place).
type SectorCipher interface {
	DecryptSector(data []byte, sector uint64)
	EncryptSector(data []byte, sector uint64)
}

// ---------- XTS ----------

type xts struct{ k1, k2 cipher.Block }

// NewXTS erzeugt AES-XTS mit doppelt langem Schlüssel.
func NewXTS(key []byte) (SectorCipher, error) {
	if len(key)%2 != 0 {
		return nil, errors.New("XTS-Schlüssel muss gerade Länge haben")
	}
	a, err := aes.NewCipher(key[:len(key)/2])
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(key[len(key)/2:])
	if err != nil {
		return nil, err
	}
	return &xts{a, b}, nil
}

func mulAlpha(t *[16]byte) {
	var carry byte
	for i := 0; i < 16; i++ {
		nc := t[i] >> 7
		t[i] = t[i]<<1 | carry
		carry = nc
	}
	if carry != 0 {
		t[0] ^= 0x87
	}
}

func (x *xts) crypt(data []byte, sector uint64, dec bool) {
	var t [16]byte
	binary.LittleEndian.PutUint64(t[:], sector)
	x.k2.Encrypt(t[:], t[:])
	var b [16]byte
	for i := 0; i+16 <= len(data); i += 16 {
		subtle.XORBytes(b[:], data[i:i+16], t[:])
		if dec {
			x.k1.Decrypt(b[:], b[:])
		} else {
			x.k1.Encrypt(b[:], b[:])
		}
		subtle.XORBytes(data[i:i+16], b[:], t[:])
		mulAlpha(&t)
	}
}

func (x *xts) DecryptSector(d []byte, s uint64) { x.crypt(d, s, true) }
func (x *xts) EncryptSector(d []byte, s uint64) { x.crypt(d, s, false) }

// ---------- CBC mit IV-Generatoren ----------

type cbcIV struct {
	b     cipher.Block
	ivgen func(sector uint64) []byte
}

func (c *cbcIV) DecryptSector(d []byte, s uint64) {
	cipher.NewCBCDecrypter(c.b, c.ivgen(s)).CryptBlocks(d, d)
}
func (c *cbcIV) EncryptSector(d []byte, s uint64) {
	cipher.NewCBCEncrypter(c.b, c.ivgen(s)).CryptBlocks(d, d)
}

type ecb struct{ b cipher.Block }

func (e *ecb) DecryptSector(d []byte, s uint64) {
	for i := 0; i+16 <= len(d); i += 16 {
		e.b.Decrypt(d[i:i+16], d[i:i+16])
	}
}
func (e *ecb) EncryptSector(d []byte, s uint64) {
	for i := 0; i+16 <= len(d); i += 16 {
		e.b.Encrypt(d[i:i+16], d[i:i+16])
	}
}

// NewDMCrypt erzeugt eine Verschlüsselung nach dm-crypt-Schreibweise
// (z. B. "aes", "xts-plain64" bzw. "aes-cbc-essiv:sha256").
func NewDMCrypt(cipherName, mode string, key []byte) (SectorCipher, error) {
	if strings.ToLower(cipherName) != "aes" {
		return nil, fmt.Errorf("Algorithmus %q nicht unterstützt (nur AES)", cipherName)
	}
	mode = strings.ToLower(mode)
	parts := strings.SplitN(mode, "-", 2)
	chain := parts[0]
	ivmode := ""
	if len(parts) > 1 {
		ivmode = parts[1]
	}
	switch chain {
	case "xts":
		if ivmode != "plain64" && ivmode != "plain" && ivmode != "" {
			return nil, fmt.Errorf("XTS-IV %q nicht unterstützt", ivmode)
		}
		return NewXTS(key)
	case "ecb":
		b, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		return &ecb{b}, nil
	case "cbc":
		b, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		c := &cbcIV{b: b}
		switch {
		case ivmode == "plain":
			c.ivgen = func(s uint64) []byte {
				iv := make([]byte, 16)
				binary.LittleEndian.PutUint32(iv, uint32(s))
				return iv
			}
		case ivmode == "plain64":
			c.ivgen = func(s uint64) []byte {
				iv := make([]byte, 16)
				binary.LittleEndian.PutUint64(iv, s)
				return iv
			}
		case strings.HasPrefix(ivmode, "essiv:"):
			hf, err := HashByName(strings.TrimPrefix(ivmode, "essiv:"))
			if err != nil {
				return nil, err
			}
			h := hf()
			h.Write(key)
			salt := h.Sum(nil)
			eb, err := aes.NewCipher(salt)
			if err != nil {
				return nil, err
			}
			c.ivgen = func(s uint64) []byte {
				iv := make([]byte, 16)
				binary.LittleEndian.PutUint64(iv, s)
				eb.Encrypt(iv, iv)
				return iv
			}
		default:
			return nil, fmt.Errorf("IV-Verfahren %q nicht unterstützt", ivmode)
		}
		return c, nil
	}
	return nil, fmt.Errorf("Modus %q nicht unterstützt", mode)
}

// ---------- AES-CCM (Entschlüsselung, BitLocker) ----------

// CCMDecrypt entschlüsselt Daten im BitLocker-Format: data = MAC(16) || Chiffrat,
// Nonce 12 Byte. Prüft den MAC.
func CCMDecrypt(key, nonce, data []byte) ([]byte, error) {
	if len(nonce) != 12 || len(data) < 16 {
		return nil, errors.New("CCM: ungültige Längen")
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	ctr := func(i uint32) []byte {
		a := make([]byte, 16)
		a[0] = 2 // L-1 = 2
		copy(a[1:13], nonce)
		a[13], a[14], a[15] = byte(i>>16), byte(i>>8), byte(i)
		b.Encrypt(a, a)
		return a
	}
	out := make([]byte, len(data))
	// Schlüsselstrom ab Zähler 0 über MAC und Chiffrat
	for i := 0; i < len(data); i += 16 {
		ks := ctr(uint32(i / 16))
		end := i + 16
		if end > len(data) {
			end = len(data)
		}
		for k := i; k < end; k++ {
			out[k] = data[k] ^ ks[k-i]
		}
	}
	mac, plain := out[:16], out[16:]
	// CBC-MAC prüfen
	b0 := make([]byte, 16)
	b0[0] = 0x3A // Adata=0, M'=7 (16 Byte), L'=2
	copy(b0[1:13], nonce)
	n := len(plain)
	b0[13], b0[14], b0[15] = byte(n>>16), byte(n>>8), byte(n)
	x := make([]byte, 16)
	b.Encrypt(x, b0)
	for i := 0; i < n; i += 16 {
		blk := make([]byte, 16)
		copy(blk, plain[i:])
		subtle.XORBytes(x, x, blk)
		b.Encrypt(x, x)
	}
	if subtle.ConstantTimeCompare(x, mac) != 1 {
		return nil, errors.New("CCM: Prüfsumme falsch (falscher Schlüssel/Passwort)")
	}
	return plain, nil
}

// ---------- Elephant-Diffuser (BitLocker AES-CBC + Diffuser) ----------

var (
	rotA = [4]int{9, 0, 13, 0}
	rotB = [4]int{0, 10, 0, 25}
)

// DiffuserADecrypt / DiffuserBDecrypt kehren die Diffusoren um.
func DiffuserADecrypt(d []uint32) {
	n := len(d)
	for c := 0; c < 5; c++ {
		for i := 0; i < n; i++ {
			d[i] += d[(i-2+n)%n] ^ bits.RotateLeft32(d[(i-5+n)%n], rotA[i%4])
		}
	}
}

func DiffuserBDecrypt(d []uint32) {
	n := len(d)
	for c := 0; c < 3; c++ {
		for i := 0; i < n; i++ {
			d[i] += d[(i+2)%n] ^ bits.RotateLeft32(d[(i+5)%n], rotB[i%4])
		}
	}
}

// DiffuserAEncrypt / DiffuserBEncrypt (für Tests und Rückrichtung).
func DiffuserAEncrypt(d []uint32) {
	n := len(d)
	for c := 0; c < 5; c++ {
		for i := n - 1; i >= 0; i-- {
			d[i] -= d[(i-2+n)%n] ^ bits.RotateLeft32(d[(i-5+n)%n], rotA[i%4])
		}
	}
}

func DiffuserBEncrypt(d []uint32) {
	n := len(d)
	for c := 0; c < 3; c++ {
		for i := n - 1; i >= 0; i-- {
			d[i] -= d[(i+2)%n] ^ bits.RotateLeft32(d[(i+5)%n], rotB[i%4])
		}
	}
}
