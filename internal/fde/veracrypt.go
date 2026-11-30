package fde

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// VeraCrypt-/TrueCrypt-Container, lesend. Unterstützt werden AES-256 im
// XTS-Modus (der Standard) mit PBKDF2-HMAC-SHA-512 oder -SHA-256, sowohl normale
// als auch versteckte Volumes. Serpent, Twofish und Kaskaden sind nicht
// implementiert. Der Kopf ist vollständig verschlüsselt und trägt keine
// Signatur – ein Volume wird dadurch erkannt, dass sich der Kopf mit dem
// Passwort entschlüsseln lässt und Magie und Prüfsummen stimmen.
//
// Format laut VeraCrypt Volume Format Specification: 64 Byte Salz (unverschlüsselt),
// danach 448 Byte verschlüsselter Kopf (XTS, Dateneinheit 0). Alle Kopffelder sind
// Big-Endian. Die Dateneinheiten des Datenbereichs sind immer 512 Byte groß; ihre
// Nummer (XTS-Tweak) ist die Byte-Position im Container geteilt durch 512 – der erste
// Sektor des Datenbereichs bei Byte 131072 hat also die Nummer 256, nicht 0. Belegt
// mit Containern, die mit dem echten VeraCrypt angelegt wurden (testdata/veracrypt).
const (
	vcSaltSize           = 64
	vcEncHeaderSize      = 448
	vcHiddenHeaderOffset = 65536  // Kopf des versteckten Volumes
	vcDataUnit           = 512    // XTS-Dateneinheit, unabhängig von der Sektorgröße
	vcKeyScopeNormalData = 131072 // Beginn des Datenbereichs (nicht System)
)

// ErrNoVeraCrypt: kein VeraCrypt-Volume bzw. falsches Passwort/PRF.
var ErrNoVeraCrypt = errors.New("kein VeraCrypt-Volume erkannt (falsches Passwort oder nicht unterstütztes Verfahren)")

type vcPRF struct {
	name string
	new  func() hash.Hash
	iter int
}

// vcPRFs sind die unterstützten PBKDF2-Varianten für Nicht-System-Volumes.
// Iterationszahl: ohne PIM (pim 0) 500000; mit PIM 15000 + pim·1000 (Spezifikation).
func vcPRFs(pim int) []vcPRF {
	iter := 500000
	if pim > 0 {
		iter = 15000 + pim*1000
	}
	return []vcPRF{
		{"HMAC-SHA-512", sha512.New, iter},
		{"HMAC-SHA-256", sha256.New, iter},
	}
}

// VeraCryptInfo beschreibt einen entschlüsselten Kopf (ohne Schlüsselmaterial).
type VeraCryptInfo struct {
	PRF        string
	Hidden     bool
	TrueCrypt  bool
	VolumeSize int64
	HiddenSize int64
	DataStart  int64
	SectorSize int
}

// vcParseHeader entschlüsselt den Kopf bei hdrOff und prüft Magie und CRC-32.
// Bei Erfolg liefert es den entschlüsselten 448-Byte-Kopf und den PRF-Namen.
func vcParseHeader(d disk.Device, hdrOff int64, pw []byte, pim int) ([]byte, vcPRF, error) {
	salt := make([]byte, vcSaltSize)
	if _, err := d.ReadAt(salt, hdrOff); err != nil {
		return nil, vcPRF{}, err
	}
	enc := make([]byte, vcEncHeaderSize)
	if _, err := d.ReadAt(enc, hdrOff+vcSaltSize); err != nil {
		return nil, vcPRF{}, err
	}
	for _, prf := range vcPRFs(pim) {
		// AES-256-XTS-Kopfschlüssel = 2 × 256 Bit = 64 Byte.
		hk := crypt.PBKDF2(prf.new, pw, salt, prf.iter, 64)
		x, err := crypt.NewXTS(hk)
		if err != nil {
			continue
		}
		buf := make([]byte, vcEncHeaderSize)
		copy(buf, enc)
		x.DecryptSector(buf, 0) // Dateneinheit 0, Blöcke 0..27
		magic := string(buf[0:4])
		if magic != "VERA" && magic != "TRUE" {
			continue
		}
		// CRC-32 der Kopffelder (entschlüsselte Bytes 64..251 ⇒ buf[0:188]) bei buf[188:192].
		if crc32.ChecksumIEEE(buf[0:188]) != binary.BigEndian.Uint32(buf[188:192]) {
			continue
		}
		// CRC-32 der Schlüssel (entschlüsselte Bytes 256..511 ⇒ buf[192:448]) bei buf[8:12].
		if crc32.ChecksumIEEE(buf[192:448]) != binary.BigEndian.Uint32(buf[8:12]) {
			continue
		}
		return buf, prf, nil
	}
	return nil, vcPRF{}, ErrNoVeraCrypt
}

