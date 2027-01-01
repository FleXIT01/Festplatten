package app

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/sysrepair"
	"github.com/flexit01/festplatten/internal/ui"
)

func cmdSysRepair(args []string) error {
	c := find("sysrepair")
	fs := flags(c)
	apply := fs.Bool("apply", false, "Reparieren, nicht nur untersuchen")
	undo := fs.Bool("undo", false, "Die letzte Reparatur zurücknehmen")
	partN := fs.Int("part", 0, "Partition mit dem System, falls es mehrere gibt")
	force := fs.Bool("force", false, "Auch reparieren, wenn das Laufwerk Zeichen eines Defekts zeigt")
	paths, err := parse(fs, args)
	if err != nil {
		return err
	}
	return repairSystems(paths, *partN, repairJob{apply: *apply, undo: *undo, force: *force})
}

// repairSystems untersucht oder repariert alles, was auf den Laufwerken startet.
func repairSystems(paths []string, partN int, do repairJob) (err error) {
	var bad []error
	defer func() { reportSysRepairErrors(append(bad, err)) }()
	if os.Geteuid() != 0 {
		return errors.New("die Systemreparatur braucht Administratorrechte (sudo)")
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return errors.New("die Systemreparatur gibt es nur für Rechner mit 64 Bit (Intel, AMD oder ARM)")
	}
	write := do.apply || do.undo
	if len(paths) == 0 {
		if paths, err = sysRepairDisks(); err != nil {
			return err
		}
	}
	if write {
		if err := mayWrite(paths); err != nil {
			return err
		}
	}
	vols, err := sysrepair.Scan(paths, !write)
	if err != nil {
		return err
	}
	defer closeInto(&err, func() error { return vols.Close() })
	if !do.windowsOnly {
		if err := vols.OpenNested(askLUKS, write); err != nil {
			return err
		}
	}
	sys, wins, err := chooseSystems(vols, partN, do.windowsOnly)
	if err != nil {
		return err
	}
	for _, w := range wins { // zuerst: Eine zerstörte EFI-Partition braucht auch Linux
		if err := do.windows(w, &vols); err != nil {
			bad = append(bad, err)
		}
	}
	if sys != nil {
		if err := do.linux(*sys, &vols); err != nil {
			bad = append(bad, err)
		}
	}
	for i := 0; i+1 < len(bad); i++ {
		ui.Err("%v", bad[i])
	}
	if len(bad) > 0 {
		last := bad[len(bad)-1]
		bad = bad[:len(bad)-1] // der letzte Fehler wird zurückgegeben und dort gemeldet
		return last
	}
	return nil
}

