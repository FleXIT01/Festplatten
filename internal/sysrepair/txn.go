// Package sysrepair prüft und repariert ein installiertes System, das nicht mehr startet, von außen (Live-Stick).
package sysrepair

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// BackupDir ist der Ordner im reparierten System, in dem die alten Dateien liegen.
const BackupDir = "/var/lib/fpt-reparatur"

// Txn ändert Dateien eines Systems so, dass sich alles zurücknehmen lässt. Vor jeder Änderung liegt die alte Datei in der
// Sicherung und die Notiz dazu auf dem Laufwerk. Jeder Abbruch lässt an jedem Pfad entweder die alte oder die neue Datei.
type Txn struct {
	Root string
	Dir  string // Sicherung, voller Pfad
	// Where sagt, wohin eine Datei des gerade eingespielten Pakets gehört, wenn eine Umleitung sie verlegt hat. Darf nil sein.
	Where func(string) string

	log  *os.File
	n    int
	done map[string]bool // hier liegt schon eine Sicherung des ursprünglichen Stands
}

// record ist eine Zeile der Notizen. Backup leer: Den Pfad gab es vorher nicht.
type record struct {
	Path   string   `json:"path"` // aus Sicht des Systems, ohne Verknüpfungen in den Ordnern
	Backup string   `json:"backup,omitempty"`
	Dir    bool     `json:"dir,omitempty"`  // angelegter Ordner
	Tree   bool     `json:"tree,omitempty"` // Ordner, in den ein Programm schreibt: Was nicht gesichert ist, war vorher nicht da
	Area   *Area    `json:"area,omitempty"` // Bereich des Laufwerks statt einer Datei
	Kept   *keptDir `json:"kept,omitempty"` // Ordner, den ein fremdes Programm gleich löscht
}

// Begin legt eine neue Sicherung an.
func Begin(root string, now time.Time) (*Txn, error) {
	base, err := pkgrepo.Rooted(root, BackupDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, err
	}
	name := now.Format("2006-01-02_150405")
	dir := filepath.Join(base, name)
	for i := 2; ; i++ {
		if err = os.Mkdir(dir, 0o700); !errors.Is(err, os.ErrExist) {
			break
		}
		dir = filepath.Join(base, name+"_"+strconv.Itoa(i))
	}
	if err != nil {
		return nil, err
	}
	t := &Txn{Root: root, Dir: dir, done: map[string]bool{}}
	if t.log, err = os.OpenFile(filepath.Join(dir, "aenderungen"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err != nil {
		return nil, err
	}
	if err := syncDir(dir); err != nil {
		return nil, err
	}
	return t, syncDir(base)
}

func (t *Txn) note(r record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if _, err := t.log.Write(append(b, '\n')); err != nil {
		return err
	}
	return t.log.Sync()
}

// locate löst die Ordner eines Pfads auf, den letzten Teil nicht: Eine Verknüpfung dort wird selbst ersetzt.
func (t *Txn) locate(p string) (full, rel string, err error) {
	p = filepath.Join("/", p)
	if p == "/" {
		return "", "", errors.New("die Wurzel lässt sich nicht ersetzen")
	}
	dir, err := pkgrepo.Rooted(t.Root, filepath.Dir(p))
	if err != nil {
		return "", "", err
	}
	full = filepath.Join(dir, filepath.Base(p))
	rel, err = filepath.Rel(t.Root, full)
	return full, "/" + rel, err
}

// save sichert, was an full liegt, und notiert es. Danach darf der Pfad geändert werden. Beim zweiten Mal passiert
// nichts, denn die Sicherung soll den Stand vor der Reparatur behalten.
func (t *Txn) save(full, rel string) error {
	if t.done[rel] {
		return nil
	}
	st, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		if err := t.note(record{Path: rel}); err != nil {
			return err
		}
		t.done[rel] = true
		return nil
	}
	if err != nil {
		return err
	}
	if st.IsDir() {
		return fmt.Errorf("%s ist ein Ordner", rel)
	}
	t.n++
	name := strconv.Itoa(t.n)
	dst := filepath.Join(t.Dir, name)
	if err := os.Link(full, dst); err != nil { // anderes Dateisystem (EFI, /boot) oder keine harten Verknüpfungen
		_ = os.Remove(dst)
		if err := copyNode(full, dst, st); err != nil {
			return fmt.Errorf("%s sichern: %w", rel, err)
		}
	}
	if err := syncDir(t.Dir); err != nil {
		return err
	}
	if err := t.note(record{Path: rel, Backup: name}); err != nil {
		return err
	}
	t.done[rel] = true
	return nil
}

// copyNode kopiert eine Datei oder Verknüpfung samt Rechten, Besitzer und Zeit.
func copyNode(src, dst string, st os.FileInfo) error {
	if st.Mode()&os.ModeSymlink != 0 {
		l, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(l, dst); err != nil {
			return err
		}
		return copyOwner(dst, st)
	}
	if !st.Mode().IsRegular() {
		return errors.New("weder Datei noch Verknüpfung")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = copyOwner(dst, st)
	}
	if err == nil {
		err = os.Chmod(dst, st.Mode())
	}
	if err == nil {
		err = os.Chtimes(dst, st.ModTime(), st.ModTime())
	}
	return err
}

// tmpName: neue Dateien entstehen im selben Ordner und werden dann umbenannt.
func tmpName(full string) string {
	return filepath.Join(filepath.Dir(full), ".fpt-neu-"+filepath.Base(full))
}

// swap sichert den alten Stand, legt mit create eine neue Datei an und tauscht sie in einem Zug aus.
func (t *Txn) swap(p string, create func(tmp string) error) error {
	full, rel, err := t.locate(p)
	if err != nil {
		return err
	}
	if err := t.Mkdir(filepath.Dir(rel), 0o755, 0, 0); err != nil {
		return err
	}
	tmp := tmpName(full)
	_ = os.Remove(tmp) // Rest eines früheren Abbruchs
	if err := create(tmp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("%s: %w", rel, err)
	}
	if err := t.save(full, rel); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(full))
}

