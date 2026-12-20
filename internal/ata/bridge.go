package ata

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// NVMe-SSDs in USB-Gehäusen: Der Brückenchip im Gehäuse übersetzt USB auf PCIe. Das Betriebssystem
// sieht nur ein SCSI-Gerät; NVMe-Verwaltungsbefehle (Identify, SMART-/Health-Log) kommen nur über
// herstellereigene SCSI-Befehle durch. Unterstützt werden die drei verbreiteten Chip-Familien.
// Die Befehlsformate sind öffentlich dokumentiert (u. a. in smartmontools, scsinvme.cpp); die USB-
// Kennungen stammen aus der dortigen Laufwerksdatenbank. Es werden nur lesende Befehle geschickt.

// Bridge ist die Art des USB-NVMe-Brückenchips.
type Bridge int

const (
	BridgeNone    Bridge = iota
	BridgeJMicron        // JMS583, JMS581 (Befehl im 512-Byte-Kopf über ATA PASS-THROUGH(12))
	BridgeASMedia        // ASM2362, ASM2364 (Befehl 0xE6, nur Identify und Get Log Page)
	BridgeRealtek        // RTL9210, RTL9211, RTL9220 (Befehl 0xE4, nur Identify und Get Log Page)
)

func (b Bridge) String() string {
	switch b {
	case BridgeJMicron:
		return "JMicron"
	case BridgeASMedia:
		return "ASMedia"
	case BridgeRealtek:
		return "Realtek"
	}
	return ""
}

type usbBridge struct {
	vid, pid uint16
	b        Bridge
	name     string
}

// Bekannte Gehäuse und Brückenchips (USB-Hersteller:Produkt).
var usbBridges = []usbBridge{
	{0x152d, 0x0583, BridgeJMicron, "JMicron JMS583"},
	{0x152d, 0xa583, BridgeJMicron, "JMicron JMS583"},
	{0x152d, 0xb581, BridgeJMicron, "JMicron JMS581"},
	{0x30de, 0x1000, BridgeJMicron, "KIOXIA EXCERIA PLUS (JMicron)"},
	{0x174c, 0x2362, BridgeASMedia, "ASMedia ASM2362"},
	{0x174c, 0x2364, BridgeASMedia, "ASMedia ASM2364"},
	{0x04e8, 0x4001, BridgeASMedia, "Samsung Portable SSD T7 (ASMedia)"},
	{0x04e8, 0x61fb, BridgeASMedia, "Samsung Portable SSD T7 Shield (ASMedia)"},
	{0x04e8, 0x61fd, BridgeASMedia, "Samsung Portable SSD T9 (ASMedia)"},
	{0x0781, 0x55ae, BridgeASMedia, "SanDisk Extreme (ASMedia)"},
	{0x0b05, 0x1932, BridgeASMedia, "ASUS ROG Strix Arion (ASMedia)"},
	{0x0bc2, 0xaa1a, BridgeASMedia, "Seagate FireCuda Gaming SSD (ASMedia)"},
	{0x1058, 0x266e, BridgeASMedia, "WD Elements SE SSD (ASMedia)"},
	{0x0411, 0x039d, BridgeASMedia, "Buffalo SSD-PSTA/N (ASMedia)"},
	{0x0bda, 0x9210, BridgeRealtek, "Realtek RTL9210"},
	{0x0bda, 0x9211, BridgeRealtek, "Realtek RTL9211"},
	{0x2eb9, 0x9211, BridgeRealtek, "Realtek RTL9211"},
	{0x0bda, 0x9220, BridgeRealtek, "Realtek RTL9220"},
	{0x1de1, 0xe101, BridgeRealtek, "Actions AM8180 (Realtek)"},
}

// BridgeByUSBID ordnet eine USB-Kennung einem Brückenchip zu.
func BridgeByUSBID(vid, pid uint16) (Bridge, string) {
	for _, u := range usbBridges {
		if u.vid == vid && u.pid == pid {
			return u.b, u.name
		}
	}
	return BridgeNone, ""
}

