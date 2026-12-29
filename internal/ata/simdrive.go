package ata

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"sync/atomic"
)

// SimDrive ist ein simuliertes Laufwerk mit Datenspeicher im Arbeitsspeicher, das
// echte Befehle beantwortet: ATA (IDENTIFY, Security Erase, Sanitize, HPA/DCO, SMART)
// oder NVMe (Identify, Sanitize, Format, Logs). Es erfüllt disk.Device.
//
// Mit Lie=true meldet die „Firmware“ Erfolg, löscht aber nichts – so lässt sich
// prüfen, dass fpt eine lügende Firmware durch Kontrolllesen entlarvt.
type SimDrive struct {
	Kind   string // "ata" oder "nvme"
	Model  string
	Serial string // leer: SIM0000001
	Lie    bool
	Mute   bool  // nach einer Firmware-Löschung lässt sich nichts mehr lesen, bis neu geschrieben wird
	NoATA  bool  // kein ATA-Befehlsweg (USB-Stick, Kartenleser)
	RPM    int   // Drehzahl im IDENTIFY (1 = SSD, Standard)
	Sector int   // logische Sektorgröße (0 = 512)
	BadLo  int64 // unlesbarer Bereich [BadLo, BadHi)
	BadHi  int64
	// ATA-Eigenschaften
	SecuritySupported, Enhanced, Frozen bool
	FrozenForever                       bool // Sperre bleibt auch nach einem Standby
	SanCrypto, SanBlock, SanOverwrite   bool
	HPASectors                          uint64 // versteckte Sektoren am Ende (HPA)
	HPALocked                           bool   // SET MAX wird abgelehnt (z. B. USB-Brücke, gesperrte HPA)
	DCOSectors                          uint64 // per DCO zusätzlich versteckte Sektoren
	// NVMe-Eigenschaften
	FormatCrypto bool
	// SMART: Rohwerte je ATA-Attribut (z. B. 197 schwebende Sektoren); NVMe: kritische Warnung, Verschleiß
	SmartRaw       map[int]uint64
	NVMeCritical   byte
	NVMePercentUse int
	// SelfTestResult: Ergebnis, mit dem der nächste Selbsttest endet (0 = bestanden, ATA 7 = Lesefehler, NVMe 7 = Fehler)
	SelfTestResult byte

	mu       sync.Mutex
	data     []byte // gesamte native Kapazität (inkl. HPA/DCO-Bereich)
	user     uint64 // Sektoren, die das Laufwerk laut IDENTIFY freigibt
	seen     uint64 // Größe, die das Betriebssystem kennt: Stand beim Anstecken, SET MAX ändert sie nicht
	native   uint64 // Sektoren bis zur HPA-Grenze
	secPW    []byte
	secOn    bool
	muted    bool
	written  map[int64]bool // seit dem Verstummen neu geschriebene Blöcke
	secLock  bool           // gesperrt: kein Lesen und Schreiben ohne Kennwort
	prepared bool
	nativeRd bool // READ NATIVE MAX unmittelbar zuvor (für SET MAX)
	sanDone  bool
	testKind byte // laufender Selbsttest (0 = keiner)
	testLeft byte // so oft meldet er noch „läuft“
	testLast byte // letztes Ergebnis
	testAny  bool
	fd       uintptr
	unreg    func()
	log      []string
}

var simFD uint32 = 0x7F000000 // weit über echten Handles, auch auf 32-Bit-Systemen

// NewSimDrive legt ein simuliertes Laufwerk an (kind "ata" oder "nvme", Größe in Byte).
// Alle Löschfunktionen sind eingeschaltet; Felder lassen sich danach anpassen,
// Start() übernimmt die Einstellungen (HPA/DCO) und meldet den Simulator an.
func NewSimDrive(kind string, size int64) *SimDrive {
	s := &SimDrive{Kind: kind, Model: "FPT Simulated " + kind, SecuritySupported: true, Enhanced: true,
		SanCrypto: true, SanBlock: true, SanOverwrite: true, FormatCrypto: true}
	s.data = make([]byte, size)
	s.fd = uintptr(atomic.AddUint32(&simFD, 1))
	return s
}

