package resize

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/flexit01/festplatten/internal/loopdev"
	"github.com/flexit01/festplatten/internal/ui"
	"os"
	"path/filepath"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
)

// Region ist ein Bereich eines Laufwerks oder einer Image-Datei, auf dem ein Dateisystem-Werkzeug arbeitet.
type Region struct {
	Path string
	Off  int64
	Size int64
}

// Tools führt die Dateisystem-Werkzeuge aus (unter Linux resize2fs, ntfsresize …; in Tests nachgebildet).
type Tools interface {
	// MinSize liefert die kleinstmögliche Größe des Dateisystems in Byte.
	MinSize(fs string, r Region) (int64, error)
	// Shrink verkleinert das Dateisystem in r auf newSize Byte (r ist noch die alte, größere Region).
	Shrink(fs string, r Region, newSize int64) error
	// Grow vergrößert das Dateisystem auf die ganze Region r.
	Grow(fs string, r Region) error
	// Check prüft das Dateisystem (nur lesend) und meldet Fehler.
	Check(fs string, r Region) error
}

// Options steuern die Ausführung.
type Options struct {
	Journal string // Journal-Datei (leer = ohne Journal, nicht fortsetzbar)
	Verify  bool   // verschobene Daten nach dem Kopieren gegen die Prüfsummen lesen
	Tools   Tools
	Log     func(msg string)
	// Progress meldet den Fortschritt eines Schritts (Bytes).
	Progress func(step int, text string, done, total int64)
	// StopAfter: nur für Tests – bricht nach so vielen geschriebenen Stücken ab (simulierter Stromausfall).
	StopAfter int
}

// ErrStopped meldet den simulierten Abbruch (nur Tests).
var ErrStopped = errors.New("abgebrochen (Test)")

// State ist der Inhalt des Journals.
type State struct {
	Plan     *Plan `json:"plan"`
	Step     int   `json:"step"`  // Schritt, an dem gerade gearbeitet wird
	Phase    int   `json:"phase"` // 0 = begonnen, 1 = Dateisystem/Daten fertig, 2 = Tabelle geschrieben
	Chunk    int64 `json:"chunk,omitempty"`
	Chunks   int64 `json:"chunks_done,omitempty"`
	Finished bool  `json:"finished,omitempty"`
}

const maxChunk = 64 << 20

// ReadJournal liest ein Journal.
func ReadJournal(path string) (*State, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("Journal %s ist beschädigt: %v", path, err)
	}
	if st.Plan == nil || st.Plan.Version != 1 || st.Plan.SectorSize <= 0 {
		return nil, fmt.Errorf("Journal %s enthält keinen gültigen Umbauplan", path)
	}
	return &st, nil
}

func (o *Options) log(format string, a ...interface{}) {
	if o.Log != nil {
		o.Log(fmt.Sprintf(format, a...))
	}
}

// writeJournal schreibt das Journal atomar (Hilfsdatei, fsync, umbenennen, Ordner fsync).
func writeJournal(path string, st *State) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return err
	}
	tmp := path + ".neu"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("Journal schreiben: %v", err)
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return fmt.Errorf("Journal schreiben: %v", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("Journal schreiben: %v", err)
	}
	f.Close()
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("Journal schreiben: %v", err)
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return nil
}

// CheckDevice prüft, ob das Laufwerk zum Plan passt (Größe, Sektorgröße, Tabellenkennung).
func CheckDevice(d disk.Device, pl *Plan) (*part.Table, error) {
	if d.Size() != pl.DiskBytes || d.SectorSize() != pl.SectorSize {
		return nil, fmt.Errorf("das Laufwerk passt nicht zum Plan (Größe %d statt %d Byte) – falsches Laufwerk?", d.Size(), pl.DiskBytes)
	}
	t, err := part.Read(d)
	if err != nil {
		return nil, err
	}
	if DiskID(t) != pl.DiskID {
		return nil, fmt.Errorf("die Partitionstabelle passt nicht zum Plan (%s statt %s) – falsches Laufwerk?", DiskID(t), pl.DiskID)
	}
	return t, nil
}

