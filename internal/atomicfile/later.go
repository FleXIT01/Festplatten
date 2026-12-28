package atomicfile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// TempPrefix beginnt jeden Zwischennamen. Was so heißt, ist nicht fertig.
const TempPrefix = "fpt-unfertig-"

// Temp liefert einen freien Zwischennamen in dir. Er ist kurz, damit er auch neben langen Dateinamen geht.
func Temp(dir string) string {
	r := make([]byte, 6)
	_, _ = rand.Read(r) // ohne Zufall bliebe der Name aus Nullen; das Anlegen mit O_EXCL fiele dann auf
	return filepath.Join(dir, TempPrefix+hex.EncodeToString(r))
}

// Named nennt in einem Fehler statt des Zwischennamens den Namen, den die Person kennt.
func Named(err error, tmp, path string) error {
	var pe *os.PathError
	if errors.As(err, &pe) && pe.Path == tmp {
		pe.Path = path
	}
	return err
}

// Stream ist Write für Inhalte, die nach und nach entstehen: Unter path steht nachher der alte oder der ganze neue
// Inhalt, auch nach einem Stromausfall. Geräte und Pipes werden direkt beschrieben.
func Stream(path string, perm os.FileMode, write func(f *os.File) error) error {
	return stream(path, perm, write, false)
}

// StreamFest ist Stream mit einem Zwischennamen, der sich aus dem Namen ergibt. Für Vorgänge, die sich fortsetzen
// lassen: Nach einem Absturz wird dieselbe halbe Datei neu geschrieben, statt eine zweite daneben liegen zu lassen.
// Nie zugleich zweimal für denselben Namen.
func StreamFest(path string, perm os.FileMode, write func(f *os.File) error) error {
	return stream(path, perm, write, true)
}

func stream(path string, perm os.FileMode, write func(f *os.File) error, fest bool) error {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	old, err := os.Stat(path)
	direct := err == nil && !old.Mode().IsRegular()
	name, flag := path, os.O_WRONLY|os.O_TRUNC
	if !direct {
		name, flag = Temp(filepath.Dir(path)), os.O_RDWR|os.O_CREATE|os.O_EXCL
		if base := filepath.Base(path); fest && len(base) < 200 { // sonst wäre der Name zu lang
			name = filepath.Join(filepath.Dir(path), TempPrefix+base)
			if err := os.Remove(name); err != nil && !os.IsNotExist(err) { // Rest vom letzten Mal
				return Named(err, name, path)
			}
		}
	}
	f, err := os.OpenFile(name, flag, perm)
	if err != nil {
		return Named(err, name, path)
	}
	err = write(f)
	if err == nil && !direct {
		if old != nil {
			err = os.Chmod(name, old.Mode().Perm())
		}
		if err == nil {
			err = f.Sync()
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if direct {
		return err
	}
	if err == nil {
		err = rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
		return Named(err, name, path)
	}
	syncDir(path)
	return nil
}

// Nachlauf gibt fertig geschriebenen Dateien ihren Namen, sobald ihr Inhalt auf dem Datenträger liegt. Er sammelt
// sie und sichert viele auf einmal: Einzeln hinterhergesichert dauern tausende kleine Dateien um ein Vielfaches länger.
type Nachlauf struct {
	mu   sync.Mutex
	open []pending
	wait map[string]bool // endgültige Namen, die vergeben, aber noch nicht zu sehen sind
	fail []Failed
}

type pending struct {
	tmp, path string
	name      func(from, to string) error
}

// batch: So viele Dateien warten höchstens auf ihren Namen.
const batch = 2000

// Failed ist eine Datei, die ihren Namen nicht bekommen hat; ihr Inhalt liegt noch unter Temp.
type Failed struct {
	Temp, Path string
	Err        error
}

// NewNachlauf legt einen Nachlauf an.
func NewNachlauf() *Nachlauf {
	return &Nachlauf{wait: map[string]bool{}}
}

// Taken meldet, ob path schon vergeben ist, die Datei aber noch auf ihren Namen wartet.
func (n *Nachlauf) Taken(path string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.wait[path]
}

// Commit übergibt die geschlossene Datei tmp, die path heißen soll. Vorhandenes wird nicht überschrieben.
func (n *Nachlauf) Commit(tmp, path string) { n.commit(tmp, path, place) }

// Replace ist Commit für Ziele, die ersetzt werden dürfen.
func (n *Nachlauf) Replace(tmp, path string) { n.commit(tmp, path, rename) }

// Write legt b als neue Datei an und übergibt sie; eine vorhandene Datei gleichen Namens wird ersetzt.
func (n *Nachlauf) Write(path string, b []byte, perm os.FileMode) error {
	tmp := Temp(filepath.Dir(path))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return Named(err, tmp, path)
	}
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(tmp)
		return Named(err, tmp, path)
	}
	n.commit(tmp, path, rename)
	return nil
}

func (n *Nachlauf) commit(tmp, path string, name func(from, to string) error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.wait[path] = true
	n.open = append(n.open, pending{tmp, path, name})
	if len(n.open) >= batch {
		n.settle()
	}
}

// settle sichert alle gesammelten Dateien und gibt ihnen dann ihren Namen. n.mu ist gesperrt.
func (n *Nachlauf) settle() {
	errs := make([]error, len(n.open))
	var all error // ein Schreibfehler dabei trifft womöglich jede Datei des Stapels
	if len(n.open) > 1 {
		all = syncFS(filepath.Dir(n.open[0].tmp))
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < 32; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				errs[i] = flush(n.open[i].tmp)
			}
		}()
	}
	for i := range n.open {
		next <- i
	}
	close(next)
	wg.Wait()
	for i, p := range n.open { // der Reihe nach: Von zwei gleichen Zielen gewinnt das zuletzt übergebene
		err := errs[i]
		if err == nil {
			err = all
		}
		if err == nil {
			err = p.name(p.tmp, p.path)
		}
		if err == nil {
			_ = os.Remove(p.tmp) // nach einer festen Verknüpfung gibt es den Zwischennamen noch
		} else {
			n.fail = append(n.fail, Failed{p.tmp, p.path, err})
		}
		delete(n.wait, p.path)
	}
	n.open = n.open[:0]
}

// Wait benennt alle übergebenen Dateien und liefert die, die ihren Namen nicht bekommen haben.
func (n *Nachlauf) Wait() []Failed {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.settle()
	f := n.fail
	n.fail = nil
	return f
}

// flush sichert den Inhalt einer geschlossenen Datei auf den Datenträger.
func flush(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if os.IsPermission(err) {
		f, err = os.Open(path) // schreibgeschützt angelegt: Linux und macOS sichern auch so
	}
	if err != nil {
		return err
	}
	err = f.Sync()
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}