// WriteFile ersetzt eine Datei durch den Inhalt von r. meta setzt Besitzer, Rechte und Zeit, bevor die Datei sichtbar wird.
func (t *Txn) WriteFile(p string, r io.Reader, meta func(tmp string) error) error {
	return t.swap(p, func(tmp string) error {
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		if err == nil && meta != nil {
			err = meta(tmp)
		}
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	})
}

// guard sichert Dateien, bevor ein Programm des Systems sie neu schreibt. Die Kopien sind eigenständig, denn das Programm
// könnte in eine Datei hineinschreiben, statt sie zu ersetzen.
func (t *Txn) guard(paths ...string) error {
	for _, p := range paths {
		if err := t.guardOne(p); err != nil {
			return err
		}
	}
	return nil
}

func (t *Txn) guardOne(p string) error {
	full, rel, err := t.locate(p)
	if err != nil {
		return err
	}
	if t.done[rel] {
		return nil
	}
	st, err := os.Lstat(full)
	if err != nil || !st.Mode().IsRegular() {
		return t.save(full, rel)
	}
	tmp := tmpName(full)
	_ = os.Remove(tmp)
	if err := copyNode(full, tmp, st); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := t.save(full, rel); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(full))
}

// Symlink ersetzt p durch eine Verknüpfung.
func (t *Txn) Symlink(target, p string) error {
	return t.swap(p, func(tmp string) error { return os.Symlink(target, tmp) })
}

// Link macht p zu einem zweiten Namen der Datei old.
func (t *Txn) Link(old, p string) error {
	src, _, err := t.locate(old)
	if err != nil {
		return err
	}
	return t.swap(p, func(tmp string) error { return os.Link(src, tmp) })
}

// Remove entfernt eine Datei; die Sicherung behält sie.
func (t *Txn) Remove(p string) error {
	full, rel, err := t.locate(p)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(full); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := t.save(full, rel); err != nil {
		return err
	}
	if err := os.Remove(full); err != nil {
		return err
	}
	return syncDir(filepath.Dir(full))
}

// Mkdir legt einen Ordner samt fehlenden Ordnern darüber an. Vorhandene bleiben, wie sie sind; liegt dort eine Datei oder
// eine Verknüpfung ins Leere, weicht sie.
func (t *Txn) Mkdir(p string, mode os.FileMode, uid, gid int) error {
	full, err := pkgrepo.Rooted(t.Root, p)
	if err != nil {
		return err
	}
	if st, err := os.Stat(full); err == nil && st.IsDir() {
		return nil
	}
	rel, err := filepath.Rel(t.Root, full)
	if err != nil {
		return err
	}
	rel = "/" + rel
	if err := t.Mkdir(filepath.Dir(rel), 0o755, 0, 0); err != nil {
		return err
	}
	if _, err := os.Lstat(full); err == nil {
		if err := t.Remove(rel); err != nil {
			return err
		}
	} else if err := t.note(record{Path: rel, Dir: true}); err != nil {
		return err
	}
	if err := os.Mkdir(full, 0o700); err != nil {
		return err
	}
	if err := os.Lchown(full, uid, gid); err != nil && os.Getuid() == 0 {
		return err
	}
	if err := os.Chmod(full, mode); err != nil {
		return err
	}
	return syncDir(filepath.Dir(full))
}

// Changed sagt, wie viele Pfade geändert wurden.
func (t *Txn) Changed() int { return len(t.done) }

// Close beendet die Reparatur. Hat sie nichts geändert, verschwindet die leere Sicherung.
func (t *Txn) Close() error {
	err := t.log.Close()
	if st, serr := os.Stat(filepath.Join(t.Dir, "aenderungen")); err == nil && serr == nil && st.Size() == 0 {
		return os.RemoveAll(t.Dir)
	}
	return err
}

