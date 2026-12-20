package ata

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// bridgeSim spielt einen USB-NVMe-Brückenchip auf Befehlsebene nach: Er nimmt die herstellereigenen
// SCSI-Befehle so entgegen, wie sie der Chip erwartet, und beantwortet sie aus einem NVMe-Modell.
type bridgeSim struct {
	kind     Bridge
	ident    []byte // Identify Controller
	health   []byte // Log 0x02
	errlog   []byte // Log 0x01
	pending  []byte // JMicron: zuletzt übergebener 512-Byte-Befehlskopf
	commands []string
}

func (s *bridgeSim) SimBridge() (Bridge, string) { return s.kind, s.kind.String() + " (Test)" }

func (s *bridgeSim) answer(op byte, nsid, cdw10 uint32, out []byte) error {
	switch op {
	case 0x06:
		if cdw10 != 1 {
			return errors.New("nur Identify Controller")
		}
		copy(out, s.ident)
	case 0x02:
		lid := byte(cdw10)
		n := int(cdw10>>16+1) * 4
		if s.kind == BridgeRealtek {
			n = len(out) // Realtek kennt keine Längenangabe im Befehl
		}
		if n != len(out) {
			return errors.New("Länge im Befehl passt nicht zur Übertragung")
		}
		if nsid != 0 && nsid != 0xffffffff {
			return errors.New("Namespace")
		}
		switch lid {
		case 0x02:
			copy(out, s.health)
		case 0x01:
			copy(out, s.errlog)
		default:
			return errors.New("Protokoll")
		}
	default:
		return errors.New("Befehl")
	}
	s.commands = append(s.commands, string(rune('A'+op)))
	return nil
}

func (s *bridgeSim) SimSCSI(cdb []byte, dir Dir, data []byte) ([]byte, error) {
	switch s.kind {
	case BridgeASMedia:
		if len(cdb) != 16 || cdb[0] != 0xe6 || dir != DirIn {
			return nil, errors.New("kein ASMedia-Befehl")
		}
		cdw10 := uint32(cdb[3]) | uint32(binary.BigEndian.Uint16(cdb[6:]))<<16
		nsid := uint32(0)
		if cdb[1] == 0x02 {
			nsid = 0xffffffff
		}
		return nil, s.answer(cdb[1], nsid, cdw10, data)
	case BridgeRealtek:
		if len(cdb) != 16 || cdb[0] != 0xe4 || dir != DirIn {
			return nil, errors.New("kein Realtek-Befehl")
		}
		if int(binary.LittleEndian.Uint16(cdb[1:])) != len(data) || len(data) > 4096 {
			return nil, errors.New("Länge")
		}
		if cdb[3] == 0x02 && len(data) > 512 {
			return nil, errors.New("Realtek liefert höchstens 512 Byte Protokoll")
		}
		return nil, s.answer(cdb[3], 0xffffffff, uint32(cdb[4]), data)
	case BridgeJMicron:
		if len(cdb) != 12 || cdb[0] != 0xa1 || cdb[1]&0x80 == 0 {
			return nil, errors.New("kein JMicron-Befehl")
		}
		n := int(cdb[3])<<16 | int(cdb[4])<<8 | int(cdb[5])
		if n != len(data) {
			return nil, errors.New("Länge")
		}
		le := binary.LittleEndian
		switch cdb[1] & 0x7f {
		case 0x0: // Befehlskopf
			if dir != DirOut || len(data) != 512 || le.Uint32(data) != 0x454d564e {
				return nil, errors.New("Befehlskopf")
			}
			s.pending = append([]byte(nil), data...)
		case 0x2: // Daten lesen
			if dir != DirIn || s.pending == nil {
				return nil, errors.New("Datenphase ohne Befehl")
			}
			p := s.pending
			if err := s.answer(byte(le.Uint32(p[8:])), le.Uint32(p[12:]), le.Uint32(p[48:]), data); err != nil {
				return nil, err
			}
		case 0xf: // Antwort
			if dir != DirIn || len(data) != 512 {
				return nil, errors.New("Antwort")
			}
			le.PutUint32(data, 0x454d564e)
			s.pending = nil
		default:
			return nil, errors.New("Protokoll")
		}
		return nil, nil
	}
	return nil, errors.New("unbekannt")
}

func (s *bridgeSim) SimATA(*Regs, bool, Dir, []byte) error              { return ErrUnsupported }
func (s *bridgeSim) SimNVMeIdentify(uint32, uint32) ([]byte, error)     { return nil, ErrUnsupported }
func (s *bridgeSim) SimNVMeGetLog(uint8, uint32, int) ([]byte, error)   { return nil, ErrUnsupported }
func (s *bridgeSim) SimNVMeSanitize(uint32, uint32, uint32, bool) error { return ErrUnsupported }
func (s *bridgeSim) SimNVMeFormat(uint32, uint32, uint32) error         { return ErrUnsupported }
func (s *bridgeSim) SimRead(uint64, int, []byte) error                  { return ErrUnsupported }

