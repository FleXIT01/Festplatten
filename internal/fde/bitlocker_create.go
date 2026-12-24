package fde

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// BitLocker selbst anlegen – so geht es auch unter Linux, macOS und Windows Home. Öffnen kann es jedes Windows ab
// Windows 10 (auch Home) ohne Zusatzprogramm, dazu Linux (cryptsetup). Aufbau wie bei Windows 10/11, nachgeprüft an
// echten BitLocker-Laufwerken.
//
// Drei Kopien der Schlüsseldaten. Windows schützt sie auf NTFS mit versteckten Dateien; hier liegen sie dort, wo das
// Dateisystem nie hinschreibt: im freigehaltenen Bereich vor der FAT. Hinter dem Dateisystem wäre auch Platz, aber
// ein exFAT, das kürzer ist als seine Partition, hält chkdsk für „RAW“.
const (
	bdeBlock    = 64 << 10
	bdeMeta1    = 1 << 20
	bdeHdrCopy  = bdeMeta1 + bdeBlock // verschlüsselte Kopie der ersten 8 KiB
	bdeHdrLen   = 8 << 10
	bdeSpare    = bdeHdrCopy + bdeHdrLen // bleibt für BitLocker frei
	bdeSpareLen = 64 << 10
	bdeMeta2    = 2 << 20
	bdeMeta3    = 3 << 20
	bdeReserve  = 4 << 20
	bdeMinSize  = 64 << 20
)

// BDELayout: wo BitLocker seine eigenen Daten ablegt (Byte ab Beginn des Volumes).
type BDELayout struct {
	Meta  [3]int64 // drei Kopien der Schlüsseldaten, je 64 KiB
	Hdr   int64    // verschlüsselte Kopie der ersten 8 KiB
	Spare int64    // 64 KiB, bleiben für BitLocker frei
}

var bdeStdLayout = BDELayout{Meta: [3]int64{bdeMeta1, bdeMeta2, bdeMeta3}, Hdr: bdeHdrCopy, Spare: bdeSpare}

// BDEHoles: So große Stücke muss ein vorhandenes Dateisystem freigeben, damit BitLocker mit den Dateien darauf
// eingerichtet werden kann. Das erste nimmt auch die 8-KiB-Kopie und den freien Bereich auf.
func BDEHoles() []int64 { return []int64{2*bdeBlock + bdeHdrLen + bdeSpareLen, bdeBlock, bdeBlock} }

// BDELayoutAt macht aus den Lagen der freigegebenen Stücke (siehe BDEHoles) den Aufbau.
func BDELayoutAt(holes []int64) BDELayout {
	return BDELayout{Meta: [3]int64{holes[0], holes[1], holes[2]}, Hdr: holes[0] + bdeBlock, Spare: holes[0] + 2*bdeBlock}
}

// BitLockerCiphers sind die Verfahren, mit denen fpt BitLocker anlegt.
var BitLockerCiphers = []string{"xts-aes256", "xts-aes128", "aes256", "aes128"}

var bdeMethods = map[string]struct {
	id  uint32
	key int
}{"xts-aes256": {0x8005, 64}, "xts-aes128": {0x8004, 32}, "aes256": {0x8003, 32}, "aes128": {0x8002, 16}}

// NewRecoveryPassword erzeugt einen 48-stelligen Wiederherstellungsschlüssel.
func NewRecoveryPassword() string {
	k := randB(16)
	g := make([]string, 8)
	for i := range g {
		g[i] = fmt.Sprintf("%06d", int(binary.LittleEndian.Uint16(k[2*i:]))*11)
	}
	return strings.Join(g, "-")
}

func bdeDatum(etype, vtype, ver uint16, parts ...[]byte) []byte {
	b := make([]byte, 8)
	for _, p := range parts {
		b = append(b, p...)
	}
	binary.LittleEndian.PutUint16(b, uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], etype)
	binary.LittleEndian.PutUint16(b[4:], vtype)
	binary.LittleEndian.PutUint16(b[6:], ver)
	return b
}

func le32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
func le64(v uint64) []byte { return binary.LittleEndian.AppendUint64(nil, v) }

// bdeSealer verschlüsselt Schlüssel-Einträge; jede Nonce (Zeit und Zähler) kommt nur einmal vor.
type bdeSealer struct {
	time  []byte
	count uint32
	err   error
}

