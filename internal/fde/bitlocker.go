package fde

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// BitLocker-Schutzarten der VMK.
const (
	protClear    = 0x0000
	protTPM      = 0x0100
	protStartup  = 0x0200
	protTPMPIN   = 0x0500
	protRecovery = 0x0800
	protPassword = 0x2000
)

var protNames = map[uint16]string{protClear: "ungeschützt (angehalten)", protTPM: "TPM", protStartup: "Systemstartschlüssel (.BEK)",
	protTPMPIN: "TPM + PIN", protRecovery: "Wiederherstellungsschlüssel", protPassword: "Kennwort", 0x0400: "TPM + Startschlüssel", 0x0600: "TPM + PIN + Startschlüssel"}

// Credentials zum Entsperren.
type Credentials struct {
	Password         string
	RecoveryPassword string // 48 Ziffern
	BEKFile          string // Pfad zur .BEK-Datei
	FVEK             []byte // roher Volume-Schlüssel (Forensik)
}

// ParseCredential deutet eine Eingabe: Wiederherstellungsschlüssel, .BEK-Datei oder Kennwort.
func ParseCredential(s string) Credentials {
	t := strings.TrimSpace(s)
	digits := strings.ReplaceAll(t, "-", "")
	if len(digits) == 48 && strings.Trim(digits, "0123456789") == "" {
		return Credentials{RecoveryPassword: t}
	}
	if strings.HasSuffix(strings.ToLower(t), ".bek") {
		if _, err := os.Stat(t); err == nil {
			return Credentials{BEKFile: t}
		}
	}
	return Credentials{Password: s}
}

type datum struct {
	etype, vtype uint16
	data         []byte
}

func parseDatums(b []byte) []datum {
	var out []datum
	for p := 0; p+8 <= len(b); {
		sz := int(binary.LittleEndian.Uint16(b[p:]))
		if sz < 8 || p+sz > len(b) {
			break
		}
		out = append(out, datum{binary.LittleEndian.Uint16(b[p+2:]), binary.LittleEndian.Uint16(b[p+4:]), b[p+8 : p+sz]})
		p += sz
	}
	return out
}

func nestedOffset(vtype uint16) int {
	switch vtype {
	case 0x0008: // VMK: GUID(16) + Zeit(8) + unbekannt(2) + Schutzart(2)
		return 28
	case 0x0009: // externer Schlüssel: GUID(16) + Zeit(8)
		return 24
	case 0x0003: // Stretch-Key: Methode(4) + Salt(16)
		return 20
	}
	return -1
}

func children(d datum) []datum {
	o := nestedOffset(d.vtype)
	if o < 0 || o > len(d.data) {
		return nil
	}
	return parseDatums(d.data[o:])
}

func ccmOpen(key []byte, d datum) ([]byte, error) {
	if d.vtype != 0x0005 || len(d.data) < 12+16 {
		return nil, errors.New("kein AES-CCM-Datum")
	}
	return crypt.CCMDecrypt(key, d.data[:12], d.data[12:])
}

// keyFromDatum liest einen Schlüssel aus einem entschlüsselten Schlüssel-Datum.
func keyFromDatum(plain []byte) ([]byte, uint32, error) {
	ds := parseDatums(plain)
	if len(ds) == 0 || ds[0].vtype != 0x0001 || len(ds[0].data) < 4 {
		return nil, 0, errors.New("entschlüsselter Schlüssel hat unerwartetes Format")
	}
	return ds[0].data[4:], binary.LittleEndian.Uint32(ds[0].data), nil
}

func stretch(hash, salt []byte) []byte {
	var st [88]byte
	copy(st[32:64], hash)
	copy(st[64:80], salt)
	for i := uint64(0); i < 0x100000; i++ {
		binary.LittleEndian.PutUint64(st[80:], i)
		h := sha256.Sum256(st[:])
		copy(st[:32], h[:])
	}
	return append([]byte(nil), st[:32]...)
}

func recoveryKeyHash(rp string) ([]byte, error) {
	groups := strings.Split(strings.TrimSpace(rp), "-")
	if len(groups) != 8 {
		groups = nil
		d := strings.ReplaceAll(rp, "-", "")
		for i := 0; i+6 <= len(d); i += 6 {
			groups = append(groups, d[i:i+6])
		}
	}
	if len(groups) != 8 {
		return nil, errors.New("Wiederherstellungsschlüssel muss 8 Blöcke à 6 Ziffern haben")
	}
	k := make([]byte, 16)
	for i, g := range groups {
		n, err := strconv.Atoi(g)
		if err != nil || n%11 != 0 || n/11 > 0xFFFF {
			return nil, fmt.Errorf("Block %d (%s) des Wiederherstellungsschlüssels ist ungültig (Tippfehler?)", i+1, g)
		}
		binary.LittleEndian.PutUint16(k[2*i:], uint16(n/11))
	}
	h := sha256.Sum256(k)
	return h[:], nil
}