// Start übernimmt HPA/DCO-Einstellungen und meldet das Laufwerk beim Befehlsweg an.
func (s *SimDrive) Start() *SimDrive {
	total := uint64(len(s.data) / 512)
	s.native = total - s.DCOSectors
	s.user = s.native - s.HPASectors
	s.seen = s.user
	s.unreg = RegisterSimulator(s.fd, s)
	return s
}

// Log liefert die empfangenen Befehle.
func (s *SimDrive) Log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.log...)
}

func (s *SimDrive) logf(f string, a ...interface{}) { s.log = append(s.log, fmt.Sprintf(f, a...)) }

// SetRaw setzt den gesamten Inhalt (inkl. versteckter Bereiche), z. B. „Altdaten“ für Tests.
func (s *SimDrive) SetRaw(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	copy(s.data, b)
}

// Raw liefert die gesamten Rohdaten (inkl. versteckter Bereiche) zur Kontrolle.
func (s *SimDrive) Raw() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.data...)
}

// ---------- disk.Device ----------

func (s *SimDrive) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lim := s.limit()
	if off >= lim {
		return 0, io.EOF
	}
	if s.secLock || s.muted && !s.written[off/4096] {
		return 0, errors.New("input/output error")
	}
	if off < s.BadHi && off+int64(len(p)) > s.BadLo {
		return 0, errors.New("input/output error")
	}
	n := copy(p, s.data[off:lim])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (s *SimDrive) WriteAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lim := s.limit()
	if s.secLock {
		return 0, errors.New("input/output error")
	}
	if off+int64(len(p)) > lim {
		return 0, errors.New("Schreiben hinter das Laufwerksende")
	}
	for b := off / 4096; s.muted && b*4096 < off+int64(len(p)); b++ {
		s.written[b] = true
	}
	return copy(s.data[off:], p), nil
}

func (s *SimDrive) Size() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(s.seen) * 512
}

// limit ist das Ende des Bereichs, den das Betriebssystem lesen und schreiben kann.
func (s *SimDrive) limit() int64 {
	if s.user < s.seen {
		return int64(s.user) * 512
	}
	return int64(s.seen) * 512
}

// LockWith sperrt das Laufwerk mit einem Kennwort, wie nach einem Stromausfall mitten im Security Erase.
func (s *SimDrive) LockWith(pw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secPW = make([]byte, 32)
	copy(s.secPW, pw)
	s.secOn, s.secLock = true, true
}

// Replug steckt das Laufwerk ab und wieder an: Erst dann kennt das Betriebssystem eine geänderte Kapazität.
func (s *SimDrive) Replug() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = s.user
}
func (s *SimDrive) SectorSize() int {
	if s.Sector > 0 {
		return s.Sector
	}
	return 512
}
func (s *SimDrive) PhysicalSectorSize() int { return 4096 }
func (s *SimDrive) Sync() error             { return nil }
func (s *SimDrive) Path() string            { return "sim:" + s.Kind }
func (s *SimDrive) IsFile() bool            { return false }
func (s *SimDrive) Direct() bool            { return true }
func (s *SimDrive) Fd() uintptr             { return s.fd }
func (s *SimDrive) Close() error {
	if s.unreg != nil {
		s.unreg()
		s.unreg = nil
	}
	return nil
}

// ---------- Hilfen ----------

func abort(cmd byte) error { return &ATAError{Cmd: cmd, Status: 0x51, Err: 0x04} }

func putATAString(b []byte, s string) {
	for i := range b {
		b[i] = ' '
	}
	for i := 0; i < len(s) && i < len(b); i++ {
		j := i ^ 1 // Zeichen je Wort vertauscht
		b[j] = s[i]
	}
}

// erase füllt [0, sectors) mit fill (nil = Zufall, wie nach Schlüsselwechsel).
func (s *SimDrive) erase(sectors uint64, fill []byte) {
	if s.Mute {
		s.muted, s.written = true, map[int64]bool{}
	}
	if s.Lie {
		s.logf("  (Firmware lügt: nichts gelöscht)")
		return
	}
	area := s.data[:sectors*512]
	if fill == nil {
		_, _ = rand.Read(area)
		return
	}
	for i := 0; i < len(area); i += len(fill) {
		copy(area[i:], fill)
	}
}

