package ata

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
)

func sim(t *testing.T, kind string, set func(*SimDrive)) *SimDrive {
	t.Helper()
	s := NewSimDrive(kind, 1<<20)
	if set != nil {
		set(s)
	}
	s.Start()
	t.Cleanup(func() { s.Close() })
	s.SetRaw(bytes.Repeat([]byte{0xEE}, 1<<20))
	return s
}

func isAbort(err error) bool {
	var ae *ATAError
	return errors.As(err, &ae) && ae.Err&4 != 0 && strings.Contains(err.Error(), "ABRT")
}

func only(b []byte, v byte) bool { return bytes.Count(b, []byte{v}) == len(b) }

// spy zeichnet die Befehle auf, die beim Laufwerk ankommen, und kann Antworten verändern.
type spy struct {
	*SimDrive
	regs   []Regs
	data   [][]byte
	onATA  func(r *Regs, data []byte) (bool, error)
	cdbs   [][]byte
	onSCSI func(cdb, data []byte) ([]byte, error)
	nvme   []uint32
	onLog  func(lid uint8, size int) ([]byte, error)
}

func (s *spy) SimATA(r *Regs, ext bool, dir Dir, data []byte) error {
	s.regs, s.data = append(s.regs, *r), append(s.data, append([]byte(nil), data...))
	if s.onATA != nil {
		if done, err := s.onATA(r, data); done {
			return err
		}
	}
	return s.SimDrive.SimATA(r, ext, dir, data)
}
func (s *spy) SimSCSI(cdb []byte, dir Dir, data []byte) ([]byte, error) {
	s.cdbs, s.data = append(s.cdbs, append([]byte(nil), cdb...)), append(s.data, append([]byte(nil), data...))
	if s.onSCSI != nil {
		return s.onSCSI(cdb, data)
	}
	return s.SimDrive.SimSCSI(cdb, dir, data)
}
func (s *spy) SimNVMeSanitize(action, ow, pattern uint32, nd bool) error {
	s.nvme = append(s.nvme, action, ow)
	return s.SimDrive.SimNVMeSanitize(action, ow, pattern, nd)
}
func (s *spy) SimNVMeFormat(nsid, lbaf, ses uint32) error {
	s.nvme = append(s.nvme, nsid, lbaf, ses)
	return s.SimDrive.SimNVMeFormat(nsid, lbaf, ses)
}
func (s *spy) SimNVMeGetLog(lid uint8, nsid uint32, size int) ([]byte, error) {
	if s.onLog != nil {
		return s.onLog(lid, size)
	}
	return s.SimDrive.SimNVMeGetLog(lid, nsid, size)
}

func spyOn(t *testing.T, d *SimDrive) *spy {
	s := &spy{SimDrive: d}
	t.Cleanup(RegisterSimulator(d.Fd(), s))
	return s
}

// ---------- HPA und DCO ----------

func TestHPACommands(t *testing.T) {
	d := sim(t, "ata", func(s *SimDrive) { s.HPASectors, s.DCOSectors = 100, 50 })
	id, err := IdentifyATA(d)
	if err != nil || id.Sectors != 2048-150 {
		t.Fatalf("%+v %v", id, err)
	}
	native, err := ReadNativeMax(d, id)
	if err != nil || native != 2048-50 {
		t.Fatalf("nativ %d %v", native, err)
	}
	if max, _, err := DCOIdentify(d); err != nil || max != 2048 {
		t.Fatalf("DCO %d %v", max, err)
	}
	if SetMaxSectors(d, id, 0, false) == nil {
		t.Error("Größe 0 angenommen")
	}
	s := spyOn(t, d)
	if err := SetMaxSectors(d, id, native, true); err != nil || d.Size() == int64(native)*512 {
		t.Fatalf("HPA entfernen: %v, %d (das System sieht die neue Größe erst nach dem Neuanstecken)", err, d.Size())
	}
	if d.Replug(); d.Size() != int64(native)*512 {
		t.Fatalf("nach dem Neuanstecken %d", d.Size())
	}
	// SET MAX muss unmittelbar auf READ NATIVE MAX folgen, dauerhaft = Zähler 1
	if len(s.regs) != 2 || s.regs[0].Command != 0x27 || s.regs[1].Command != 0x37 || s.regs[1].Count != 1 || s.regs[1].LBA != native-1 {
		t.Errorf("Befehlsfolge %+v", s.regs)
	}
	if err := DCORestore(d); err != nil {
		t.Fatal(err)
	}
	if n, _ := ReadNativeMax(d, id); n != 2048 {
		t.Errorf("nach DCO-Rücksetzen %d", n)
	}
}