func (s *bdeSealer) seal(etype uint16, key, plain []byte) []byte {
	s.count++
	nonce := append(append([]byte(nil), s.time...), le32(s.count)...)
	c, err := crypt.CCMEncrypt(key, nonce, plain)
	if err != nil {
		s.err = err
	}
	return bdeDatum(etype, 0x0005, 1, nonce, c)
}

func bdeKey(method uint32, k []byte) []byte { return bdeDatum(0, 0x0001, 0, le32(method), k) }

// bdeArtifacts erzeugt Schlüsseldaten (für alle drei Kopien gleich) und Startsektor eines neuen BitLocker-Volumes mit
// size Bytes. hidden: Sektoren vor der Partition.
func bdeArtifacts(size, ss int64, hidden uint32, pw, recovery, cipherName string, lay BDELayout) (mb, boot []byte, method uint32, err error) {
	fail := func(err error) ([]byte, []byte, uint32, error) { return nil, nil, 0, err }
	name := strings.ToLower(strings.TrimSpace(cipherName))
	if name == "" || name == "aes" {
		name = BitLockerCiphers[0]
	}
	me, ok := bdeMethods[name]
	if !ok {
		return fail(fmt.Errorf("BitLocker: Verfahren %q nicht möglich (möglich: %v)", cipherName, BitLockerCiphers))
	}
	if n := len(utf16.Encode([]rune(pw))); n < 8 || n > 256 {
		return fail(fmt.Errorf("BitLocker verlangt ein Kennwort mit 8 bis 256 Zeichen"))
	}
	if size < bdeMinSize {
		return fail(fmt.Errorf("zu klein für BitLocker (mindestens 64 MB)"))
	}
	recHash, err := recoveryKeyHash(recovery)
	if err != nil {
		return fail(err)
	}
	now := le64(uint64(time.Now().UTC().UnixNano()/100) + 116444736000000000) // FILETIME
	s := &bdeSealer{time: now}
	vmk, fvek := randB(32), randB(me.key)
	vmkPlain := bdeKey(0x2003, vmk)

	protector := func(kind uint16, hash []byte, recKey []byte) []byte {
		salt := randB(16)
		sk := stretch(hash, salt)
		method, nested := uint32(0x1001), []byte(nil)
		if recKey == nil {
			nested = s.seal(0, vmk, bdeKey(0x2007, sk))
		} else {
			method = 0x1000
			nested = append(s.seal(0x0012, vmk, bdeKey(0x1000, recKey)), s.seal(0x0013, vmk, bdeKey(0x2008, sk))...)
		}
		return bdeDatum(0x0002, 0x0008, 1, randB(16), now, []byte{0, 0, byte(kind), byte(kind >> 8)},
			bdeDatum(0, 0x0003, 1, le32(method), salt, nested), s.seal(0, sk, vmkPlain))
	}
	recKey := make([]byte, 16)
	for i, g := range strings.Split(recovery, "-") {
		n := 0
		fmt.Sscanf(g, "%d", &n)
		binary.LittleEndian.PutUint16(recKey[2*i:], uint16(n/11))
	}
	var desc []byte
	for _, c := range utf16.Encode([]rune("fpt " + time.Now().Format("2006-01-02") + "\x00")) {
		desc = append(desc, byte(c), byte(c>>8))
	}
	// Beschreibung der verschobenen ersten 8 KiB, Felder wie bei Windows 10
	hd := make([]byte, 92)
	copy(hd, le64(uint64(lay.Hdr)))
	copy(hd[8:], le64(bdeHdrLen))
	copy(hd[16:], []byte{5, 0, 0x4C, 0})
	hd[24] = 0x0A
	if ss == 4096 {
		hd[24] = 0x0B
	}
	copy(hd[44:], le32(uint32(ss)))
	copy(hd[48:], le32(uint32(ss)))
	hd[52] = 0x0A
	copy(hd[60:], le32(19041)) // Windows-Build, für den der Aufbau gilt
	hd[64] = 2
	copy(hd[72:], []byte{0x10, 1, 1, 2})
	copy(hd[76:], le64(uint64(lay.Spare)))
	copy(hd[84:], le64(bdeSpareLen))

	var ds []byte
	ds = append(ds, bdeDatum(0x0007, 0x0002, 1, desc)...)
	ds = append(ds, protector(protPassword, passwordHash(pw), nil)...)
	ds = append(ds, protector(protRecovery, recHash, recKey)...)
	ds = append(ds, s.seal(0x0003, vmk, bdeKey(me.id, fvek))...)
	ds = append(ds, bdeDatum(0x000F, 0x000F, 1, hd)...)

	mb = disk.AlignedBuf(bdeBlock)
	ms := 48 + len(ds)
	end := (64 + ms + 15) &^ 15
	copy(mb, "-FVE-FS-")
	le := binary.LittleEndian
	le.PutUint16(mb[8:], uint16(end/16))
	le.PutUint16(mb[10:], 2)
	le.PutUint16(mb[12:], 4) // vollständig verschlüsselt
	le.PutUint16(mb[14:], 4)
	le.PutUint64(mb[16:], uint64(size))
	le.PutUint32(mb[28:], uint32(bdeHdrLen/ss))
	for i, o := range lay.Meta {
		le.PutUint64(mb[32+8*i:], uint64(o))
	}
	le.PutUint64(mb[56:], uint64(lay.Hdr))
	h := mb[64:]
	le.PutUint32(h, uint32(ms))
	le.PutUint32(h[4:], 1)
	le.PutUint32(h[8:], 48)
	le.PutUint32(h[12:], uint32(ms))
	copy(h[16:], randB(16))
	le.PutUint32(h[32:], s.count+2) // nächste freie Nonce (die folgende Prüfsumme braucht noch eine)
	le.PutUint32(h[36:], me.id)
	copy(h[40:], now)
	copy(h[48:], ds)
	sum := sha256.Sum256(mb[:end])
	seal := s.seal(0, vmk, bdeKey(0x2005, sum[:]))
	if s.err != nil {
		return fail(s.err)
	}
	le.PutUint16(mb[end:], uint16(bdeBlock-end))
	le.PutUint16(mb[end+2:], 2)
	le.PutUint32(mb[end+4:], crc32.ChecksumIEEE(mb[:end]))
	copy(mb[end+8:], seal)

	boot = disk.AlignedBuf(int(ss))
	copy(boot, "\xEB\x58\x90-FVE-FS-")
	le.PutUint16(boot[11:], uint16(ss))
	boot[13] = byte(4096 / ss)
	boot[21] = 0xF8
	le.PutUint16(boot[24:], 63)
	le.PutUint16(boot[26:], 255)
	le.PutUint32(boot[28:], hidden)
	le.PutUint32(boot[36:], 0x1FE0)
	le.PutUint16(boot[48:], 1)
	le.PutUint16(boot[50:], 6)
	boot[64], boot[66] = 0x80, 0x29
	copy(boot[71:], "NO NAME    FAT32   ")
	copy(boot[90:], "\xFA\xF4\xEB\xFD") // kein Startlaufwerk: anhalten
	copy(boot[160:], "\x3B\xD6\x67\x49\x29\x2E\xD8\x4A\x83\x99\xF6\xA3\x39\xE3\xD0\x01")
	for i, o := range lay.Meta {
		le.PutUint64(boot[176+8*i:], uint64(o))
	}
	boot[510], boot[511] = 0x55, 0xAA

	return mb, boot, me.id, nil
}