func passwordHash(pw string) []byte {
	u := utf16.Encode([]rune(pw))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	h1 := sha256.Sum256(b)
	h2 := sha256.Sum256(h1[:])
	return h2[:]
}

// bekKey liest Schlüssel-GUID und Schlüssel aus einer .BEK-Datei.
func bekKey(path string) ([]byte, []byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	if len(b) < 48 {
		return nil, nil, errors.New("BEK-Datei zu kurz")
	}
	hs := int(binary.LittleEndian.Uint32(b[8:]))
	if hs < 48 || hs > len(b) {
		hs = 48
	}
	for _, d := range parseDatums(b[hs:]) {
		if d.vtype == 0x0009 && len(d.data) >= 24 {
			for _, c := range children(d) {
				if c.vtype == 0x0001 && len(c.data) > 4 {
					return d.data[:16], c.data[4:], nil
				}
			}
		}
	}
	return nil, nil, errors.New("kein Schlüssel in der BEK-Datei gefunden")
}

// BitLockerInfo beschreibt ein BitLocker-Volume ohne es zu entsperren.
type BitLockerInfo struct {
	Version     int
	Method      uint16
	Description string
	Protectors  []string
	EncSize     int64
}

var methodNames = map[uint16]string{0x8000: "AES-128-CBC + Diffuser", 0x8001: "AES-256-CBC + Diffuser", 0x8002: "AES-128-CBC",
	0x8003: "AES-256-CBC", 0x8004: "AES-128-XTS", 0x8005: "AES-256-XTS"}

// bdeEOWGUID im Startsektor: Verschlüsselung läuft noch („encrypt on write“). Welche Bereiche schon verschlüsselt sind,
// steht nur in einer Karte, deren Aufbau nicht bekannt ist.
const bdeEOWGUID = "\x3b\x4d\xa8\x92\x80\xdd\x0e\x4d\x9e\x4e\xb1\xe3\x28\x4e\xae\xd8"

// IsBitLocker prüft die Signatur.
func IsBitLocker(d disk.Device, off int64) bool {
	b, err := disk.ReadSectors(d, off, 512)
	return err == nil && fsx.IsBitLockerBoot(b)
}

type bdeMeta struct {
	version      int
	curState     uint16
	nextState    uint16
	mft2         uint64
	encSize      int64
	hdrSectors   int64
	metaOffsets  []int64
	volHdrOffset int64
	method       uint16
	sector       int64 // Sektorgröße des Laufwerks: Einheit der Verschlüsselung
	toGo         bool  // BitLocker To Go
	datums       []datum
}

func readBDEMeta(d disk.Device, off int64) (*bdeMeta, error) {
	bs, err := disk.ReadSectors(d, off, 512)
	if err != nil {
		return nil, err
	}
	if !fsx.IsBitLockerBoot(bs) {
		return nil, errors.New("kein BitLocker-Volume")
	}
	toGo := fsx.IsBitLockerToGoBoot(bs)
	sector := int64(binary.LittleEndian.Uint16(bs[11:]))
	if sector != 1024 && sector != 2048 && sector != 4096 {
		sector = 512
	}
	at := 0xB0
	if toGo {
		at = 0x1B8
	}
	var cands []int64
	for _, o := range []int{at, at + 8, at + 16} {
		if v := int64(binary.LittleEndian.Uint64(bs[o:])); v > 0 && v < d.Size()-off {
			cands = append(cands, v)
		}
	}
	if len(cands) == 0 && !toGo { // Vista: über das MFT-Spiegel-Feld
		bps := int64(binary.LittleEndian.Uint16(bs[11:]))
		spc := int64(bs[13])
		if v := int64(binary.LittleEndian.Uint64(bs[0x38:])) * bps * spc; v > 0 && v < d.Size()-off {
			cands = append(cands, v)
		}
	}
	var lastErr error = errors.New("keine FVE-Metadaten gefunden")
	for _, mo := range cands {
		b, err := disk.ReadSectors(d, off+mo, 64<<10)
		if err != nil || string(b[:8]) != "-FVE-FS-" {
			lastErr = fmt.Errorf("FVE-Metadatenblock bei %d unlesbar", mo)
			continue
		}
		m := &bdeMeta{sector: sector, toGo: toGo, version: int(binary.LittleEndian.Uint16(b[10:])), encSize: int64(binary.LittleEndian.Uint64(b[16:])),
			curState: binary.LittleEndian.Uint16(b[12:]), nextState: binary.LittleEndian.Uint16(b[14:])}
		if m.version < 2 {
			m.mft2 = binary.LittleEndian.Uint64(b[56:])
		}
		for _, o := range []int{32, 40, 48} {
			m.metaOffsets = append(m.metaOffsets, int64(binary.LittleEndian.Uint64(b[o:])))
		}
		if m.version >= 2 {
			m.hdrSectors = int64(binary.LittleEndian.Uint32(b[28:]))
			m.volHdrOffset = int64(binary.LittleEndian.Uint64(b[56:]))
		}
		h := b[64:]
		msize := int(binary.LittleEndian.Uint32(h))
		hs := int(binary.LittleEndian.Uint32(h[8:]))
		if msize > len(h) || hs < 48 || hs > msize {
			lastErr = errors.New("FVE-Metadaten-Header beschädigt")
			continue
		}
		m.method = binary.LittleEndian.Uint16(h[36:])
		m.datums = parseDatums(h[hs:msize])
		return m, nil
	}
	return nil, lastErr
}