func TestHPALocked(t *testing.T) {
	d := sim(t, "ata", func(s *SimDrive) { s.HPASectors, s.HPALocked = 100, true })
	id, _ := IdentifyATA(d)
	size := d.Size()
	if err := SetMaxSectors(d, id, 2048, true); !isAbort(err) || d.Size() != size {
		t.Errorf("gesperrte HPA: %v", err)
	}
}

// Je nach Laufwerk drei verschiedene Befehlspaare; der alte 28-Bit-Befehl liefert nur 28 gültige Bit.
func TestNativeMaxVariants(t *testing.T) {
	d := sim(t, "ata", nil)
	for _, c := range []struct {
		name     string
		id       Identify
		get, set byte
		lba      uint64
		want     uint64
	}{
		{"AMAC", Identify{Sectors: 1000, AMACSupported: true, LBA48: true}, 0x78, 0x78, 0x1_2345_6789, 0x1_2345_678A},
		{"48 Bit", Identify{Sectors: 1000, LBA48: true}, 0x27, 0x37, 0x1_2345_6789, 0x1_2345_678A},
		{"28 Bit", Identify{Sectors: 1000}, 0xF8, 0xF9, 0xF234_5678, 0x0234_5679},
	} {
		s := spyOn(t, d)
		s.onATA = func(r *Regs, _ []byte) (bool, error) {
			if r.Command == c.get && r.Feature == 0 {
				r.LBA = c.lba
			}
			return true, nil
		}
		if n, err := ReadNativeMax(d, &c.id); err != nil || n != c.want {
			t.Errorf("%s: %#x %v", c.name, n, err)
		}
		if err := SetMaxSectors(d, &c.id, 5000, false); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if last := s.regs[len(s.regs)-1]; last.Command != c.set || last.LBA != 4999 || last.Count != 0 {
			t.Errorf("%s: %+v", c.name, last)
		}
	}
}

// USB-Adapter, die nur 24 Bit zurückgeben: Das darf nie als „keine HPA vorhanden“ enden.
func TestNativeMaxTruncated(t *testing.T) {
	d := sim(t, "ata", nil)
	for lba, frag := range map[uint64]string{1953525167 & 0xffffff: "verkürzt", 0: "keine native"} {
		s := spyOn(t, d)
		s.onATA = func(r *Regs, _ []byte) (bool, error) { r.LBA = lba; return true, nil }
		if n, err := ReadNativeMax(d, &Identify{Sectors: 1953525168, LBA48: true}); err == nil || !strings.Contains(err.Error(), frag) {
			t.Errorf("LBA %d: %d %v", lba, n, err)
		}
	}
}

func TestIdentifyRejects(t *testing.T) {
	d := sim(t, "ata", nil)
	for name, fill := range map[string]func([]byte){
		"ATAPI": func(b []byte) { b[1] = 0x85; copy(b[54:], "DVD") },
		"leer":  func(b []byte) {},
	} {
		s := spyOn(t, d)
		s.onATA = func(_ *Regs, data []byte) (bool, error) { fill(data); return true, nil }
		if id, err := IdentifyATA(d); err == nil {
			t.Errorf("%s angenommen: %+v", name, id)
		}
	}
	if _, err := IdentifyATA(sim(t, "nvme", nil)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("NVMe: %v", err)
	}
}

// ---------- Security Erase und Sanitize ----------