// SerialNumber liefert die Seriennummer der Simulation (Standard SIM0000001).
func (s *SimDrive) SerialNumber() string {
	if s.Serial == "" {
		return "SIM0000001"
	}
	return s.Serial
}

func (s *SimDrive) identify() []byte {
	b := make([]byte, 512)
	w := func(n int, v uint16) { binary.LittleEndian.PutUint16(b[n*2:], v) }
	w(0, 0x0040)
	putATAString(b[20:40], s.SerialNumber())
	putATAString(b[46:54], "1.0")
	putATAString(b[54:94], s.Model)
	u := s.user
	if u > 0x0FFFFFFF {
		w(60, 0xFFFF)
		w(61, 0x0FFF)
	} else {
		w(60, uint16(u))
		w(61, uint16(u>>16))
	}
	w(82, 1|1<<10) // SMART, HPA
	w(83, 1<<10|1<<11|1<<14)
	w(85, 1|1<<10)
	w(100, uint16(u))
	w(101, uint16(u>>16))
	w(102, uint16(u>>32))
	w(106, 0x4000|1<<13|3) // 4096 Byte physisch
	w(169, 1)              // TRIM
	rpm := s.RPM
	if rpm == 0 {
		rpm = 1 // SSD
	}
	w(217, uint16(rpm))
	var sec uint16
	if s.SecuritySupported {
		sec |= 1
		if s.secOn {
			sec |= 2
		}
		if s.secLock {
			sec |= 4
		}
		if s.Frozen {
			sec |= 8
		}
		if s.Enhanced {
			sec |= 32
		}
	}
	w(128, sec)
	w(89, 1)
	w(90, 1)
	var san uint16
	if s.SanCrypto || s.SanBlock || s.SanOverwrite {
		san |= 1 << 12
	}
	if s.SanCrypto {
		san |= 1 << 13
	}
	if s.SanOverwrite {
		san |= 1 << 14
	}
	if s.SanBlock {
		san |= 1 << 15
	}
	w(59, san)
	return b
}

// ---------- ATA ----------