// usbIDFunc liefert die USB-Kennung des Gehäuses zu einem Gerät (systemabhängig, siehe bridge_*.go).
var usbIDFunc = usbIDOf

// DetectBridge erkennt den Brückenchip eines USB-Laufwerks anhand der USB-Kennung.
func DetectBridge(d disk.Device) (Bridge, string) {
	if simFor(d.Fd()) != nil {
		if b, ok := simFor(d.Fd()).(interface{ SimBridge() (Bridge, string) }); ok {
			return b.SimBridge()
		}
		return BridgeNone, ""
	}
	if d.IsFile() {
		return BridgeNone, ""
	}
	vid, pid, ok := usbIDFunc(d.Path())
	if !ok {
		return BridgeNone, ""
	}
	return BridgeByUSBID(vid, pid)
}

const bridgeTimeout = 10 * time.Second

// bridgeAdmin schickt einen lesenden NVMe-Verwaltungsbefehl (Identify, Get Log Page) über den Brückenchip.
func bridgeAdmin(fd uintptr, b Bridge, op byte, nsid, cdw10, cdw12, cdw13 uint32, buf []byte) error {
	if op != 0x06 && op != 0x02 {
		return fmt.Errorf("Befehl 0x%02x über USB-Brücke nicht vorgesehen: %w", op, ErrUnsupported)
	}
	switch b {
	case BridgeASMedia, BridgeRealtek:
		if op == 0x06 && !(cdw10 == 1 || (cdw10 == 0 && nsid == 1)) {
			return fmt.Errorf("Identify CNS %d über %s nicht möglich: %w", cdw10, b, ErrUnsupported)
		}
		var cdb [16]byte
		size := len(buf)
		if b == BridgeASMedia {
			hi := cdw10 >> 16
			cdb[0], cdb[1], cdb[3] = 0xe6, op, byte(cdw10)
			cdb[6], cdb[7] = byte(hi>>8), byte(hi)
			binary.BigEndian.PutUint32(cdb[8:], cdw13)
			binary.BigEndian.PutUint32(cdb[12:], cdw12)
		} else {
			if op == 0x02 && size > 512 { // mehr liefert der Chip nicht zuverlässig (alte Daten)
				size = 512
			}
			if cdw12 != 0 || cdw13 != 0 {
				return fmt.Errorf("Versatz im Protokoll über Realtek nicht möglich: %w", ErrUnsupported)
			}
			cdb[0] = 0xe4
			binary.LittleEndian.PutUint16(cdb[1:], uint16(size))
			cdb[3], cdb[4] = op, byte(cdw10)
		}
		for i := range buf {
			buf[i] = 0
		}
		_, st, err := scsiCmd(fd, cdb[:], DirIn, buf[:size], bridgeTimeout)
		if err != nil {
			return err
		}
		if st != 0 {
			return fmt.Errorf("%s-Brücke lehnt den Befehl ab (SCSI-Status 0x%02x)", b, st)
		}
		return nil
	case BridgeJMicron:
		const sig = 0x454d564e // "NVME", little endian
		hdr := func(proto byte, n int) []byte {
			c := make([]byte, 12)
			c[0], c[1] = 0xa1, 0x80|proto // ATA PASS-THROUGH(12), Verwaltungsbefehl
			c[3], c[4], c[5] = byte(n>>16), byte(n>>8), byte(n)
			return c
		}
		// Selbsttest-Protokoll: größere Anfragen lassen den Chip hängen (bekannter Fehler)
		if op == 0x02 && cdw10&0xff == 0x06 && len(buf) > 0x218 {
			cdw10 = 0x06 | uint32(0x218/4-1)<<16
			buf = buf[:0x218]
		}
		cmd := make([]byte, 512)
		le := binary.LittleEndian
		le.PutUint32(cmd[0:], sig)
		le.PutUint32(cmd[8:], uint32(op))
		le.PutUint32(cmd[12:], nsid)
		le.PutUint32(cmd[48:], cdw10)
		le.PutUint32(cmd[56:], cdw12)
		le.PutUint32(cmd[60:], cdw13)
		if _, st, err := scsiCmd(fd, hdr(0x0, 512), DirOut, cmd, bridgeTimeout); err != nil || st != 0 {
			return bridgeErr(b, "Befehl", st, err)
		}
		for i := range buf {
			buf[i] = 0
		}
		if _, st, err := scsiCmd(fd, hdr(0x2, len(buf)), DirIn, buf, bridgeTimeout); err != nil || st != 0 {
			return bridgeErr(b, "Daten", st, err)
		}
		rep := make([]byte, 512)
		if _, st, err := scsiCmd(fd, hdr(0xf, 512), DirIn, rep, bridgeTimeout); err != nil || st != 0 {
			return bridgeErr(b, "Antwort", st, err)
		}
		if le.Uint32(rep[0:]) != sig {
			return fmt.Errorf("JMicron-Brücke: unerwartete Antwort")
		}
		if status := le.Uint32(rep[20:]) >> 17; status != 0 {
			t, _ := nvmeLogStatus(int(status>>8)&7, int(status&0xff))
			return fmt.Errorf("NVMe-Status über JMicron-Brücke: %s", t)
		}
		return nil
	}
	return fmt.Errorf("keine USB-NVMe-Brücke: %w", ErrUnsupported)
}