func TestSecurityCommands(t *testing.T) {
	d := sim(t, "ata", nil)
	if err := SecurityErase(d, "fpt", false, false, time.Second); !isAbort(err) || !only(d.Raw(), 0xEE) {
		t.Fatalf("Löschen ohne gesetztes Passwort: %v", err)
	}
	if err := SecuritySetPassword(d, "fpt", false); err != nil {
		t.Fatal(err)
	}
	if id, _ := IdentifyATA(d); !id.Security.Enabled {
		t.Error("Passwort nicht aktiv")
	}
	if err := SecurityDisablePassword(d, "falsch", false); !isAbort(err) {
		t.Errorf("falsches Passwort: %v", err)
	}
	if err := SecurityErase(d, "falsch", false, false, time.Second); !isAbort(err) || !only(d.Raw(), 0xEE) {
		t.Errorf("Löschen mit falschem Passwort: %v", err)
	}
	s := spyOn(t, d)
	if err := SecurityErase(d, "fpt", false, true, time.Second); err != nil {
		t.Fatal(err)
	}
	if len(s.regs) != 2 || s.regs[0].Command != 0xF3 || s.regs[1].Command != 0xF4 {
		t.Errorf("Befehlsfolge %+v", s.regs)
	}
	if b := s.data[1]; len(b) != 512 || b[0] != 2 || string(b[2:5]) != "fpt" || !only(b[5:], 0) {
		t.Errorf("Datenblock % x", s.data[1][:8])
	}
	if id, _ := IdentifyATA(d); id.Security.Enabled {
		t.Error("Passwort nach dem Löschen noch aktiv")
	}
	SecuritySetPassword(d, "fpt", true)
	if b := s.data[len(s.data)-1]; b[0] != 1 {
		t.Error("Hauptpasswort nicht gekennzeichnet")
	}
	if err := SecurityDisablePassword(d, "fpt", true); err != nil {
		t.Error(err)
	}
	s.onATA = func(*Regs, []byte) (bool, error) { return true, nil }
	if err := SecurityUnlock(d, "fpt", false); err != nil || s.regs[len(s.regs)-1].Command != 0xF2 {
		t.Error("Entsperren")
	}
	fr := sim(t, "ata", func(s *SimDrive) { s.Frozen = true })
	if err := SecuritySetPassword(fr, "fpt", false); !isAbort(err) {
		t.Errorf("eingefroren: %v", err)
	}
	if err := SecurityErase(fr, "fpt", false, false, time.Second); err == nil || !strings.Contains(err.Error(), "PREPARE") {
		t.Errorf("eingefroren: %v", err)
	}
}

func TestATASanitizeCommands(t *testing.T) {
	for kind, check := range map[string]func([]byte) bool{
		"block": func(b []byte) bool { return only(b, 0) },
		"overwrite": func(b []byte) bool {
			return binary.LittleEndian.Uint32(b) == 0xDEADBEEF && bytes.Equal(b[:4], b[len(b)-4:])
		},
		"crypto": func(b []byte) bool { return !bytes.Contains(b, bytes.Repeat([]byte{0xEE}, 16)) },
	} {
		d := sim(t, "ata", func(s *SimDrive) { s.HPASectors = 64 })
		if p, err := ATASanitizeStatus(d); err != nil || p.Completed {
			t.Errorf("vorher schon fertig: %+v %v", p, err)
		}
		if err := ATASanitize(d, kind, 1, 0xDEADBEEF); err != nil {
			t.Fatal(kind, err)
		}
		if p, err := ATASanitizeStatus(d); err != nil || !p.Completed || p.InProgress || p.Failed {
			t.Errorf("%s: %+v %v", kind, p, err)
		}
		if !check(d.Raw()) {
			t.Errorf("%s: Inhalt (samt HPA) nicht gelöscht", kind)
		}
	}
	d := sim(t, "ata", func(s *SimDrive) { s.SanCrypto = false })
	if err := ATASanitize(d, "crypto", 1, 0); !isAbort(err) {
		t.Errorf("nicht unterstützt: %v", err)
	}
	s := spyOn(t, d)
	for _, n := range []int{0, 17, -1} {
		if ATASanitize(d, "overwrite", n, 0) == nil {
			t.Errorf("%d Durchgänge angenommen", n)
		}
	}
	if ATASanitize(d, "quatsch", 1, 0) == nil || len(s.regs) != 0 {
		t.Error("ungültiger Auftrag kam beim Laufwerk an")
	}
	// 16 Durchgänge heißen im Befehl 0
	if err := ATASanitize(d, "overwrite", 16, 0); err != nil || s.regs[0].Count != 0 {
		t.Errorf("16 Durchgänge: %+v %v", s.regs, err)
	}
	for _, c := range []struct {
		count uint16
		err   error
		want  SanitizeProgress
	}{
		{1 << 14, nil, SanitizeProgress{InProgress: true, Percent: 50}},
		{1<<15 | 1<<13, nil, SanitizeProgress{Completed: true, Frozen: true, Percent: 50}},
		{0, abort(0xB4), SanitizeProgress{Failed: true}},
	} {
		s.onATA = func(r *Regs, _ []byte) (bool, error) { r.Count, r.LBA = c.count, 0x8000; return true, c.err }
		if p, err := ATASanitizeStatus(d); err != nil || p != c.want {
			t.Errorf("Status %04x: %+v %v", c.count, p, err)
		}
	}
	s.onATA = func(*Regs, []byte) (bool, error) { return true, errors.New("Kabel weg") }
	if _, err := ATASanitizeStatus(d); err == nil {
		t.Error("Verbindungsfehler verschluckt")
	}
}

