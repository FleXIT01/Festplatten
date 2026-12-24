package fde

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// VeraCrypt-/TrueCrypt-Container, lesend. Unterstützt werden alle Verfahren des aktuellen
// VeraCrypt: AES, Serpent, Twofish, Camellia, Kuznyechik und ihre Kaskaden (XTS), Schlüssel-
// ableitung über PBKDF2 mit HMAC-SHA-512, -SHA-256, -BLAKE2s-256, -Whirlpool, -Streebog oder
// über Argon2id, jeweils mit PIM; normale und versteckte Volumes, Sicherungsköpfe. Der Kopf
// ist vollständig verschlüsselt und trägt keine Signatur – ein Volume wird dadurch erkannt,
// dass sich der Kopf mit dem Passwort entschlüsseln lässt und Magie und Prüfsummen stimmen.
// Da Verfahren und Hash nicht im Kopf stehen, werden wie bei VeraCrypt alle Kombinationen
// probiert (die Hashfunktionen parallel).
//
// Format laut VeraCrypt Volume Format Specification: 64 Byte Salz (unverschlüsselt),
// danach 448 Byte verschlüsselter Kopf (XTS, Dateneinheit 0). Alle Kopffelder sind
// Big-Endian. Die Dateneinheiten des Datenbereichs sind immer 512 Byte groß; ihre
// Nummer (XTS-Tweak) ist die Byte-Position im Container geteilt durch 512 – der erste
// Sektor des Datenbereichs bei Byte 131072 hat also die Nummer 256, nicht 0. Belegt
// mit Containern, die mit dem echten VeraCrypt angelegt wurden (testdata/veracrypt),
// und mit VeraCrypts eigenen Selbsttest-Vektoren (veracrypt_ea_test.go).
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
	name  string
	key   string // Kurzname für --hash / FPT_VC_HASH
	new   func() hash.Hash
	argon bool // Argon2id statt PBKDF2
}

// vcPRFList: alle Schlüsselableitungen in VeraCrypts Reihenfolge.
var vcPRFList = []vcPRF{
	{"HMAC-SHA-512", "sha512", sha512.New, false},
	{"HMAC-SHA-256", "sha256", sha256.New, false},
	{"HMAC-BLAKE2s-256", "blake2s", crypt.NewBlake2s256, false},
	{"HMAC-Whirlpool", "whirlpool", crypt.NewWhirlpool, false},
	{"HMAC-Streebog", "streebog", crypt.NewStreebog512, false},
	{"Argon2id", "argon2", nil, true},
}

// vcIterations: PBKDF2-Durchläufe bzw. Argon2id-Zeit- und Speicherkosten (KiB) nach VeraCrypts
// get_pkcs5_iteration_count/get_argon2_params. boot: Systemverschlüsselung (Vorstart-Anmeldung) –
// dort nutzen SHA-256, BLAKE2s und Streebog 200 000 Runden bzw. PIM·2048 (SHA-512 und Whirlpool
// bleiben unverändert).
func vcIterations(p vcPRF, pim int, boot bool) (iter int, memKiB int) {
	if p.argon {
		if pim <= 0 {
			pim = 12
		}
		mib := 64 + (pim-1)*32
		if mib > 1024 {
			mib = 1024
		}
		if pim <= 31 {
			iter = 3 + (pim-1)/3
		} else {
			iter = 13 + (pim - 31)
		}
		return iter, mib * 1024
	}
	if boot && (p.key == "sha256" || p.key == "blake2s" || p.key == "streebog") {
		if pim > 0 {
			return pim * 2048, 0
		}
		return 200000, 0
	}
	if pim > 0 {
		return 15000 + pim*1000, 0
	}
	return 500000, 0
}

// VeraCryptOptions schränkt das Probieren ein: Hash (sha512, sha256, blake2s, whirlpool,
// streebog, argon2) und Cipher (VeraCrypt-Name, z. B. „AES-Twofish“); leer = alle.
type VeraCryptOptions struct {
	PIM    int
	Hash   string
	Cipher string
	// System: Kopf einer Systemverschlüsselung (Bootlaufwerk) – andere Rundenzahlen, kein Argon2id.
	System bool
}