// InspectBitLocker liefert Infos (Schutzarten, Verfahren).
func InspectBitLocker(d disk.Device, off int64) (*BitLockerInfo, error) {
	m, err := readBDEMeta(d, off)
	if err != nil {
		return nil, err
	}
	inf := &BitLockerInfo{Version: m.version, Method: m.method, EncSize: m.encSize}
	for _, x := range m.datums {
		switch {
		case x.etype == 0x0007 && x.vtype == 0x0002:
			inf.Description = utf16str(x.data)
		case x.etype == 0x0002 && x.vtype == 0x0008 && len(x.data) >= 28:
			p := binary.LittleEndian.Uint16(x.data[26:])
			n := protNames[p]
			if n == "" {
				n = fmt.Sprintf("Schutzart 0x%04X", p)
			}
			inf.Protectors = append(inf.Protectors, n)
		}
	}
	return inf, nil
}

func utf16str(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00")
}

// MethodName liefert den Namen des Verschlüsselungsverfahrens.
func MethodName(m uint16) string {
	if n, ok := methodNames[m]; ok {
		return n
	}
	return fmt.Sprintf("0x%04X", m)
}

// OpenBitLocker entsperrt ein BitLocker-Volume (Vista bis Windows 11).
func OpenBitLocker(d disk.Device, off int64, cr Credentials) (*Volume, error) {
	m, err := readBDEMeta(d, off)
	if err != nil {
		return nil, err
	}
	if m.curState == 1 && m.nextState == 1 {
		// vollständig entschlüsselt: Daten liegen im Klartext vor
		return bdeVolume(d, off, m, 0, nil, "keine (Volume ist entschlüsselt)")
	}
	var vmk []byte
	var usedProt string
	tryVMK := func(key []byte, x datum) bool {
		for _, c := range children(x) {
			if c.vtype == 0x0005 {
				if p, err := ccmOpen(key, c); err == nil {
					if k, _, err := keyFromDatum(p); err == nil {
						vmk = k
						return true
					}
				}
			}
		}
		return false
	}
	var bekGUID, bekK []byte
	if cr.BEKFile != "" {
		bekGUID, bekK, err = bekKey(cr.BEKFile)
		if err != nil {
			return nil, err
		}
	}
	var recHash []byte
	if cr.RecoveryPassword != "" {
		if recHash, err = recoveryKeyHash(cr.RecoveryPassword); err != nil {
			return nil, err
		}
	}
	fvek := cr.FVEK
	for _, x := range m.datums {
		if fvek != nil || vmk != nil {
			break
		}
		if x.etype != 0x0002 || x.vtype != 0x0008 || len(x.data) < 28 {
			continue
		}
		prot := binary.LittleEndian.Uint16(x.data[26:])
		var salt []byte
		for _, c := range children(x) {
			if c.vtype == 0x0003 && len(c.data) >= 20 {
				salt = c.data[4:20]
			}
		}
		switch {
		case prot == protClear:
			for _, c := range children(x) {
				if c.vtype == 0x0001 && len(c.data) > 4 && tryVMK(c.data[4:], x) {
					usedProt = protNames[prot]
				}
			}
		case prot == protPassword && cr.Password != "" && salt != nil:
			if tryVMK(stretch(passwordHash(cr.Password), salt), x) {
				usedProt = protNames[prot]
			}
		case prot == protRecovery && recHash != nil && salt != nil:
			if tryVMK(stretch(recHash, salt), x) {
				usedProt = protNames[prot]
			}
		case bekK != nil && bytes.Equal(x.data[:16], bekGUID):
			if tryVMK(bekK, x) {
				usedProt = "Schlüsseldatei (.BEK)"
			}
		}
	}
	method := m.method
	if fvek == nil {
		if vmk == nil {
			inf, _ := InspectBitLocker(d, off)
			p := ""
			if inf != nil {
				p = strings.Join(inf.Protectors, ", ")
			}
			if strings.Contains(p, "ungeschützt") {
				return nil, errors.New("BitLocker angehalten, aber Klarschlüssel nicht nutzbar")
			}
			return nil, fmt.Errorf("%v – vorhandene Schutzarten: %s", ErrWrongKey, p)
		}
		for _, x := range m.datums {
			if x.etype == 0x0003 && x.vtype == 0x0005 {
				p, err := ccmOpen(vmk, x)
				if err != nil {
					return nil, fmt.Errorf("FVEK entschlüsseln: %v", err)
				}
				var meth uint32
				fvek, meth, err = keyFromDatum(p)
				if err != nil {
					return nil, err
				}
				if meth&0xFFFF != 0 {
					method = uint16(meth)
				}
				break
			}
		}
		if fvek == nil {
			return nil, errors.New("FVEK-Eintrag fehlt")
		}
	}
	return bdeVolume(d, off, m, method, fvek, usedProt)
}