// smartData füllt die Antwort auf SMART READ DATA.
func (s *SimDrive) smartData(data []byte) {
	if len(data) < 364 {
		return
	}
	data[0] = 0x10
	ids := make([]int, 0, len(s.SmartRaw))
	for id := range s.SmartRaw {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for i, id := range ids {
		if i >= 30 {
			break
		}
		e := data[2+12*i:]
		e[0], e[1], e[3], e[4] = byte(id), 1, 100, 100
		v := s.SmartRaw[id]
		for k := 0; k < 6; k++ {
			e[5+k] = byte(v >> (8 * k))
		}
	}
	if s.testStep() {
		data[363] = 0xF0 | s.testLeft*3
	} else {
		data[363] = s.testLast << 4
	}
}

func (s *SimDrive) SimATA(r *Regs, ext bool, dir Dir, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Kind != "ata" || s.NoATA {
		return ErrUnsupported
	}
	s.logf("ATA %02X/%04X", r.Command, r.Feature)
	wasNative := s.nativeRd
	s.nativeRd = false
	pw := func() []byte {
		if len(data) < 34 {
			return nil
		}
		return append([]byte(nil), data[2:34]...)
	}
	switch r.Command {
	case 0xEC: // IDENTIFY DEVICE
		copy(data, s.identify())
	case 0x27: // READ NATIVE MAX ADDRESS EXT
		r.LBA = s.native - 1
		s.nativeRd = true
	case 0x37: // SET MAX ADDRESS EXT
		if !wasNative || r.LBA+1 > s.native || s.HPALocked {
			return abort(r.Command)
		}
		s.user = r.LBA + 1
	case 0xB1: // DEVICE CONFIGURATION OVERLAY
		switch r.Feature {
		case 0xC2:
			binary.LittleEndian.PutUint64(data[6:14], uint64(len(s.data)/512)-1)
		case 0xC0:
			s.native = uint64(len(s.data) / 512)
		default:
			return abort(r.Command)
		}
	case 0xB0: // SMART
		switch r.Feature {
		case 0xDA:
			r.LBA = 0xC24F00
		case 0xD0: // SMART READ DATA
			s.smartData(data)
		case 0xD5: // SMART READ LOG
			if byte(r.LBA) == 0x06 && s.testAny && len(data) >= 512 {
				data[2], data[3], data[508] = 1, s.testLast<<4, 1
			}
		case 0xD1:
		case 0xD8:
		case 0xD4: // EXECUTE OFF-LINE IMMEDIATE
			s.startTest(byte(r.LBA), 127)
		default:
			return abort(r.Command)
		}
	case 0xF1: // SECURITY SET PASSWORD
		if !s.SecuritySupported || s.Frozen || s.secLock {
			return abort(r.Command)
		}
		s.secPW, s.secOn = pw(), true
	case 0xF2: // SECURITY UNLOCK
		if !s.secOn || s.Frozen || string(pw()) != string(s.secPW) {
			return abort(r.Command)
		}
		s.secLock = false
	case 0xF6: // SECURITY DISABLE PASSWORD
		if !s.secOn || s.secLock || string(pw()) != string(s.secPW) {
			return abort(r.Command)
		}
		s.secOn, s.secPW = false, nil
	case 0xF3: // SECURITY ERASE PREPARE
		if s.prepared = s.SecuritySupported && !s.Frozen; !s.prepared {
			return abort(r.Command)
		}
	case 0xF4: // SECURITY ERASE UNIT
		if !s.prepared || !s.secOn || string(pw()) != string(s.secPW) {
			s.prepared = false
			return abort(r.Command)
		}
		s.prepared = false
		enh := binary.LittleEndian.Uint16(data)&2 != 0
		if enh && !s.Enhanced {
			return abort(r.Command)
		}
		if enh {
			s.erase(s.native, nil) // herstellerspezifisches Muster: hier Zufall
		} else {
			s.erase(s.user, []byte{0})
		}
		s.secOn, s.secPW, s.secLock = false, nil, false
	case 0xB4: // SANITIZE
		if r.Feature == 0x0000 { // SANITIZE STATUS EXT
			s.sanitizeStatus(r)
			return nil
		}
		if s.Frozen {
			return abort(r.Command)
		}
		all := uint64(len(s.data) / 512) // Sanitize erfasst alles, auch HPA/DCO
		switch {
		case r.Feature == 0x0011 && s.SanCrypto && r.LBA == 0x43727970:
			s.erase(all, nil)
		case r.Feature == 0x0012 && s.SanBlock && r.LBA == 0x426B4572:
			s.erase(all, []byte{0})
		case r.Feature == 0x0014 && s.SanOverwrite && r.LBA>>32 == 0x4F57:
			p := make([]byte, 4)
			binary.LittleEndian.PutUint32(p, uint32(r.LBA))
			s.erase(all, p)
		default:
			return abort(r.Command)
		}
		s.sanDone = true
	default:
		return abort(r.Command)
	}
	return nil
}

func (s *SimDrive) SimRead(lba uint64, n int, buf []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if lba+uint64(n) > s.user {
		return abort(0x25)
	}
	copy(buf, s.data[lba*512:(lba+uint64(n))*512])
	return nil
}

func (s *SimDrive) SimSCSI(cdb []byte, dir Dir, data []byte) ([]byte, error) {
	return nil, &SCSIError{Status: 2, Key: 5, ASC: 0x20}
}

// ---------- NVMe ----------

func (s *SimDrive) SimNVMeIdentify(cns, nsid uint32) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Kind != "nvme" {
		return nil, ErrUnsupported
	}
	b := make([]byte, 4096)
	switch cns {
	case 1:
		binary.LittleEndian.PutUint16(b[0:], 0x1e0f)
		copy(b[4:24], fmt.Sprintf("%-20s", s.SerialNumber()))
		copy(b[24:64], s.Model+"                                        ")
		copy(b[64:72], "1.0     ")
		binary.LittleEndian.PutUint16(b[256:], 1<<1|1<<4) // Format, Selbsttest
		binary.LittleEndian.PutUint64(b[280:], uint64(len(s.data)))
		binary.LittleEndian.PutUint32(b[516:], 1)
		if s.FormatCrypto {
			b[524] = 4
		}
		var sc uint32
		if s.SanCrypto {
			sc |= 1
		}
		if s.SanBlock {
			sc |= 2
		}
		if s.SanOverwrite {
			sc |= 4
		}
		binary.LittleEndian.PutUint32(b[328:], sc)
	case 0:
		n := uint64(len(s.data) / 512)
		binary.LittleEndian.PutUint64(b[0:], n)
		binary.LittleEndian.PutUint64(b[8:], n)
		binary.LittleEndian.PutUint32(b[128:], 9<<16) // LBA-Format 0: 512 Byte
	default:
		return nil, ErrUnsupported
	}
	return b, nil
}

