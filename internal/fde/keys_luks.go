package fde

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"sort"
	"strconv"
	"time"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/mem"
	"github.com/flexit01/festplatten/internal/num"
)

// Kennwörter eines LUKS-Containers ändern, hinzufügen und entfernen. Die Daten bleiben unberührt: Geändert wird nur,
// womit der Hauptschlüssel verpackt ist.
//
// Reihenfolge gegen Stromausfall: Das neue Schlüsselmaterial kommt zuerst auf das Laufwerk, dann erst zeigt der Kopf
// darauf; das alte wird zuletzt entfernt. Zu jedem Zeitpunkt öffnet mindestens ein gültiges Kennwort den Container.

// ErrLastKey: das letzte Kennwort lässt sich nicht entfernen, sonst wären die Daten verloren.
var ErrLastKey = errors.New("das ist das einzige Kennwort – ohne es wären alle Daten verloren")

// KeyKDF steuert die Schlüsselableitung neuer LUKS2-Plätze (0 = Standard: Argon2id, 256 MiB, 4 Durchläufe).
type KeyKDF struct{ Time, Memory, CPUs uint32 }

// AddLUKSKey richtet zusätzlich zu old das Kennwort neu ein und liefert die Nummer des neuen Schlüsselplatzes.
func AddLUKSKey(d disk.Device, off int64, old, neu []byte, k KeyKDF) (int, error) {
	v, err := OpenLUKS(d, off, old)
	if err != nil {
		return 0, err
	}
	if len(neu) == 0 {
		return 0, fmt.Errorf("kein Kennwort angegeben")
	}
	if _, err := OpenLUKS(d, off, neu); err == nil {
		return 0, fmt.Errorf("dieses Kennwort gibt es schon")
	} else if !errors.Is(err, ErrWrongKey) {
		return 0, err
	}
	var slot int
	if v.kind == "LUKS1" {
		slot, err = luks1Add(d, off, v.key, neu)
	} else {
		slot, err = luks2Add(d, off, v, neu, k)
	}
	if err != nil {
		return 0, err
	}
	w, err := OpenLUKS(d, off, neu)
	if err != nil {
		return 0, fmt.Errorf("Gegenprobe: Das neue Kennwort öffnet den Container nicht (%v) – das alte gilt weiter", err)
	}
	if subtle.ConstantTimeCompare(w.key, v.key) != 1 {
		return 0, fmt.Errorf("Gegenprobe: Das neue Kennwort liefert einen anderen Schlüssel – das alte gilt weiter")
	}
	return slot, nil
}

// RemoveLUKSKey entfernt das Kennwort pw. Das letzte lässt sich nicht entfernen.
func RemoveLUKSKey(d disk.Device, off int64, pw []byte) error {
	v, err := OpenLUKS(d, off, pw)
	if err != nil {
		return err
	}
	inf, err := InspectLUKS(d, off)
	if err != nil {
		return err
	}
	if len(inf.Keyslots) < 2 {
		return ErrLastKey
	}
	if v.kind == "LUKS1" {
		return luks1Remove(d, off, v.slot)
	}
	return luks2Remove(d, off, v.slot)
}

// ChangeLUKSKey ersetzt old durch neu.
func ChangeLUKSKey(d disk.Device, off int64, old, neu []byte, k KeyKDF) error {
	if _, err := AddLUKSKey(d, off, old, neu, k); err != nil {
		return err
	}
	if err := RemoveLUKSKey(d, off, old); err != nil {
		return fmt.Errorf("das neue Kennwort gilt, das alte ließ sich nicht entfernen: %v", err)
	}
	if _, err := OpenLUKS(d, off, neu); err != nil {
		return fmt.Errorf("Gegenprobe nach dem Entfernen des alten Kennworts: %v", err)
	}
	return nil
}

// sealKey verpackt den Hauptschlüssel mit dk (Anti-Forensik-Aufteilung, dann verschlüsselt).
func sealKey(mk, dk []byte, stripes int, hf func() hash.Hash, enc string) ([]byte, error) {
	split, err := afSplitHash(mk, stripes, hf)
	if err != nil {
		return nil, err
	}
	area := disk.AlignedBuf((len(split) + 4095) / 4096 * 4096)
	copy(area, split)
	ci, mo := splitCipher(enc)
	c, err := crypt.NewDMCrypt(ci, mo, dk)
	if err != nil {
		return nil, err
	}
	for s := 0; s < len(area)/512; s++ {
		c.EncryptSector(area[s*512:(s+1)*512], uint64(s))
	}
	return area, nil
}

func writeSync(d disk.Device, b []byte, off int64) error {
	a := disk.AlignedBuf(len(b))
	copy(a, b)
	if _, err := d.WriteAt(a, off); err != nil {
		return err
	}
	return d.Sync()
}

