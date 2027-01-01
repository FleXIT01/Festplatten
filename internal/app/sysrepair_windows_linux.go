package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/sysrepair"
	"github.com/flexit01/festplatten/internal/ui"
)

func openWindows(w *sysrepair.WinSystem, write bool, f func() error) (err error) {
	if err := w.Open(os.TempDir(), write); err != nil {
		return err
	}
	defer closeInto(&err, w.Close)
	return f()
}

// windows untersucht und repariert die Startdateien der Windows auf einem Laufwerk.
func (j repairJob) windows(w *sysrepair.WinSystem, vols *sysrepair.Volumes) error {
	if j.undo {
		return undoWindows(w)
	}
	name, files := "Windows", false
	look := func() (faults, stuck []string, err error) {
		err = openWindows(w, false, func() error {
			var names []string
			for _, s := range w.Systems {
				names = append(names, s.Name)
			}
			name = strings.Join(names, ", ")
			faults, stuck, err = w.Examine()
			files = len(stuck) > 0 && winSystemFiles(w.Systems, w.UEFI)
			return err
		})
		return faults, stuck, err
	}
	faults, stuck, err := look()
	if err != nil {
		return err
	}
	ui.Header(ui.Tf("Systemreparatur: %s", name))
	ui.Info("Gefunden auf %s", volumeName(w.Vols[0]))
	sick := driveSick(w.Disk)
	for _, f := range append(append([]string{}, faults...), stuck...) {
		ui.Warn("%s", f)
	}
	found := sysRepairReport{Kind: "windows", Name: name, State: "faults", Faults: faults, Stuck: stuck, Sick: sick, Files: files}
	switch {
	case len(faults) == 0 && len(stuck) == 0:
		found.State = "fine"
	case len(faults) == 0:
		found.State = "stuck"
	}
	reportSysRepair(found)
	broken := errors.New("bei Windows sind Teile beschädigt, die fpt nicht ersetzen kann – zuerst die eigenen Dateien sichern, dann mit dem Windows-Stick reparieren oder neu installieren")
	if len(faults) == 0 {
		if len(stuck) > 0 {
			return broken
		}
		ui.OK("Die Startdateien und das Startmenü von Windows sind in Ordnung.")
		return nil
	}
	if !j.apply {
		ui.Info("Geändert wurde nichts. Reparieren: fpt sysrepair %s --apply", w.Disk)
		return nil
	}
	if err := j.may(sick, name, volumeName(w.Vols[0])); err != nil {
		return err
	}
	if err := repairWindows(w, vols); err != nil {
		ui.Info("Nochmals versuchen geht jederzeit. Alles zurücknehmen: fpt sysrepair %s --undo", w.Disk)
		return err
	}
	if faults, stuck, err = look(); err != nil {
		return err
	}
	for _, f := range append(append([]string{}, faults...), stuck...) {
		ui.Warn("%s", f)
	}
	done := sysRepairReport{Kind: "windows", Name: name, State: "repaired", Faults: faults, Stuck: stuck, Files: files}
	if len(faults) > 0 || len(stuck) > 0 {
		done.State = "partly"
	}
	reportSysRepair(done)
	switch {
	case len(faults) > 0:
		return errors.New("das System ist noch nicht ganz in Ordnung")
	case len(stuck) > 0:
		return broken
	}
	ui.OK("Repariert. Alles ist noch einmal geprüft und stimmt jetzt.")
	ui.Info("Jetzt den Stick abstecken und neu starten. Falls etwas nicht passt: fpt sysrepair %s --undo", w.Disk)
	return nil
}

func repairWindows(w *sysrepair.WinSystem, vols *sysrepair.Volumes) error {
	if w.NeedsFormat() {
		ui.Info("Das Dateisystem der EFI-Partition ist zerstört. Ich stelle es wieder her.")
		if err := w.Format(vols); err != nil {
			return err
		}
	} else if changed, err := sysrepair.CheckFS(w.Boot, true); err != nil {
		return err
	} else if changed {
		ui.OK("Dateisystem auf %s ausgebessert.", volumeName(w.Boot))
	}
	return openWindows(w, true, func() error {
		return w.Repair(time.Now(), func(f string, a ...any) { ui.Info(f, a...) })
	})
}

func undoWindows(w *sysrepair.WinSystem) error {
	ui.Header(ui.Tf("Systemreparatur: %s", "Windows"))
	none := errors.New("es gibt keine Reparatur, die sich zurücknehmen lässt")
	if w.Boot == nil {
		return none
	}
	var last string
	err := openWindows(w, false, func() error {
		if b := sysrepair.Backups(w.Dir); len(b) > 0 {
			last = filepath.Base(b[0])
		}
		return nil
	})
	if err != nil {
		return err
	}
	if last == "" {
		return none
	}
	if !ui.ConfirmRisky("JA", "Letzte Reparatur auf %s zurücknehmen", volumeName(w.Boot)) {
		return errSysAborted
	}
	return openWindows(w, true, func() error {
		b := sysrepair.Backups(w.Dir)
		if len(b) == 0 || filepath.Base(b[0]) != last {
			return none
		}
		n, err := sysrepair.Undo(w.Dir, b[0], w.Disk)
		if err != nil {
			return err
		}
		ui.OK("%d Änderungen zurückgenommen.", n)
		reportSysRepair(sysRepairReport{Kind: "windows", Name: "Windows", State: "undone"})
		return nil
	})
}
