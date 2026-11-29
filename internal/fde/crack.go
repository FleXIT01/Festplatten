package fde

import (
	"encoding/hex"
	"fmt"

	"github.com/flexit01/festplatten/internal/disk"
)

// PasswordHash liefert einen Kennwort-Hash zum Auslagern an GPU-Werkzeuge (Hashcat/John).
// BitLocker: Format von Hashcat-Modus 22100 ($bitlocker$). LUKS: nicht unterstützt (LUKS2/Argon2 ist
// speicherhart und von GPU-Werkzeugen kaum beschleunigbar – „fpt crack“ direkt verwenden).
func PasswordHash(d disk.Device, off int64) (string, error) {
	if IsBitLocker(d, off) {
		return bitlockerHash(d, off)
	}
	if IsLUKS(d, off) {
		return "", fmt.Errorf("LUKS: kein GPU-Hash-Export (Argon2 ist speicherhart) – „fpt crack“ direkt oder cryptsetup verwenden")
	}
	return "", fmt.Errorf("kein unterstützter Container bei Offset %d", off)
}

// bitlockerHash baut die $bitlocker$-Zeichenkette (Typ 0 = Kennwort) aus Stretch-Salt und AES-CCM-VMK.
func bitlockerHash(d disk.Device, off int64) (string, error) {
	m, err := readBDEMeta(d, off)
	if err != nil {
		return "", err
	}
	for _, x := range m.datums {
		if x.etype != 0x0002 || x.vtype != 0x0008 || len(x.data) < 28 {
			continue
		}
		// Nur kennwortbasierte VMK (Schutzart 0x2000)
		prot := uint16(x.data[26]) | uint16(x.data[27])<<8
		if prot != 0x2000 {
			continue
		}
		var salt []byte
		var ccm *datum
		for _, c := range children(x) {
			if c.vtype == 0x0003 && len(c.data) >= 20 {
				salt = c.data[4:20]
			}
			if c.vtype == 0x0005 && len(c.data) >= 12+16 {
				cc := c
				ccm = &cc
			}
		}
		if salt == nil || ccm == nil {
			continue
		}
		nonce := ccm.data[:12]
		payload := ccm.data[12:] // 16 Byte MAC + verschlüsselter VMK
		const iterations = 0x100000
		return fmt.Sprintf("$bitlocker$0$%d$%s$%d$%d$%s$%d$%s",
			len(salt), hex.EncodeToString(salt), iterations,
			len(nonce), hex.EncodeToString(nonce), len(payload), hex.EncodeToString(payload)), nil
	}
	return "", fmt.Errorf("kein kennwortgeschützter Schlüsselplatz gefunden (nur Wiederherstellungsschlüssel/TPM?)")
}