// ---------- LUKS1 ----------

const (
	luks1Active   = 0x00AC71F3
	luks1Inactive = 0x0000DEAD
)

// luks1Slot liefert Bereich und Größe des Schlüsselmaterials von Platz i, geprüft gegen den Datenbeginn.
func luks1Slot(h []byte, i int) (s []byte, km, size int64, stripes int, err error) {
	s = h[208+48*i : 256+48*i]
	keyBytes := int64(binary.BigEndian.Uint32(h[108:]))
	km, stripes = int64(binary.BigEndian.Uint32(s[40:]))*512, num.Len(binary.BigEndian.Uint32(s[44:]))
	payload := int64(binary.BigEndian.Uint32(h[104:])) * 512
	if stripes <= 0 || stripes > 100000 || keyBytes <= 0 || keyBytes > 128 {
		return nil, 0, 0, 0, fmt.Errorf("Schlüsselplatz %d ist beschädigt", i)
	}
	size = (keyBytes*int64(stripes) + 4095) / 4096 * 4096
	if km < 592 || payload > 0 && km+size > payload {
		return nil, 0, 0, 0, fmt.Errorf("Schlüsselplatz %d ist beschädigt", i)
	}
	return s, km, size, stripes, nil
}

func luks1Add(d disk.Device, off int64, mk, pw []byte) (int, error) {
	raw, err := disk.ReadSectors(d, off, 4096)
	if err != nil {
		return 0, err
	}
	h := append([]byte(nil), raw...)
	hf, err := crypt.HashByName(cstr(h[72:104]))
	if err != nil {
		return 0, err
	}
	slot := -1
	for i := 0; i < 8 && slot < 0; i++ {
		if binary.BigEndian.Uint32(h[208+48*i:]) != luks1Active {
			slot = i
		}
	}
	if slot < 0 {
		return 0, fmt.Errorf("alle 8 Schlüsselplätze sind belegt – zuerst ein Kennwort entfernen")
	}
	s, km, _, stripes, err := luks1Slot(h, slot)
	if err != nil {
		return 0, err
	}
	salt, iter := randB(32), luks1Rounds(hf, len(mk))
	area, err := sealKey(mk, crypt.PBKDF2(hf, pw, salt, iter, len(mk)), stripes, hf, cstr(h[8:40])+"-"+cstr(h[40:72]))
	if err != nil {
		return 0, err
	}
	if err := writeSync(d, area, off+km); err != nil {
		return 0, err
	}
	binary.BigEndian.PutUint32(s, luks1Active)
	binary.BigEndian.PutUint32(s[4:], uint32(iter))
	copy(s[8:40], salt)
	return slot, writeSync(d, h, off)
}

func luks1Remove(d disk.Device, off int64, slot int) error {
	raw, err := disk.ReadSectors(d, off, 4096)
	if err != nil {
		return err
	}
	h := append([]byte(nil), raw...)
	s, km, size, _, err := luks1Slot(h, slot)
	if err != nil {
		return err
	}
	binary.BigEndian.PutUint32(s, luks1Inactive)
	binary.BigEndian.PutUint32(s[4:], 0)
	copy(s[8:40], make([]byte, 32))
	if err := writeSync(d, h, off); err != nil {
		return err
	}
	return writeSync(d, randB(int(size)), off+km)
}

var luks1Rounds = pbkdf2Rounds // in Tests kürzer

// pbkdf2Rounds: so viele Runden, dass eine Prüfung auf diesem Rechner rund eine Sekunde dauert.
func pbkdf2Rounds(hf func() hash.Hash, n int) int {
	const probe, least, most = 100000, 200000, 20000000
	t0 := time.Now()
	crypt.PBKDF2(hf, []byte("probe"), make([]byte, 32), probe, n)
	r := int64(least)
	if dt := time.Since(t0); dt > 0 {
		r = int64(probe) * int64(time.Second) / int64(dt)
	}
	if r < least {
		r = least
	}
	if r > most {
		r = most
	}
	return int(r)
}

// ---------- LUKS2 ----------

// luks2Header ist ein geprüfter Kopf. Die Metadaten bleiben als allgemeine Struktur erhalten, damit beim Zurückschreiben
// nichts verloren geht, was fpt nicht kennt (z. B. Einträge für TPM oder FIDO2).
type luks2Header struct {
	bin  []byte // Binärkopf der ersten Kopie, 4096 Bytes
	size int64
	seq  uint64
	meta map[string]interface{}
	salt [2][]byte
}