func TestSCSISanitizeCommands(t *testing.T) {
	d := sim(t, "ata", nil)
	s := spyOn(t, d)
	var answer []byte
	s.onSCSI = func(cdb, data []byte) ([]byte, error) { copy(data, answer); return nil, nil }
	for kind, sa := range map[string]byte{"overwrite": 1, "block": 2, "crypto": 3, "exit": 0x1f} {
		s.cdbs, s.data = nil, nil
		if err := SCSISanitize(d, kind, 3); err != nil || s.cdbs[0][0] != 0x48 || s.cdbs[0][1] != sa|0x20 {
			t.Errorf("%s: % x %v", kind, s.cdbs, err)
		}
		if kind == "overwrite" && (!bytes.Equal(s.data[0], []byte{3, 0, 0, 4, 0, 0, 0, 0}) || s.cdbs[0][8] != 8) {
			t.Errorf("Parameterliste % x, CDB % x", s.data[0], s.cdbs[0])
		}
	}
	s.cdbs = nil
	if SCSISanitize(d, "overwrite", 0) == nil || SCSISanitize(d, "overwrite", 32) == nil || SCSISanitize(d, "x", 1) == nil || len(s.cdbs) != 0 {
		t.Error("ungültiger Auftrag kam beim Laufwerk an")
	}
	for b1, want := range map[byte][2]bool{0x03: {true, true}, 0x05: {true, true}, 0x01: {false, true}, 0x00: {false, false}} {
		answer = []byte{0, b1}
		if sup, known := SCSISanitizeSupported(d, "block"); sup != want[0] || known != want[1] {
			t.Errorf("Auskunft %02x: %v %v", b1, sup, known)
		}
	}
	answer = make([]byte, 252)
	answer[0], answer[2], answer[12], answer[13] = 0x70, 2, 0x04, 0x1B
	if p, err := SCSISanitizeProgress(d); err != nil || !p.InProgress || p.Completed {
		t.Errorf("läuft: %+v %v", p, err)
	}
	s.onSCSI = func([]byte, []byte) ([]byte, error) { return nil, &SCSIError{Status: 2, Key: 5, ASC: 0x20} }
	if _, known := SCSISanitizeSupported(d, "block"); known {
		t.Error("abgelehnte Abfrage gilt als Auskunft")
	}
	if _, err := SCSISanitizeProgress(d); err == nil || !strings.Contains(err.Error(), "Befehl unbekannt") {
		t.Errorf("%v", err)
	}
}

