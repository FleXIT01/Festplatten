package app

import (
	"crypto/rand"
	"os"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
)

// Simulierte Laufwerke für Trockenläufe und Tests – nur mit FPT_SIM=1, damit sie
// nie versehentlich auftauchen. Pfad: sim:ata oder sim:nvme, Zusätze mit Doppelpunkt:
//
//	lie     Firmware meldet Erfolg, löscht aber nicht
//	hpa     64 Sektoren per HPA versteckt
//	hpalock wie hpa, aber das Entfernen wird vom Laufwerk abgelehnt
//	frozen  ATA-Security „frozen“ (BIOS-Sperre)
//	eis     wie frozen, die Sperre bleibt auch nach einem Standby
//	nosan   kein Sanitize (nur Security Erase bzw. Format)
//	nohw    gar keine Hardware-Löschung (weder Sanitize noch Security Erase)
//	hdd     Festplatte (drehend)
//	sshd    Hybridfestplatte (drehend mit Flash-Cache)
//	stick   USB-Stick (kein ATA-Befehlsweg)
//	defekt  zwei unlesbare Sektoren bei 20 MiB
//	4kn     arbeitet mit 4096-Byte-Sektoren
//	usb     am USB-Adapter angeschlossen
//	perc    logisches Laufwerk eines Hardware-RAID-Controllers (Dell PERC, keine ATA-Befehle)
//
// Beispiel: FPT_SIM=1 fpt sanitize sim:ata:lie --yes
var (
	simMu     sync.Mutex
	simDrives = map[string]*ata.SimDrive{}
)

type simHandle struct{ *ata.SimDrive }

func (simHandle) Close() error { return nil } // bleibt für weitere Befehle im selben Prozess erhalten

func simEnabled(path string) bool {
	return strings.HasPrefix(path, "sim:") && os.Getenv("FPT_SIM") != ""
}

func openSim(path string) (disk.Device, *disk.Info) {
	simMu.Lock()
	defer simMu.Unlock()
	s := simDrives[path]
	if s == nil {
		parts := strings.Split(path, ":")
		kind := "ata"
		if len(parts) > 1 && parts[1] == "nvme" {
			kind = "nvme"
		}
		s = ata.NewSimDrive(kind, 64<<20)
		lock := ""
		for _, o := range parts[2:] {
			switch o {
			case "lie":
				s.Lie = true
			case "hpa":
				s.HPASectors = 64
			case "hpalock": // HPA lässt sich nicht entfernen
				s.HPASectors, s.HPALocked = 64, true
			case "frozen":
				s.Frozen = true
			case "eis": // Sperre bleibt auch nach dem Standby
				s.Frozen, s.FrozenForever = true, true
			case "gesperrt": // Security Erase durch Stromausfall unterbrochen: fpts eigenes Kennwort ist noch gesetzt
				lock = "fpt"
			case "fremdpw":
				lock = "geheim"
			case "stumm": // nach der Firmware-Löschung lässt sich nichts mehr lesen
				s.Mute = true
			case "nosan":
				s.SanCrypto, s.SanBlock, s.SanOverwrite = false, false, false
			case "nohw":
				s.SanCrypto, s.SanBlock, s.SanOverwrite, s.SecuritySupported, s.Enhanced, s.FormatCrypto = false, false, false, false, false, false
			case "hdd":
				s.Model, s.RPM = "FPT Simulated HDD", 7200
			case "sshd":
				s.Model, s.RPM = "ST1000LX015-1U7172 SSHD", 5400
			case "pending": // sterbende Platte: schwebende, neu zugewiesene und unkorrigierbare Sektoren
				s.SmartRaw = map[int]uint64{5: 40, 9: 31000, 194: 41, 197: 120, 198: 8}
			case "crc": // Kabel-/Adapterproblem
				s.SmartRaw = map[int]uint64{9: 1200, 194: 35, 199: 57}
			case "hot":
				s.SmartRaw = map[int]uint64{9: 1200, 194: 61}
			case "worn": // NVMe verschlissen, nur noch lesbar
				s.NVMeCritical, s.NVMePercentUse = 0x08, 103
			case "defekt":
				s.BadLo, s.BadHi = 20<<20, 20<<20+1024
			case "4kn":
				s.Sector = 4096
			case "stick":
				s.NoATA, s.Model = true, "FPT Simulated Stick"
			case "perc":
				s.NoATA, s.Model = true, "PERC H730P Mini"
				s.SanCrypto, s.SanBlock, s.SanOverwrite, s.SecuritySupported, s.Enhanced, s.FormatCrypto = false, false, false, false, false, false
			}
		}
		s.Start()
		old := make([]byte, 64<<20) // „Altdaten“ überall, auch im versteckten Bereich
		_, _ = rand.Read(old)
		s.SetRaw(old)
		if lock != "" {
			s.LockWith(lock)
		}
		simDrives[path] = s
	}
	inf := &disk.Info{Path: path, Name: path, Model: s.Model, Serial: s.SerialNumber(), Size: s.Size(), LogicalSector: s.SectorSize(),
		PhysicalSector: 4096, Transport: s.Kind, RotationalKnown: true}
	for _, o := range strings.Split(path, ":") {
		switch o {
		case "hdd", "sshd":
			inf.Rotational = true
		case "stick":
			inf.Transport, inf.Removable = "usb", true
		case "usb":
			inf.Transport = "usb"
		case "perc":
			inf.Transport, inf.Vendor, inf.Driver, inf.Rotational = "scsi", "DELL", "megaraid_sas", true
		}
	}
	return simHandle{s}, inf
}