// readLUKS2 liest beide Kopien und nimmt die gültige mit dem neueren Stand.
func readLUKS2(d disk.Device, off int64) (*luks2Header, error) {
	first, err := disk.ReadSectors(d, off, 4096)
	if err != nil {
		return nil, err
	}
	size := int64(binary.BigEndian.Uint64(first[8:]))
	if size < 16384 || size > 4<<20 || size%4096 != 0 {
		return nil, fmt.Errorf("unplausible LUKS2-Headergröße")
	}
	var best *luks2Header
	var salts [2][]byte
	for i := int64(0); i < 2; i++ {
		raw, err := disk.ReadSectors(d, off+i*size, int(size))
		if err != nil {
			continue
		}
		b := append([]byte(nil), raw...)
		salts[i] = append([]byte(nil), b[104:168]...)
		seq := binary.BigEndian.Uint64(b[16:])
		if !luks2SumOK(b) || best != nil && seq <= best.seq {
			continue
		}
		js := b[4096:]
		if n := bytes.IndexByte(js, 0); n >= 0 {
			js = js[:n]
		}
		dec := json.NewDecoder(bytes.NewReader(js))
		dec.UseNumber()
		meta := map[string]interface{}{}
		if dec.Decode(&meta) != nil {
			continue
		}
		best = &luks2Header{bin: b[:4096], size: size, seq: seq, meta: meta}
	}
	if best == nil {
		return nil, fmt.Errorf("beide Kopien des LUKS2-Kopfs sind beschädigt – es wird nichts verändert")
	}
	best.salt = salts
	return best, nil
}

func luks2SumOK(b []byte) bool {
	hf, err := crypt.HashByName(cstr(b[72:104]))
	if err != nil {
		return false
	}
	h := hf()
	h.Write(b[:448])
	h.Write(make([]byte, 64))
	h.Write(b[512:])
	sum := h.Sum(nil)
	return len(sum) <= 64 && bytes.Equal(sum, b[448:448+len(sum)])
}

// write schreibt beide Kopien nacheinander, jede für sich sicher auf das Laufwerk.
func (h *luks2Header) write(d disk.Device, off int64) error {
	js, err := json.Marshal(h.meta)
	if err != nil {
		return err
	}
	if int64(len(js)) >= h.size-4096 {
		return fmt.Errorf("LUKS2-Metadaten zu groß")
	}
	hf, err := crypt.HashByName(cstr(h.bin[72:104]))
	if err != nil {
		return err
	}
	for i := int64(0); i < 2; i++ {
		b := make([]byte, h.size)
		copy(b, h.bin)
		copy(b, [2]string{"LUKS\xba\xbe", "SKUL\xba\xbe"}[i])
		binary.BigEndian.PutUint64(b[16:], h.seq+1)
		binary.BigEndian.PutUint64(b[256:], uint64(i*h.size))
		if len(h.salt[i]) == 64 {
			copy(b[104:168], h.salt[i])
		}
		copy(b[448:512], make([]byte, 64))
		copy(b[4096:], js)
		s := hf()
		s.Write(b)
		copy(b[448:512], s.Sum(nil))
		if err := writeSync(d, b, off+i*h.size); err != nil {
			return err
		}
	}
	h.seq++
	return nil
}

func (h *luks2Header) obj(name string) map[string]interface{} {
	m, _ := h.meta[name].(map[string]interface{})
	if m == nil {
		m = map[string]interface{}{}
		h.meta[name] = m
	}
	return m
}

func jsonInt(v interface{}) int64 {
	switch x := v.(type) {
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	case json.Number:
		n, _ := x.Int64()
		return n
	}
	return 0
}

// editable lehnt Container ab, an denen gerade umgebaut wird oder die etwas verlangen, das fpt nicht kennt.
func (h *luks2Header) editable() error {
	if r, ok := h.obj("config")["requirements"].(map[string]interface{}); ok {
		if m, _ := r["mandatory"].([]interface{}); len(m) > 0 {
			return fmt.Errorf("der Container wird gerade umgebaut oder braucht Funktionen, die fpt nicht kennt (%v) – es wird nichts verändert", m)
		}
	}
	for _, k := range h.obj("keyslots") {
		if m, _ := k.(map[string]interface{}); m != nil && m["type"] != "luks2" {
			return fmt.Errorf("der Container wird gerade umgebaut (%v) – es wird nichts verändert", m["type"])
		}
	}
	return nil
}

func (h *luks2Header) area(slot string) (off, size int64, ok bool) {
	k, _ := h.obj("keyslots")[slot].(map[string]interface{})
	a, _ := k["area"].(map[string]interface{})
	off, size = jsonInt(a["offset"]), jsonInt(a["size"])
	lo, hi := h.keyArea()
	return off, size, off >= lo && size > 0 && size <= hi-off
}