func TestWaitSanitize(t *testing.T) {
	a, b := SanitizeInitialWait, SanitizePollInterval
	SanitizeInitialWait, SanitizePollInterval = 0, time.Millisecond
	defer func() { SanitizeInitialWait, SanitizePollInterval = a, b }()
	run := func(max time.Duration, steps ...SanitizeProgress) (int, error) {
		n := 0
		err := WaitSanitize(func() (SanitizeProgress, error) {
			p := steps[len(steps)-1]
			if n < len(steps) {
				p = steps[n]
			}
			n++
			return p, nil
		}, func(SanitizeProgress) {}, max)
		return n, err
	}
	busy, done := SanitizeProgress{InProgress: true}, SanitizeProgress{Completed: true}
	if n, err := run(5*time.Second, busy, busy, done); err != nil || n != 3 {
		t.Errorf("%d Abfragen, %v", n, err)
	}
	// Manche Laufwerke melden „fertig“ vom letzten Mal, während der neue Vorgang noch läuft
	if n, err := run(5*time.Second, SanitizeProgress{Completed: true, InProgress: true}, done); err != nil || n != 2 {
		t.Errorf("%d Abfragen, %v", n, err)
	}
	if _, err := run(5*time.Second, busy, SanitizeProgress{Failed: true}); err == nil || !strings.Contains(err.Error(), "FEHLGESCHLAGEN") {
		t.Errorf("%v", err)
	}
	if _, err := run(20*time.Millisecond, busy); err == nil {
		t.Error("nie fertig, trotzdem Erfolg")
	}
	if err := WaitSanitize(func() (SanitizeProgress, error) { return done, errors.New("weg") }, nil, time.Second); err == nil {
		t.Error("Abfragefehler gilt als Erfolg")
	}
}

// ---------- SMART ----------

func TestSMARTCommands(t *testing.T) {
	d := sim(t, "ata", func(s *SimDrive) { s.SmartRaw = map[int]uint64{197: 8} })
	if err := SMARTEnable(d); err != nil {
		t.Error(err)
	}
	if b, err := SMARTReadData(d); err != nil || b[2] != 197 || b[7] != 8 {
		t.Errorf("% x %v", b[:14], err)
	}
	if b, err := SMARTReadThresholds(d); err != nil || len(b) != 512 {
		t.Error(err)
	}
	if ok, err := SMARTReturnStatus(d); err != nil || !ok {
		t.Errorf("gesundes Laufwerk: %v %v", ok, err)
	}
	s := spyOn(t, d)
	if err := SMARTSelfTest(d, 2); err != nil || s.regs[0].LBA != 0xC24F02 {
		t.Errorf("%+v %v", s.regs, err)
	}
	if b, err := SMARTReadLog(d, 6, 2); err != nil || len(b) != 1024 || s.regs[1].Count != 2 || s.regs[1].LBA != 0xC24F06 {
		t.Errorf("%+v %v", s.regs, err)
	}
	s.onATA = func(r *Regs, _ []byte) (bool, error) { r.LBA = 0x2CF400; return true, nil }
	if ok, err := SMARTReturnStatus(d); err != nil || ok {
		t.Errorf("Schwellwert überschritten, aber „gesund“: %v", err)
	}
	r := &Regs{Command: 0xE5}
	if err := ATACommand(d, r, false, DirNone, nil, time.Second); err != nil {
		t.Error(err)
	}
}

// ---------- NVMe ----------

