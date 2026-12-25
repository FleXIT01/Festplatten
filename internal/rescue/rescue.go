package rescue

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Options steuern den Rettungsvorgang.
type Options struct {
	MapFile    string
	Cmdline    string
	BlockSize  int           // Lesegröße Phase 1 (Standard 64 KiB)
	Retries    int           // Wiederholungen für defekte Sektoren
	Reverse    bool          // Phase 1 rückwärts
	NoScrape   bool          // Scrape-Phase überspringen (schnell)
	NoTrim     bool          // Trim-Phase überspringen
	SlowRead   time.Duration // langsamer Lesevorgang → Bereich zunächst überspringen
	FillBad    bool          // unlesbare Sektoren im Ziel mit Markierung füllen
	MaxSkip    int64         // maximale Sprungweite
	Start, End int64
	Stop       *int32
	Progress   *ui.Progress
	Log        func(string, ...interface{})
	// Recover wird aufgerufen, wenn das Laufwerk hängt oder verschwunden ist (z. B.
	// Stromzyklus und Neuerkennung); liefert das wieder geöffnete Quellgerät.
	Recover     func() (disk.Device, error)
	HangTimeout time.Duration // Lesevorgang länger als das gilt als Hänger (Standard 30 s, nur mit Recover)
	MaxCycles   int           // höchstens so viele Wiederbelebungen (Standard 20)
	// Priority: Bereichslisten (absolut, [Offset, Länge]), die vor allem anderen gelesen werden –
	// z. B. zuerst Dateisystem-Metadaten, dann belegte Daten, dann der Rest.
	Priority []PriorityArea
	// Binding ordnet die Mapdatei Quelle und Ziel zu. Eine vorhandene Map mit anderer Zuordnung wird
	// abgelehnt (z. B. Abbild verschoben, Map liegt noch da) – sonst gälte ein leeres Ziel als „gerettet“.
	Binding string
	// TargetNew: das Ziel wurde in diesem Lauf neu angelegt.
	TargetNew bool
	// AcceptMap: eine Map ohne Zuordnung (GNU ddrescue, ältere fpt-Version) ausdrücklich übernehmen.
	AcceptMap bool
	// ResumeOnly verlangt eine vorhandene Mapdatei und verhindert einen Neustart.
	ResumeOnly bool
	// MatchLegacyBinding erlaubt eine geprüfte Zuordnung aus einer älteren fpt-Version.
	MatchLegacyBinding func(string) bool
}

func (o Options) matchesBinding(binding string) bool {
	return binding == o.Binding || o.MatchLegacyBinding != nil && o.MatchLegacyBinding(binding)
}

// ErrMapMismatch: die Mapdatei gehört nicht zu diesem Ziel.
var ErrMapMismatch = errors.New("Mapdatei passt nicht zu Quelle/Ziel")

// PriorityArea ist eine benannte Bereichsliste mit Vorrang.
type PriorityArea struct {
	Name   string
	Ranges [][2]int64
}

// ErrDeviceLost: das Laufwerk reagiert nicht mehr (auch nicht nach Wiederbelebung).
var ErrDeviceLost = errors.New("Laufwerk reagiert nicht mehr")

var errHang = errors.New("Lesevorgang hängt")

// Stats fasst das Ergebnis zusammen.
type Stats struct {
	Rescued   int64         `json:"rescued_bytes"`
	Bad       int64         `json:"bad_bytes"`
	Pending   int64         `json:"pending_bytes"`
	ErrAreas  int           `json:"error_areas"`
	ReadErrs  int64         `json:"read_errors"`
	Elapsed   time.Duration `json:"elapsed_ns"`
	Completed bool          `json:"completed"`
	Saved     *MapCounts    `json:"-"` // letzter sicher in der Map gespeicherter Stand
}

type MapCounts struct {
	Rescued int64 `json:"rescued_bytes"`
	Bad     int64 `json:"bad_bytes"`
	Pending int64 `json:"pending_bytes"`
}