func (s *SimDrive) SimNVMeGetLog(lid uint8, nsid uint32, size int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Kind != "nvme" {
		return nil, ErrUnsupported
	}
	b := make([]byte, size)
	switch lid {
	case 0x02:
		binary.LittleEndian.PutUint16(b[1:], 273+35)
		b[3], b[4] = 100, 10
		b[0], b[5] = s.NVMeCritical, byte(s.NVMePercentUse)
	case 0x06: // Device Self-test
		if len(b) < 564 {
			return nil, ErrUnsupported
		}
		if s.testStep() {
			b[0], b[1] = s.testKind, 100-s.testLeft*30
		}
		for i := 0; i < 20; i++ {
			b[4+28*i] = 0xF
		}
		if s.testAny {
			b[4] = 1<<4 | s.testLast
		}
	case 0x81:
		if s.sanDone {
			binary.LittleEndian.PutUint16(b[0:], 0xFFFF)
			binary.LittleEndian.PutUint16(b[2:], 1)
		}
	default:
		return nil, ErrUnsupported
	}
	return b, nil
}

// startTest beginnt einen Selbsttest; abort ist der Befehl, der einen laufenden abbricht.
func (s *SimDrive) startTest(kind, abort byte) {
	s.logf("Selbsttest %d", kind)
	if kind != abort {
		s.testKind, s.testLeft = kind, 3
	} else if s.testKind != 0 {
		s.testKind, s.testLast, s.testAny = 0, 1, true
	}
}

// testStep: Jede Abfrage bringt den laufenden Selbsttest ein Stück weiter. true: Er läuft noch.
func (s *SimDrive) testStep() bool {
	if s.testKind == 0 {
		return false
	}
	if s.testLeft--; s.testLeft > 0 {
		return true
	}
	s.testKind, s.testLast, s.testAny = 0, s.SelfTestResult, true
	return false
}

// SimNVMeSelfTest beantwortet den Befehl Device Self-test.
func (s *SimDrive) SimNVMeSelfTest(code uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Kind != "nvme" {
		return ErrUnsupported
	}
	s.startTest(byte(code), 0xF)
	return nil
}

func (s *SimDrive) SimNVMeSanitize(action, owPasses, pattern uint32, noDealloc bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Kind != "nvme" {
		return ErrUnsupported
	}
	s.logf("NVMe Sanitize %d", action)
	all := uint64(len(s.data) / 512)
	switch {
	case action == 2 && s.SanBlock:
		s.erase(all, []byte{0})
	case action == 3 && s.SanOverwrite:
		p := make([]byte, 4)
		binary.LittleEndian.PutUint32(p, pattern)
		s.erase(all, p)
	case action == 4 && s.SanCrypto:
		s.erase(all, nil)
	default:
		return fmt.Errorf("NVMe: Sanitize-Aktion %d nicht unterstützt", action)
	}
	s.sanDone = true
	return nil
}

func (s *SimDrive) SimNVMeFormat(nsid, lbaf, ses uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Kind != "nvme" {
		return ErrUnsupported
	}
	s.logf("NVMe Format SES=%d", ses)
	all := uint64(len(s.data) / 512)
	switch ses {
	case 0:
	case 1:
		s.erase(all, []byte{0})
	case 2:
		if !s.FormatCrypto {
			return fmt.Errorf("NVMe: Crypto Erase nicht unterstützt")
		}
		s.erase(all, nil)
	default:
		return fmt.Errorf("NVMe: SES %d ungültig", ses)
	}
	return nil
}

func (s *SimDrive) sanitizeStatus(r *Regs) {
	r.Count, r.LBA = 0, 0xFFFF
	if s.sanDone {
		r.Count = 1 << 15
	}
	if s.Frozen {
		r.Count |= 1 << 13
	}
}
