package ata

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// ---------- Transport: IF-SEND / IF-RECV ----------

// secRecv liest Daten des Sicherheitsprotokolls (proto, comID) – je nach Gerät
// über NVMe Security Receive, ATA TRUSTED RECEIVE oder SCSI SECURITY PROTOCOL IN.
func secRecv(d disk.Device, mode string, proto byte, comID uint16, n int) ([]byte, error) {
	buf := make([]byte, n)
	switch mode {
	case "nvme":
		_, err := NVMeAdmin(d.Fd(), &NVMeCmd{Opcode: 0x82, Cdw10: uint32(proto)<<24 | uint32(comID)<<8, Cdw11: uint32(n), Data: buf, Timeout: 30 * time.Second})
		return buf, err
	case "ata":
		blocks := n / 512
		r := &Regs{Command: 0x5C, Feature: uint16(proto), Count: uint16(blocks & 0xff), LBA: uint64(blocks>>8)&0xff | uint64(comID)<<8, Device: 0x40}
		return buf, ataCmd(d.Fd(), r, false, DirIn, buf, 30*time.Second, false)
	}
	cdb := make([]byte, 12)
	cdb[0], cdb[1] = 0xA2, proto
	binary.BigEndian.PutUint16(cdb[2:], comID)
	binary.BigEndian.PutUint32(cdb[6:], uint32(n))
	_, err := SCSI(d.Fd(), cdb, DirIn, buf, 30*time.Second)
	return buf, err
}

func secSend(d disk.Device, mode string, proto byte, comID uint16, data []byte) error {
	switch mode {
	case "nvme":
		_, err := NVMeAdmin(d.Fd(), &NVMeCmd{Opcode: 0x81, Cdw10: uint32(proto)<<24 | uint32(comID)<<8, Cdw11: uint32(len(data)), Data: data, Timeout: 30 * time.Second})
		return err
	case "ata":
		blocks := len(data) / 512
		r := &Regs{Command: 0x5E, Feature: uint16(proto), Count: uint16(blocks & 0xff), LBA: uint64(blocks>>8)&0xff | uint64(comID)<<8, Device: 0x40}
		return ataCmd(d.Fd(), r, false, DirOut, data, 30*time.Second, false)
	}
	cdb := make([]byte, 12)
	cdb[0], cdb[1] = 0xB5, proto
	binary.BigEndian.PutUint16(cdb[2:], comID)
	binary.BigEndian.PutUint32(cdb[6:], uint32(len(data)))
	_, err := SCSI(d.Fd(), cdb, DirOut, data, 30*time.Second)
	return err
}

func secMode(d disk.Device) string {
	if _, err := NVMeIdentifyController(d); err == nil {
		if _, err := NVMeAdmin(d.Fd(), &NVMeCmd{Opcode: 0x82, Cdw10: 0, Cdw11: 512, Data: make([]byte, 512), Timeout: 5 * time.Second}); errors.Is(err, ErrUnsupported) {
			return "scsi" // z. B. Windows: SCSI-Übersetzung des NVMe-Treibers
		}
		return "nvme"
	}
	if _, err := IdentifyATA(d); err == nil {
		return "ata"
	}
	return "scsi"
}

// ---------- Level-0-Discovery ----------

// OpalInfo fasst die Discovery zusammen.
type OpalInfo struct {
	SSC            []string `json:"ssc"`
	BaseComID      uint16   `json:"base_comid"`
	LockingSupport bool     `json:"locking_supported"`
	LockingEnabled bool     `json:"locking_enabled"`
	Locked         bool     `json:"locked"`
	MediaEncrypt   bool     `json:"media_encryption"`
	MBREnabled     bool     `json:"mbr_shadow_enabled"`
	MBRDone        bool     `json:"mbr_done"`
	Transport      string   `json:"transport"`
}

