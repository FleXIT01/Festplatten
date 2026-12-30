package fde

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"sort"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

// ErrWrongKey: Passwort/Schlüssel passt zu keinem Schlüsselplatz.
var ErrWrongKey = errors.New("falsches Passwort bzw. Schlüssel – kein Schlüsselplatz passt")

// IsLUKS prüft die Signatur.
func IsLUKS(d disk.Device, off int64) bool {
	b, err := disk.ReadSectors(d, off, 512)
	return err == nil && bytes.HasPrefix(b, []byte("LUKS\xba\xbe"))
}

func cstr(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return strings.TrimSpace(string(b))
}

// afMerge kehrt den Anti-Forensik-Splitter von LUKS um.
func afMerge(src []byte, keyLen, stripes int, hf func() hash.Hash) []byte {
	d := make([]byte, keyLen)
	for i := 0; i < stripes-1; i++ {
		subtle.XORBytes(d, d, src[i*keyLen:(i+1)*keyLen])
		d = diffuse(d, hf)
	}
	out := make([]byte, keyLen)
	subtle.XORBytes(out, d, src[(stripes-1)*keyLen:stripes*keyLen])
	return out
}

func diffuse(b []byte, hf func() hash.Hash) []byte {
	h := hf()
	ds := h.Size()
	out := make([]byte, len(b))
	iv := make([]byte, 4)
	for i := 0; i*ds < len(b); i++ {
		end := (i + 1) * ds
		if end > len(b) {
			end = len(b)
		}
		h.Reset()
		binary.BigEndian.PutUint32(iv, uint32(i))
		h.Write(iv)
		h.Write(b[i*ds : end])
		copy(out[i*ds:end], h.Sum(nil))
	}
	return out
}

// decryptArea liest und entschlüsselt einen Schlüsselbereich (512-Byte-Sektoren ab 0).
func decryptArea(d disk.Device, off int64, n int, enc string, key []byte) ([]byte, error) {
	ci, mo := splitCipher(enc)
	c, err := crypt.NewDMCrypt(ci, mo, key)
	if err != nil {
		return nil, err
	}
	sz := (n + 511) / 512 * 512
	b, err := disk.ReadSectors(d, off, sz)
	if err != nil {
		return nil, err
	}
	buf := append([]byte(nil), b...)
	for s := 0; s < sz/512; s++ {
		c.DecryptSector(buf[s*512:(s+1)*512], uint64(s))
	}
	return buf[:n], nil
}

func splitCipher(enc string) (string, string) {
	i := strings.Index(enc, "-")
	if i < 0 {
		return enc, "ecb"
	}
	return enc[:i], enc[i+1:]
}

// OpenLUKS entschlüsselt LUKS1/LUKS2 ab Offset off mit Passwort oder Schlüsseldatei-Inhalt.
func OpenLUKS(d disk.Device, off int64, password []byte) (*Volume, error) {
	h, err := disk.ReadSectors(d, off, 4096)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(h, []byte("LUKS\xba\xbe")) {
		return nil, fmt.Errorf("kein LUKS-Header")
	}
	switch binary.BigEndian.Uint16(h[6:]) {
	case 1:
		return openLUKS1(d, off, h, password)
	case 2:
		return openLUKS2(d, off, h, password)
	}
	return nil, fmt.Errorf("LUKS-Version %d nicht unterstützt", binary.BigEndian.Uint16(h[6:]))
}