type bdeCipher struct {
	method uint16
	fvek   cipher.Block
	tweak  cipher.Block
	xts    crypt.SectorCipher
}

// EncryptSector: nur die Verfahren ohne Diffuser (selbst angelegte Volumes).
func (b *bdeCipher) EncryptSector(data []byte, s uint64) {
	if b.xts != nil {
		b.xts.EncryptSector(data, s)
		return
	}
	iv := make([]byte, 16)
	binary.LittleEndian.PutUint64(iv, s*uint64(len(data)))
	b.fvek.Encrypt(iv, iv)
	cipher.NewCBCEncrypter(b.fvek, iv).CryptBlocks(data, data)
}

// DecryptSector: s ist die Sektornummer im Volume, gezählt in Sektoren des Laufwerks (512 oder 4096 Bytes).
func (b *bdeCipher) DecryptSector(data []byte, s uint64) {
	if b.method == 0 {
		return
	}
	off := s * uint64(len(data))
	switch b.method {
	case 0x8004, 0x8005:
		b.xts.DecryptSector(data, s)
		return
	}
	iv := make([]byte, 16)
	binary.LittleEndian.PutUint64(iv, off)
	b.fvek.Encrypt(iv, iv)
	cipher.NewCBCDecrypter(b.fvek, iv).CryptBlocks(data, data)
	if b.method == 0x8000 || b.method == 0x8001 {
		words := make([]uint32, len(data)/4)
		for i := range words {
			words[i] = binary.LittleEndian.Uint32(data[4*i:])
		}
		crypt.DiffuserBDecrypt(words)
		crypt.DiffuserADecrypt(words)
		for i := range words {
			binary.LittleEndian.PutUint32(data[4*i:], words[i])
		}
		sk := make([]byte, 32)
		e := make([]byte, 16)
		binary.LittleEndian.PutUint64(e, off)
		b.tweak.Encrypt(sk[:16], e)
		e[15] = 0x80
		b.tweak.Encrypt(sk[16:], e)
		for i := range data {
			data[i] ^= sk[i%32]
		}
	}
}