func TestNVMeCommands(t *testing.T) {
	d := sim(t, "nvme", func(s *SimDrive) { s.NVMePercentUse, s.NVMeCritical = 42, 4 })
	if !IsNVMe(d) || IsNVMe(sim(t, "ata", nil)) {
		t.Fatal("NVMe-Erkennung")
	}
	c, err := NVMeIdentifyController(d)
	if err != nil || c.Serial != "SIM0000001" || !c.FormatSupported || !c.SanitizeCrypto || !c.FormatCrypto {
		t.Fatalf("%+v %v", c, err)
	}
	if ns, err := NVMeIdentifyNamespace(d, 0); err != nil || ns.Size != 2048 || ns.BlockSize != 512 {
		t.Fatalf("%+v %v", ns, err)
	}
	if h, err := NVMeReadSMART(d); err != nil || h.PercentageUsed != 42 || h.CriticalWarning != 4 || h.TemperatureC != 35 {
		t.Fatalf("%+v %v", h, err)
	}
	s := spyOn(t, d)
	if p, _ := NVMeSanitizeStatus(d); p.Completed {
		t.Error("vorher schon fertig")
	}
	if NVMeSanitize(d, "overwrite", 17) == nil || NVMeSanitize(d, "x", 1) == nil || len(s.nvme) != 0 || !only(d.Raw(), 0xEE) {
		t.Error("ungültiger Auftrag kam beim Laufwerk an")
	}
	if err := NVMeSanitize(d, "overwrite", 16); err != nil || s.nvme[0] != 3 || s.nvme[1] != 0 || !only(d.Raw(), 0) {
		t.Errorf("%v %v", s.nvme, err)
	}
	if p, err := NVMeSanitizeStatus(d); err != nil || !p.Completed || p.Percent != 100 {
		t.Errorf("%+v %v", p, err)
	}
	for v, want := range map[byte]SanitizeProgress{2: {InProgress: true, Percent: 50}, 3: {Failed: true, Percent: 50}, 0: {Percent: 50}, 4: {Completed: true, Percent: 100}} {
		s.onLog = func(_ uint8, n int) ([]byte, error) { b := make([]byte, n); b[1], b[2] = 0x80, v; return b, nil }
		if p, err := NVMeSanitizeStatus(d); err != nil || p != want {
			t.Errorf("Status %d: %+v %v", v, p, err)
		}
	}
	// Formatieren behält ohne Vorgabe die aktuelle Blockgröße
	s.nvme = nil
	d.SetRaw(bytes.Repeat([]byte{0xEE}, 1<<20))
	if err := NVMeFormat(d, 1, -1); err != nil || s.nvme[0] != 1 || s.nvme[1] != 0 || s.nvme[2] != 1 || !only(d.Raw(), 0) {
		t.Errorf("%v %v", s.nvme, err)
	}
	if err := NVMeFormat(d, 7, 0); err == nil {
		t.Error("ungültige Löschart")
	}
}

func TestNVMeLogs(t *testing.T) {
	d := sim(t, "nvme", nil)
	s := spyOn(t, d)
	logs := map[uint8][]byte{1: make([]byte, 128), 3: make([]byte, 512), 6: bytes.Repeat([]byte{0xff}, 564)}
	le := binary.LittleEndian
	le.PutUint64(logs[1], 9)
	le.PutUint16(logs[1][8:], 3)
	le.PutUint16(logs[1][12:], (2<<8|0x81)<<1)
	le.PutUint64(logs[1][16:], 4711)
	logs[3][0] = 2
	copy(logs[3][16:], "FW2.0   ")
	logs[6][0], logs[6][1] = 1, 30
	logs[6][4] = 1<<4 | 7 // kurzer Test, Fehler im Segment (NVMe-Spezifikation: 7)
	le.PutUint64(logs[6][8:], 1234)
	s.onLog = func(lid uint8, n int) ([]byte, error) {
		if logs[lid] == nil {
			return nil, ErrUnsupported
		}
		return append(append([]byte(nil), logs[lid]...), make([]byte, 4096)...)[:n], nil
	}
	es, err := NVMeErrorLog(d, 1000)
	if err != nil || len(es) != 1 || es[0].LBA != 4711 || !es[0].Media || es[0].Count != 9 || !strings.Contains(es[0].Text, "Lesefehler") {
		t.Errorf("%+v %v", es, err)
	}
	if act, slots, err := NVMeFirmwareSlots(d); err != nil || act != 2 || len(slots) != 7 || slots[1] != "FW2.0" {
		t.Errorf("%d %q %v", act, slots, err)
	}
	cur, pct, res, err := NVMeSelfTestLog(d)
	if err != nil || cur != 1 || pct != 30 || len(res) != 1 || res[0].Code != 1 || res[0].PowerOnHrs != 1234 || res[0].Result != "Fehler (Segment)" {
		t.Errorf("%d %d %+v %v", cur, pct, res, err)
	}
	s.onLog = func(uint8, int) ([]byte, error) { return nil, ErrUnsupported }
	if _, err := NVMeReadSMART(d); err == nil {
		t.Error("fehlendes Protokoll ohne Fehler")
	}
	if _, err := NVMeSanitizeStatus(d); err == nil {
		t.Error("fehlendes Protokoll ohne Fehler")
	}
	if _, media := nvmeLogStatus(0, 0x06); !media {
		t.Error("interner Fehler nicht als Medienfehler")
	}
	if txt, media := nvmeLogStatus(1, 0x1D); media || !strings.Contains(txt, "Sanitize") {
		t.Error(txt)
	}
	if txt, _ := nvmeLogStatus(7, 0x99); !strings.Contains(txt, "0x99") {
		t.Error(txt)
	}
}

