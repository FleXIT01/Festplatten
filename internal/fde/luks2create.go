package fde

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/mem"
)

// Verschlüsselte Images: fpt schreibt einen genormten LUKS2-Container (wie „cryptsetup luksFormat“
// mit aes-xts-plain64, 512-Bit-Schlüssel, Argon2id). Er lässt sich unter Linux mit
// „cryptsetup open“ einbinden und in fpt überall als Quelle „crypt:DATEI“ verwenden.

const (
	luksHdrSize    = 16384    // je Header (Binärkopf 4 KiB + JSON 12 KiB), zwei Kopien
	luksDataOffset = 16 << 20 // Beginn der Nutzdaten (wie cryptsetup)
	luksKeyArea    = 32768    // Schlüsselbereich von Schlüsselplatz 0
	luksStripes    = 4000
	luksKeyBytes   = 64 // aes-xts mit 2×256 Bit
)

// LUKS2CipherNames sind die Verfahren für neue LUKS2-Container; der Linux-Kernel bringt sie alle mit.
var LUKS2CipherNames = []string{"aes", "serpent", "twofish", "camellia"}

// CreateOptions steuert die Schlüsselableitung (Argon2id).
type CreateOptions struct {
	Label   string
	Cipher  string // aes (Standard), serpent, twofish oder camellia
	Time    uint32 // Durchläufe (Standard 4)
	Memory  uint32 // KiB (Standard 256 MiB)
	CPUs    uint32 // Parallelität (Standard 4)
	PBKDF2  int    // Iterationen für den Digest (Standard 100000)
	Sector  int64  // Sektorgröße der Nutzdaten (Standard 512)
	MinSize int64  // Nutzdatengröße, auf die der Container vorab vergrößert wird
}

func afSplit(key []byte, stripes int) ([]byte, error) { return afSplitHash(key, stripes, sha256.New) }

func afSplitHash(key []byte, stripes int, hf func() hash.Hash) ([]byte, error) {
	n := len(key)
	out := make([]byte, n*stripes)
	if _, err := rand.Read(out[:n*(stripes-1)]); err != nil {
		return nil, err
	}
	d := make([]byte, n)
	for i := 0; i < stripes-1; i++ {
		for k := range d {
			d[k] ^= out[i*n+k]
		}
		d = diffuse(d, hf)
	}
	for k := range d {
		out[(stripes-1)*n+k] = d[k] ^ key[k]
	}
	return out, nil
}

