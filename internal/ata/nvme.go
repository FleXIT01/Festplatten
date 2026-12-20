package ata

import (
	"encoding/binary"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// NVMeController sind ausgewertete Identify-Controller-Daten.
type NVMeController struct {
	VendorID        uint16 `json:"vendor_id"`
	Serial          string `json:"serial"`
	Model           string `json:"model"`
	Firmware        string `json:"firmware"`
	OACS            uint16 `json:"oacs"`
	FormatSupported bool   `json:"format_supported"`
	FwDownload      bool   `json:"firmware_download"`
	SelfTest        bool   `json:"self_test"`
	FwSlots         int    `json:"firmware_slots"`
	FwSlot1RO       bool   `json:"firmware_slot1_readonly"`
	SanitizeCrypto  bool   `json:"sanitize_crypto"`
	SanitizeBlock   bool   `json:"sanitize_block"`
	SanitizeOverwr  bool   `json:"sanitize_overwrite"`
	FormatCrypto    bool   `json:"format_crypto_erase"`
	FormatAllNS     bool   `json:"format_all_namespaces"`
	Namespaces      uint32 `json:"namespaces"`
	TotalCapacity   string `json:"total_capacity_bytes"`
	FwUpdateGran    int    `json:"fw_update_granularity"`
	ErrLogEntries   int    `json:"error_log_capacity"` // Plätze im Fehlerprotokoll (ELPE+1)
	Raw             []byte `json:"-"`
}

// NVMeNamespace beschreibt einen Namespace.
type NVMeNamespace struct {
	Size        uint64     `json:"size_blocks"`
	Capacity    uint64     `json:"capacity_blocks"`
	Utilization uint64     `json:"utilization_blocks"`
	CurrentLBAF int        `json:"current_lbaf"`
	LBAFormats  []NVMeLBAF `json:"lba_formats"`
	BlockSize   int        `json:"block_size"`
}

// NVMeLBAF ist ein LBA-Format.
type NVMeLBAF struct {
	Index    int `json:"index"`
	DataSize int `json:"data_size"`
	MetaSize int `json:"metadata_size"`
	RelPerf  int `json:"relative_performance"`
}

func trimStr(b []byte) string { return strings.TrimSpace(strings.TrimRight(string(b), "\x00")) }

func le128(b []byte) *big.Int {
	be := make([]byte, 16)
	for i := 0; i < 16; i++ {
		be[15-i] = b[i]
	}
	return new(big.Int).SetBytes(be)
}

// IsNVMe prüft, ob das Gerät NVMe-Befehle beantwortet.
func IsNVMe(d disk.Device) bool {
	if d.IsFile() {
		return false
	}
	_, err := nvmeIdentify(d.Fd(), 1, 0)
	return err == nil
}

// NVMeIdentifyController liest Identify Controller (CNS 1).
func NVMeIdentifyController(d disk.Device) (*NVMeController, error) {
	if d.IsFile() {
		return nil, ErrUnsupported
	}
	b, err := nvmeIdentify(d.Fd(), 1, 0)
	if err != nil {
		return nil, err
	}
	return ParseNVMeController(b), nil
}

// ParseNVMeController wertet die 4096 Byte von Identify Controller aus.
func ParseNVMeController(b []byte) *NVMeController {
	if len(b) < 4096 {
		b = append(b, make([]byte, 4096-len(b))...)
	}
	c := &NVMeController{Raw: b}
	c.VendorID = binary.LittleEndian.Uint16(b[0:])
	c.Serial = trimStr(b[4:24])
	c.Model = trimStr(b[24:64])
	c.Firmware = trimStr(b[64:72])
	c.OACS = binary.LittleEndian.Uint16(b[256:])
	c.SelfTest = c.OACS&(1<<4) != 0
	c.FormatSupported = c.OACS&(1<<1) != 0
	c.FwDownload = c.OACS&(1<<2) != 0
	frmw := b[260]
	c.FwSlot1RO = frmw&1 != 0
	c.FwSlots = int(frmw>>1) & 0x7
	c.TotalCapacity = le128(b[280:296]).String()
	c.Namespaces = binary.LittleEndian.Uint32(b[516:])
	fna := b[524]
	c.FormatAllNS = fna&1 != 0
	c.FormatCrypto = fna&4 != 0
	sc := binary.LittleEndian.Uint32(b[328:])
	c.SanitizeCrypto = sc&1 != 0
	c.SanitizeBlock = sc&2 != 0
	c.SanitizeOverwr = sc&4 != 0
	c.FwUpdateGran = int(b[319]) * 4096
	c.ErrLogEntries = int(b[262]) + 1
	return c
}

// NVMeErrorEntry ist ein Eintrag im Fehlerprotokoll (Log 0x01).
type NVMeErrorEntry struct {
	Count   uint64 `json:"count"` // laufende Nummer des Fehlers
	Queue   uint16 `json:"queue"` // 0 = Admin-Befehl (Verwaltung), sonst Lese-/Schreibbefehl
	Command uint16 `json:"command_id"`
	SCT     int    `json:"status_type"`
	SC      int    `json:"status_code"`
	LBA     uint64 `json:"lba"`
	NSID    uint32 `json:"nsid"`
	Text    string `json:"text"`
	Media   bool   `json:"media_error"` // echter Medienfehler (Lesen/Schreiben/Prüfsumme)
}

// ParseNVMeErrorLog wertet Log 0x01 aus (64 Byte je Eintrag, neueste zuerst; leere Einträge
// haben die Nummer 0).
func ParseNVMeErrorLog(b []byte) []NVMeErrorEntry {
	var out []NVMeErrorEntry
	for off := 0; off+64 <= len(b); off += 64 {
		e := b[off : off+64]
		n := binary.LittleEndian.Uint64(e[0:])
		if n == 0 {
			continue
		}
		st := binary.LittleEndian.Uint16(e[12:]) >> 1
		x := NVMeErrorEntry{Count: n, Queue: binary.LittleEndian.Uint16(e[8:]), Command: binary.LittleEndian.Uint16(e[10:]),
			SC: int(st & 0xff), SCT: int(st>>8) & 7, LBA: binary.LittleEndian.Uint64(e[16:]), NSID: binary.LittleEndian.Uint32(e[24:])}
		x.Text, x.Media = nvmeLogStatus(x.SCT, x.SC)
		out = append(out, x)
	}
	return out
}

func nvmeLogStatus(sct, sc int) (string, bool) {
	switch sct {
	case 0:
		m := map[int]string{0x00: "erfolgreich", 0x01: "ungültiger Befehl", 0x02: "ungültiges Feld im Befehl",
			0x04: "Datenübertragungsfehler", 0x05: "abgebrochen (Stromausfall)", 0x06: "interner Fehler",
			0x07: "abgebrochen (auf Anforderung)", 0x0B: "ungültiger Namespace", 0x80: "Adresse außerhalb des Laufwerks",
			0x81: "Kapazität überschritten", 0x82: "Namespace nicht bereit"}
		if t, ok := m[sc]; ok {
			return t, sc == 0x04 || sc == 0x06
		}
	case 1:
		m := map[int]string{0x02: "ungültiges Protokoll", 0x05: "ungültiger Firmware-Platz", 0x06: "ungültiges Firmware-Image",
			0x09: "ungültige Protokollseite", 0x0B: "Firmware braucht Neustart", 0x1D: "Sanitize fehlgeschlagen"}
		if t, ok := m[sc]; ok {
			return t, false
		}
	case 2:
		m := map[int]string{0x80: "Schreibfehler", 0x81: "nicht lesbarer Bereich (Lesefehler)", 0x82: "Prüfsummenfehler (Guard)",
			0x83: "Prüfsummenfehler (App-Tag)", 0x84: "Prüfsummenfehler (Ref-Tag)", 0x85: "Vergleich fehlgeschlagen",
			0x86: "Zugriff verweigert", 0x87: "nicht zugewiesener Block gelesen"}
		if t, ok := m[sc]; ok {
			return t, sc != 0x86 && sc != 0x87
		}
	}
	return fmt.Sprintf("Status %d/0x%02x", sct, sc), sct == 2
}

// NVMeErrorLog liest bis zu n Einträge des Fehlerprotokolls.
func NVMeErrorLog(d disk.Device, n int) ([]NVMeErrorEntry, error) {
	if n < 1 {
		n = 1
	}
	if n > 64 {
		n = 64
	}
	b, err := nvmeGetLog(d.Fd(), 0x01, 0xFFFFFFFF, 64*n)
	if err != nil {
		return nil, err
	}
	return ParseNVMeErrorLog(b), nil
}

// NVMeIdentifyNamespace liest Identify Namespace (CNS 0).
func NVMeIdentifyNamespace(d disk.Device, nsid uint32) (*NVMeNamespace, error) {
	if nsid == 0 {
		nsid = nvmeNSID(d.Fd())
	}
	b, err := nvmeIdentify(d.Fd(), 0, nsid)
	if err != nil {
		return nil, err
	}
	ns := &NVMeNamespace{Size: binary.LittleEndian.Uint64(b[0:]), Capacity: binary.LittleEndian.Uint64(b[8:]), Utilization: binary.LittleEndian.Uint64(b[16:])}
	nlbaf := int(b[25]) + 1
	flbas := b[26]
	ns.CurrentLBAF = int(flbas & 0xf)
	for i := 0; i < nlbaf && i < 16; i++ {
		v := binary.LittleEndian.Uint32(b[128+4*i:])
		lf := NVMeLBAF{Index: i, MetaSize: int(v & 0xffff), DataSize: 1 << ((v >> 16) & 0xff), RelPerf: int(v>>24) & 3}
		ns.LBAFormats = append(ns.LBAFormats, lf)
		if i == ns.CurrentLBAF {
			ns.BlockSize = lf.DataSize
		}
	}
	return ns, nil
}

// NVMeSMART ist das Health-Log (Log-ID 0x02).
type NVMeSMART struct {
	CriticalWarning  byte     `json:"critical_warning"`
	TemperatureC     int      `json:"temperature_c"`
	AvailableSpare   int      `json:"available_spare_pct"`
	SpareThreshold   int      `json:"spare_threshold_pct"`
	PercentageUsed   int      `json:"percentage_used"`
	DataUnitsRead    *big.Int `json:"data_units_read"`
	DataUnitsWritten *big.Int `json:"data_units_written"`
	HostReads        *big.Int `json:"host_read_commands"`
	HostWrites       *big.Int `json:"host_write_commands"`
	BusyMinutes      *big.Int `json:"controller_busy_minutes"`
	PowerCycles      *big.Int `json:"power_cycles"`
	PowerOnHours     *big.Int `json:"power_on_hours"`
	UnsafeShutdowns  *big.Int `json:"unsafe_shutdowns"`
	MediaErrors      *big.Int `json:"media_errors"`
	ErrorLogEntries  *big.Int `json:"error_log_entries"`
	WarnTempMinutes  uint32   `json:"warning_temp_minutes"`
	CritTempMinutes  uint32   `json:"critical_temp_minutes"`
	SensorTemps      []int    `json:"sensor_temps_c,omitempty"`
}

// ParseNVMeSMART wertet ein 512-Byte-Health-Log aus.
func ParseNVMeSMART(b []byte) *NVMeSMART {
	s := &NVMeSMART{CriticalWarning: b[0], AvailableSpare: int(b[3]), SpareThreshold: int(b[4]), PercentageUsed: int(b[5])}
	s.TemperatureC = int(binary.LittleEndian.Uint16(b[1:])) - 273
	s.DataUnitsRead = le128(b[32:])
	s.DataUnitsWritten = le128(b[48:])
	s.HostReads = le128(b[64:])
	s.HostWrites = le128(b[80:])
	s.BusyMinutes = le128(b[96:])
	s.PowerCycles = le128(b[112:])
	s.PowerOnHours = le128(b[128:])
	s.UnsafeShutdowns = le128(b[144:])
	s.MediaErrors = le128(b[160:])
	s.ErrorLogEntries = le128(b[176:])
	s.WarnTempMinutes = binary.LittleEndian.Uint32(b[192:])
	s.CritTempMinutes = binary.LittleEndian.Uint32(b[196:])
	for i := 0; i < 8; i++ {
		t := int(binary.LittleEndian.Uint16(b[200+2*i:]))
		if t != 0 {
			s.SensorTemps = append(s.SensorTemps, t-273)
		}
	}
	return s
}

// NVMeReadSMART liest das Health-Log.
func NVMeReadSMART(d disk.Device) (*NVMeSMART, error) {
	b, err := nvmeGetLog(d.Fd(), 0x02, 0xFFFFFFFF, 512)
	if err != nil {
		return nil, err
	}
	return ParseNVMeSMART(b), nil
}

// NVMeSanitizeStatus liest das Sanitize-Status-Log (0x81).
func NVMeSanitizeStatus(d disk.Device) (SanitizeProgress, error) {
	b, err := nvmeGetLog(d.Fd(), 0x81, 0xFFFFFFFF, 512)
	if err != nil {
		return SanitizeProgress{}, err
	}
	sprog := binary.LittleEndian.Uint16(b[0:])
	sstat := binary.LittleEndian.Uint16(b[2:]) & 0x7
	p := SanitizeProgress{Percent: float64(sprog) * 100 / 65536}
	switch sstat {
	case 1, 4:
		p.Completed, p.Percent = true, 100
	case 2:
		p.InProgress = true
	case 3:
		p.Failed = true
	}
	return p, nil
}

// NVMeSanitize startet Sanitize: "block", "crypto", "overwrite", "exit".
func NVMeSanitize(d disk.Device, kind string, passes int) error {
	act := map[string]uint32{"exit": 1, "block": 2, "overwrite": 3, "crypto": 4}[kind]
	if act == 0 {
		return fmt.Errorf("unbekannte Sanitize-Art %q", kind)
	}
	if kind == "overwrite" && (passes < 1 || passes > 16) {
		return fmt.Errorf("NVMe Sanitize Overwrite: %d Durchgänge nicht möglich (erlaubt 1 bis 16)", passes)
	}
	if passes < 1 || passes > 16 {
		passes = 1 // bei Block/Crypto ohne Bedeutung
	}
	// OWPASS hat 4 Bit; 0 bedeutet laut NVMe-Spezifikation 16 Durchgänge.
	return nvmeSanitize(d.Fd(), act, uint32(passes%16), 0, false)
}

// NVMeFormat führt Format NVM aus (ses: 0 keine Löschung, 1 User Data Erase, 2 Crypto Erase).
func NVMeFormat(d disk.Device, ses int, lbaf int) error {
	nsid := nvmeNSID(d.Fd())
	if lbaf < 0 {
		if ns, err := NVMeIdentifyNamespace(d, nsid); err == nil {
			lbaf = ns.CurrentLBAF
		} else {
			lbaf = 0
		}
	}
	return nvmeFormat(d.Fd(), nsid, uint32(lbaf), uint32(ses))
}

// NVMeSelfTest startet (1=kurz, 2=erweitert, 0xF=Abbruch).
func NVMeSelfTest(d disk.Device, code int) error { return nvmeSelfTest(d.Fd(), uint32(code)) }

// NVMeSelfTestResult ist ein Eintrag im Selbsttest-Log.
type NVMeSelfTestResult struct {
	Code       int    `json:"code"`
	Result     string `json:"result"`
	PowerOnHrs uint64 `json:"power_on_hours"`
}

// NVMeSelfTestLog liest Log 0x06.
func NVMeSelfTestLog(d disk.Device) (int, int, []NVMeSelfTestResult, error) {
	b, err := nvmeGetLog(d.Fd(), 0x06, 0xFFFFFFFF, 564)
	if err != nil {
		return 0, 0, nil, err
	}
	cur, compl := int(b[0]&0xf), int(b[1]&0x7f)
	var res []NVMeSelfTestResult
	names := []string{"ohne Fehler", "abgebrochen (Befehl)", "abgebrochen (Reset)", "abgebrochen (Namespace)", "Fehler (unbekanntes Segment)",
		"Fehler (Segment)", "Fehler (fataler Fehler)", "abgebrochen (unbekannt)", "Fehler (Sanitize)"}
	for i := 0; i < 20; i++ {
		e := b[4+28*i:]
		st := int(e[0])
		if st&0xf == 0xf {
			continue
		}
		r := NVMeSelfTestResult{Code: st >> 4, PowerOnHrs: binary.LittleEndian.Uint64(e[4:])}
		if st&0xf < len(names) {
			r.Result = names[st&0xf]
		}
		res = append(res, r)
	}
	return cur, compl, res, nil
}

// NVMeFirmwareSlots liest Log 0x03.
func NVMeFirmwareSlots(d disk.Device) (int, []string, error) {
	b, err := nvmeGetLog(d.Fd(), 0x03, 0xFFFFFFFF, 512)
	if err != nil {
		return 0, nil, err
	}
	active := int(b[0] & 0x7)
	var slots []string
	for i := 0; i < 7; i++ {
		slots = append(slots, trimStr(b[8+8*i:16+8*i]))
	}
	return active, slots, nil
}

// NVMeFirmwareUpdate lädt ein Image hoch und aktiviert es in slot (1-7).
// action: 1 = ersetzen+aktivieren bei Reset, 3 = sofort aktivieren.
func NVMeFirmwareUpdate(d disk.Device, img []byte, slot int, action int, gran int) error {
	if len(img)%4 != 0 {
		pad := make([]byte, 4-len(img)%4)
		img = append(img, pad...)
	}
	chunk := 32 << 10
	if gran > 0 && gran < chunk {
		chunk = gran
	}
	if err := nvmeFwDownload(d.Fd(), img, chunk); err != nil {
		return err
	}
	return nvmeFwCommit(d.Fd(), uint32(slot), uint32(action))
}

// WaitSanitize wartet auf Abschluss und ruft progress regelmäßig auf.
func WaitSanitize(status func() (SanitizeProgress, error), progress func(SanitizeProgress), max time.Duration) error {
	deadline := time.Now().Add(max)
	time.Sleep(SanitizeInitialWait)
	for time.Now().Before(deadline) {
		p, err := status()
		if err != nil {
			return err
		}
		if progress != nil {
			progress(p)
		}
		if p.Failed {
			return fmt.Errorf("Sanitize vom Laufwerk als FEHLGESCHLAGEN gemeldet")
		}
		if p.Completed && !p.InProgress {
			return nil
		}
		time.Sleep(SanitizePollInterval)
	}
	return fmt.Errorf("Zeitüberschreitung beim Warten auf Sanitize")
}