func bridgeErr(b Bridge, phase string, st byte, err error) error {
	if err != nil {
		return fmt.Errorf("%s-Brücke (%s): %v", b, phase, err)
	}
	return fmt.Errorf("%s-Brücke (%s): SCSI-Status 0x%02x", b, phase, st)
}

func bridgeGetLog(fd uintptr, b Bridge, lid byte, size int) ([]byte, error) {
	buf := make([]byte, size)
	cdw10 := uint32(lid) | uint32(size/4-1)<<16
	if err := bridgeAdmin(fd, b, 0x02, 0xffffffff, cdw10, 0, 0, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// BridgeIdentifyController liest Identify Controller über den Brückenchip.
func BridgeIdentifyController(d disk.Device, b Bridge) (*NVMeController, error) {
	buf := make([]byte, 4096)
	if err := bridgeAdmin(d.Fd(), b, 0x06, 0, 1, 0, 0, buf); err != nil {
		return nil, err
	}
	c := ParseNVMeController(buf)
	// Plausibilität: Ein Brückenchip ohne NVMe-Unterstützung liefert Nullen oder Unsinn
	if c.Model == "" || strings.IndexFunc(c.Model, func(r rune) bool { return r < 0x20 || r > 0x7e }) >= 0 {
		return nil, fmt.Errorf("%s-Brücke liefert keine NVMe-Kennung", b)
	}
	return c, nil
}

// BridgeReadSMART liest das Health-Log über den Brückenchip.
func BridgeReadSMART(d disk.Device, b Bridge) (*NVMeSMART, error) {
	buf, err := bridgeGetLog(d.Fd(), b, 0x02, 512)
	if err != nil {
		return nil, err
	}
	return ParseNVMeSMART(buf), nil
}

// BridgeErrorLog liest bis zu n Einträge des Fehlerprotokolls über den Brückenchip.
func BridgeErrorLog(d disk.Device, b Bridge, n int) ([]NVMeErrorEntry, error) {
	if n < 1 {
		n = 1
	}
	if n > 64 {
		n = 64
	}
	if b == BridgeRealtek && n > 8 { // höchstens 512 Byte
		n = 8
	}
	buf, err := bridgeGetLog(d.Fd(), b, 0x01, 64*n)
	if err != nil {
		return nil, err
	}
	return ParseNVMeErrorLog(buf), nil
}
