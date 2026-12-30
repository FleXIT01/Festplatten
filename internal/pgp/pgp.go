package pgp

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha1"
	_ "crypto/sha256" // Hashverfahren für crypto.Hash
	_ "crypto/sha512"
	"encoding/binary"
	"fmt"
	"hash"
	"io"
	"math/big"
	"time"
)

// Key ist ein öffentlicher Schlüssel, der Daten signieren darf (Haupt- oder bestätigter Unterschlüssel).
type Key struct {
	Fingerprint string // groß, hexadezimal
	Primary     string // Fingerabdruck des Hauptschlüssels
	UserID      string
	Created     time.Time

	id   uint64
	algo byte
	pub  crypto.PublicKey
	raw  []byte // Paketinhalt, geht in die Prüfung von Bestätigungen ein
}

// Keyring sind die Schlüssel, denen vertraut wird.
type Keyring []*Key

// signature ist eine zerlegte Signatur.
type signature struct {
	version, typ, algo byte
	hash               crypto.Hash
	left               [2]byte
	hashed             []byte // geht samt Schlusszeile in die Prüfsumme ein
	created            time.Time
	expires            uint32 // Sekunden ab created, 0 = nie
	keyID              uint64
	fingerprint        string
	flags              byte
	hasFlags           bool
	mpi                [][]byte
	native             []byte // Ed25519 im neuen Format
}

var hashes = map[byte]crypto.Hash{2: crypto.SHA1, 8: crypto.SHA256, 9: crypto.SHA384, 10: crypto.SHA512, 11: crypto.SHA224}

// ReadKeyring liest öffentliche Schlüssel, binär oder als Text. Unterschlüssel zählen nur, wenn der Hauptschlüssel sie zum
// Signieren bestätigt hat, zurückgezogene Schlüssel gar nicht. Unbekannte Schlüsselarten werden ausgelassen.
func ReadKeyring(data []byte) (Keyring, error) {
	raw, err := dearmor(data)
	if err != nil {
		return nil, err
	}
	ps, err := packets(raw)
	if err != nil {
		return nil, err
	}
	var out Keyring
	for i := 0; i < len(ps); {
		if ps[i].tag != tagPublicKey {
			i++
			continue
		}
		end := i + 1
		for end < len(ps) && ps[end].tag != tagPublicKey {
			end++
		}
		out = append(out, readEntity(ps[i:end])...)
		i = end
	}
	if len(out) == 0 {
		return nil, ErrFormat
	}
	return out, nil
}

// readEntity wertet einen Hauptschlüssel mit allem aus, was dazugehört.
func readEntity(ps []packet) Keyring {
	prim, err := parseKey(ps[0].body)
	if err != nil {
		return nil
	}
	prim.Primary = prim.Fingerprint
	out := Keyring{prim}
	var sub *Key
	bound, revoked := false, false
	flush := func() {
		if sub != nil && bound && !revoked {
			sub.Primary, sub.UserID = prim.Fingerprint, prim.UserID
			out = append(out, sub)
		}
		sub, bound, revoked = nil, false, false
	}
	for _, p := range ps[1:] {
		switch p.tag {
		case tagUserID:
			if prim.UserID == "" {
				prim.UserID = string(p.body)
			}
		case tagSubkey:
			flush()
			sub, _ = parseKey(p.body)
		case tagSignature:
			s, err := parseSignature(p.body)
			if err != nil {
				continue
			}
			switch s.typ {
			case 0x20: // Hauptschlüssel zurückgezogen
				if prim.verifyKeySig(s, nil) == nil {
					return nil
				}
			case 0x18:
				if sub != nil && s.hasFlags && s.flags&2 != 0 && prim.verifyKeySig(s, sub) == nil {
					bound = true
				}
			case 0x28:
				if sub != nil && prim.verifyKeySig(s, sub) == nil {
					revoked = true
				}
			}
		}
	}
	flush()
	return out
}