// ParseDiscovery wertet eine Level-0-Discovery-Antwort aus.
func ParseDiscovery(b []byte) (*OpalInfo, error) {
	if len(b) < 48 {
		return nil, errors.New("Discovery-Antwort zu kurz")
	}
	total := int(binary.BigEndian.Uint32(b)) + 4
	if total > len(b) {
		total = len(b)
	}
	inf := &OpalInfo{}
	names := map[uint16]string{0x0100: "Enterprise", 0x0200: "Opal 1.0", 0x0201: "Opalite", 0x0202: "Pyrite 1.0", 0x0203: "Opal 2.0",
		0x0301: "Pyrite 1.0", 0x0302: "Pyrite 2.0", 0x0303: "Pyrite 2.0", 0x0304: "Ruby", 0x0305: "Key Per I/O"}
	for p := 48; p+4 <= total; {
		code := binary.BigEndian.Uint16(b[p:])
		l := int(b[p+3])
		if p+4+l > total {
			break
		}
		f := b[p+4 : p+4+l]
		switch {
		case code == 0x0002 && l >= 1:
			inf.LockingSupport = f[0]&1 != 0
			inf.LockingEnabled = f[0]&2 != 0
			inf.Locked = f[0]&4 != 0
			inf.MediaEncrypt = f[0]&8 != 0
			inf.MBREnabled = f[0]&16 != 0
			inf.MBRDone = f[0]&32 != 0
		case names[code] != "":
			inf.SSC = append(inf.SSC, names[code])
			if l >= 2 && inf.BaseComID == 0 {
				inf.BaseComID = binary.BigEndian.Uint16(f)
			}
		}
		p += 4 + l
	}
	if len(inf.SSC) == 0 {
		return inf, errors.New("Laufwerk meldet kein TCG-Sicherheitsprofil (kein Opal/Enterprise/Pyrite)")
	}
	return inf, nil
}

// OpalDiscovery führt Level-0-Discovery aus.
func OpalDiscovery(d disk.Device) (*OpalInfo, error) {
	if d.IsFile() {
		return nil, ErrUnsupported
	}
	mode := secMode(d)
	b, err := secRecv(d, mode, 0x01, 0x0001, 2048)
	if err != nil {
		return nil, fmt.Errorf("Laufwerk unterstützt keine TCG-Sicherheitsbefehle (kein Opal/SED) – %s: %v", mode, err)
	}
	inf, err := ParseDiscovery(b)
	if inf != nil {
		inf.Transport = mode
	}
	return inf, err
}

// ---------- TCG-Token-Kodierung ----------

const (
	tStartList  = 0xF0
	tEndList    = 0xF1
	tStartName  = 0xF2
	tEndName    = 0xF3
	tCall       = 0xF8
	tEndOfData  = 0xF9
	tEndSession = 0xFA
)

// UIDs aus der TCG-Spezifikation.
var (
	uidSMU          = uid(0x00000000000000FF)
	uidAdminSP      = uid(0x0000020500000001)
	uidPSID         = uid(0x000000090001FF01)
	uidStartSession = uid(0x000000000000FF02)
	uidRevert       = uid(0x0000000600000202)
)