func bdeVolume(d disk.Device, off int64, m *bdeMeta, method uint16, fvek []byte, prot string) (*Volume, error) {
	bc := &bdeCipher{method: method}
	var err error
	plain := fvek == nil
	switch method {
	case 0:
	case 0x8000, 0x8002:
		if len(fvek) < 16 {
			return nil, errors.New("FVEK zu kurz")
		}
		bc.fvek, err = aes.NewCipher(fvek[:16])
		if method == 0x8000 && len(fvek) >= 48 {
			bc.tweak, err = aes.NewCipher(fvek[32:48])
		}
	case 0x8001, 0x8003:
		if len(fvek) < 32 {
			return nil, errors.New("FVEK zu kurz")
		}
		bc.fvek, err = aes.NewCipher(fvek[:32])
		if method == 0x8001 && len(fvek) >= 64 {
			bc.tweak, err = aes.NewCipher(fvek[32:64])
		}
	case 0x8004:
		bc.xts, err = crypt.NewXTS(fvek[:32])
	case 0x8005:
		if len(fvek) < 64 {
			return nil, errors.New("FVEK zu kurz")
		}
		bc.xts, err = crypt.NewXTS(fvek[:64])
	default:
		return nil, fmt.Errorf("Verschlüsselungsverfahren 0x%04X nicht unterstützt", method)
	}
	if err != nil {
		return nil, err
	}
	if !plain && (method == 0x8000 || method == 0x8001) && bc.tweak == nil {
		return nil, errors.New("Diffuser-Schlüssel fehlt")
	}
	bs, err := disk.ReadSectors(d, off, 512)
	if err != nil {
		return nil, err
	}
	size, ss := d.Size()-off, m.sector
	if m.version < 2 {
		ss = 512
	}
	if tot := int64(binary.LittleEndian.Uint64(bs[0x28:])); !m.toGo && tot > 0 && tot < size/ss {
		size = (tot + 1) * ss
	}
	name := "BitLocker"
	if m.toGo {
		name = "BitLocker To Go"
	}
	size = size / ss * ss
	v := &Volume{src: d, off: off, size: size, sectorSize: ss, c: bc, kind: "BitLocker", key: fvek,
		Info: fmt.Sprintf("%s v%d, %s, entsperrt über %s", name, m.version, MethodName(method), prot)}
	if string(bs[0xA0:0xB0]) == bdeEOWGUID {
		v.Info += " – Windows war mit dem Verschlüsseln noch nicht fertig, Teile des Inhalts können unlesbar sein"
	}
	reserved := [][2]int64{}
	for _, mo := range m.metaOffsets {
		if mo > 0 {
			reserved = append(reserved, [2]int64{mo, mo + 64<<10})
		}
	}
	if m.version >= 2 && m.volHdrOffset > 0 && m.hdrSectors > 0 {
		reserved = append(reserved, [2]int64{m.volHdrOffset, m.volHdrOffset + m.hdrSectors*ss})
	}
	for _, x := range m.datums { // Windows 8 und neuer: weiterer Bereich, den BitLocker für sich behält
		if x.etype == 0x000F && x.vtype == 0x000F && len(x.data) >= 92 {
			if o, n := int64(binary.LittleEndian.Uint64(x.data[76:])), int64(binary.LittleEndian.Uint64(x.data[84:])); o > 0 && n > 0 && n <= 1<<20 && o < size {
				reserved = append(reserved, [2]int64{o, o + n})
			}
		}
	}
	v.mapWrite = func(sec int64) (int64, bool) {
		if sec < m.hdrSectors {
			return m.volHdrOffset/ss + sec, true
		}
		for _, r := range reserved {
			if bo := sec * ss; bo >= r[0] && bo < r[1] {
				return 0, false
			}
		}
		return sec, true
	}
	v.mapSector = func(sec int64, buf []byte) (bool, error) {
		bo := sec * ss
		if m.version >= 2 && sec < m.hdrSectors && m.volHdrOffset > 0 {
			// Original-Bootbereich liegt verschlüsselt an der Volume-Header-Position
			src, err := disk.ReadSectors(d, off+m.volHdrOffset+bo, int(ss))
			if err != nil {
				return true, err
			}
			copy(buf, src)
			if !plain {
				bc.DecryptSector(buf, uint64((m.volHdrOffset+bo)/ss))
			}
			return true, nil
		}
		if m.version < 2 && sec == 0 {
			copy(buf[3:11], "NTFS    ")
			binary.LittleEndian.PutUint64(buf[0x38:], m.mft2)
			return true, nil
		}
		if m.version < 2 && sec < 16 {
			return true, nil // Vista: Bootbereich unverschlüsselt
		}
		if plain {
			return true, nil
		}
		for _, r := range reserved {
			if bo >= r[0] && bo < r[1] {
				for i := range buf {
					buf[i] = 0
				}
				return true, nil
			}
		}
		if m.encSize > 0 && bo >= m.encSize {
			return true, nil // noch nicht verschlüsselter Bereich (Verschlüsselung läuft/angehalten)
		}
		return false, nil
	}
	return v, nil
}