// VeraCryptHashNames listet die Kurznamen der Schlüsselableitungen.
func VeraCryptHashNames() []string {
	var out []string
	for _, p := range vcPRFList {
		out = append(out, p.key)
	}
	return out
}

func (o VeraCryptOptions) prfs() ([]vcPRF, error) {
	if o.Hash == "" {
		if o.System { // VeraCrypt bietet Argon2id für die Systemverschlüsselung nicht an
			return vcPRFList[:len(vcPRFList)-1], nil
		}
		return vcPRFList, nil
	}
	h := strings.ToLower(strings.NewReplacer("-", "", "hmac", "", "argon2id", "argon2", "blake2s256", "blake2s").Replace(o.Hash))
	for _, p := range vcPRFList {
		if p.key == h {
			if p.argon && o.System {
				return nil, fmt.Errorf("Argon2id gibt es bei der VeraCrypt-Systemverschlüsselung nicht")
			}
			return []vcPRF{p}, nil
		}
	}
	return nil, fmt.Errorf("unbekannter VeraCrypt-Hash %q (möglich: %s)", o.Hash, strings.Join(VeraCryptHashNames(), ", "))
}

func (o VeraCryptOptions) eas() ([]vcEA, error) {
	if o.Cipher == "" {
		// Nach Schlüssellänge: Einzelchiffren brauchen nur die ersten 64 Byte der Ableitung.
		var out []vcEA
		for n := 1; n <= 3; n++ {
			for _, e := range vcEAs {
				if len(e.ciphers) == n {
					out = append(out, e)
				}
			}
		}
		return out, nil
	}
	if e, ok := vcEAByName(o.Cipher); ok {
		return []vcEA{e}, nil
	}
	return nil, fmt.Errorf("unbekanntes VeraCrypt-Verfahren %q (möglich: %s)", o.Cipher, strings.Join(VeraCryptCipherNames(false), ", "))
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

// vcCheckHeader prüft Magie und beide CRC-32 eines entschlüsselten Kopfes.
func vcCheckHeader(buf []byte) bool {
	magic := string(buf[0:4])
	if magic != "VERA" && magic != "TRUE" {
		return false
	}
	// CRC-32 der Kopffelder (entschlüsselte Bytes 64..251 ⇒ buf[0:188]) bei buf[188:192].
	if crc32.ChecksumIEEE(buf[0:188]) != binary.BigEndian.Uint32(buf[188:192]) {
		return false
	}
	// CRC-32 der Schlüssel (entschlüsselte Bytes 256..511 ⇒ buf[192:448]) bei buf[8:12].
	return crc32.ChecksumIEEE(buf[192:448]) == binary.BigEndian.Uint32(buf[8:12])
}

// vcTryPRF leitet mit einer Hashfunktion den Kopfschlüssel ab und probiert alle Verfahren.
func vcTryPRF(enc, salt, pw []byte, p vcPRF, pim int, boot bool, eas []vcEA, stop func() bool) ([]byte, vcEA, bool) {
	iter, mem := vcIterations(p, pim, boot)
	var key func(n int) []byte
	if p.argon {
		// Argon2id liefert immer 192 Byte (ARGON2_HEADER_KEYDATA_SIZE); die Länge geht in den Hash ein.
		k, err := crypt.Argon2(crypt.Argon2id, pw, salt, uint32(iter), uint32(mem), 1, 192)
		if err != nil {
			return nil, vcEA{}, false
		}
		key = func(n int) []byte { return k[:n] }
	} else {
		st := crypt.NewPBKDF2Stream(p.new, pw, salt, iter)
		st.Stop = stop
		key = st.Bytes
	}
	maxNeed := 0
	for _, ea := range eas {
		if 2*ea.keySize() > maxNeed {
			maxNeed = 2 * ea.keySize()
		}
	}
	for _, ea := range eas {
		n := 2 * ea.keySize()
		if n > 64 {
			n = maxNeed // ab den Kaskaden gleich alles (die Blöcke entstehen parallel)
		}
		k := key(n)
		if k != nil {
			k = k[:2*ea.keySize()]
		}
		if k == nil {
			return nil, vcEA{}, false
		}
		c, err := ea.fromKey(k)
		if err != nil {
			continue
		}
		buf := make([]byte, vcEncHeaderSize)
		copy(buf, enc)
		c.DecryptSector(buf, 0) // Dateneinheit 0, Blöcke 0..27
		if vcCheckHeader(buf) {
			return buf, ea, true
		}
	}
	return nil, vcEA{}, false
}

// vcParseHeader entschlüsselt den Kopf bei hdrOff und prüft Magie und CRC-32. Die
// PBKDF2-Varianten laufen parallel; Argon2id (viel Speicher) erst danach.
func vcParseHeader(d disk.Device, hdrOff int64, pw []byte, o VeraCryptOptions) ([]byte, vcPRF, vcEA, error) {
	prfs, err := o.prfs()
	if err != nil {
		return nil, vcPRF{}, vcEA{}, err
	}
	eas, err := o.eas()
	if err != nil {
		return nil, vcPRF{}, vcEA{}, err
	}
	h, err := disk.ReadSectors(d, hdrOff, vcSaltSize+vcEncHeaderSize) // Windows und macOS lesen Laufwerke nur in ganzen Sektoren
	if err != nil {
		return nil, vcPRF{}, vcEA{}, err
	}
	if len(h) < vcSaltSize+vcEncHeaderSize {
		return nil, vcPRF{}, vcEA{}, io.ErrUnexpectedEOF
	}
	salt, enc := h[:vcSaltSize:vcSaltSize], h[vcSaltSize:]
	type result struct {
		buf []byte
		p   vcPRF
		ea  vcEA
	}
	var found atomic.Bool
	var mu sync.Mutex
	var res *result
	run := func(list []vcPRF) {
		var wg sync.WaitGroup
		for _, p := range list {
			wg.Add(1)
			go func(p vcPRF) {
				defer wg.Done()
				if buf, ea, ok := vcTryPRF(enc, salt, pw, p, o.PIM, o.System, eas, found.Load); ok {
					mu.Lock()
					if res == nil {
						res = &result{buf, p, ea}
						found.Store(true)
					}
					mu.Unlock()
				}
			}(p)
		}
		wg.Wait()
	}
	var pb, ar []vcPRF
	for _, p := range prfs {
		if p.argon {
			ar = append(ar, p)
		} else {
			pb = append(pb, p)
		}
	}
	run(pb)
	if res == nil && len(ar) > 0 {
		run(ar)
	}
	if res == nil {
		return nil, vcPRF{}, vcEA{}, ErrNoVeraCrypt
	}
	return res.buf, res.p, res.ea, nil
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
	return OpenVeraCryptOpts(d, off, pw, hidden, VeraCryptOptions{PIM: pim})
}

// OpenVeraCryptOpts öffnet ein VeraCrypt-Volume; o schränkt Hash und Verfahren ein.
func OpenVeraCryptOpts(d disk.Device, off int64, pw []byte, hidden bool, o VeraCryptOptions) (*Volume, error) {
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
	var ea vcEA
	var err error = ErrNoVeraCrypt
	for _, hdrOff := range cands {
		buf, prf, ea, err = vcParseHeader(d, hdrOff, pw, o)
		if err == nil || err != ErrNoVeraCrypt {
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
	// Hauptschlüssel ab buf[192]: Datenschlüssel aller Chiffren, dann Tweak-Schlüssel.
	mk := buf[192 : 192+2*ea.keySize()]
	dc, err := ea.fromKey(mk)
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
		ivOffset: mkScope / vcDataUnit, c: dc, kind: kind, key: append([]byte(nil), mk...),
		Hash: prf.key, Hidden: hidden,
		Info: fmt.Sprintf("%s (%s-XTS, %s, %s), Datenbeginn %d, Größe %s",
			name, ea.Name(), prf.name, what, mkScope, siBytes(int64(volSize))),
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
