package fde

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"

	"github.com/flexit01/festplatten/internal/crypt"
)

// CreateVeraCrypt legt eine VeraCrypt-Containerdatei an, die das echte VeraCrypt
// öffnen kann: AES-256 im XTS-Modus, PBKDF2-HMAC-SHA-512 (500000 Iterationen),
// normales Volume. Geschrieben werden Haupt- und Sicherungskopf (je eigenes Salz,
// dieselben Hauptschlüssel) und ein verschlüsselter Datenbereich. Nach dem
// Einhängen in VeraCrypt wird der Datenbereich dort einmalig formatiert.
//
// Das Kopfformat ist dasselbe, das der (gegen echtes VeraCrypt geprüfte) Leser
// liest; Haupt- und Sicherungskopf werden unabhängig entschlüsselbar abgelegt.
func CreateVeraCrypt(path string, pw []byte, size int64) error {
	return CreateVeraCryptOpts(path, pw, size, "AES")
}

// CreateVeraCryptOpts legt einen VeraCrypt-Container mit wählbarem Verfahren an (AES,
// Serpent, Twofish, Camellia oder einer der Kaskaden, die das echte VeraCrypt anlegt;
// siehe VeraCryptCipherNames(true)). Schlüsselableitung PBKDF2-HMAC-SHA-512.
func CreateVeraCryptOpts(path string, pw []byte, size int64, cipher string) error {
	if cipher == "" {
		cipher = "AES"
	}
	ea, ok := vcEAByName(cipher)
	if !ok || !ea.create {
		return fmt.Errorf("VeraCrypt legt das Verfahren %q nicht an (möglich: %v)", cipher, VeraCryptCipherNames(true))
	}
	const hdrArea = 2 * vcHiddenHeaderOffset // 131072
	if size < 3*hdrArea {
		return fmt.Errorf("VeraCrypt-Container braucht mindestens %d Bytes", 3*hdrArea)
	}
	// 512er-Vielfaches.
	size &^= 511
	dataStart := int64(hdrArea)
	dataLen := size - 2*hdrArea // Datenbereich zwischen Haupt- und Sicherungskopfbereich
	if dataLen <= 0 {
		return fmt.Errorf("Container zu klein für Daten")
	}

	mk := make([]byte, 2*ea.keySize()) // Hauptschlüssel: Daten- + Tweak-Schlüssel aller Chiffren
	if _, err := rand.Read(mk); err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) // wie LUKS2: nur für den Besitzer
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		return err
	}

	// Kopf (448 Byte, entschlüsselt) zusammenbauen.
	buildHeader := func() []byte {
		h := make([]byte, vcEncHeaderSize)
		copy(h[0:4], "VERA")
		binary.BigEndian.PutUint16(h[4:6], 5)   // Formatversion
		binary.BigEndian.PutUint16(h[6:8], 5)   // Mindestprogrammversion
		binary.BigEndian.PutUint64(h[28:36], 0) // keine versteckte Größe
		binary.BigEndian.PutUint64(h[36:44], uint64(dataLen))
		binary.BigEndian.PutUint64(h[44:52], uint64(dataStart))
		binary.BigEndian.PutUint64(h[52:60], uint64(dataLen))
		binary.BigEndian.PutUint32(h[60:64], 0)   // Flags
		binary.BigEndian.PutUint32(h[64:68], 512) // Sektorgröße
		copy(h[192:192+len(mk)], mk)
		binary.BigEndian.PutUint32(h[8:12], crc32.ChecksumIEEE(h[192:448]))
		binary.BigEndian.PutUint32(h[188:192], crc32.ChecksumIEEE(h[0:188]))
		return h
	}

	// Einen Kopf (Salz + verschlüsselter Block) an Offset schreiben.
	writeHeader := func(off int64) error {
		salt := make([]byte, vcSaltSize)
		if _, err := rand.Read(salt); err != nil {
			return err
		}
		hk := crypt.PBKDF2(sha512.New, pw, salt, 500000, 2*ea.keySize())
		x, err := ea.fromKey(hk)
		if err != nil {
			return err
		}
		enc := buildHeader()
		x.EncryptSector(enc, 0) // verschlüsseln (Dateneinheit 0, Blöcke 0..27)
		if _, err := f.WriteAt(salt, off); err != nil {
			return err
		}
		if _, err := f.WriteAt(enc, off+vcSaltSize); err != nil {
			return err
		}
		return nil
	}

	// Kopfbereiche (außer dem eigentlichen Kopf) mit Zufall füllen – wie bei VeraCrypt.
	fillRandom := func(off, n int64) error {
		buf := make([]byte, 1<<16)
		for n > 0 {
			m := int64(len(buf))
			if n < m {
				m = n
			}
			if _, err := rand.Read(buf[:m]); err != nil {
				return err
			}
			if _, err := f.WriteAt(buf[:m], off); err != nil {
				return err
			}
			off += m
			n -= m
		}
		return nil
	}

	// Reihenfolge: zuerst Kopfbereiche mit Zufall, dann die echten Köpfe darüber.
	if err := fillRandom(0, hdrArea); err != nil { // primärer + versteckter Kopfbereich
		return err
	}
	if err := fillRandom(size-hdrArea, hdrArea); err != nil { // Sicherungskopfbereich
		return err
	}
	if err := writeHeader(0); err != nil { // Hauptkopf
		return err
	}
	if err := writeHeader(size - hdrArea); err != nil { // primärer Sicherungskopf
		return err
	}

	// Datenbereich: verschlüsselte Nullen (unformatiert; in VeraCrypt formatieren).
	dc, err := ea.fromKey(mk)
	if err != nil {
		return err
	}
	sector := make([]byte, 512)
	zero := make([]byte, 512)
	for o := int64(0); o < dataLen; o += 512 {
		copy(sector, zero)
		unit := uint64((dataStart + o) / 512)
		dc.EncryptSector(sector, unit)
		if _, err := f.WriteAt(sector, dataStart+o); err != nil {
			return err
		}
	}
	return f.Sync()
}
