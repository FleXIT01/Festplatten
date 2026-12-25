package resize

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/loopdev"
	"github.com/flexit01/festplatten/internal/ui"
	"os"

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
	// Stop hält zwischen zwei Stücken an. Ohne Journal gäbe es kein Zurück, dort läuft der Umbau zu Ende.
	Stop func() bool
}

// ErrPaused: auf Wunsch angehalten, mit dem Journal geht es weiter.
var ErrPaused = errors.New("angehalten")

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
	// Unhashed: So viele Stücke am Anfang wurden ohne Prüfsumme verschoben (--no-verify, dann ohne fortgesetzt).
	Unhashed int64 `json:"unhashed,omitempty"`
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

func (o *Options) paused() bool { return o.Journal != "" && o.Stop != nil && o.Stop() }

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
	if err := atomicfile.Write(path, b, 0o600); err != nil {
		return fmt.Errorf("Journal schreiben: %v", err)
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
		old, err := ReadJournal(opt.Journal)
		if err == nil && !old.Finished {
			return fmt.Errorf("Journal %s gibt es schon – ein unterbrochener Umbau? Fortsetzen mit --resume, sonst die Datei löschen", opt.Journal)
		} else if err != nil && !os.IsNotExist(err) { // nicht überschreiben: vielleicht der einzige Weg zurück
			return err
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
	for st.Step < len(pl.Steps) {
		s := &pl.Steps[st.Step]
		opt.log(ui.T("Schritt %d/%d: %s"), st.Step+1, len(pl.Steps), s.Text(pl.SectorSize))
		if err := runStep(d, st, s, opt); err != nil {
			return err
		}
		st.Step++
		st.Phase, st.Chunk, st.Chunks, st.Unhashed = 0, 0, 0, 0
		if st.Step == len(pl.Steps) {
			st.Finished = true
		}
		if err := writeJournal(opt.Journal, st); err != nil {
			return err
		}
		if !st.Finished && opt.paused() {
			return ErrPaused
		}
	}
	disk.RereadPartitions(d)
	if opt.Journal != "" {
		os.Remove(hashPath(opt.Journal))
	}
	opt.log(ui.T("Umbau abgeschlossen."))
	return nil
}

func runStep(d disk.Device, st *State, s *Step, opt Options) error {
	ss := int64(st.Plan.SectorSize)
	switch s.Kind {
	case StepShrink:
		return stepShrink(d, st, s, opt, ss)
	case StepMove:
		return stepMove(d, st, s, opt, ss)
	case StepGrow:
		return stepGrow(d, st, s, opt, ss)
	case StepCheck:
		if err := flush(d); err != nil {
			return err
		}
		if err := fsCheck(d, opt, s.FS, region(d, s.To, ss)); err != nil {
			return fmt.Errorf("Prüfung von Partition %d: %v", s.Index, err)
		}
		return nil
	}
	return fmt.Errorf("unbekannter Schritt %q", s.Kind)
}

func stepShrink(d disk.Device, st *State, s *Step, opt Options, ss int64) error {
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
	return nil
}

func stepMove(d disk.Device, st *State, s *Step, opt Options, ss int64) error {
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
	return nil
}

func stepGrow(d disk.Device, st *State, s *Step, opt Options, ss int64) error {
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
	m, err := newMover(d, st, s, opt)
	if err != nil {
		return err
	}
	if m.sums != nil {
		defer m.sums.Close()
	}
	m.progress("verschieben", st.Chunks-1)
	for i := st.Chunks; i < m.n; i++ {
		if err := m.copy(i); err != nil {
			return err
		}
		st.Chunks = i + 1
		if err := writeJournal(opt.Journal, st); err != nil {
			return err
		}
		m.progress("verschieben", i)
		if opt.paused() {
			return ErrPaused
		}
		if m.moved++; opt.StopAfter > 0 && m.moved >= opt.StopAfter {
			return ErrStopped
		}
	}
	if !opt.Verify {
		return nil
	}
	opt.log(ui.T("Prüfe die verschobenen Daten …"))
	m.progress("prüfen", st.Unhashed-1)
	for i := st.Unhashed; i < m.n; i++ {
		if err := m.check(i); err != nil {
			return err
		}
		m.progress("prüfen", i)
		if opt.paused() {
			return ErrPaused
		}
	}
	return nil
}

// mover verschiebt eine Partition Stück für Stück. Ein Stück ist nie länger als der Versatz, überschreibt also
// nie Daten, die noch nicht kopiert sind.
type mover struct {
	d               disk.Device
	st              *State
	opt             Options
	src, dst, total int64
	c, n            int64 // Stückgröße und Anzahl
	buf             []byte
	sums            *os.File   // Prüfsummen neben dem Journal …
	hashes          [][32]byte // … oder ohne Journal im Speicher
	moved           int
}

func newMover(d disk.Device, st *State, s *Step, opt Options) (*mover, error) {
	ss := int64(st.Plan.SectorSize)
	m := &mover{d: d, st: st, opt: opt, src: int64(s.From.Start) * ss, dst: int64(s.To.Start) * ss, total: int64(s.From.Sectors()) * ss}
	shift := m.dst - m.src
	if shift < 0 {
		shift = -shift
	}
	if st.Chunk == 0 {
		c := min64(maxChunk, shift)
		c -= c % ss
		if c <= 0 {
			return nil, fmt.Errorf("Versatz zu klein")
		}
		st.Chunk = c
		if err := writeJournal(opt.Journal, st); err != nil {
			return nil, err
		}
	}
	m.c = st.Chunk
	m.n = (m.total + m.c - 1) / m.c
	if opt.Verify && opt.Journal != "" {
		f, err := os.OpenFile(hashPath(opt.Journal), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		m.sums = f
	} else if opt.Verify {
		m.hashes = make([][32]byte, m.n)
	}
	m.buf = disk.AlignedBuf(int(m.c))
	return m, nil
}

// at liefert den Versatz des i-ten Stücks innerhalb der Partition und dessen Länge. Nach hinten wird vom Ende
// her verschoben.
func (m *mover) at(i int64) (int64, int64) {
	l := min64(m.c, m.total-i*m.c)
	if m.dst < m.src {
		return i * m.c, l
	}
	return m.total - i*m.c - l, l
}

func (m *mover) copy(i int64) error {
	o, l := m.at(i)
	b := m.buf[:l]
	if _, err := m.d.ReadAt(b, m.src+o); err != nil {
		return fmt.Errorf("Lesen bei Byte %d: %v", m.src+o, err)
	}
	if _, err := m.d.WriteAt(b, m.dst+o); err != nil {
		return fmt.Errorf("Schreiben bei Byte %d: %v", m.dst+o, err)
	}
	if err := m.d.Sync(); err != nil {
		return err
	}
	if !m.opt.Verify {
		m.st.Unhashed = i + 1
		return nil
	}
	h := sha256.Sum256(b)
	if m.sums == nil {
		m.hashes[i] = h
		return nil
	}
	if _, err := m.sums.WriteAt(h[:], 32*i); err != nil {
		return err
	}
	return m.sums.Sync()
}

// check liest ein verschobenes Stück zurück und vergleicht es mit der Prüfsumme der Quelle.
func (m *mover) check(i int64) error {
	o, l := m.at(i)
	b := m.buf[:l]
	if _, err := m.d.ReadAt(b, m.dst+o); err != nil {
		return fmt.Errorf("Prüflesen bei Byte %d: %v", m.dst+o, err)
	}
	var want [32]byte
	if m.sums == nil {
		want = m.hashes[i]
	} else if _, err := m.sums.ReadAt(want[:], 32*i); err != nil {
		return fmt.Errorf("Prüfsummen lesen: %v", err)
	}
	if sha256.Sum256(b) != want {
		return fmt.Errorf("Prüfung: die verschobenen Daten bei Byte %d weichen ab – das Laufwerk schreibt fehlerhaft? Nichts weiter ändern und das Laufwerk prüfen", m.dst+o)
	}
	return nil
}

func (m *mover) progress(what string, i int64) {
	if m.opt.Progress != nil {
		m.opt.Progress(m.st.Step, what, min64((i+1)*m.c, m.total), m.total)
	}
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