func (m *Map) counts() MapCounts {
	t := m.Totals()
	return MapCounts{Rescued: t[Finished], Bad: t[BadSector], Pending: t[NonTried] + t[NonTrimmed] + t[NonScraped]}
}

type engine struct {
	src, dst disk.Device
	o        Options
	m        *Map
	ss       int64
	buf      []byte
	readErrs int64
	lastSave time.Time
	saved    *MapCounts
	marker   []byte
	consec   int   // aufeinanderfolgende Lesefehler
	cycles   int   // durchgeführte Wiederbelebungen
	lost     error // Laufwerk verloren → alle Phasen beenden
}

func (e *engine) logf(f string, a ...interface{}) {
	if e.o.Log != nil {
		e.o.Log(f, a...)
	}
}

func (e *engine) stopped() bool {
	return e.lost != nil || (e.o.Stop != nil && atomic.LoadInt32(e.o.Stop) != 0)
}

func (e *engine) save(force bool) {
	if force || time.Since(e.lastSave) > 20*time.Second {
		// Erst das Ziel auf das Laufwerk bringen, dann den Stand vermerken: Die Map darf nie mehr als
		// „gerettet“ führen, als tatsächlich dauerhaft geschrieben ist (Stromausfall).
		if err := e.dst.Sync(); err != nil {
			e.logf("Ziel nicht synchronisiert (%v) – Mapdatei bleibt auf dem letzten sicheren Stand", err)
			return
		}
		if err := e.m.Save(e.o.MapFile, e.o.Cmdline); err != nil {
			e.logf("Mapdatei speichern: %v", err)
		} else if e.o.MapFile != "" {
			counts := e.m.counts()
			e.saved = &counts
		}
		e.lastSave = time.Now()
	}
}

func (e *engine) progress() {
	if e.o.Progress == nil {
		return
	}
	t := e.m.Totals()
	e.o.Progress.Set(t[Finished] + t[BadSector])
	e.o.Progress.SetExtra(fmt.Sprintf(" | gerettet %s, defekt %s, Fehlerbereiche %d", ui.SI(t[Finished]), ui.SI(t[BadSector]), e.m.Errors()))
}

// read liest einen Bereich; liefert Fehler und Dauer. Mit Recover werden hängende
// oder verschwundene Laufwerke erkannt, wiederbelebt und der Lesevorgang wiederholt.
func (e *engine) read(pos int64, n int) ([]byte, time.Duration, error) {
	b := e.buf[:n]
	for {
		t0 := time.Now()
		err := e.readOnce(b, pos)
		dur := time.Since(t0)
		if err == nil {
			e.consec = 0
			return b, dur, nil
		}
		if e.lost == nil && e.o.Recover == nil && disk.Lost(e.src) {
			e.save(true)
			e.lost = fmt.Errorf("%w – abgesteckt oder Wackelkontakt? Stand ist gespeichert: neu anstecken und fortsetzen", ErrDeviceLost)
		}
		if e.o.Recover == nil || e.lost != nil {
			return b, dur, err
		}
		e.consec++
		if err != errHang && !gone(err) && (e.consec < 32 || e.probe() == nil) {
			return b, dur, err // gewöhnlicher Lesefehler (defekter Bereich)
		}
		if !e.revive(err) {
			return b, dur, e.lost
		}
	}
}

func (e *engine) readOnce(b []byte, pos int64) error {
	if e.o.Recover == nil {
		return disk.ReadFull(e.src, b, pos)
	}
	// mit Zeitlimit: ein hängender Systemaufruf lässt sich nicht abbrechen – eigener Puffer,
	// damit ein später zurückkehrender Aufruf nichts mehr überschreibt
	tmp := disk.AlignedBuf(len(b))
	done := make(chan error, 1)
	src := e.src
	go func() { done <- disk.ReadFull(src, tmp, pos) }()
	select {
	case err := <-done:
		if err == nil {
			copy(b, tmp)
		}
		return err
	case <-time.After(e.o.HangTimeout):
		return errHang
	}
}

// probe prüft, ob das Laufwerk überhaupt noch antwortet (Sektor 0).
func (e *engine) probe() error {
	return e.readOnce(make([]byte, e.ss), 0)
}