// Run führt einen neuen Plan aus. Die Tabelle muss noch genau dem Ausgangszustand entsprechen.
func Run(d disk.Device, pl *Plan, opt Options) error {
	t, err := CheckDevice(d, pl)
	if err != nil {
		return err
	}
	for _, b := range pl.Before {
		p := findPart(t, b.Index)
		if p == nil || p.StartLBA != b.Start || p.EndLBA != b.End {
			return fmt.Errorf("Partition %d hat sich seit der Planung verändert – bitte neu planen", b.Index)
		}
	}
	if opt.Journal != "" {
		if old, err := ReadJournal(opt.Journal); err == nil && !old.Finished {
			return fmt.Errorf("Journal %s gibt es schon – ein unterbrochener Umbau? Fortsetzen mit --resume, sonst die Datei löschen", opt.Journal)
		}
	}
	st := &State{Plan: pl}
	if err := writeJournal(opt.Journal, st); err != nil {
		return err
	}
	return run(d, st, opt)
}

// Resume setzt einen unterbrochenen Umbau anhand des Journals fort.
func Resume(d disk.Device, opt Options) error {
	if opt.Journal == "" {
		return fmt.Errorf("zum Fortsetzen wird das Journal gebraucht (--journal DATEI)")
	}
	st, err := ReadJournal(opt.Journal)
	if err != nil {
		return err
	}
	if st.Finished {
		return fmt.Errorf("dieser Umbau ist laut Journal schon abgeschlossen")
	}
	if _, err := CheckDevice(d, st.Plan); err != nil {
		return err
	}
	opt.log(ui.T("Setze fort bei Schritt %d von %d."), st.Step+1, len(st.Plan.Steps))
	return run(d, st, opt)
}

func findPart(t *part.Table, idx int) *part.Partition {
	for i := range t.Partitions {
		if t.Partitions[i].Index == idx {
			return &t.Partitions[i]
		}
	}
	return nil
}

func run(d disk.Device, st *State, opt Options) error {
	pl := st.Plan
	ss := int64(pl.SectorSize)
	for st.Step < len(pl.Steps) {
		s := &pl.Steps[st.Step]
		opt.log(ui.T("Schritt %d/%d: %s"), st.Step+1, len(pl.Steps), s.Text(pl.SectorSize))
		switch s.Kind {
		case StepShrink:
			if st.Phase == 0 {
				if err := flush(d); err != nil {
					return err
				}
				if err := fsShrink(d, opt, s.FS, region(d, s.From, ss), int64(s.To.Sectors())*ss); err != nil {
					return fmt.Errorf("Partition %d verkleinern: %v", s.Index, err)
				}
				if err := next(st, opt, 1); err != nil {
					return err
				}
			}
			if st.Phase == 1 {
				if err := setGeom(d, s.To); err != nil {
					return err
				}
			}
		case StepMove:
			if st.Phase == 0 {
				if err := move(d, st, s, opt); err != nil {
					return err
				}
				if err := fixBoot(d, s.From, s.To, int(ss)); err != nil {
					return fmt.Errorf("Partition %d: Startsektor im Dateisystem anpassen: %v", s.Index, err)
				}
				if err := next(st, opt, 1); err != nil {
					return err
				}
			}
			if st.Phase == 1 {
				// Bootsektor erneut anpassen (falls der Abbruch dazwischen lag) – das ist wiederholbar
				if err := fixBoot(d, s.From, s.To, int(ss)); err != nil {
					return err
				}
				if err := setGeom(d, s.To); err != nil {
					return err
				}
			}
		case StepGrow:
			owner := ownsTable(opt, s.FS)
			if st.Phase == 0 {
				if !owner {
					if err := setGeom(d, s.To); err != nil {
						return err
					}
				}
				if err := next(st, opt, 1); err != nil {
					return err
				}
			}
			if st.Phase == 1 {
				if err := flush(d); err != nil {
					return err
				}
				if err := fsGrow(d, opt, s.FS, region(d, s.To, ss)); err != nil {
					return fmt.Errorf("Partition %d vergrößern: %v", s.Index, err)
				}
				if owner {
					// das Werkzeug hat die Tabelle selbst angepasst – nachprüfen (und notfalls setzen)
					if err := setGeom(d, s.To); err != nil {
						return err
					}
				}
			}
		case StepCheck:
			if err := flush(d); err != nil {
				return err
			}
			if err := fsCheck(d, opt, s.FS, region(d, s.To, ss)); err != nil {
				return fmt.Errorf("Prüfung von Partition %d: %v", s.Index, err)
			}
		default:
			return fmt.Errorf("unbekannter Schritt %q", s.Kind)
		}
		st.Step++
		st.Phase, st.Chunk, st.Chunks = 0, 0, 0
		if st.Step == len(pl.Steps) {
			st.Finished = true
		}
		if err := writeJournal(opt.Journal, st); err != nil {
			return err
		}
	}
	disk.RereadPartitions(d)
	if opt.Journal != "" {
		os.Remove(hashPath(opt.Journal))
	}
	opt.log(ui.T("Umbau abgeschlossen."))
	return nil
}