// FormatBitLocker legt ab off (size Bytes) ein BitLocker-Volume mit Kennwort und Wiederherstellungsschlüssel an.
func FormatBitLocker(d disk.Device, off, size int64, pw, recovery, cipherName string) (*Volume, error) {
	ss := int64(d.SectorSize())
	if ss < 512 {
		ss = 512
	}
	size = size / ss * ss
	mb, boot, method, err := bdeArtifacts(size, ss, uint32(off/ss), pw, recovery, cipherName, bdeStdLayout)
	if err != nil {
		return nil, err
	}
	// Startsektor zuletzt: Erst wenn alles andere sicher steht, gilt das Laufwerk als BitLocker.
	zero := disk.AlignedBuf(bdeReserve)
	if _, err := d.WriteAt(zero, off); err != nil {
		return nil, err
	}
	for _, o := range bdeStdLayout.Meta {
		if _, err := d.WriteAt(mb, off+o); err != nil {
			return nil, err
		}
	}
	if err := d.Sync(); err != nil {
		return nil, err
	}
	if _, err := d.WriteAt(boot, off); err != nil {
		return nil, err
	}
	if err := d.Sync(); err != nil {
		return nil, err
	}
	v, err := OpenBitLocker(d, off, Credentials{Password: pw})
	if err != nil {
		return nil, fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err)
	}
	if v.size > size {
		v.size = size
	}
	v.rw, v.reserve = true, bdeReserve
	v.Info = "BitLocker, " + MethodName(uint16(method))
	return v, nil
}