func uid(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

type tokens []byte

func (t *tokens) raw(b ...byte) { *t = append(*t, b...) }

func (t *tokens) uint(v uint64) {
	if v < 64 {
		*t = append(*t, byte(v))
		return
	}
	var b []byte
	for x := v; x > 0; x >>= 8 {
		b = append([]byte{byte(x)}, b...)
	}
	*t = append(*t, 0x80|byte(len(b)))
	*t = append(*t, b...)
}

func (t *tokens) bytes(b []byte) {
	switch {
	case len(b) < 16:
		*t = append(*t, 0xA0|byte(len(b)))
	case len(b) < 2048:
		*t = append(*t, 0xD0|byte(len(b)>>8), byte(len(b)))
	default:
		*t = append(*t, 0xE2, byte(len(b)>>16), byte(len(b)>>8), byte(len(b)))
	}
	*t = append(*t, b...)
}

// atom ist ein dekodiertes Token.
type atom struct {
	ctl   byte // 0 = Wert, sonst Steuer-Token
	bytes []byte
	num   uint64
	isNum bool
}

func decodeTokens(b []byte) []atom {
	var out []atom
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c < 0x80: // tiny atom
			out = append(out, atom{num: uint64(c & 0x3F), isNum: true})
			i++
		case c < 0xC0: // short atom
			l := int(c & 0x0F)
			if i+1+l > len(b) {
				return out
			}
			a := atom{bytes: b[i+1 : i+1+l]}
			if c&0x20 == 0 {
				a.isNum = true
				for _, x := range a.bytes {
					a.num = a.num<<8 | uint64(x)
				}
			}
			out = append(out, a)
			i += 1 + l
		case c < 0xE0: // medium atom
			if i+2 > len(b) {
				return out
			}
			l := int(c&0x07)<<8 | int(b[i+1])
			if i+2+l > len(b) {
				return out
			}
			out = append(out, atom{bytes: b[i+2 : i+2+l]})
			i += 2 + l
		case c < 0xF0: // long atom
			if i+4 > len(b) {
				return out
			}
			l := int(b[i+1])<<16 | int(b[i+2])<<8 | int(b[i+3])
			if i+4+l > len(b) {
				return out
			}
			out = append(out, atom{bytes: b[i+4 : i+4+l]})
			i += 4 + l
		default:
			if c != 0xFF {
				out = append(out, atom{ctl: c})
			}
			i++
		}
	}
	return out
}

// methodCall baut einen Methodenaufruf inkl. Statusliste.
func methodCall(invoking, method []byte, args func(*tokens)) []byte {
	var t tokens
	t.raw(tCall)
	t.bytes(invoking)
	t.bytes(method)
	t.raw(tStartList)
	if args != nil {
		args(&t)
	}
	t.raw(tEndList, tEndOfData, tStartList, 0, 0, 0, tEndList)
	return t
}

// packet verpackt Nutzdaten in ComPacket/Packet/SubPacket (auf 512 Byte aufgefüllt).
func packet(comID uint16, tsn, hsn uint32, payload []byte) []byte {
	pl := (len(payload) + 3) &^ 3
	sub := make([]byte, 12+pl)
	binary.BigEndian.PutUint32(sub[8:], uint32(len(payload)))
	copy(sub[12:], payload)
	pk := make([]byte, 24+len(sub))
	binary.BigEndian.PutUint32(pk[0:], tsn)
	binary.BigEndian.PutUint32(pk[4:], hsn)
	binary.BigEndian.PutUint32(pk[20:], uint32(len(sub)))
	copy(pk[24:], sub)
	cp := make([]byte, 20+len(pk))
	binary.BigEndian.PutUint16(cp[4:], comID)
	binary.BigEndian.PutUint32(cp[16:], uint32(len(pk)))
	copy(cp[20:], pk)
	total := (len(cp) + 511) &^ 511
	out := make([]byte, total)
	copy(out, cp)
	return out
}

// unpack liefert TSN, HSN und Nutzdaten einer Antwort.
func unpack(b []byte) (tsn, hsn uint32, payload []byte, outstanding uint32, err error) {
	if len(b) < 56 {
		return 0, 0, nil, 0, errors.New("Antwort zu kurz")
	}
	outstanding = binary.BigEndian.Uint32(b[8:])
	cpl := binary.BigEndian.Uint32(b[16:])
	if cpl == 0 {
		return 0, 0, nil, outstanding, nil
	}
	tsn, hsn = binary.BigEndian.Uint32(b[20:]), binary.BigEndian.Uint32(b[24:])
	sl := int(binary.BigEndian.Uint32(b[20+24+8:]))
	if 56+sl > len(b) {
		return 0, 0, nil, 0, errors.New("Antwortlänge ungültig")
	}
	return tsn, hsn, b[56 : 56+sl], outstanding, nil
}