// Undo stellt den Stand vor der Reparatur wieder her. Es darf jederzeit abbrechen und noch einmal laufen: Die Sicherung
// bleibt, bis alles zurück ist. dev ist das Laufwerk, von dem das System startet; gebraucht wird es nur, wenn auch der
// Startbereich geändert wurde.
func Undo(root, dir, dev string) (restored int, err error) {
	recs, err := readLog(filepath.Join(dir, "aenderungen"))
	if err != nil {
		return 0, err
	}
	saved := map[string]bool{}
	for _, r := range recs {
		saved[r.Path] = saved[r.Path] || r.Backup != ""
		if r.Area != nil && dev == "" {
			return 0, errors.New("der Startbereich wurde geändert, dafür braucht es das Laufwerk")
		}
	}
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		if r.Area != nil {
			if err := undoArea(dev, filepath.Join(dir, filepath.Base(r.Backup)), *r.Area); err != nil {
				return restored, err
			}
			restored++
			continue
		}
		full, err := pkgrepo.Rooted(root, filepath.Dir(r.Path))
		if err != nil {
			return restored, err
		}
		full = filepath.Join(full, filepath.Base(r.Path))
		if r.Tree {
			if err := undoTree(root, full, saved); err != nil {
				return restored, err
			}
			continue
		}
		if r.Kept != nil {
			if err := undoKept(full, *r.Kept); err != nil {
				return restored, fmt.Errorf("%s zurücknehmen: %w", r.Path, err)
			}
			continue
		}
		if r.Dir {
			_ = os.Remove(full) // nur, wenn er leer ist; Fremdes darin bleibt
			continue
		}
		if err := undoOne(full, filepath.Join(dir, filepath.Base(r.Backup)), r.Backup != ""); err != nil {
			return restored, fmt.Errorf("%s zurücknehmen: %w", r.Path, err)
		}
		restored++
	}
	return restored, os.Rename(dir, dir+"_zurueckgenommen")
}

type keptDir struct {
	Mode     os.FileMode `json:"mode"`
	UID, GID int
}

// keepDir merkt sich einen Ordner, den ein fremdes Programm gleich löschen könnte.
func (t *Txn) keepDir(p string) error {
	full, rel, err := t.locate(p)
	if err != nil || t.done[rel+"/."] {
		return err
	}
	st, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s ist kein Ordner", rel)
	}
	uid, gid := owner(st)
	t.done[rel+"/."] = true
	return t.note(record{Path: rel, Kept: &keptDir{st.Mode(), uid, gid}})
}

func undoKept(full string, k keptDir) error {
	if _, err := os.Lstat(full); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		return err
	}
	if err := os.Lchown(full, k.UID, k.GID); err != nil {
		return err
	}
	return os.Chmod(full, k.Mode)
}

func undoArea(dev, backup string, a Area) error {
	b, err := os.ReadFile(backup)
	if err != nil {
		return err
	}
	if int64(len(b)) != a.Len {
		return errors.New("die Sicherung des Startbereichs ist unvollständig")
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(b, a.Off)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func undoTree(root, dir string, saved map[string]bool) error {
	var dirs []string
	err := filepath.Walk(dir, func(f string, st os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if st.IsDir() {
			dirs = append(dirs, f)
			return nil
		}
		rel, err := filepath.Rel(root, f)
		if err != nil || saved["/"+rel] {
			return err
		}
		return os.Remove(f)
	})
	for i := len(dirs) - 1; i > 0; i-- {
		if es, rerr := os.ReadDir(dirs[i]); rerr == nil && len(es) == 0 {
			_ = os.Remove(dirs[i])
		}
	}
	return err
}

func undoOne(full, backup string, had bool) error {
	st, err := os.Lstat(full)
	if err == nil && st.IsDir() { // an der Stelle einer Datei wurde ein Ordner angelegt
		if err := os.Remove(full); err != nil {
			return err
		}
	}
	if !had {
		// ENOTDIR: Ein früherer, abgebrochener Durchgang hat statt des Ordners schon wieder die alte Datei hingelegt.
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return err
		}
		return nil
	}
	bst, err := os.Lstat(backup)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp := tmpName(full)
	_ = os.Remove(tmp)
	if err := os.Link(backup, tmp); err != nil {
		if err := copyNode(backup, tmp, bst); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, full); err != nil {
		return err
	}
	_ = os.Remove(tmp) // Umbenennen auf dieselbe Datei lässt den zweiten Namen stehen
	return syncDir(filepath.Dir(full))
}

// readLog liest die Notizen. Eine halbe letzte Zeile stammt von einem Abbruch vor der Änderung und zählt nicht.
func readLog(p string) ([]record, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []record
	r := bufio.NewReader(f)
	for {
		l, err := r.ReadBytes('\n')
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		var rec record
		if err := json.Unmarshal(l, &rec); err != nil {
			return nil, fmt.Errorf("die Notizen der Reparatur sind beschädigt: %w", err)
		}
		out = append(out, rec)
	}
}