func parseKey(b []byte) (*Key, error) {
	if len(b) < 6 || b[0] != 4 || len(b) > 0xffff {
		return nil, ErrFormat
	}
	k := &Key{Created: time.Unix(int64(binary.BigEndian.Uint32(b[1:])), 0).UTC(), algo: b[5], raw: b}
	h := sha1.New()
	h.Write([]byte{0x99, byte(len(b) >> 8), byte(len(b))})
	h.Write(b)
	fp := h.Sum(nil)
	k.Fingerprint, k.id = fmt.Sprintf("%X", fp), binary.BigEndian.Uint64(fp[12:])
	var err error
	k.pub, err = parsePublic(k.algo, b[6:])
	return k, err
}

func parsePublic(algo byte, b []byte) (crypto.PublicKey, error) {
	switch algo {
	case 1, 3: // RSA
		n, rest, err := readMPI(b)
		if err != nil {
			return nil, err
		}
		e, _, err := readMPI(rest)
		if err != nil || len(e) == 0 || len(e) > 3 || len(n) < 128 || len(n) > 2048 {
			return nil, ErrFormat
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, nil
	case 19, 22: // ECDSA, EdDSA mit Kurvenkennung
		if len(b) < 1 || len(b) < 1+int(b[0]) {
			return nil, ErrFormat
		}
		oid := string(b[1 : 1+int(b[0])])
		pt, _, err := readMPI(b[1+int(b[0]):])
		if err != nil {
			return nil, err
		}
		if algo == 22 {
			if oid != "\x2b\x06\x01\x04\x01\xda\x47\x0f\x01" || len(pt) != 33 || pt[0] != 0x40 {
				return nil, ErrFormat
			}
			return ed25519.PublicKey(pt[1:]), nil
		}
		curve := map[string]elliptic.Curve{"\x2a\x86\x48\xce\x3d\x03\x01\x07": elliptic.P256(), "\x2b\x81\x04\x00\x22": elliptic.P384(),
			"\x2b\x81\x04\x00\x23": elliptic.P521()}[oid]
		if curve == nil {
			return nil, ErrFormat
		}
		x, y := elliptic.Unmarshal(curve, pt) // prüft auch, ob der Punkt auf der Kurve liegt
		if x == nil {
			return nil, ErrFormat
		}
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
	case 27: // Ed25519 im neuen Format
		if len(b) != 32 {
			return nil, ErrFormat
		}
		return ed25519.PublicKey(b), nil
	}
	return nil, fmt.Errorf("Schlüsselart %d wird nicht unterstützt", algo)
}

func parseSignature(b []byte) (*signature, error) {
	if len(b) < 1 {
		return nil, ErrFormat
	}
	switch b[0] {
	case 3: // noch in älteren RPM-Paketen
		if len(b) < 19 || b[1] != 5 {
			return nil, ErrFormat
		}
		s := &signature{version: 3, typ: b[2], hashed: b[2:7], created: time.Unix(int64(binary.BigEndian.Uint32(b[3:])), 0).UTC(),
			keyID: binary.BigEndian.Uint64(b[7:]), algo: b[15], hash: hashes[b[16]], left: [2]byte{b[17], b[18]}}
		return s, s.values(b[19:])
	case 4:
		if len(b) < 6 {
			return nil, ErrFormat
		}
		s := &signature{version: 4, typ: b[1], algo: b[2], hash: hashes[b[3]]}
		n := int(binary.BigEndian.Uint16(b[4:]))
		if len(b) < 6+n+2 {
			return nil, ErrFormat
		}
		s.hashed = b[:6+n]
		if err := s.subpackets(b[6:6+n], true); err != nil {
			return nil, err
		}
		rest := b[6+n:]
		u := int(binary.BigEndian.Uint16(rest))
		if len(rest) < 2+u+2 {
			return nil, ErrFormat
		}
		if err := s.subpackets(rest[2:2+u], false); err != nil {
			return nil, err
		}
		rest = rest[2+u:]
		s.left = [2]byte{rest[0], rest[1]}
		return s, s.values(rest[2:])
	}
	return nil, fmt.Errorf("Signaturversion %d wird nicht unterstützt", b[0])
}

// subpackets: Aus dem ungeschützten Teil zählt nur, welcher Schlüssel es war – das ist nur ein Hinweis zum Suchen.
func (s *signature) subpackets(b []byte, protected bool) error {
	for len(b) > 0 {
		n, used, err := newLength(b)
		if err != nil {
			return err
		}
		b = b[used:]
		if n == 0 || uint64(n) > uint64(len(b)) {
			return ErrFormat
		}
		typ, body := b[0], b[1:n]
		b = b[n:]
		critical := typ&0x80 != 0
		switch typ &= 0x7f; {
		case typ == 16 && len(body) == 8:
			s.keyID = binary.BigEndian.Uint64(body)
		case typ == 33 && len(body) == 21 && body[0] == 4:
			s.fingerprint = fmt.Sprintf("%X", body[1:])
		case !protected:
		case typ == 2 && len(body) == 4:
			s.created = time.Unix(int64(binary.BigEndian.Uint32(body)), 0).UTC()
		case typ == 3 && len(body) == 4:
			s.expires = binary.BigEndian.Uint32(body)
		case typ == 27 && len(body) >= 1:
			s.flags, s.hasFlags = body[0], true
		case critical && typ != 9 && typ != 11 && typ != 21 && typ != 22 && typ != 23 && typ != 25 && typ != 30 && typ != 32:
			return fmt.Errorf("Signatur mit unbekannter Bedingung (%d)", typ)
		}
	}
	return nil
}

func (s *signature) values(b []byte) error {
	if s.algo == 27 {
		if len(b) != 64 {
			return ErrFormat
		}
		s.native = b
		return nil
	}
	for len(b) > 0 {
		v, rest, err := readMPI(b)
		if err != nil {
			return err
		}
		s.mpi, b = append(s.mpi, v), rest
	}
	return nil
}

// finish hängt an, was außer den Daten mitsigniert ist, und liefert die Prüfsumme.
func (s *signature) finish(h hash.Hash) []byte {
	h.Write(s.hashed)
	if s.version == 4 {
		var t [6]byte
		t[0], t[1] = 4, 0xff
		binary.BigEndian.PutUint32(t[2:], uint32(len(s.hashed)))
		h.Write(t[:])
	}
	return h.Sum(nil)
}

// verifyKeySig prüft eine Signatur des Hauptschlüssels k über sich selbst und, falls angegeben, einen Unterschlüssel.
func (k *Key) verifyKeySig(s *signature, sub *Key) error {
	if s.hash == 0 {
		return ErrBad
	}
	h := s.hash.New()
	for _, x := range []*Key{k, sub} {
		if x != nil {
			h.Write([]byte{0x99, byte(len(x.raw) >> 8), byte(len(x.raw))})
			h.Write(x.raw)
		}
	}
	return k.check(s, s.finish(h))
}

func pad(b []byte, n int) []byte {
	if len(b) >= n {
		return b
	}
	return append(make([]byte, n-len(b)), b...)
}

func (k *Key) check(s *signature, sum []byte) error {
	if s.left != [2]byte{sum[0], sum[1]} {
		return ErrBad
	}
	ok := false
	switch pub := k.pub.(type) {
	case *rsa.PublicKey:
		if (s.algo == 1 || s.algo == 3) && len(s.mpi) == 1 {
			ok = rsa.VerifyPKCS1v15(pub, s.hash, sum, pad(s.mpi[0], pub.Size())) == nil
		}
	case *ecdsa.PublicKey:
		if s.algo == 19 && len(s.mpi) == 2 {
			ok = ecdsa.Verify(pub, sum, new(big.Int).SetBytes(s.mpi[0]), new(big.Int).SetBytes(s.mpi[1]))
		}
	case ed25519.PublicKey:
		if s.algo == 27 && k.algo == 27 {
			ok = ed25519.Verify(pub, sum, s.native)
		} else if s.algo == 22 && k.algo == 22 && len(s.mpi) == 2 && len(s.mpi[0]) <= 32 && len(s.mpi[1]) <= 32 {
			ok = ed25519.Verify(pub, sum, append(append([]byte{}, pad(s.mpi[0], 32)...), pad(s.mpi[1], 32)...))
		}
	}
	if !ok {
		return ErrBad
	}
	return nil
}

// Result nennt den Schlüssel und den Zeitpunkt einer gültigen Signatur.
type Result struct {
	Key     *Key
	Created time.Time
}

// Verify prüft eine abgesetzte Signatur (binär oder Text) über data. Es reicht eine gültige Signatur eines Schlüssels aus
// dem Schlüsselbund. SHA-1 zählt dabei nicht, es lässt sich fälschen.
func (ring Keyring) Verify(data io.Reader, sig []byte) (*Result, error) {
	raw, err := dearmor(sig)
	if err != nil {
		return nil, err
	}
	return ring.verify(data, raw, 0)
}

// VerifyClear prüft eine Datei mit eingebetteter Signatur (InRelease) und liefert nur den geprüften Text.
func (ring Keyring) VerifyClear(file []byte) ([]byte, *Result, error) {
	signed, text, sig, err := splitClear(file)
	if err != nil {
		return nil, nil, err
	}
	res, err := ring.verify(&sliceReader{signed}, sig, 1)
	if err != nil {
		return nil, nil, err
	}
	return text, res, nil
}

type sliceReader struct{ b []byte }

func (r *sliceReader) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.b)
	r.b = r.b[n:]
	return n, nil
}

