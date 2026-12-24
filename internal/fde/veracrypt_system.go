package fde

import (
	"encoding/binary"
	"fmt"

	"github.com/flexit01/festplatten/internal/disk"
)

// VeraCrypt-Systemverschlüsselung (verschlüsseltes Windows-Bootlaufwerk mit Vorstart-Anmeldung).
//
// Laut VeraCrypt-Quelltext (Boot/Windows/BootCommon.h, Driver/DriveFilter.c, EncryptedIoQueue.c):
//   - Der Kopf liegt in Sektor 62 des Laufwerks (TC_BOOT_VOLUME_HEADER_SECTOR = 63−1, Byte 31744),
//     bei BIOS/MBR- wie bei EFI/GPT-Start; Aufbau wie bei Containern (64 Byte Salz, 448 Byte
//     verschlüsselt), mit gesetztem Kopf-Flag 1 (TC_HEADER_FLAG_ENCRYPTED_SYSTEM).
//   - Verschlüsselt ist der Bereich [EncryptedAreaStart, +EncryptedAreaLength) des Laufwerks – eine
//     Partition oder (fast) das ganze Laufwerk. Ist die Verschlüsselung noch nicht fertig, ist der
//     Rest des geplanten Bereichs (VolumeSize) noch Klartext.
//   - Die XTS-Dateneinheit ist die absolute Sektornummer auf dem Laufwerk (Byte-Position / 512).
//   - Schlüsselableitung mit den Boot-Rundenzahlen (vcIterations), kein Argon2id; beim BIOS-Start
//     nur SHA-256 oder BLAKE2s, beim EFI-Start alle PBKDF2-Varianten.
//
// fpt liefert das ganze Laufwerk als Gerät: Partitionstabelle, Bootbereich und unverschlüsselte
// Partitionen unverändert, der verschlüsselte Bereich entschlüsselt – damit funktionieren
// Partitionsauswahl, Undelete, Abbilder usw. wie bei einem unverschlüsselten Laufwerk.
// Nicht unterstützt: verstecktes Betriebssystem, TrueCrypt-Systemverschlüsselung (RIPEMD-160).
const (
	vcSysHeaderOffset = 62 * 512
	vcFlagSystem      = 1
)

// HasBootSignature: Sektor 0 trägt 0x55AA (MBR bzw. Schutz-MBR einer GPT) – Voraussetzung für ein
// Bootlaufwerk und damit für eine Systemverschlüsselung.
func HasBootSignature(d disk.Device) bool {
	b, err := disk.ReadSectors(d, 0, 512)
	if err != nil || len(b) < 512 {
		return false
	}
	return b[510] == 0x55 && b[511] == 0xAA
}

// OpenVeraCryptSystem öffnet ein mit VeraCrypt systemverschlüsseltes Laufwerk (d = ganzes Laufwerk
// bzw. dessen Abbild). Ergebnis ist das ganze Laufwerk mit entschlüsseltem Systembereich.
func OpenVeraCryptSystem(d disk.Device, pw []byte, o VeraCryptOptions) (*Volume, error) {
	if d.Size() < vcSysHeaderOffset+512 {
		return nil, fmt.Errorf("zu klein für ein Bootlaufwerk")
	}
	r, err := vcFindHeader(d, []vcCand{{off: vcSysHeaderOffset, system: true}}, pw, o)
	if err != nil {
		return nil, err
	}
	return vcSystemVolume(d, r)
}

// vcSystemVolume baut aus dem Kopf in Sektor 62 das Laufwerk mit entschlüsseltem Systembereich.
func vcSystemVolume(d disk.Device, r *vcHeader) (*Volume, error) {
	buf, prf, ea := r.buf, r.prf, r.ea
	be64 := func(i int) int64 { return int64(binary.BigEndian.Uint64(buf[i:])) }
	volSize, encStart, encLen := be64(36), be64(44), be64(52)
	flags := binary.BigEndian.Uint32(buf[60:64])
	if flags&vcFlagSystem == 0 {
		return nil, fmt.Errorf("der VeraCrypt-Kopf in Sektor 62 ist keine Systemverschlüsselung")
	}
	size := d.Size()
	if encStart < 0 || encLen < 0 || volSize < 0 || encStart%vcDataUnit != 0 || encLen%vcDataUnit != 0 ||
		encStart > size || encLen > 1<<62-encStart {
		return nil, fmt.Errorf("VeraCrypt-Systemkopf unplausibel (Bereich %d+%d, Laufwerk %d Byte)", encStart, encLen, size)
	}
	// Ein Abbild kann kürzer sein als das Laufwerk, das der Kopf beschreibt (abgebrochene oder nur
	// teilweise Sicherung) – dann wird entschlüsselt, was vorhanden ist.
	short := ""
	if encLen > size-encStart {
		short = fmt.Sprintf("; Abbild kürzer als das Laufwerk laut Kopf (%s)", siBytes(encStart+encLen))
	}
	mk := buf[192 : 192+2*ea.keySize()]
	dc, err := ea.fromKey(mk)
	if err != nil {
		return nil, err
	}
	encEnd := encStart + encLen
	state := "vollständig verschlüsselt"
	if encLen == 0 {
		state = "Verschlüsselung noch nicht begonnen"
	} else if volSize > encLen {
		state = fmt.Sprintf("erst zu %d %% verschlüsselt (Rest noch Klartext)", encLen*100/volSize)
	}
	v := &Volume{
		src: d, off: 0, size: size, sectorSize: vcDataUnit, ivOffset: 0, c: dc, kind: "veracrypt-system",
		key: append([]byte(nil), mk...), Hash: prf.key,
		// Außerhalb des verschlüsselten Bereichs (MBR/GPT, Bootlader, andere Partitionen) unverändert lassen.
		mapSector: func(sec int64, _ []byte) (bool, error) {
			pos := sec * vcDataUnit
			return pos < encStart || pos >= encEnd, nil
		},
		Info: fmt.Sprintf("VeraCrypt-Systemverschlüsselung (%s-XTS, %s), Bereich ab Byte %d, %s – %s%s",
			ea.Name(), prf.name, encStart, siBytes(encLen), state, short),
	}
	return v, nil
}

// VeraCryptSystemKeyArea: der Kopf in Sektor 62 trägt das einzige Salz der Systemverschlüsselung
// auf dem Laufwerk. Achtung: Eine VeraCrypt-Rettungs-CD/-USB enthält eine Kopie des Kopfes.
func VeraCryptSystemKeyArea() KeyArea {
	return KeyArea{vcSysHeaderOffset, 512, "VeraCrypt-Systemkopf (Sektor 62, mit Salz)"}
}