// keyArea: der Platz für Schlüsselmaterial zwischen den Köpfen und den Daten.
func (h *luks2Header) keyArea() (lo, hi int64) {
	lo = 2 * h.size
	n := jsonInt(h.obj("config")["keyslots_size"])
	if n < 0 || n > 128<<20 { // mehr erlaubt cryptsetup nicht; der Kopf ist beschädigt
		n = 0
	}
	hi = lo + n
	for _, s := range h.obj("segments") {
		if m, _ := s.(map[string]interface{}); m != nil {
			if o := jsonInt(m["offset"]); o >= lo && o < hi {
				hi = o
			}
		}
	}
	return lo, hi
}

// freeArea sucht eine Lücke für size Bytes.
func (h *luks2Header) freeArea(size int64) (int64, error) {
	lo, hi := h.keyArea()
	var used [][2]int64
	for id := range h.obj("keyslots") {
		o, n, ok := h.area(id)
		if !ok {
			return 0, fmt.Errorf("Schlüsselplatz %s ist beschädigt", id)
		}
		used = append(used, [2]int64{o, o + n})
	}
	sort.Slice(used, func(i, j int) bool { return used[i][0] < used[j][0] })
	pos := lo
	for _, u := range append(used, [2]int64{hi, hi}) {
		if u[0]-pos >= size {
			return pos, nil
		}
		if u[1] > pos {
			pos = (u[1] + 4095) / 4096 * 4096
		}
	}
	return 0, fmt.Errorf("kein Platz für ein weiteres Kennwort – zuerst eines entfernen")
}

func luks2Add(d disk.Device, off int64, v *Volume, pw []byte, k KeyKDF) (int, error) {
	h, err := readLUKS2(d, off)
	if err != nil {
		return 0, err
	}
	if err := h.editable(); err != nil {
		return 0, err
	}
	slot := 0
	for ; h.obj("keyslots")[strconv.Itoa(slot)] != nil; slot++ {
	}
	if slot > 31 {
		return 0, fmt.Errorf("alle 32 Schlüsselplätze sind belegt – zuerst ein Kennwort entfernen")
	}
	if k.Time == 0 {
		k.Time = 4
	}
	if k.Memory == 0 {
		k.Memory, k.Time = mem.KDF(256<<10, k.Time)
	}
	if k.CPUs == 0 {
		k.CPUs = 4
	}
	salt := randB(32)
	dk, err := crypt.Argon2(crypt.Argon2id, pw, salt, k.Time, k.Memory, k.CPUs, luksKeyBytes)
	if err != nil {
		return 0, err
	}
	area, err := sealKey(v.key, dk, luksStripes, sha256.New, "aes-xts-plain64")
	if err != nil {
		return 0, err
	}
	pos, err := h.freeArea(int64(len(area)))
	if err != nil {
		return 0, err
	}
	if err := writeSync(d, area, off+pos); err != nil {
		return 0, err
	}
	id, old := strconv.Itoa(slot), strconv.Itoa(v.slot)
	h.obj("keyslots")[id] = map[string]interface{}{
		"type": "luks2", "key_size": len(v.key),
		"af":   map[string]interface{}{"type": "luks1", "stripes": luksStripes, "hash": "sha256"},
		"area": map[string]interface{}{"type": "raw", "offset": strconv.FormatInt(pos, 10), "size": strconv.Itoa(len(area)), "encryption": "aes-xts-plain64", "key_size": luksKeyBytes},
		"kdf":  map[string]interface{}{"type": "argon2id", "time": k.Time, "memory": k.Memory, "cpus": k.CPUs, "salt": base64.StdEncoding.EncodeToString(salt)},
	}
	for _, g := range h.obj("digests") {
		if m, _ := g.(map[string]interface{}); m != nil {
			if l, _ := m["keyslots"].([]interface{}); hasID(l, old) {
				m["keyslots"] = append(l, id)
			}
		}
	}
	return slot, h.write(d, off)
}

func luks2Remove(d disk.Device, off int64, slot int) error {
	h, err := readLUKS2(d, off)
	if err != nil {
		return err
	}
	if err := h.editable(); err != nil {
		return err
	}
	id := strconv.Itoa(slot)
	pos, size, ok := h.area(id)
	if !ok || size > 16<<20 {
		return fmt.Errorf("Schlüsselplatz %s ist beschädigt", id)
	}
	delete(h.obj("keyslots"), id)
	for _, part := range []string{"digests", "tokens"} {
		for _, g := range h.obj(part) {
			if m, _ := g.(map[string]interface{}); m != nil {
				l, _ := m["keyslots"].([]interface{})
				rest := []interface{}{}
				for _, x := range l {
					if x != id {
						rest = append(rest, x)
					}
				}
				m["keyslots"] = rest
			}
		}
	}
	if err := h.write(d, off); err != nil {
		return err
	}
	return writeSync(d, randB(int(size)), off+pos)
}

func hasID(l []interface{}, id string) bool {
	for _, x := range l {
		if x == id {
			return true
		}
	}
	return false
}