// ---------- Direktes Lesen ----------

func TestNewDirectModes(t *testing.T) {
	for _, c := range []struct {
		kind, mode string
		noATA      bool
	}{{"ata", "ata", false}, {"nvme", "nvme", false}, {"ata", "scsi", true}} {
		d := sim(t, c.kind, func(s *SimDrive) { s.NoATA = c.noATA })
		x, err := NewDirect(d, 0)
		if err != nil || x.Mode() != c.mode {
			t.Fatalf("%+v: %v", c, err)
		}
		d.SetRaw(append(bytes.Repeat([]byte{1}, 100<<10), bytes.Repeat([]byte{2}, 100<<10)...))
		b := make([]byte, 200<<10) // mehr als ein Befehl
		if n, err := x.ReadAt(b, 0); err != nil || n != len(b) || !only(b[:100<<10], 1) || !only(b[100<<10:], 2) {
			t.Errorf("%s: %d %v", c.mode, n, err)
		}
		if n, err := x.ReadAt(b[:10], 100<<10-5); err != nil || n != 10 || !bytes.Equal(b[:10], []byte{1, 1, 1, 1, 1, 2, 2, 2, 2, 2}) {
			t.Errorf("%s krumm: %d %v % x", c.mode, n, err, b[:10])
		}
		if _, err := x.ReadAt(b[:512], d.Size()); err == nil {
			t.Errorf("%s: Lesen hinter dem Ende", c.mode)
		}
	}
}

// ---------- Antworten auswerten ----------

func TestParseATAReturn(t *testing.T) {
	desc := []byte{0x72, 1, 0, 0x1D, 0, 0, 0, 14, 0x09, 12, 1, 0x04, 0xC0, 0x01, 0x44, 0x11, 0x55, 0x22, 0x66, 0x33, 0x40, 0x51}
	var r Regs
	if !parseATAReturn(desc, &r) || r.Error != 4 || r.Status != 0x51 || r.Device != 0x40 || r.Count != 0xC001 || r.LBA != 0x665544332211 {
		t.Errorf("%+v (LBA %#x)", r, r.LBA)
	}
	for n := range desc { // abgeschnittene Antworten: kein Absturz, kein halbes Ergebnis
		var x Regs
		if parseATAReturn(desc[:n], &x) || x != (Regs{}) {
			t.Errorf("%d Byte angenommen: %+v", n, x)
		}
	}
	fixed := make([]byte, 18)
	fixed[0], fixed[3], fixed[4], fixed[5], fixed[6], fixed[9], fixed[10], fixed[11] = 0x70, 4, 0x51, 0x40, 7, 0x11, 0x22, 0x33
	r = Regs{}
	if !parseATAReturn(fixed, &r) || r.LBA != 0x332211 || r.Count != 7 || r.Status != 0x51 || r.Error != 4 {
		t.Errorf("%+v", r)
	}
	if parseATAReturn(append([]byte{0x72, 1, 0, 0, 0, 0, 0, 2}, 0x02, 0), &Regs{}) || parseATAReturn(make([]byte, 32), &Regs{}) {
		t.Error("Antwort ohne ATA-Register angenommen")
	}
	for e, want := range map[error]string{
		&ATAError{Cmd: 0xF4, Status: 0x51, Err: 4}:        "ABRT",
		&ATAError{Cmd: 0xF4, Status: 0x51, Err: 0x40}:     "0xF4",
		&SCSIError{Key: 5, ASC: 0x24}:                     "ungültiges Feld",
		&SCSIError{Key: 2, ASC: 4}:                        "nicht bereit",
		&SCSIError{Key: 7}:                                "geschützt",
		&SCSIError{Key: 3, ASC: 0x11, HostInfo: "(host)"}: "(host)",
	} {
		if !strings.Contains(e.Error(), want) {
			t.Errorf("%q ohne %q", e, want)
		}
	}
}