func randB(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func newUUID() string {
	b := randB(16)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// luksHeader baut einen Header (Binärkopf + JSON) mit Prüfsumme.
func luksHeader(js []byte, secondary bool, uuid, label string) ([]byte, error) {
	if len(js) >= luksHdrSize-4096 {
		return nil, fmt.Errorf("LUKS2-Metadaten zu groß")
	}
	h := make([]byte, luksHdrSize)
	if secondary {
		copy(h, "SKUL\xba\xbe")
		binary.BigEndian.PutUint64(h[256:], luksHdrSize)
	} else {
		copy(h, "LUKS\xba\xbe")
	}
	binary.BigEndian.PutUint16(h[6:], 2)
	binary.BigEndian.PutUint64(h[8:], luksHdrSize)
	binary.BigEndian.PutUint64(h[16:], 1) // seqid
	copy(h[24:72], label)
	copy(h[72:], "sha256")
	copy(h[104:168], randB(64))
	copy(h[168:208], uuid)
	copy(h[4096:], js)
	sum := sha256.Sum256(h)
	copy(h[448:], sum[:])
	return h, nil
}

// CreateLUKS2 legt in path einen neuen LUKS2-Container an und liefert ihn beschreibbar geöffnet.
// luks2Artifacts erzeugt Volume-Schlüssel, Header (beide Kopien) und den verschlüsselten
// Schlüsselbereich für einen neuen LUKS2-Container.
func luks2Artifacts(password []byte, o *CreateOptions) (mk, h1, h2, area []byte, err error) {
	if len(password) == 0 {
		return nil, nil, nil, nil, fmt.Errorf("kein Kennwort angegeben")
	}
	if o.Time == 0 {
		o.Time = 4
	}
	if o.Memory == 0 {
		o.Memory, o.Time = mem.KDF(256<<10, o.Time)
	}
	if o.CPUs == 0 {
		o.CPUs = 4
	}
	if o.PBKDF2 == 0 {
		o.PBKDF2 = 100000
	}
	if o.Sector == 0 {
		o.Sector = 512
	}
	if o.Cipher = strings.ToLower(o.Cipher); o.Cipher == "" {
		o.Cipher = "aes"
	}
	if !contains(LUKS2CipherNames, o.Cipher) {
		return nil, nil, nil, nil, fmt.Errorf("LUKS2: Verfahren %q nicht möglich (möglich: %v)", o.Cipher, LUKS2CipherNames)
	}
	mk = randB(luksKeyBytes)
	dsalt := randB(32)
	digest := crypt.PBKDF2(sha256.New, mk, dsalt, o.PBKDF2, 32)
	ksalt := randB(32)
	dk, err := crypt.Argon2(crypt.Argon2id, password, ksalt, o.Time, o.Memory, o.CPUs, luksKeyBytes)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	split, err := afSplit(mk, luksStripes)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	areaSize := (len(split) + 4095) / 4096 * 4096
	area = make([]byte, areaSize)
	copy(area, split)
	ac, err := crypt.NewDMCrypt("aes", "xts-plain64", dk)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for sct := 0; sct < areaSize/512; sct++ {
		ac.EncryptSector(area[sct*512:(sct+1)*512], uint64(sct))
	}
	b64 := base64.StdEncoding.EncodeToString
	str := func(v int64) string { return strconv.FormatInt(v, 10) }
	meta := map[string]interface{}{
		"keyslots": map[string]interface{}{"0": map[string]interface{}{
			"type": "luks2", "key_size": luksKeyBytes,
			"af":   map[string]interface{}{"type": "luks1", "stripes": luksStripes, "hash": "sha256"},
			"area": map[string]interface{}{"type": "raw", "offset": str(luksKeyArea), "size": str(int64(areaSize)), "encryption": "aes-xts-plain64", "key_size": luksKeyBytes},
			"kdf":  map[string]interface{}{"type": "argon2id", "time": o.Time, "memory": o.Memory, "cpus": o.CPUs, "salt": b64(ksalt)},
		}},
		"tokens": map[string]interface{}{},
		"segments": map[string]interface{}{"0": map[string]interface{}{
			"type": "crypt", "offset": str(luksDataOffset), "size": "dynamic", "iv_tweak": "0", "encryption": o.Cipher + "-xts-plain64", "sector_size": o.Sector,
		}},
		"digests": map[string]interface{}{"0": map[string]interface{}{
			"type": "pbkdf2", "keyslots": []string{"0"}, "segments": []string{"0"}, "hash": "sha256", "iterations": o.PBKDF2,
			"salt": b64(dsalt), "digest": b64(digest),
		}},
		"config": map[string]interface{}{"json_size": str(luksHdrSize - 4096), "keyslots_size": str(luksDataOffset - 2*luksHdrSize)},
	}
	js, err := json.Marshal(meta)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	uuid := newUUID()
	h1, err = luksHeader(js, false, uuid, o.Label)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	h2, _ = luksHeader(js, true, uuid, o.Label)
	return mk, h1, h2, area, nil
}

// FormatLUKS2Device legt einen LUKS2-Container direkt auf einem geöffneten, beschreibbaren Laufwerk
// (oder einer Partition) an und liefert ihn beschreibbar zurück. Das Laufwerk wird NICHT abgeschnitten.
func FormatLUKS2Device(d disk.Device, password []byte, o CreateOptions) (*Volume, error) {
	if d.Size() <= luksDataOffset {
		return nil, fmt.Errorf("Ziel zu klein für LUKS2 (mindestens %d MiB)", (luksDataOffset>>20)+1)
	}
	if ss := int64(d.SectorSize()); o.Sector == 0 && ss == 4096 {
		o.Sector = ss // 4K-Laufwerke nehmen nur ganze Sektoren
	}
	mk, h1, h2, area, err := luks2Artifacts(password, &o)
	if err != nil {
		return nil, err
	}
	// Alles vor den Nutzdaten in einem Zug: So verschwinden auch Kennungen alter Dateisysteme. Danach die
	// Zweitkopie einer GPT-Partitionstabelle am Laufwerksende.
	head := disk.AlignedBuf(luksDataOffset)
	copy(head, h1)
	copy(head[luksHdrSize:], h2)
	copy(head[luksKeyArea:], area)
	if _, err := d.WriteAt(head, 0); err != nil {
		return nil, err
	}
	tail := int64(1 << 20)
	if room := d.Size() - luksDataOffset; tail > room {
		tail = room
	}
	tail &^= 4095
	if end := d.Size() &^ 4095; tail > 0 {
		if _, err := d.WriteAt(disk.AlignedBuf(int(tail)), end-tail); err != nil {
			return nil, err
		}
	}
	if err := d.Sync(); err != nil {
		return nil, err
	}
	c, err := crypt.NewDMCrypt(o.Cipher, "xts-plain64", mk)
	if err != nil {
		return nil, err
	}
	return &Volume{key: mk, src: d, off: luksDataOffset, size: (d.Size() - luksDataOffset) / o.Sector * o.Sector, sectorSize: o.Sector, ivStep: uint64(o.Sector / 512), c: c, kind: "LUKS2", rw: true,
		Info: fmt.Sprintf("LUKS2, %s-xts-plain64, 512-Bit, Argon2id (%d MiB, t=%d)", o.Cipher, o.Memory>>10, o.Time)}, nil
}

func CreateLUKS2(path string, password []byte, o CreateOptions) (*Volume, error) {
	o2 := o
	mk, h1, h2, area, err := luks2Artifacts(password, &o2)
	if err != nil {
		return nil, err
	}
	o = o2
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.WriteAt(h1, 0)
	if err == nil {
		_, err = f.WriteAt(h2, luksHdrSize)
	}
	if err == nil {
		_, err = f.WriteAt(area, luksKeyArea)
	}
	if err == nil {
		size := (o.MinSize + o.Sector - 1) / o.Sector * o.Sector
		err = f.Truncate(luksDataOffset + size)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	d, err := disk.Open(path, disk.OpenOptions{Write: true})
	if err != nil {
		return nil, err
	}
	c, err := crypt.NewDMCrypt(o.Cipher, "xts-plain64", mk)
	if err != nil {
		d.Close()
		return nil, err
	}
	v := &Volume{key: mk, src: d, off: luksDataOffset, size: (d.Size() - luksDataOffset) / o.Sector * o.Sector, sectorSize: o.Sector, ivStep: uint64(o.Sector / 512), c: c, kind: "LUKS2", rw: true,
		Info: fmt.Sprintf("LUKS2, %s-xts-plain64, 512-Bit, Argon2id (%d MiB, t=%d)", o.Cipher, o.Memory>>10, o.Time)}
	return v, nil
}