func next(st *State, opt Options, phase int) error {
	st.Phase = phase
	return writeJournal(opt.Journal, st)
}

func region(d disk.Device, g Geom, ss int64) Region {
	return Region{Path: d.Path(), Off: int64(g.Start) * ss, Size: int64(g.Sectors()) * ss}
}

// flush schreibt alles auf das Laufwerk, bevor ein Werkzeug über ein Loop-Gerät darauf zugreift.
func flush(d disk.Device) error {
	if err := d.Sync(); err != nil {
		return fmt.Errorf("Puffer schreiben: %v", err)
	}
	flushBuffers(d.Path())
	return nil
}

// setGeom setzt Anfang und Ende eines Tabelleneintrags (wiederholbar).
func setGeom(d disk.Device, g Geom) error {
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	p := findPart(t, g.Index)
	if p == nil {
		return fmt.Errorf("Partition %d fehlt in der Tabelle", g.Index)
	}
	if p.StartLBA == g.Start && p.EndLBA == g.End {
		return nil
	}
	p.StartLBA, p.EndLBA = g.Start, g.End
	if err := part.Write(d, t); err != nil {
		return fmt.Errorf("Partitionstabelle schreiben: %v", err)
	}
	if err := d.Sync(); err != nil {
		return err
	}
	t2, err := part.Read(d)
	if err != nil {
		return fmt.Errorf("Partitionstabelle nach dem Schreiben nicht lesbar: %v", err)
	}
	if q := findPart(t2, g.Index); q == nil || q.StartLBA != g.Start || q.EndLBA != g.End {
		return fmt.Errorf("Partitionstabelle: Partition %d steht nach dem Schreiben nicht an der neuen Stelle", g.Index)
	}
	return nil
}

func hashPath(journal string) string { return journal + ".pruefsummen" }

