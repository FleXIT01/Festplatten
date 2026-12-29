package ata

import (
	"encoding/binary"
	"fmt"
)

// IOCTL_STORAGE_PROTOCOL_COMMAND reicht unter Windows (ab 10, Version 1903) ausgewählte NVMe-Befehle durch. Aufbau
// laut winioctl.h: STORAGE_PROTOCOL_COMMAND mit 20 Feldern zu 4 Byte, dahinter der NVMe-Befehl mit 64 Byte.
const (
	ioctlStorageProtocolCommand = 0x002DD3C0
	protocolHead                = 80
	protocolNVMeLen             = 64
	protocolStatusOK            = 1
	protocolStatusUnsupported   = 0xFF
)

// selfTestCommand baut die Anfrage für den Befehl Device Self-test (Opcode 14h). Er überträgt keine Daten.
func selfTestCommand(code uint32) []byte {
	b := make([]byte, protocolHead+protocolNVMeLen)
	put := func(field int, v uint32) { binary.LittleEndian.PutUint32(b[field*4:], v) }
	put(0, 1)                       // Version
	put(1, protocolHead+4)          // Length = sizeof(STORAGE_PROTOCOL_COMMAND)
	put(2, 3)                       // ProtocolTypeNvme
	put(3, 0x80000000)              // an den Controller, nicht an einen Namensraum
	put(6, protocolNVMeLen)         // CommandLength
	put(10, 30)                     // TimeOutValue in Sekunden
	put(14, 1)                      // Admin-Befehl
	put(protocolHead/4, 0x14)       // CDW0: Opcode
	put(protocolHead/4+1, 1<<32-1)  // NSID: alle Namensräume
	put(protocolHead/4+10, code&15) // CDW10: 1 = kurz, 2 = lang, 15 = abbrechen
	return b
}

// protocolResult wertet ReturnStatus und ErrorCode der Antwort aus.
func protocolResult(b []byte) error {
	if len(b) < protocolHead {
		return fmt.Errorf("NVMe-Abfrage: ungültige Antwort")
	}
	switch st := binary.LittleEndian.Uint32(b[16:]); st {
	case protocolStatusOK:
		return nil
	case protocolStatusUnsupported:
		return ErrUnsupported
	default:
		return fmt.Errorf("Das Laufwerk hat den Selbsttest abgelehnt (Windows-Status %d, Fehler 0x%X)", st, binary.LittleEndian.Uint32(b[20:]))
	}
}