func newBridgeSim(kind Bridge) *bridgeSim {
	id := make([]byte, 4096)
	copy(id[4:24], "S6B0NL0W123456      ")
	copy(id[24:64], "Samsung SSD 980 PRO 1TB                 ")
	copy(id[64:72], "5B2QGXA7")
	id[262] = 3 // 4 Plätze im Fehlerprotokoll
	h := make([]byte, 512)
	binary.LittleEndian.PutUint16(h[1:], 273+41)
	h[3], h[4], h[5] = 100, 10, 7
	h[32] = 200 // gelesene Einheiten
	h[48] = 100 // geschriebene Einheiten
	el := make([]byte, 64*4)
	binary.LittleEndian.PutUint64(el[0:], 3)
	binary.LittleEndian.PutUint16(el[8:], 1)
	binary.LittleEndian.PutUint16(el[12:], uint16((2<<8|0x81)<<1))
	binary.LittleEndian.PutUint64(el[16:], 4711)
	return &bridgeSim{kind: kind, ident: id, health: h, errlog: el}
}

// simDevice ist ein Gerät ohne Daten mit erfundenem Handle, an dem der Simulator hängt.
type simDevice struct{ fd uintptr }

func (s simDevice) ReadAt([]byte, int64) (int, error)  { return 0, ErrUnsupported }
func (s simDevice) WriteAt([]byte, int64) (int, error) { return 0, ErrUnsupported }
func (s simDevice) Size() int64                        { return 1 << 30 }
func (s simDevice) SectorSize() int                    { return 512 }
func (s simDevice) PhysicalSectorSize() int            { return 512 }
func (s simDevice) Sync() error                        { return nil }
func (s simDevice) Close() error                       { return nil }
func (s simDevice) Path() string                       { return "/dev/sim-usb" }
func (s simDevice) IsFile() bool                       { return false }
func (s simDevice) Direct() bool                       { return false }
func (s simDevice) Fd() uintptr                        { return s.fd }

func TestBridgesEndToEnd(t *testing.T) {
	for _, kind := range []Bridge{BridgeJMicron, BridgeASMedia, BridgeRealtek} {
		t.Run(kind.String(), func(t *testing.T) {
			d := simDevice{fd: 0x5b00 + uintptr(kind)}
			sim := newBridgeSim(kind)
			defer RegisterSimulator(d.Fd(), sim)()
			b, _ := DetectBridge(d)
			if b != kind {
				t.Fatalf("erkannt: %v", b)
			}
			c, err := BridgeIdentifyController(d, b)
			if err != nil {
				t.Fatal(err)
			}
			if c.Model != "Samsung SSD 980 PRO 1TB" || c.Firmware != "5B2QGXA7" || c.ErrLogEntries != 4 {
				t.Fatalf("%+v", c)
			}
			h, err := BridgeReadSMART(d, b)
			if err != nil {
				t.Fatal(err)
			}
			if h.TemperatureC != 41 || h.PercentageUsed != 7 || h.DataUnitsWritten.Int64() != 100 {
				t.Fatalf("%+v", h)
			}
			el, err := BridgeErrorLog(d, b, c.ErrLogEntries)
			if err != nil {
				t.Fatal(err)
			}
			if len(el) != 1 || el[0].LBA != 4711 || !el[0].Media {
				t.Fatalf("%+v", el)
			}
		})
	}
}

func TestBridgeRejectsWrites(t *testing.T) {
	for _, op := range []byte{0x80, 0x84, 0x10, 0x11} { // Format, Sanitize, Firmware
		if err := bridgeAdmin(1, BridgeJMicron, op, 0, 0, 0, 0, nil); err == nil || !errors.Is(err, ErrUnsupported) {
			t.Fatalf("Befehl 0x%02x nicht abgelehnt: %v", op, err)
		}
	}
}

func TestBridgeByUSBID(t *testing.T) {
	if b, n := BridgeByUSBID(0x152d, 0x0583); b != BridgeJMicron || !strings.Contains(n, "JMS583") {
		t.Fatal(b, n)
	}
	if b, _ := BridgeByUSBID(0x04e8, 0x4001); b != BridgeASMedia {
		t.Fatal("Samsung T7")
	}
	if b, _ := BridgeByUSBID(0x0bda, 0x9210); b != BridgeRealtek {
		t.Fatal("RTL9210")
	}
	if b, _ := BridgeByUSBID(0x1234, 0x5678); b != BridgeNone {
		t.Fatal("unbekannt")
	}
}

func TestUSBIDFromSysfs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("nur Linux")
	}
	root := t.TempDir()
	usb := filepath.Join(root, "devices/pci0000:00/usb2/2-1")
	dev := filepath.Join(usb, "2-1:1.0/host6/target6:0:0/6:0:0:0")
	os.MkdirAll(dev, 0o755)
	os.WriteFile(filepath.Join(usb, "idVendor"), []byte("174c\n"), 0o644)
	os.WriteFile(filepath.Join(usb, "idProduct"), []byte("2362\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "class/block/sdx"), 0o755)
	os.Symlink(dev, filepath.Join(root, "class/block/sdx/device"))
	old := sysBlock
	sysBlock = filepath.Join(root, "class/block")
	defer func() { sysBlock = old }()
	vid, pid, ok := usbIDOf("/dev/sdx")
	if !ok || vid != 0x174c || pid != 0x2362 {
		t.Fatalf("%x:%x %v", vid, pid, ok)
	}
}