// move verschiebt die Daten einer Partition in Stücken. Ein Stück ist nie größer als der Versatz,
// deshalb überschreibt es nie seine eigene Quelle; nach links wird von vorn, nach rechts von hinten
// kopiert. Ein nach einem Abbruch wiederholtes Stück liest daher immer noch unveränderte Daten.
func move(d disk.Device, st *State, s *Step, opt Options) error {
	ss := int64(st.Plan.SectorSize)
	src, dst := int64(s.From.Start)*ss, int64(s.To.Start)*ss
	total := int64(s.From.Sectors()) * ss
	shift := dst - src
	if shift < 0 {
		shift = -shift
	}
	if st.Chunk == 0 {
		c := int64(maxChunk)
		if shift < c {
			c = shift
		}
		c -= c % ss
		if c <= 0 {
			return fmt.Errorf("Versatz zu klein")
		}
		st.Chunk = c
		if err := writeJournal(opt.Journal, st); err != nil {
			return err
		}
	}
	c := st.Chunk
	n := (total + c - 1) / c
	var hf *os.File
	if opt.Verify && opt.Journal != "" {
		f, err := os.OpenFile(hashPath(opt.Journal), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		hf = f
	}
	var hashes [][32]byte
	if opt.Verify && hf == nil {
		hashes = make([][32]byte, n)
	}
	buf := disk.AlignedBuf(int(c))
	at := func(k int64) (int64, int64) { // Versatz innerhalb der Partition und Länge des k-ten Stücks
		l := c
		if rest := total - k*c; rest < l {
			l = rest
		}
		if dst < src {
			return k * c, l
		}
		return total - k*c - l, l
	}
	written := 0
	for k := st.Chunks; k < n; k++ {
		o, l := at(k)
		b := buf[:l]
		if _, err := d.ReadAt(b, src+o); err != nil {
			return fmt.Errorf("Lesen bei Byte %d: %v", src+o, err)
		}
		if _, err := d.WriteAt(b, dst+o); err != nil {
			return fmt.Errorf("Schreiben bei Byte %d: %v", dst+o, err)
		}
		if err := d.Sync(); err != nil {
			return err
		}
		if opt.Verify {
			h := sha256.Sum256(b)
			if hf != nil {
				if _, err := hf.WriteAt(h[:], 32*k); err != nil {
					return err
				}
				if err := hf.Sync(); err != nil {
					return err
				}
			} else {
				hashes[k] = h
			}
		}
		st.Chunks = k + 1
		if err := writeJournal(opt.Journal, st); err != nil {
			return err
		}
		if opt.Progress != nil {
			opt.Progress(st.Step, "verschieben", min64((k+1)*c, total), total)
		}
		written++
		if opt.StopAfter > 0 && written >= opt.StopAfter {
			return ErrStopped
		}
	}
	if !opt.Verify {
		return nil
	}
	opt.log(ui.T("Prüfe die verschobenen Daten …"))
	var want [32]byte
	for k := int64(0); k < n; k++ {
		o, l := at(k)
		b := buf[:l]
		if _, err := d.ReadAt(b, dst+o); err != nil {
			return fmt.Errorf("Prüflesen bei Byte %d: %v", dst+o, err)
		}
		if hf != nil {
			if _, err := hf.ReadAt(want[:], 32*k); err != nil {
				return fmt.Errorf("Prüfsummen lesen: %v", err)
			}
		} else {
			want = hashes[k]
		}
		got := sha256.Sum256(b)
		if !bytes.Equal(got[:], want[:]) {
			return fmt.Errorf("Prüfung: die verschobenen Daten bei Byte %d weichen ab – das Laufwerk schreibt fehlerhaft? Nichts weiter ändern und das Laufwerk prüfen", dst+o)
		}
		if opt.Progress != nil {
			opt.Progress(st.Step, "prüfen", min64((k+1)*c, total), total)
		}
	}
	return nil
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// TableOwner: Werkzeuge, die beim Vergrößern den Tabelleneintrag selbst mit anpassen (Windows:
// Resize-Partition). Für sie schreibt fpt die Tabelle nicht vorher, sondern prüft sie nur danach.
type TableOwner interface {
	OwnsTable(fs string) bool
}

func ownsTable(opt Options, fs string) bool {
	if NativeFS(fs) {
		return false
	}
	o, ok := opt.Tools.(TableOwner)
	return ok && o.OwnsTable(fs)
}

// FAT16/FAT32/exFAT ändert fpt selbst (überall gleich), alles andere übernehmen die Werkzeuge des Systems.
func fsShrink(d disk.Device, opt Options, fs string, r Region, newSize int64) error {
	if NativeFS(fs) {
		return FATResize(d, r.Off, newSize, opt.Log)
	}
	return opt.Tools.Shrink(fs, r, newSize)
}

func fsGrow(d disk.Device, opt Options, fs string, r Region) error {
	if NativeFS(fs) {
		return FATResize(d, r.Off, r.Size, opt.Log)
	}
	return opt.Tools.Grow(fs, r)
}

// CheckFS prüft ein Dateisystem wie beim Umbau (FAT/exFAT mit fpts eigener Prüfung, sonst mit den Werkzeugen).
func CheckFS(d disk.Device, t Tools, fs string, r Region) error {
	return fsCheck(d, Options{Tools: t}, fs, r)
}

// fsCheck: bei FAT/exFAT die eigene Prüfung und – wo vorhanden und mit Root-Rechten – zusätzlich fsck.fat/fsck.exfat.
func fsCheck(d disk.Device, opt Options, fs string, r Region) error {
	if NativeFS(fs) {
		if err := FATCheck(d, r.Off); err != nil {
			return err
		}
		if err := opt.Tools.Check(fs, r); err != nil && !errors.Is(err, ErrNoTools) && !errors.Is(err, loopdev.ErrUnavailable) {
			return err
		}
		return nil
	}
	return opt.Tools.Check(fs, r)
}