// gone erkennt Fehler „Gerät weg“ (statt defekter Sektor).
func gone(err error) bool {
	s := strings.ToLower(err.Error())
	for _, k := range []string{"no such device", "no medium", "device not configured", "no such file", "device is not ready",
		"das gerät ist nicht bereit", "gerät nicht bereit", "the device is not connected", "bad file descriptor"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// revive sichert den Stand und lässt das Laufwerk wiederbeleben.
func (e *engine) revive(cause error) bool {
	e.save(true)
	if e.cycles >= e.o.MaxCycles {
		e.lost = fmt.Errorf("%w (%v) – %d Wiederbelebungen ausgeschöpft; Stand ist gespeichert, später fortsetzen", ErrDeviceLost, cause, e.cycles)
		return false
	}
	e.cycles++
	e.logf("Laufwerk reagiert nicht (%v) – Wiederbelebung %d/%d …", cause, e.cycles, e.o.MaxCycles)
	nsrc, err := e.o.Recover()
	if err != nil {
		e.lost = fmt.Errorf("%w: Wiederbelebung fehlgeschlagen: %v – Stand ist gespeichert", ErrDeviceLost, err)
		return false
	}
	old := e.src
	e.src, e.consec = nsrc, 0
	go old.Close() // kann bei hängendem Gerät blockieren
	e.logf("Laufwerk wieder erreichbar – Rettung läuft weiter")
	return true
}

func (e *engine) write(pos int64, b []byte) error {
	_, err := e.dst.WriteAt(b, pos)
	return err
}

func (e *engine) markBad(pos, size int64) {
	if !e.o.FillBad || size <= 0 {
		return
	}
	b := disk.AlignedBuf(int(size))
	for i := range b {
		b[i] = e.marker[i%len(e.marker)]
	}
	if err := e.write(pos, b); err != nil {
		e.logf("Markierung defekter Bereich bei %d nicht geschrieben: %v", pos, err)
	}
}

// Run rettet src nach dst.
func Run(src, dst disk.Device, o Options) (*Stats, error) {
	ss := o.normalize(src)
	e := &engine{src: src, dst: dst, o: o, ss: ss, buf: disk.AlignedBuf(o.BlockSize), marker: []byte("FPT-BADSECTOR!!\n")}
	if err := e.prepare(); err != nil {
		return nil, err
	}
	t0 := time.Now()
	if o.Progress != nil {
		o.Progress.Reset("Rettung", src.Size())
	}
	var runErr error
	for pi, ph := range e.phases() {
		e.m.CurPass = pi + 1
		e.logf("%s", ph.name)
		if err := ph.fn(); err != nil {
			runErr = err
			break
		}
		e.save(true)
	}
	if e.lost != nil {
		runErr = e.lost
	}
	e.m.CurStatus = Finished
	e.logf("Ziel wird synchronisiert")
	if o.Progress != nil {
		ui.EmitProgress(ui.T("Ziel wird synchronisiert"), 0, 0)
	}
	if err := dst.Sync(); err != nil && runErr == nil {
		runErr = fmt.Errorf("Ziel nicht vollständig geschrieben (Sync: %v) – Abbild möglicherweise unvollständig, Rettung fortsetzen", err)
	}
	e.save(true) // synchronisiert erneut und schreibt den Stand nur, wenn das gelingt
	if o.Progress != nil {
		e.progress()
		o.Progress.Finish()
	}
	counts := e.m.counts()
	st := &Stats{Rescued: counts.Rescued, Bad: counts.Bad, Pending: counts.Pending,
		ErrAreas: e.m.Errors(), ReadErrs: e.readErrs, Elapsed: time.Since(t0), Saved: e.saved}
	st.Completed = runErr == nil && st.Pending == 0
	return st, runErr
}

// normalize setzt die Standardwerte und liefert die Sektorgröße der Quelle.
func (o *Options) normalize(src disk.Device) int64 {
	if o.BlockSize <= 0 {
		o.BlockSize = 64 << 10
	}
	ss := int64(src.SectorSize())
	if ss <= 0 {
		ss = 512
	}
	o.BlockSize = int((int64(o.BlockSize) + ss - 1) / ss * ss)
	if o.End <= 0 || o.End > src.Size() {
		o.End = src.Size()
	}
	if o.MaxSkip <= 0 {
		o.MaxSkip = src.Size() / 100
		if o.MaxSkip < 1<<20 {
			o.MaxSkip = 1 << 20
		}
	}

	if o.Recover != nil {
		if o.HangTimeout <= 0 {
			o.HangTimeout = 30 * time.Second
		}
		if o.MaxCycles <= 0 {
			o.MaxCycles = 20
		}
	}
	return ss
}

// prepare lädt oder beginnt die Karte und bringt das Ziel auf die nötige Größe.
func (e *engine) prepare() error {
	src, dst, o := e.src, e.dst, e.o
	// Ein abgelehnter Fortsetzungsversuch darf das Ziel nicht vergrößern.
	m, err := LoadResumeMap(src, dst, o)
	if err != nil {
		return err
	}
	if m != nil {
		counts := m.counts()
		if o.matchesBinding(m.Binding) {
			e.saved = &counts
		}
		e.logf("Mapdatei geladen – Fortsetzung: %s bereits gerettet, %s offen", ui.SI(counts.Rescued), ui.SI(counts.Pending))
	}
	if dst.IsFile() && dst.Size() < o.End {
		if err := disk.Grow(dst, src.Size()); err != nil {
			return err
		}
	}
	if !dst.IsFile() && dst.Size() < o.End {
		return fmt.Errorf("Ziel (%s) ist kleiner als die Quelle (%s)", ui.SI(dst.Size()), ui.SI(o.End))
	}
	if m == nil {
		m = NewMap(src.Size())
		if o.Start > 0 {
			m.Set(0, o.Start, Finished)
		}
		if o.End < src.Size() {
			m.Set(o.End, src.Size()-o.End, Finished)
		}
	}
	m.Binding = o.Binding
	e.m = m
	return nil
}

// phase ist ein Arbeitsschritt der Rettung.
type phase struct {
	name string
	fn   func() error
}

// phases: zuerst das Leichte und Wichtige, defekte Stellen zuletzt.
func (e *engine) phases() []phase {
	o := e.o
	var out []phase
	for _, pa := range o.Priority {
		pa := pa
		out = append(out, phase{"Vorrang: " + pa.Name, func() error { return e.copyPassIn(pa.Ranges, false, true) }})
	}
	out = append(out,
		phase{"Phase 1: Kopieren (schnell, Fehler überspringen)", func() error { return e.copyPass(o.Reverse, true) }},
		phase{"Phase 2: Kopieren übersprungener Bereiche", func() error { return e.copyPass(!o.Reverse, false) }})
	if !o.NoTrim {
		out = append(out, phase{"Phase 3: Trimmen der Fehlerränder", e.trimPass})
	}
	if !o.NoScrape {
		out = append(out, phase{"Phase 4: Scrapen (sektorweise)", e.scrapePass})
	}
	for i := 0; i < o.Retries; i++ {
		rev := i%2 == 0
		out = append(out, phase{fmt.Sprintf("Phase 5: Wiederholung %d/%d", i+1, o.Retries), func() error { return e.retryPass(rev) }})
	}
	return out
}

// LoadResumeMap prüft die vorhandene Map gegen Quelle und Ziel, ohne etwas zu schreiben.
// Ist dst nil, existiert das Ziel noch nicht.
func LoadResumeMap(src, dst disk.Device, o Options) (*Map, error) {
	if o.MapFile == "" {
		if o.ResumeOnly {
			return nil, fmt.Errorf("Zum Fortsetzen ist eine vorhandene Mapdatei erforderlich")
		}
		return nil, nil
	}
	st, err := os.Stat(o.MapFile)
	if os.IsNotExist(err) {
		if o.ResumeOnly {
			return nil, fmt.Errorf("Mapdatei zum Fortsetzen fehlt: %s", o.MapFile)
		}
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Mapdatei %s lesen: %w", o.MapFile, err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s ist keine normale Datei", o.MapFile)
	}
	m, err := LoadMap(o.MapFile, src.Size())
	if err != nil {
		return nil, fmt.Errorf("Mapdatei %s lesen: %w", o.MapFile, err)
	}
	t := m.Totals()
	if done := t[Finished] + t[BadSector] + t[NonTrimmed] + t[NonScraped]; done > 0 || o.ResumeOnly {
		switch {
		case o.TargetNew || dst == nil:
			return nil, fmt.Errorf("%w: %s führt %s als bereits bearbeitet, das Ziel wurde aber gerade neu angelegt (verschoben oder gelöscht?) – "+
				"altes Ziel wieder an seinen Platz legen, oder für einen Neuanfang die Mapdatei löschen", ErrMapMismatch, o.MapFile, ui.SI(done))
		case m.Binding == "" && o.Binding != "" && !o.AcceptMap:
			return nil, fmt.Errorf("%w: %s enthält keine Zuordnung (GNU ddrescue oder ältere fpt-Version) – nur wenn sicher ist, dass sie zu genau diesem Ziel gehört, mit --accept-map übernehmen",
				ErrMapMismatch, o.MapFile)
		case m.Binding != "" && o.Binding != "" && !o.matchesBinding(m.Binding):
			return nil, fmt.Errorf("%w: %s gehört zu „%s“, jetzt ist es „%s“ – anderes Ziel? Dann eigene Mapdatei (--map) verwenden oder die alte löschen",
				ErrMapMismatch, o.MapFile, m.Binding, o.Binding)
		}
	}
	if dst != nil {
		end := o.End
		if end <= 0 || end > src.Size() {
			end = src.Size()
		}
		if err := checkTargetMatchesMap(src, dst, m, dst.Size(), o.Start, end); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// checkTargetMatchesMap prüft beim Fortsetzen, ob das Ziel noch enthält, was die Map als gerettet führt.
// So fällt ein gekürztes, genulltes oder ausgetauschtes Ziel auf, auch wenn es dieselbe Datei ist:
//
//  1. Größe: Das Ziel muss VOR dem automatischen Vergrößern (origSize) bis zum Ende des letzten geretteten
//     Bereichs reichen – ein auf 0 Byte gekürztes Abbild wird sonst unbemerkt wieder aufgefüllt.
//  2. Zeugenstellen (Maps von fpt): Das Ziel muss an jeder Stelle genau den Inhalt haben, den fpt dort
//     geschrieben hat. Gelesen wird nur das Ziel; die Zeugen enthalten echte Daten, daher greift die
//     Prüfung auch bei überwiegend leeren Laufwerken.
//  3. Ohne Zeugen (Map von GNU ddrescue oder älterem fpt): 16 Stichproben gegen die Quelle, je ein Sektor;
//     unlesbare Quellstellen werden übersprungen (sterbende Platte schonen).
//
// Geprüft wird nur der bearbeitete Bereich [start, end) – außerhalb führt die Map Bereiche nur pro forma
// als erledigt.
func checkTargetMatchesMap(src, dst disk.Device, m *Map, origSize, start, end int64) error {
	var fin []Region
	var total, maxEnd int64
	for _, r := range m.Regions {
		if r.Status != Finished || r.Size <= 0 {
			continue
		}
		lo, hi := r.Pos, r.End()
		if lo < start {
			lo = start
		}
		if end > 0 && hi > end {
			hi = end
		}
		if hi <= lo {
			continue
		}
		fin = append(fin, Region{lo, hi - lo, Finished})
		total += hi - lo
		if hi > maxEnd {
			maxEnd = hi
		}
	}
	if total == 0 {
		return nil
	}
	if origSize < maxEnd {
		return fmt.Errorf("%w: Die Map führt Daten bis Byte %d als gerettet, das Ziel ist aber nur %d Byte groß (gekürzt oder ersetzt?) – für einen Neuanfang die Mapdatei löschen",
			ErrMapMismatch, maxEnd, origSize)
	}
	if len(m.Witnesses) > 0 {
		checked, wrong := 0, 0
		for _, w := range m.Witnesses {
			if m.StatusAt(w.Pos) != Finished || w.Pos+int64(w.Len) > origSize {
				continue
			}
			b := disk.AlignedBuf(w.Len)
			checked++
			if _, err := dst.ReadAt(b, w.Pos); err != nil || witnessSum(b) != w.Sum {
				wrong++
			}
		}
		if wrong > 0 {
			return fmt.Errorf("%w: An %d von %d Zeugenstellen enthält das Ziel nicht mehr, was fpt dort geschrieben hat (Ziel überschrieben, gekürzt oder ausgetauscht?) – für einen Neuanfang die Mapdatei löschen",
				ErrMapMismatch, wrong, checked)
		}
		if checked > 0 {
			return nil
		}
	}
	if src == nil {
		return nil // Bei der Untersuchung eines Abbilds ist nur das Ziel verfügbar.
	}
	ss := int64(src.SectorSize())
	if ss <= 0 {
		ss = 512
	}
	const samples = 16
	a, b := disk.AlignedBuf(int(ss)), disk.AlignedBuf(int(ss))
	checked, wrong := 0, 0
	for i := int64(0); i < samples; i++ {
		want := total * i / samples // gleichmäßig über die geretteten Bytes verteilt
		for _, r := range fin {
			if want >= r.Size {
				want -= r.Size
				continue
			}
			off := (r.Pos + want) / ss * ss
			if off < r.Pos {
				off = r.Pos
			}
			n := ss // je Prüfstelle nur ein Sektor: schont eine schwache Quelle beim Fortsetzen
			if r.End()-off < n {
				break // kein ganzer Sektor mehr in diesem Bereich – Stelle überspringen
			}
			if _, err := src.ReadAt(a[:n], off); err != nil {
				break // Quelle hier nicht lesbar – Stelle überspringen
			}
			checked++
			if _, err := dst.ReadAt(b[:n], off); err != nil || !bytes.Equal(a[:n], b[:n]) {
				wrong++
			}
			break
		}
	}
	if wrong > 0 {
		return fmt.Errorf("%w: An %d von %d Prüfstellen stimmt das Ziel nicht mit der Quelle überein, obwohl die Map sie als gerettet führt (Ziel überschrieben, gekürzt oder ausgetauscht?) – für einen Neuanfang die Mapdatei löschen",
			ErrMapMismatch, wrong, checked)
	}
	return nil
}

// CheckSnapshotTarget prüft die Größe und vorhandene Zeugenstellen des Abbilds.
func CheckSnapshotTarget(dst disk.Device, m *Map) error {
	return checkTargetMatchesMap(nil, dst, m, dst.Size(), 0, m.Size)
}

// copyPass liest alle '?'-Bereiche blockweise; bei Fehlern wird übersprungen.
func (e *engine) copyPass(reverse, skip bool) error { return e.copyPassIn(nil, reverse, skip) }

// clip schneidet Bereiche auf die Liste limit (absolut, sortiert) zu.
func clip(regions []Region, limit [][2]int64) []Region {
	var out []Region
	for _, r := range regions {
		for _, l := range limit {
			s, e := r.Pos, r.End()
			if l[0] > s {
				s = l[0]
			}
			if l[0]+l[1] < e {
				e = l[0] + l[1]
			}
			if s < e {
				out = append(out, Region{Pos: s, Size: e - s, Status: r.Status})
			}
		}
	}
	return out
}

// asyncWriter schreibt gelesene Blöcke parallel zum nächsten Lesevorgang. Ein Block wird erst dann in der
// Mapdatei als gerettet markiert, wenn sein Schreiben bestätigt ist – die Map bleibt so immer ehrlich.
// Die Map wird nur in der Haupt-Goroutine verändert (collect).
type asyncWriter struct {
	e       *engine
	jobs    chan wjob
	results chan wjob
	pool    chan []byte
	pending int
	err     error
}

type wjob struct {
	pos int64
	b   []byte
	err error
}

func newAsyncWriter(e *engine, bs int, depth int) *asyncWriter {
	w := &asyncWriter{e: e, jobs: make(chan wjob, depth), results: make(chan wjob, depth), pool: make(chan []byte, depth)}
	for i := 0; i < depth; i++ {
		w.pool <- disk.AlignedBuf(bs)
	}
	go func() {
		for j := range w.jobs {
			j.err = e.write(j.pos, j.b)
			w.results <- j
		}
		close(w.results)
	}()
	return w
}

// submit übernimmt eine Kopie der Daten (der Lesepuffer wird sofort wiederverwendet).
func (w *asyncWriter) submit(pos int64, data []byte) {
	var b []byte
	select {
	case b = <-w.pool:
	default:
		w.wait() // alle Puffer unterwegs: auf einen fertigen Schreibvorgang warten
		b = <-w.pool
	}
	b = b[:cap(b)][:len(data)]
	copy(b, data)
	w.pending++
	w.jobs <- wjob{pos: pos, b: b}
	w.collect(false)
}

func (w *asyncWriter) handle(j wjob) {
	w.pending--
	if j.err != nil {
		if w.err == nil {
			w.err = fmt.Errorf("Schreibfehler am Ziel bei %d: %v", j.pos, j.err)
		}
	} else {
		w.e.m.Set(j.pos, int64(len(j.b)), Finished)
		w.e.m.NoteWitness(j.pos, j.b, int(w.e.ss))
	}
	w.pool <- j.b
}

func (w *asyncWriter) wait() { w.handle(<-w.results) }

// collect übernimmt fertige Schreibvorgänge in die Map (blockierend nur mit all=true).
func (w *asyncWriter) collect(all bool) {
	for w.pending > 0 {
		if all {
			w.wait()
			continue
		}
		select {
		case j := <-w.results:
			w.handle(j)
		default:
			return
		}
	}
}

// close wartet auf alle ausstehenden Schreibvorgänge und liefert den ersten Schreibfehler.
func (w *asyncWriter) close() error {
	w.collect(true)
	close(w.jobs)
	return w.err
}

// nextBlock liefert den nächsten Block ab pos innerhalb von lo bis hi, rückwärts den davor; n = 0: fertig.
func nextBlock(pos, lo, hi, bs int64, reverse bool) (cur, n int64) {
	n = hi - pos
	if reverse {
		n = pos - lo
	}
	if n > bs {
		n = bs
	}
	if reverse {
		return pos - n, n
	}
	return pos, n
}

// copyPassIn wie copyPass, aber nur innerhalb von limit (nil = überall).
func (e *engine) copyPassIn(limit [][2]int64, reverse, skip bool) (err error) {
	e.m.CurStatus = NonTried
	regions := e.m.Find(NonTried)
	if limit != nil {
		regions = clip(regions, limit)
	}
	if reverse {
		for i, j := 0, len(regions)-1; i < j; i, j = i+1, j-1 {
			regions[i], regions[j] = regions[j], regions[i]
		}
	}
	bs := int64(e.o.BlockSize)
	aw := newAsyncWriter(e, int(bs), 4)
	defer func() {
		if werr := aw.close(); werr != nil && err == nil {
			err = werr
		}
	}()
	for _, r := range regions {
		skipSize := bs
		pos := r.Pos
		end := r.End()
		if reverse {
			pos = end
		}
		for {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			cur, n := nextBlock(pos, r.Pos, end, bs, reverse)
			if n <= 0 {
				break
			}
			if e.m.StatusAt(cur) != NonTried {
				if !reverse {
					pos += n
				} else {
					pos -= n
				}
				continue
			}
			e.m.CurrentPos = cur
			data, dur, rerr := e.read(cur, int(n))
			if aw.err != nil {
				return aw.err
			}
			if rerr == nil {
				aw.submit(cur, data) // Map wird nach bestätigtem Schreiben gesetzt
				skipSize = bs
				if skip && e.o.SlowRead > 0 && dur > e.o.SlowRead {
					// langsamer Bereich: vorerst überspringen
					jump := skipSize * 16
					if !reverse {
						pos = cur + n + jump
					} else {
						pos = cur - jump
					}
					e.progress()
					continue
				}
			} else {
				if e.lost != nil {
					return e.lost
				}
				e.readErrs++
				e.m.Set(cur, n, NonTrimmed)
				if skip {
					skipSize *= 2
					if skipSize > e.o.MaxSkip {
						skipSize = e.o.MaxSkip
					}
					if !reverse {
						pos = cur + n + skipSize
					} else {
						pos = cur - skipSize
					}
					e.progress()
					e.save(false)
					continue
				}
			}
			if !reverse {
				pos = cur + n
			} else {
				pos = cur
			}
			e.progress()
			e.save(false)
		}
	}
	return nil
}

func (e *engine) readSector(pos int64) bool {
	data, _, err := e.read(pos, int(e.ss))
	if err != nil {
		e.readErrs++
		return false
	}
	if werr := e.write(pos, data); werr != nil { // Das Ziel ist voll oder weg: Der Sektor der Quelle ist nicht defekt.
		e.lost = fmt.Errorf("Schreibfehler am Ziel bei %d: %v", pos, werr)
		return false
	}
	e.m.NoteWitness(pos, data, int(e.ss)) // gilt erst mit der nächsten (nach Sync gespeicherten) Map
	return true
}

// setBad vermerkt einen defekten Sektor – nicht, wenn das Laufwerk oder das Ziel weg ist (e.lost).
func (e *engine) setBad(pos int64) {
	if e.lost == nil {
		e.m.Set(pos, e.ss, BadSector)
		e.markBad(pos, e.ss)
	}
}

// trimPass liest Fehlerbereiche von beiden Rändern sektorweise ein.
func (e *engine) trimPass() error {
	e.m.CurStatus = NonTrimmed
	for _, r := range e.m.Find(NonTrimmed) {
		lo, hi := r.Pos, r.End()
		for lo < hi {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			e.m.CurrentPos = lo
			if e.readSector(lo) {
				e.m.Set(lo, e.ss, Finished)
				lo += e.ss
				continue
			}
			if e.setBad(lo); e.lost != nil {
				return e.lost
			}
			lo += e.ss
			break
		}
		for hi > lo {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			s := hi - e.ss
			e.m.CurrentPos = s
			if e.readSector(s) {
				e.m.Set(s, e.ss, Finished)
				hi = s
				continue
			}
			if e.setBad(s); e.lost != nil {
				return e.lost
			}
			hi = s
			break
		}
		if hi > lo {
			e.m.Set(lo, hi-lo, NonScraped)
		}
		e.progress()
		e.save(false)
	}
	return nil
}

// scrapePass liest verbliebene Bereiche Sektor für Sektor.
func (e *engine) scrapePass() error {
	e.m.CurStatus = NonScraped
	for _, r := range e.m.Find(NonScraped) {
		for p := r.Pos; p < r.End(); p += e.ss {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			e.m.CurrentPos = p
			if e.readSector(p) {
				e.m.Set(p, e.ss, Finished)
			} else if e.setBad(p); e.lost != nil {
				return e.lost
			}
			e.progress()
			e.save(false)
		}
	}
	return nil
}

// retryPass versucht defekte Sektoren erneut.
func (e *engine) retryPass(reverse bool) error {
	e.m.CurStatus = BadSector
	regs := e.m.Find(BadSector)
	var secs []int64
	for _, r := range regs {
		for p := r.Pos; p < r.End(); p += e.ss {
			secs = append(secs, p)
		}
	}
	if reverse {
		for i, j := 0, len(secs)-1; i < j; i, j = i+1, j-1 {
			secs[i], secs[j] = secs[j], secs[i]
		}
	}
	for _, p := range secs {
		if e.stopped() {
			return fmt.Errorf("abgebrochen")
		}
		e.m.CurrentPos = p
		if e.readSector(p) {
			e.m.Set(p, e.ss, Finished)
		}
		e.progress()
		e.save(false)
	}
	return nil
}
