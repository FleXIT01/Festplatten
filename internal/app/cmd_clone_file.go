package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/ui"
)

var freeSpace = disk.FreeSpace // in Tests ersetzbar

// followLinks liefert die Datei hinter einer Verknüpfung, auch wenn es sie noch nicht gibt.
func followLinks(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	for i := 0; i < 40; i++ {
		t, err := os.Readlink(p)
		if err != nil {
			break
		}
		if !filepath.IsAbs(t) {
			t = filepath.Join(filepath.Dir(p), t)
		}
		p = t
	}
	return p
}

// openFile: In eine Datei wird unter einem Zwischennamen geklont; den endgültigen bekommt sie erst, wenn sie fertig
// ist. Zum Fortsetzen bleibt die Zwischendatei liegen. Verknüpfungen, Rechte, Besitzer und die Länge einer
// vorhandenen Datei bleiben, wie sie sind.
func (j *cloneJob) openFile(srcPath string, resume bool) error {
	j.file = followLinks(j.dstPath)
	if st, err := os.Stat(j.file); err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("%s ist keine normale Datei", j.dstPath)
		}
		f, err := os.OpenFile(j.file, os.O_WRONLY, 0) // schreibgeschützt bleibt schreibgeschützt
		if err != nil {
			return err
		}
		f.Close()
		j.old = st
	}
	j.inf = disk.InfoFor(j.dstPath)
	state, key, sid, did := cloneStateFor(srcPath, j.dstPath, disk.InfoFor(srcPath), j.inf, j.src.Size())
	resume = resume && state != "" && fileExists(state)
	if j.old != nil && hardLinks(j.file, j.old) > 1 {
		return j.openInPlace(resume, state)
	}
	j.tmp = j.file + ".fpt-neu"
	switch {
	case resume && fileExists(j.tmp): // dort weitermachen
		j.resuming = true
	default:
		var err error
		if j.resuming, err = j.takeOver(resume, state, key, sid, did); err != nil {
			return err
		}
		if !j.resuming { // neu beginnen; ein Stand ohne seine Datei würde Lücken lassen
			if state != "" {
				_ = os.Remove(state)
			}
			_ = os.Remove(j.tmp)
		}
	}
	return j.openTmp(resume, state)
}

// takeOver: fpt bis 2.15.0 schrieb direkt in die Zieldatei. Ist sie nachweislich der angefangene Klon, bekommt sie
// den Zwischennamen und wird fortgesetzt.
func (j *cloneJob) takeOver(resume bool, state string, key []byte, sid, did string) (bool, error) {
	if !resume || j.old == nil {
		return false, nil
	}
	d, err := disk.Open(j.file, disk.OpenOptions{})
	if err != nil {
		return false, err
	}
	ui.Info("Prüfe, ob %s der angefangene Klon ist …", j.dstPath)
	ok, err := imaging.StartedIn(d, state, key, sid, did, nil, &Stop)
	d.Close()
	if err != nil || !ok {
		return false, err
	}
	_ = os.Remove(j.tmp)
	if err := os.Rename(j.file, j.tmp); err != nil {
		return false, err
	}
	j.old = nil // sie ist jetzt die Zwischendatei
	return true, nil
}

// openTmp legt die Zwischendatei an und gibt ihr Besitzer, Rechte und Länge der alten. Geht das nicht, wird wie
// bisher direkt in die vorhandene Datei geschrieben.
func (j *cloneJob) openTmp(resume bool, state string) (err error) {
	j.dst, err = disk.Open(j.tmp, disk.OpenOptions{Write: true, Create: true})
	if err != nil {
		if j.old != nil && os.IsPermission(err) {
			return j.openInPlace(resume, state)
		}
		return atomicfile.Named(err, j.tmp, j.dstPath)
	}
	if j.old == nil {
		return nil
	}
	if err := keepOwner(j.tmp, j.old); err != nil {
		j.closeTarget()
		_ = os.Remove(j.tmp)
		return j.openInPlace(resume, state)
	}
	if j.old.Size() > j.src.Size() { // eine größere Zieldatei behält ihre Länge (z. B. für --extend)
		return disk.Grow(j.dst, j.old.Size())
	}
	return nil
}

func (j *cloneJob) openInPlace(resume bool, state string) (err error) {
	j.inPlace, j.tmp = true, ""
	if !resume && state != "" {
		_ = os.Remove(state)
	}
	ui.Warn("%s wird direkt überschrieben, weil sich ein zweiter Name, der Besitzer oder die Rechte sonst nicht erhalten ließen. Bricht es ab, ist die Datei unvollständig.", j.dstPath)
	j.dst, err = disk.Open(j.file, disk.OpenOptions{Write: true})
	return err
}

// room: Passt die neue Datei nicht neben die alte, wird gar nicht erst angefangen.
func (j *cloneJob) room(o imaging.Options) error {
	if j.tmp == "" || j.old == nil || j.resuming {
		return nil
	}
	need := j.src.Size()
	if o.Size > 0 && o.Size < need {
		need = o.Size
	}
	size := need
	for _, r := range o.Unused { // freier Platz wird nicht geschrieben
		if a, b := r[0], r[0]+r[1]; a < size {
			if b > size {
				b = size
			}
			need -= b - a
		}
	}
	free, ok := freeSpace(filepath.Dir(j.file))
	if !ok || free >= need {
		return nil
	}
	return fmt.Errorf("Zu wenig Platz: Die alte Datei %s bleibt, bis die neue fertig ist. Für die neue werden %s gebraucht, frei sind %s. Schaffe Platz, verschiebe oder lösche die alte Datei selbst, oder wähle ein anderes Ziel.",
		j.dstPath, ui.SI(need), ui.SI(free))
}

// dropPartial räumt nach einem Fehler auf und sagt, welche Datei die alte und welche unfertig ist. Ohne Stand zum
// Fortsetzen ist die Zwischendatei nutzlos und belegt nur Platz.
func (j *cloneJob) dropPartial(state string) {
	if j.inPlace {
		ui.Warn("%s ist jetzt unvollständig – nicht verwenden. Denselben Klonauftrag noch einmal starten.", j.dstPath)
		return
	}
	if j.tmp == "" {
		return
	}
	j.closeTarget()
	keep := state != "" && fileExists(state)
	if !keep {
		_ = os.Remove(j.tmp)
	}
	if j.old != nil {
		ui.Info("Die alte Datei %s ist unverändert.", j.dstPath)
	}
	if keep {
		ui.Info("Unfertig liegt der Klon unter %s", j.tmp)
	}
}

// nameTarget gibt der fertigen Datei ihren Namen.
func (j *cloneJob) nameTarget() error {
	if j.tmp == "" {
		return nil
	}
	j.closeTarget()
	if err := replaceFile(j.tmp, j.file); err != nil {
		ui.Info("Der fertige Klon liegt unter %s", j.tmp)
		return err
	}
	return nil
}