// OpenVeraCrypt öffnet ab off ein VeraCrypt-Volume ohne PIM. hidden wählt das
// versteckte Volume.
func OpenVeraCrypt(d disk.Device, off int64, pw []byte, hidden bool) (*Volume, error) {
	return OpenVeraCryptPIM(d, off, pw, hidden, 0)
}

// OpenVeraCryptPIM öffnet ein VeraCrypt-Volume mit optionalem PIM (0 = Standard).
// Lässt sich der Hauptkopf nicht lesen (beschädigt), wird der Sicherungskopf am
// Ende des Volumes versucht; er trägt dieselben Hauptschlüssel unter einem
// anderen Salz.
func OpenVeraCryptPIM(d disk.Device, off int64, pw []byte, hidden bool, pim int) (*Volume, error) {
	vlen := d.Size() - off
	// Kandidaten: Haupt- und (falls das Volume groß genug ist) Sicherungskopf.
	var cands []int64
	if hidden {
		cands = append(cands, off+vcHiddenHeaderOffset)
		if vlen >= 2*vcHiddenHeaderOffset {
			cands = append(cands, off+vlen-vcHiddenHeaderOffset) // versteckter Sicherungskopf
		}
	} else {
		cands = append(cands, off)
		if vlen >= 2*2*vcHiddenHeaderOffset {
			cands = append(cands, off+vlen-2*vcHiddenHeaderOffset) // primärer Sicherungskopf
		}
	}
	var buf []byte
	var prf vcPRF
	var err error = ErrNoVeraCrypt
	for _, hdrOff := range cands {
		buf, prf, err = vcParseHeader(d, hdrOff, pw, pim)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	magic := string(buf[0:4])
	hiddenSize := binary.BigEndian.Uint64(buf[28:36])
	volSize := binary.BigEndian.Uint64(buf[36:44])
	mkScope := binary.BigEndian.Uint64(buf[44:52]) // absoluter Byte-Offset des Datenbereichs
	sectorSize := binary.BigEndian.Uint32(buf[64:68])
	if sectorSize == 0 {
		sectorSize = 512
	}
	if volSize == 0 || mkScope == 0 {
		return nil, fmt.Errorf("VeraCrypt-Kopf unplausibel (Größe %d, Datenbeginn %d)", volSize, mkScope)
	}
	// AES-256-XTS: die ersten 64 Byte des Schlüsselmaterials (buf[192:448]).
	dc, err := crypt.NewXTS(buf[192 : 192+64])
	if err != nil {
		return nil, err
	}
	name := "VeraCrypt"
	if magic == "TRUE" {
		name = "TrueCrypt"
	}
	kind := "veracrypt"
	what := "normal"
	if hidden {
		what = "versteckt"
	}
	v := &Volume{
		src: d, off: off + int64(mkScope), size: int64(volSize), sectorSize: vcDataUnit,
		ivOffset: mkScope / vcDataUnit, c: dc, kind: kind, key: append([]byte(nil), buf[192:192+64]...),
		Info: fmt.Sprintf("%s (AES-256-XTS, %s, %s), Datenbeginn %d, Größe %s",
			name, prf.name, what, mkScope, siBytes(int64(volSize))),
	}
	_ = hiddenSize
	return v, nil
}

// VeraCryptKeyAreas liefert die zu vernichtenden Kopf-/Salzbereiche eines
// VeraCrypt-Volumes, das bei volStart beginnt und volLen Bytes umfasst. Mit dem
// primären Kopf (einschließlich des Bereichs für den versteckten Kopf) und den
// Sicherungsköpfen am Ende verschwinden alle Salze – ohne sie lässt sich aus
// keinem Kennwort mehr ein Schlüssel ableiten (Krypto-Löschung in Sekunden).
func VeraCryptKeyAreas(volStart, volLen int64) []KeyArea {
	const hdr = 2 * vcHiddenHeaderOffset // 131072: primärer + versteckter Kopfbereich
	a := []KeyArea{{volStart, hdr, "VeraCrypt-Kopf + Bereich des versteckten Kopfes (Salz)"}}
	if volLen >= 2*hdr {
		a = append(a, KeyArea{volStart + volLen - hdr, hdr, "VeraCrypt-Sicherungsköpfe am Ende"})
	}
	return a
}

// siBytes ist eine kleine Hilfsausgabe (kein Import von ui, um Zyklen zu meiden).
func siBytes(n int64) string {
	f := float64(n)
	u := []string{"B", "kB", "MB", "GB", "TB"}
	i := 0
	for f >= 1000 && i < len(u)-1 {
		f /= 1000
		i++
	}
	return fmt.Sprintf("%.1f %s", f, u[i])
}
