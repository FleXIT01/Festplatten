package fde

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// vcMaxPassword: längstes Kennwort (Bytes), das VeraCrypt annimmt.
const vcMaxPassword = 128

// CreateVeraCrypt legt eine VeraCrypt-Containerdatei mit AES an, siehe CreateVeraCryptOpts.
func CreateVeraCrypt(path string, pw []byte, size int64) error {
	return CreateVeraCryptOpts(path, pw, size, "AES")
}

// CreateVeraCryptOpts legt einen leeren VeraCrypt-Container an (siehe CreateVeraCryptFile) und schließt ihn.
func CreateVeraCryptOpts(path string, pw []byte, size int64, cipher string) error {
	v, err := CreateVeraCryptFile(path, pw, size, cipher)
	if err != nil {
		return err
	}
	if err = v.Fill(nil, nil); err == nil {
		err = v.Sync()
	}
	if e := v.Close(); err == nil {
		err = e
	}
	return err
}

// CreateVeraCryptFile legt eine VeraCrypt-Containerdatei an, die das echte VeraCrypt öffnen kann, und liefert
// sie beschreibbar geöffnet. Verfahren: AES, Serpent, Twofish, Camellia oder eine der Kaskaden, die das echte
// VeraCrypt anlegt (siehe VeraCryptCipherNames(true)); XTS-Modus, PBKDF2-HMAC-SHA-512 mit 500000 Iterationen.
func CreateVeraCryptFile(path string, pw []byte, size int64, cipher string) (*Volume, error) {
	if _, err := vcCreateCheck(pw, size&^511, cipher); err != nil { // vor dem Anlegen der Datei
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) // wie LUKS2: nur für den Besitzer
	if err != nil {
		return nil, err
	}
	err = f.Truncate(size &^ 511) // 512er-Vielfaches
	if e := f.Close(); err == nil {
		err = e
	}
	var d disk.Device
	if err == nil {
		d, err = disk.Open(path, disk.OpenOptions{Write: true})
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	v, err := FormatVeraCryptDevice(d, pw, cipher)
	if err != nil {
		d.Close()
		os.Remove(path)
		return nil, err
	}
	return v, nil
}

func vcCreateCheck(pw []byte, size int64, cipher string) (vcEA, error) {
	if cipher == "" {
		cipher = "AES"
	}
	ea, ok := vcEAByName(cipher)
	if !ok || !ea.create {
		return ea, fmt.Errorf("VeraCrypt legt das Verfahren %q nicht an (möglich: %v)", cipher, VeraCryptCipherNames(true))
	}
	if len(pw) == 0 {
		return ea, fmt.Errorf("kein Kennwort angegeben")
	}
	if len(pw) > vcMaxPassword {
		return ea, fmt.Errorf("Kennwort zu lang – VeraCrypt nimmt höchstens %d Bytes", vcMaxPassword)
	}
	const hdrArea = 2 * vcHiddenHeaderOffset
	if size < 3*hdrArea {
		return ea, fmt.Errorf("VeraCrypt-Container braucht mindestens %d Bytes", 3*hdrArea)
	}
	return ea, nil
}

// FormatVeraCryptDevice legt auf einem geöffneten, beschreibbaren Laufwerk (Partition, Datei) ein normales
// VeraCrypt-Volume an und liefert es beschreibbar zurück: Haupt- und Sicherungskopf mit je eigenem Salz und
// denselben Hauptschlüsseln, der Rest der beiden Kopfbereiche ist Zufall. Der Datenbereich bleibt unberührt –
// alte Daten stehen dort noch, bis sie überschrieben sind (siehe Volume.Fill).
//
// Das Kopfformat ist dasselbe, das der (gegen echtes VeraCrypt geprüfte) Leser liest.
func FormatVeraCryptDevice(d disk.Device, pw []byte, cipher string) (*Volume, error) {
	size := d.Size() &^ 511
	ea, err := vcCreateCheck(pw, size, cipher)
	if err != nil {
		return nil, err
	}
	const hdrArea = 2 * vcHiddenHeaderOffset // 131072: Kopf und Platz für den Kopf eines versteckten Volumes
	ss := d.SectorSize()
	if ss < 512 {
		ss = 512
	}
	dataLen := size - 2*hdrArea
	mk := randB(2 * ea.keySize()) // Hauptschlüssel: Daten- + Tweak-Schlüssel aller Chiffren
	h := make([]byte, vcEncHeaderSize)
	copy(h[0:4], "VERA")
	binary.BigEndian.PutUint16(h[4:6], 5) // Formatversion
	// Mindestprogrammversion: Steht hier weniger als 1.0b, hält VeraCrypt unter Windows das Volume für das alte
	// Format und sucht die Daten gleich hinter dem Kopf (Ntvol.c, LegacyVolume) – das Laufwerk erscheint als RAW.
	binary.BigEndian.PutUint16(h[6:8], 0x010b)
	binary.BigEndian.PutUint64(h[36:44], uint64(dataLen))
	binary.BigEndian.PutUint64(h[44:52], hdrArea)
	binary.BigEndian.PutUint64(h[52:60], uint64(dataLen))
	binary.BigEndian.PutUint32(h[64:68], uint32(ss))
	copy(h[192:192+len(mk)], mk)
	binary.BigEndian.PutUint32(h[8:12], crc32.ChecksumIEEE(h[192:448]))
	binary.BigEndian.PutUint32(h[188:192], crc32.ChecksumIEEE(h[0:188]))

	// Zuerst der Sicherungskopf am Ende, dann der Hauptkopf. In einem Stück geschrieben: Laufwerke nehmen
	// unter Windows und macOS nur ganze Sektoren.
	for _, off := range []int64{size - hdrArea, 0} {
		b := disk.AlignedBuf(hdrArea)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		x, err := ea.fromKey(crypt.PBKDF2(sha512.New, pw, b[:vcSaltSize], 500000, 2*ea.keySize()))
		if err != nil {
			return nil, err
		}
		enc := b[vcSaltSize : vcSaltSize+vcEncHeaderSize]
		copy(enc, h)
		x.EncryptSector(enc, 0) // Dateneinheit 0, Blöcke 0..27
		if _, err := d.WriteAt(b, off); err != nil {
			return nil, err
		}
	}
	if err := d.Sync(); err != nil {
		return nil, err
	}
	c, err := ea.fromKey(mk)
	if err != nil {
		return nil, err
	}
	return &Volume{key: mk, src: d, off: hdrArea, size: dataLen, sectorSize: vcDataUnit, ivOffset: hdrArea / vcDataUnit, c: c,
		kind: "veracrypt", Hash: "sha512", cipher: ea.Name(), rw: true, Info: fmt.Sprintf("VeraCrypt (%s-XTS, SHA-512)", ea.Name())}, nil
}

// Fill überschreibt den ganzen Datenbereich mit verschlüsselten Nullen: Alte Daten sind danach weg, und von
// außen ist nicht zu sehen, wie viel belegt ist. progress bekommt die geschriebenen Bytes je Schritt.
func (v *Volume) Fill(progress func(int64), stop func() bool) error {
	b := make([]byte, 4<<20)
	for off := int64(0); off < v.size; {
		if stop != nil && stop() {
			return fmt.Errorf("abgebrochen")
		}
		n := v.size - off
		if n > int64(len(b)) {
			n = int64(len(b))
		}
		if _, err := v.WriteAt(b[:n], off); err != nil {
			return err
		}
		off += n
		if progress != nil {
			progress(n)
		}
	}
	return nil
}

// Reopen öffnet ein selbst angelegtes Volume noch einmal nur mit dem Kennwort (Gegenprobe, nur lesend).
func (v *Volume) Reopen(pw []byte) (*Volume, error) {
	if v.kind == "veracrypt" {
		o := VeraCryptOptions{Hash: v.Hash, Cipher: v.cipher}
		return OpenVeraCryptOpts(v.src, 0, pw, false, o)
	}
	if v.kind == "BitLocker" {
		return OpenBitLocker(v.src, v.off, Credentials{Password: string(pw)})
	}
	return OpenLUKS(v.src, 0, pw)
}