// mayWrite prüft vor dem ersten Schreiben die Rechte des Auftrags und ob noch die bestätigten Laufwerke dastecken.
func mayWrite(paths []string) error {
	for _, p := range paths {
		if disk.WriteGuard != nil {
			if err := disk.WriteGuard(p); err != nil {
				return err
			}
		}
		if err := ensureSameDrive(p, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

type repairJob struct{ apply, undo, force, windowsOnly bool }

// may prüft vor dem ersten Schreiben das Laufwerk und holt das Ja.
func (j repairJob) may(sick bool, name, where string) error {
	if sick && !j.force {
		return coded("sick", errors.New("das Laufwerk zeigt Zeichen eines Defekts – zuerst die Daten sichern (fpt rescue), danach mit --force reparieren"))
	}
	if !ui.ConfirmRisky("JA", "%s auf %s reparieren", name, where) {
		return errors.New("abgebrochen")
	}
	return nil
}

func (j repairJob) linux(sys sysrepair.Candidate, vols *sysrepair.Volumes) error {
	name := linuxName(sys)
	ui.Header(ui.Tf("Systemreparatur: %s", name))
	ui.Info("Gefunden auf %s", volumeName(sys.Vol))
	found := sysRepairReport{Kind: "linux", Name: name}
	if sys.Sealed {
		reportSysRepair(found)
		return sysrepair.ErrSealed
	}
	if j.undo {
		return undoSystem(sys, *vols)
	}
	sick := driveSick(sys.Vol.Disk)
	found.Sick = sick
	rep, err := examine(sys, *vols)
	if err != nil {
		reportSysRepair(found)
		return err
	}
	found.State, found.Faults = "faults", rep.Faults
	if len(rep.Faults) == 0 {
		found.State = "fine"
	}
	reportSysRepair(found)
	if len(rep.Faults) == 0 {
		ui.OK("Kernel, Startdateien und Programme sind in Ordnung.")
		ui.Info("Startet es trotzdem nicht, liegt es eher an der Hardware, am BIOS/UEFI oder an der Grafik.")
		return nil
	}
	if !j.apply {
		ui.Info("Geändert wurde nichts. Reparieren: fpt sysrepair %s --apply", sys.Vol.Disk)
		return nil
	}
	if err := j.may(sick, name, volumeName(sys.Vol)); err != nil {
		return err
	}
	if rep.LostESP {
		if rep.Pi {
			ui.Info("Das Dateisystem der Startpartition ist zerstört. Ich stelle es wieder her.")
		} else {
			ui.Info("Das Dateisystem der EFI-Partition ist zerstört. Ich stelle es wieder her.")
		}
		if err := sysrepair.RestoreESP(sys.Vol.Disk, vols, rep.Pi); err != nil {
			return err
		}
	}
	return repairSystem(sys, *vols)
}

func linuxName(sys sysrepair.Candidate) string {
	if sys.Name == "" {
		return ui.T("Linux (Name nicht lesbar)")
	}
	return sys.Name
}

// askLUKS fragt nach dem Kennwort eines verschlüsselten Teils. Ein mitgegebenes (FPT_KEY) gilt nur für den ersten Versuch.
func askLUKS(v *sysrepair.Volume, try int) []byte {
	if pw := os.Getenv("FPT_KEY"); pw != "" && try == 0 {
		return []byte(pw)
	}
	if !ui.IsTerminal(os.Stdin) {
		return nil
	}
	if try > 0 {
		ui.Warn("Das Kennwort stimmt nicht.")
	}
	return []byte(ui.ReadPassword(ui.Tf("Kennwort für den verschlüsselten Teil auf %s (leer: auslassen): ", volumeName(v))))
}

func closeInto(err *error, f func() error) {
	if e := f(); e != nil && *err == nil {
		*err = e
	}
}

func volumeName(v *sysrepair.Volume) string {
	if v.Part == 0 {
		return v.Disk
	}
	return ui.Tf("%s, Partition %d", v.Disk, v.Part)
}

// sysRepairDisks sind alle Laufwerke außer dem, von dem gerade gestartet wurde.
func sysRepairDisks() ([]string, error) {
	l, err := disk.List()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, i := range l {
		if !i.System && i.Size > 0 && !strings.HasPrefix(i.Path, "/dev/loop") && !strings.HasPrefix(i.Path, "/dev/sr") {
			out = append(out, i.Path)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("kein Laufwerk gefunden, das sich reparieren lässt – das laufende System kann sich nicht selbst reparieren, dafür den fpt-Live-Stick starten")
	}
	return out, nil
}

// chooseSystems sucht ein Linux und alle Windows. Mit partN gilt nur, was auf dieser Partition liegt.
func chooseSystems(vols sysrepair.Volumes, partN int, windowsOnly bool) (*sysrepair.Candidate, []*sysrepair.WinSystem, error) {
	if busy := sysrepair.Busy(vols); len(busy) > 0 {
		return nil, nil, coded("busy", fmt.Errorf("gerade in Verwendung: %s – das laufende System kann sich nicht selbst reparieren, dafür den fpt-Live-Stick starten", strings.Join(busy, ", ")))
	}
	var all []sysrepair.Candidate
	var err error
	if !windowsOnly {
		if all, err = sysrepair.FindSystems(vols, os.TempDir()); err != nil {
			return nil, nil, err
		}
	}
	var hit []sysrepair.Candidate
	for _, s := range all {
		if partN == 0 || s.Vol.Part == partN {
			hit = append(hit, s)
		}
	}
	if len(hit) > 1 {
		for _, s := range hit {
			ui.Info("%s: %s", volumeName(s.Vol), s.Name)
			reportSysRepair(sysRepairReport{Kind: "choice", Name: s.Name, Part: s.Vol.Part})
		}
		return nil, nil, coded("several", errors.New("es gibt mehrere Systeme – das richtige mit GERÄT und --part N auswählen"))
	}
	found, notes, err := sysrepair.FindWindows(vols, os.TempDir())
	if err != nil {
		return nil, nil, err
	}
	for _, n := range notes {
		ui.Info("%s", n)
	}
	var wins []*sysrepair.WinSystem
	for _, w := range found {
		ok := partN == 0
		for _, v := range w.Vols {
			ok = ok || v.Part == partN
		}
		if ok {
			wins = append(wins, w)
		}
	}
	if len(hit) == 1 {
		return &hit[0], wins, nil
	}
	if len(wins) > 0 {
		return nil, wins, nil
	}
	if windowsOnly {
		return nil, nil, coded("none", errors.New("kein Windows gefunden"))
	}
	for _, v := range vols {
		if strings.HasPrefix(v.Type, "LUKS") && !vols.Opened(v) {
			return nil, nil, coded("locked", fmt.Errorf("%s ist verschlüsselt (%s) – ohne das richtige Kennwort kann fpt dort nichts reparieren", volumeName(v), v.Type))
		}
	}
	return nil, nil, coded("none", errors.New("kein Linux und kein Windows gefunden"))
}

// driveSick sagt, ob das Laufwerk selbst am Ende ist. Dann ist jede Reparatur gefährlich.
func driveSick(path string) bool {
	d, err := openRead(path, false)
	if err != nil {
		return false
	}
	defer d.Close()
	s, err := smart.Read(d)
	if err != nil || s == nil {
		ui.Info("Gesundheitswerte gibt dieses Laufwerk nicht heraus.")
		return false
	}
	if s.Health == "SCHLECHT" {
		ui.Err("Das Laufwerk selbst ist krank (%s). Zuerst die Daten sichern.", ui.T(s.Health))
		return true
	}
	return false
}

// reportSysRepairErrors meldet der Oberfläche, woran es lag.
func reportSysRepairErrors(errs []error) {
	for _, err := range errs {
		var c codedError
		switch {
		case err == nil:
		case errors.Is(err, pkgrepo.ErrOffline):
			reportSysRepair(sysRepairReport{Error: "offline"})
		case errors.Is(err, sysrepair.ErrSealed):
			reportSysRepair(sysRepairReport{Error: "sealed"})
		case errors.Is(err, sysrepair.ErrUnknownSystem):
			reportSysRepair(sysRepairReport{Error: "unknown"})
		case errors.As(err, &c):
			reportSysRepair(sysRepairReport{Error: c.code})
		}
	}
}

// inside hängt das System ein, führt f aus und hängt es in jedem Fall wieder aus.
func inside(sys sysrepair.Candidate, vols sysrepair.Volumes, write bool, f func(*sysrepair.Mounted) error) (err error) {
	dir, err := os.MkdirTemp("", "fpt-system")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	m, err := sysrepair.Mount(sys, vols, dir, write)
	if err != nil {
		return err
	}
	defer closeInto(&err, m.Close)
	return f(m)
}

func examine(sys sysrepair.Candidate, vols sysrepair.Volumes) (rep *sysrepair.Report, err error) {
	ui.Info("Ich untersuche das System, dabei wird nur gelesen …")
	err = inside(sys, vols, false, func(m *sysrepair.Mounted) error {
		rep, err = sysrepair.Diagnose(m, runtime.GOARCH)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, n := range rep.Notes {
		ui.Info("%s", n)
	}
	for _, f := range rep.Faults {
		ui.Warn("%s", f)
	}
	return rep, nil
}

func repairSystem(sys sysrepair.Candidate, vols sysrepair.Volumes) error {
	for _, v := range vols {
		if v.Disk != sys.Vol.Disk {
			continue
		}
		changed, err := sysrepair.CheckFS(v, true)
		if err != nil {
			return err
		}
		if changed {
			ui.OK("Dateisystem auf %s ausgebessert.", volumeName(v))
		}
	}
	var res *sysrepair.Result
	err := inside(sys, vols, true, func(m *sysrepair.Mounted) (err error) {
		res, err = sysrepair.Repair(m.Root, sysrepair.Options{Client: distro.NewClient(), Arch: runtime.GOARCH, Now: time.Now(), Mounted: m,
			Log: func(f string, a ...any) { ui.Info(f, a...) }})
		return err
	})
	if err != nil {
		ui.Info("Nochmals versuchen geht jederzeit. Alles zurücknehmen: fpt sysrepair %s --undo", sys.Vol.Disk)
		return err
	}
	done := sysRepairReport{Kind: "linux", Name: linuxName(sys), State: "repaired", Faults: res.Remains}
	if len(res.Remains) > 0 {
		done.State = "partly"
	}
	reportSysRepair(done)
	if len(res.Remains) > 0 {
		for _, r := range res.Remains {
			ui.Warn("%s", r)
		}
		if res.Boots {
			return errors.New("das System sollte wieder starten, ganz in Ordnung ist es aber noch nicht – mit Internet noch einmal reparieren")
		}
		return errors.New("das System ist noch nicht ganz in Ordnung")
	}
	ui.OK("Repariert. Alles ist noch einmal geprüft und stimmt jetzt.")
	ui.Info("Jetzt den Stick abstecken und neu starten. Falls etwas nicht passt: fpt sysrepair %s --undo", sys.Vol.Disk)
	return nil
}

func undoSystem(sys sysrepair.Candidate, vols sysrepair.Volumes) error {
	if !ui.ConfirmRisky("JA", "Letzte Reparatur auf %s zurücknehmen", volumeName(sys.Vol)) {
		return errors.New("abgebrochen")
	}
	return inside(sys, vols, true, func(m *sysrepair.Mounted) error {
		b := sysrepair.Backups(m.Root)
		if len(b) == 0 {
			return errors.New("es gibt keine Reparatur, die sich zurücknehmen lässt")
		}
		dev := sys.Vol.Disk
		if v := m.Where["/boot"]; v != nil {
			dev = v.Disk
		}
		n, err := sysrepair.Undo(m.Root, b[0], dev)
		if err != nil {
			return err
		}
		ui.OK("%d Änderungen zurückgenommen.", n)
		reportSysRepair(sysRepairReport{Kind: "linux", Name: linuxName(sys), State: "undone"})
		return nil
	})
}

func repairWindowsBoot(dev string, apply bool) error {
	return repairSystems([]string{disk.ResolvePath(dev)}, 0, repairJob{apply: apply, windowsOnly: true})
}