func openLUKS1(d disk.Device, off int64, h []byte, pw []byte) (*Volume, error) {
	ci, mode, hashName := cstr(h[8:40]), cstr(h[40:72]), cstr(h[72:104])
	payload := int64(binary.BigEndian.Uint32(h[104:])) * 512
	keyBytes := num.Len(binary.BigEndian.Uint32(h[108:]))
	digest := h[112:132]
	dSalt := h[132:164]
	dIter := num.Len(binary.BigEndian.Uint32(h[164:]))
	hf, err := crypt.HashByName(hashName)
	if err != nil {
		return nil, err
	}
	if keyBytes <= 0 || keyBytes > 128 {
		return nil, fmt.Errorf("unplausible Schlüssellänge")
	}
	// Wie bei den Schlüsselplätzen begrenzen: ein beschädigter Kopf mit 4 Milliarden Runden
	// würde sonst stundenlang rechnen (auf 32 Bit wird der Wert zudem negativ).
	if dIter <= 0 || dIter > 200000000 {
		return nil, fmt.Errorf("unplausible Rundenzahl im LUKS-Kopf")
	}
	for slot := 0; slot < 8; slot++ {
		s := h[208+48*slot:]
		if binary.BigEndian.Uint32(s) != 0x00AC71F3 {
			continue
		}
		iter := num.Len(binary.BigEndian.Uint32(s[4:]))
		salt := s[8:40]
		kmOff := int64(binary.BigEndian.Uint32(s[40:])) * 512
		stripes := num.Len(binary.BigEndian.Uint32(s[44:]))
		if stripes <= 0 || stripes > 100000 || iter <= 0 || iter > 200000000 {
			continue
		}
		dk := crypt.PBKDF2(hf, pw, salt, iter, keyBytes)
		km, err := decryptArea(d, off+kmOff, keyBytes*stripes, ci+"-"+mode, dk)
		if err != nil {
			return nil, err
		}
		mk := afMerge(km, keyBytes, stripes, hf)
		if subtle.ConstantTimeCompare(crypt.PBKDF2(hf, mk, dSalt, dIter, 20), digest) == 1 {
			c, err := crypt.NewDMCrypt(ci, mode, mk)
			if err != nil {
				return nil, err
			}
			v := &Volume{key: mk, slot: slot, src: d, off: off + payload, size: d.Size() - off - payload, sectorSize: 512, c: c, kind: "LUKS1", dm: ci + "-" + mode,
				Info: fmt.Sprintf("LUKS1, %s-%s, %d-Bit, Schlüsselplatz %d", ci, mode, keyBytes*8, slot)}
			return v, nil
		}
	}
	return nil, ErrWrongKey
}

type luks2JSON struct {
	Keyslots map[string]struct {
		Type    string `json:"type"`
		KeySize int    `json:"key_size"`
		AF      struct {
			Type    string `json:"type"`
			Stripes int    `json:"stripes"`
			Hash    string `json:"hash"`
		} `json:"af"`
		Area struct {
			Type       string `json:"type"`
			Offset     string `json:"offset"`
			Size       string `json:"size"`
			Encryption string `json:"encryption"`
			KeySize    int    `json:"key_size"`
		} `json:"area"`
		KDF struct {
			Type       string `json:"type"`
			Hash       string `json:"hash"`
			Iterations int    `json:"iterations"`
			Time       uint32 `json:"time"`
			Memory     uint32 `json:"memory"`
			CPUs       uint32 `json:"cpus"`
			Salt       string `json:"salt"`
		} `json:"kdf"`
	} `json:"keyslots"`
	Segments map[string]struct {
		Type       string `json:"type"`
		Offset     string `json:"offset"`
		Size       string `json:"size"`
		IVTweak    string `json:"iv_tweak"`
		Encryption string `json:"encryption"`
		SectorSize int64  `json:"sector_size"`
		Integrity  any    `json:"integrity"`
	} `json:"segments"`
	Digests map[string]struct {
		Type       string   `json:"type"`
		Keyslots   []string `json:"keyslots"`
		Segments   []string `json:"segments"`
		Hash       string   `json:"hash"`
		Iterations int      `json:"iterations"`
		Salt       string   `json:"salt"`
		Digest     string   `json:"digest"`
	} `json:"digests"`
}