func (s *opalSession) exchange(req []byte) ([]atom, error) {
	if err := secSend(s.d, s.mode, 0x01, s.comID, packet(s.comID, s.tsn, s.hsn, req)); err != nil {
		return nil, err
	}
	for i := 0; i < 200; i++ {
		b, err := secRecv(s.d, s.mode, 0x01, s.comID, 2048)
		if err != nil {
			return nil, err
		}
		tsn, hsn, pl, outst, err := unpack(b)
		if err != nil {
			return nil, err
		}
		if pl == nil && outst != 0 || pl == nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if s.tsn == 0 {
			s.tsn, s.hsn = tsn, hsn
		}
		return decodeTokens(pl), nil
	}
	return nil, errors.New("keine Antwort vom Laufwerk (Zeitüberschreitung)")
}

type opalSession struct {
	d        disk.Device
	mode     string
	comID    uint16
	tsn, hsn uint32
}

// statusOf liest den Methodenstatus (erstes Element der Statusliste nach EndOfData).
func statusOf(a []atom) (uint64, error) {
	for i := range a {
		if a[i].ctl == tEndOfData && i+2 < len(a) && a[i+1].ctl == tStartList && a[i+2].isNum {
			return a[i+2].num, nil
		}
	}
	return 0, errors.New("Antwort ohne Statusliste")
}

var opalStatus = map[uint64]string{1: "nicht berechtigt (falsche PSID?)", 3: "SP belegt", 4: "SP ausgefallen", 5: "SP deaktiviert",
	6: "SP gefroren", 0x0C: "ungültiger Parameter", 0x12: "Authentifizierung gesperrt (zu viele Versuche – Stromzyklus nötig)", 0x3F: "Fehler"}

// PSIDRevert setzt das Laufwerk mit der aufgedruckten PSID auf Werkszustand
// zurück: alle Daten werden kryptografisch gelöscht, Passwörter entfernt.
func PSIDRevert(d disk.Device, psid string) error {
	inf, err := OpalDiscovery(d)
	if err != nil {
		return err
	}
	psid = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(psid), "-", ""))
	if len(psid) != 32 {
		return fmt.Errorf("PSID muss 32 Zeichen lang sein (steht auf dem Laufwerksetikett)")
	}
	comID := inf.BaseComID
	if comID == 0 {
		comID = 0x07FE
	}
	s := &opalSession{d: d, mode: inf.Transport, comID: comID}
	const hostSession = 105
	start := methodCall(uidSMU, uidStartSession, func(t *tokens) {
		t.uint(hostSession)
		t.bytes(uidAdminSP)
		t.uint(1) // schreibend
		t.raw(tStartName)
		t.uint(0) // HostChallenge
		t.bytes([]byte(psid))
		t.raw(tEndName, tStartName)
		t.uint(3) // HostSigningAuthority
		t.bytes(uidPSID)
		t.raw(tEndName)
	})
	resp, err := s.exchange(start)
	if err != nil {
		return fmt.Errorf("StartSession: %v", err)
	}
	if st, err := statusOf(resp); err != nil || st != 0 {
		if err != nil {
			return err
		}
		return fmt.Errorf("Sitzung abgelehnt: %s", opalStatus[st])
	}
	// SyncSession liefert die Sitzungsnummern: [HSN, TSN]
	var nums []uint64
	for _, a := range resp {
		if a.isNum {
			nums = append(nums, a.num)
		}
	}
	if len(nums) >= 2 {
		s.hsn, s.tsn = uint32(nums[0]), uint32(nums[1])
	}
	resp, err = s.exchange(methodCall(uidAdminSP, uidRevert, nil))
	if err != nil {
		return fmt.Errorf("Revert: %v", err)
	}
	if st, err := statusOf(resp); err != nil || st != 0 {
		if err != nil {
			return err
		}
		return fmt.Errorf("Revert abgelehnt: %s", opalStatus[st])
	}
	return nil
}
