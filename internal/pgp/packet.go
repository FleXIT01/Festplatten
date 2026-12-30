// Package pgp prüft OpenPGP-Signaturen von Paketquellen und Paketen (RFC 4880/9580: v4-Schlüssel, v3- und v4-Signaturen
// mit RSA, ECDSA und Ed25519). Es kann nur prüfen. Unbekanntes wird abgelehnt, nie übergangen.
package pgp

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
)

var (
	// ErrFormat: keine lesbaren OpenPGP-Daten.
	ErrFormat = errors.New("keine gültigen OpenPGP-Daten")
	// ErrNoKey: Es gibt eine Signatur, aber keinen passenden Schlüssel.
	ErrNoKey = errors.New("Signatur von einem unbekannten Schlüssel")
	// ErrBad: Die Signatur passt nicht zu den Daten.
	ErrBad = errors.New("Signatur ungültig")
)

const (
	tagSignature = 2
	tagPublicKey = 6
	tagSubkey    = 14
	tagUserID    = 13
)

type packet struct {
	tag  int
	body []byte
}

// nextPacket trennt das erste Paket ab. Teillängen gibt es bei Schlüsseln und Signaturen nicht, sie gelten als Fehler.
func nextPacket(b []byte) (p packet, rest []byte, err error) {
	if len(b) < 2 || b[0]&0x80 == 0 {
		return p, nil, ErrFormat
	}
	var n uint32
	hdr := 0
	if b[0]&0x40 != 0 { // neues Format
		p.tag = int(b[0] & 0x3f)
		var l int
		if n, l, err = newLength(b[1:]); err != nil {
			return p, nil, err
		}
		hdr = 1 + l
	} else {
		p.tag = int(b[0]>>2) & 0xf
		l := 1 << (b[0] & 3)
		if l == 8 || len(b) < 1+l {
			return p, nil, ErrFormat
		}
		for _, c := range b[1 : 1+l] {
			n = n<<8 | uint32(c)
		}
		hdr = 1 + l
	}
	b = b[hdr:]
	if uint64(n) > uint64(len(b)) {
		return p, nil, ErrFormat
	}
	p.body = b[:n]
	return p, b[n:], nil
}

// newLength liest eine Länge im neuen Format (auch für Unterpakete).
func newLength(b []byte) (n uint32, used int, err error) {
	switch {
	case len(b) >= 1 && b[0] < 192:
		return uint32(b[0]), 1, nil
	case len(b) >= 2 && b[0] >= 192 && b[0] < 224:
		return (uint32(b[0])-192)<<8 + uint32(b[1]) + 192, 2, nil
	case len(b) >= 5 && b[0] == 255:
		return binary.BigEndian.Uint32(b[1:]), 5, nil
	}
	return 0, 0, ErrFormat
}

func packets(b []byte) ([]packet, error) {
	var out []packet
	for len(b) > 0 {
		p, rest, err := nextPacket(b)
		if err != nil {
			return out, err
		}
		out, b = append(out, p), rest
	}
	return out, nil
}

// readMPI liest eine Zahl beliebiger Länge.
func readMPI(b []byte) (v, rest []byte, err error) {
	if len(b) < 2 {
		return nil, nil, ErrFormat
	}
	n := (int(binary.BigEndian.Uint16(b)) + 7) / 8
	if len(b) < 2+n {
		return nil, nil, ErrFormat
	}
	return b[2 : 2+n], b[2+n:], nil
}

// dearmor liefert die Binärdaten; Text mit „-----BEGIN PGP“ wird entpackt (auch mehrere Blöcke hintereinander).
func dearmor(b []byte) ([]byte, error) {
	if len(b) > 0 && b[0]&0x80 != 0 {
		return b, nil
	}
	var out, body []byte
	state := 0 // 0 außerhalb, 1 Kopfzeilen, 2 Daten
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "-----BEGIN PGP "):
			if state != 0 {
				return nil, ErrFormat
			}
			state, body = 1, nil
		case strings.HasPrefix(l, "-----END PGP "):
			if state != 2 {
				return nil, ErrFormat
			}
			raw, err := base64.StdEncoding.DecodeString(string(body))
			if err != nil {
				return nil, ErrFormat
			}
			out, state = append(out, raw...), 0
		case state == 1 && l == "":
			state = 2
		case state == 2 && l != "" && !strings.HasPrefix(l, "="): // „=“: Prüfsumme CRC24, die Signatur prüft mehr
			body = append(body, l...)
		}
	}
	if state != 0 || len(out) == 0 {
		return nil, ErrFormat
	}
	return out, nil
}

// splitClear zerlegt eine Klartext-Signatur: der signierte Text (so, wie er signiert wurde, und lesbar) und die Signatur.
// Text vor oder nach dem signierten Teil ist ein Fehler, damit niemand Ungeprüftes für geprüft hält.
func splitClear(b []byte) (signed, text, sig []byte, err error) {
	const begin, sigBegin = "-----BEGIN PGP SIGNED MESSAGE-----", "-----BEGIN PGP SIGNATURE-----"
	lines := bytes.Split(b, []byte("\n"))
	trim := func(l []byte) []byte { return bytes.TrimRight(l, " \t\r") }
	if len(lines) == 0 || string(trim(lines[0])) != begin {
		return nil, nil, nil, ErrFormat
	}
	i := 1
	for ; i < len(lines) && len(trim(lines[i])) > 0; i++ {
		if !bytes.HasPrefix(lines[i], []byte("Hash: ")) {
			return nil, nil, nil, ErrFormat
		}
	}
	var s, t bytes.Buffer
	for i++; i < len(lines); i++ {
		l := trim(lines[i])
		if string(l) == sigBegin {
			break
		}
		if bytes.HasPrefix(l, []byte("- ")) {
			l = l[2:]
		} else if bytes.HasPrefix(l, []byte("-")) {
			return nil, nil, nil, ErrFormat
		}
		if s.Len() > 0 || t.Len() > 0 {
			s.WriteString("\r\n")
		}
		s.Write(l)
		t.Write(l)
		t.WriteByte('\n')
	}
	if i >= len(lines) {
		return nil, nil, nil, ErrFormat
	}
	tail := bytes.Join(lines[i:], []byte("\n"))
	const sigEnd = "-----END PGP SIGNATURE-----"
	e := bytes.Index(tail, []byte(sigEnd))
	if e < 0 || len(bytes.TrimSpace(tail[e+len(sigEnd):])) != 0 {
		return nil, nil, nil, ErrFormat
	}
	sig, err = dearmor(tail)
	return s.Bytes(), t.Bytes(), sig, err
}