// luks2Meta liefert die Metadaten: aus der gültigen Kopie mit dem neueren Stand. Stimmt bei keiner die Prüfsumme,
// gilt die erste, die sich überhaupt lesen lässt.
func luks2Meta(d disk.Device, off, hdrSize int64) (*luks2JSON, error) {
	var j luks2JSON
	if h, err := readLUKS2(d, off); err == nil {
		if js, err := json.Marshal(h.meta); err == nil && json.Unmarshal(js, &j) == nil {
			return &j, nil
		}
	}
	var first error
	for i := int64(0); i < 2; i++ {
		raw, err := disk.ReadSectors(d, off+i*hdrSize+4096, int(hdrSize-4096))
		if err == nil {
			if n := bytes.IndexByte(raw, 0); n >= 0 {
				raw = raw[:n]
			}
			j = luks2JSON{}
			if err = json.Unmarshal(raw, &j); err == nil {
				return &j, nil
			}
		}
		if first == nil {
			first = err
		}
	}
	return nil, fmt.Errorf("LUKS2-Metadaten beschädigt: %v", first)
}

func openLUKS2(d disk.Device, off int64, h []byte, pw []byte) (*Volume, error) {
	hdrSize := int64(binary.BigEndian.Uint64(h[8:]))
	if hdrSize < 16384 || hdrSize > 4<<20 {
		return nil, fmt.Errorf("unplausible LUKS2-Headergröße")
	}
	j, err := luks2Meta(d, off, hdrSize)
	if err != nil {
		return nil, err
	}
	if len(j.Segments) > 1 { // halb verschlüsselt, halb nicht: Jede Lesart wäre zum Teil Zufall
		return nil, fmt.Errorf("dieses LUKS-Laufwerk wird gerade von cryptsetup umgebaut und ist damit noch nicht fertig. Zuerst fertig machen: sudo cryptsetup reencrypt --resume-only %s", d.Path())
	}
	for _, seg := range j.Segments {
		if seg.Integrity != nil {
			return nil, fmt.Errorf("LUKS2 mit Integritätsprüfung (dm-integrity) kann fpt nicht lesen – mit cryptsetup öffnen")
		}
	}
	ids := make([]string, 0, len(j.Keyslots))
	for k := range j.Keyslots {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, id := range ids {
		ks := j.Keyslots[id]
		if ks.Type != "luks2" {
			continue
		}
		salt, err := base64.StdEncoding.DecodeString(ks.KDF.Salt)
		if err != nil {
			continue
		}
		akey := ks.Area.KeySize
		var dk []byte
		switch ks.KDF.Type {
		case "pbkdf2":
			if ks.KDF.Iterations <= 0 || ks.KDF.Iterations > 200000000 {
				continue
			}
			hf, err := crypt.HashByName(ks.KDF.Hash)
			if err != nil {
				return nil, err
			}
			dk = crypt.PBKDF2(hf, pw, salt, ks.KDF.Iterations, akey)
		case "argon2i", "argon2id":
			if ks.KDF.Time > 1000 {
				continue
			}
			typ := crypt.Argon2i
			if ks.KDF.Type == "argon2id" {
				typ = crypt.Argon2id
			}
			dk, err = crypt.Argon2(typ, pw, salt, ks.KDF.Time, ks.KDF.Memory, ks.KDF.CPUs, akey)
			if err != nil {
				return nil, err
			}
		default:
			continue
		}
		aoff, _ := strconv.ParseInt(ks.Area.Offset, 10, 64)
		hf, err := crypt.HashByName(ks.AF.Hash)
		if err != nil {
			return nil, err
		}
		stripes := ks.AF.Stripes
		if stripes <= 0 || stripes > 100000 || ks.KeySize <= 0 || ks.KeySize > 128 {
			continue
		}
		km, err := decryptArea(d, off+aoff, ks.KeySize*stripes, ks.Area.Encryption, dk)
		if err != nil {
			return nil, err
		}
		mk := afMerge(km, ks.KeySize, stripes, hf)
		// Volume-Key über den zugehörigen Digest prüfen
		for _, dg := range j.Digests {
			if dg.Type != "pbkdf2" || !contains(dg.Keyslots, id) {
				continue
			}
			ds, _ := base64.StdEncoding.DecodeString(dg.Salt)
			want, _ := base64.StdEncoding.DecodeString(dg.Digest)
			dhf, err := crypt.HashByName(dg.Hash)
			if err != nil {
				return nil, err
			}
			if subtle.ConstantTimeCompare(crypt.PBKDF2(dhf, mk, ds, dg.Iterations, len(want)), want) != 1 {
				continue
			}
			for _, sid := range dg.Segments {
				seg, ok := j.Segments[sid]
				if !ok || seg.Type != "crypt" {
					continue
				}
				soff, _ := strconv.ParseInt(seg.Offset, 10, 64)
				size := d.Size() - off - soff
				if seg.Size != "dynamic" {
					if v, err := strconv.ParseInt(seg.Size, 10, 64); err == nil {
						size = v
					}
				}
				ss := seg.SectorSize
				if ss == 0 {
					ss = 512
				}
				tweak, _ := strconv.ParseUint(seg.IVTweak, 10, 64)
				ci, mo := splitCipher(seg.Encryption)
				c, err := crypt.NewDMCrypt(ci, mo, mk)
				if err != nil {
					return nil, err
				}
				slot, _ := strconv.Atoi(id)
				return &Volume{key: mk, slot: slot, src: d, off: off + soff, size: size / ss * ss, sectorSize: ss, ivOffset: tweak, ivStep: luksIVStep(d, off+soff, ss, tweak, c, cstr(h[24:72])), c: c, kind: "LUKS2", dm: seg.Encryption,
					Info: fmt.Sprintf("LUKS2, %s, %d-Bit, Sektor %d B, Schlüsselplatz %s (%s)", seg.Encryption, len(mk)*8, ss, id, ks.KDF.Type)}, nil
			}
		}
	}
	return nil, ErrWrongKey
}

// luksIVStep: LUKS2 zählt die Sektornummer für den IV immer in 512-Byte-Schritten, auch wenn in größeren Sektoren
// verschlüsselt wird (dm-crypt ohne iv_large_sectors). fpt bis 2.12.0 hat beim Verschlüsseln von 4K-Laufwerken
// falsch gezählt; solche Laufwerke (Name „fpt“) bleiben lesbar: Die Sicherungskopie des Startsektors (exFAT: Sektor 12,
// FAT32: 6) stimmt dann nur mit der alten Zählung mit dem Startsektor überein.
func luksIVStep(d disk.Device, off, ss int64, tweak uint64, c crypt.SectorCipher, label string) uint64 {
	step := uint64(ss / 512)
	if step <= 1 || label != "fpt" {
		return step
	}
	first, err := disk.ReadSectors(d, off, int(ss))
	if err != nil {
		return step
	}
	first = append([]byte(nil), first...)
	c.DecryptSector(first, tweak)
	if len(bytes.Trim(first, "\x00")) == 0 {
		return step
	}
	for _, n := range []int64{6, 12} {
		b, err := disk.ReadSectors(d, off+n*ss, int(ss))
		if err != nil {
			continue
		}
		b = append([]byte(nil), b...)
		c.DecryptSector(b, tweak+uint64(n))
		if bytes.Equal(b[:11], first[:11]) {
			return 1
		}
	}
	return step
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func volumeKeyHex(v *Volume) string { return fmt.Sprintf("%x", v.key) }

// DMTable beschreibt den geöffneten LUKS-Bereich so, wie ihn dmsetup unter Linux braucht. dev ist das Gerät, das ab dem
// LUKS-Kopf beginnt. Der Text enthält den Schlüssel.
func (v *Volume) DMTable(dev string) (string, error) {
	if v.dm == "" || v.off%512 != 0 {
		return "", fmt.Errorf("%s lässt sich so nicht öffnen", v.kind)
	}
	t := fmt.Sprintf("0 %d crypt %s %x %d %s %d", v.size/512, v.dm, v.key, v.ivOffset, dev, v.off/512)
	if v.sectorSize != 512 {
		opts := []string{fmt.Sprintf("sector_size:%d", v.sectorSize)}
		if v.ivStep < 2 { // zählt hier nicht in 512ern
			opts = append(opts, "iv_large_sectors")
		}
		t += fmt.Sprintf(" %d %s", len(opts), strings.Join(opts, " "))
	}
	return t + "\n", nil
}