func (ring Keyring) verify(data io.Reader, raw []byte, typ byte) (*Result, error) {
	ps, err := packets(raw)
	if err != nil {
		return nil, err
	}
	type try struct {
		s *signature
		k *Key
		h hash.Hash
	}
	var tries []try
	fail := ErrFormat
	for _, p := range ps {
		if p.tag != tagSignature || len(tries) >= 16 {
			continue
		}
		s, err := parseSignature(p.body)
		if err != nil {
			fail = err
			continue
		}
		if s.typ != typ {
			continue
		}
		if s.hash == 0 || s.hash == crypto.SHA1 {
			fail = errWeakHash
			continue
		}
		k := ring.find(s)
		if k == nil {
			fail = fmt.Errorf("%w (%016X)", ErrNoKey, s.keyID)
			continue
		}
		tries = append(tries, try{s, k, s.hash.New()})
	}
	if len(tries) == 0 {
		return nil, fail
	}
	ws := make([]io.Writer, len(tries))
	for i := range tries {
		ws[i] = tries[i].h
	}
	if _, err := io.Copy(io.MultiWriter(ws...), data); err != nil {
		return nil, err
	}
	for _, t := range tries {
		if t.k.check(t.s, t.s.finish(t.h)) != nil {
			continue
		}
		if t.s.expires != 0 && time.Now().After(t.s.created.Add(time.Duration(t.s.expires)*time.Second)) {
			return nil, fmt.Errorf("Signatur abgelaufen (%s)", t.s.created.Format("2006-01-02"))
		}
		return &Result{Key: t.k, Created: t.s.created}, nil
	}
	return nil, ErrBad
}

var errWeakHash = fmt.Errorf("Signatur mit veraltetem oder unbekanntem Hashverfahren")

func (ring Keyring) find(s *signature) *Key {
	for _, k := range ring {
		if s.fingerprint != "" && k.Fingerprint == s.fingerprint || s.fingerprint == "" && s.keyID != 0 && k.id == s.keyID {
			return k
		}
	}
	return nil
}
