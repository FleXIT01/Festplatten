package wipe

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sort"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// VerifyMode legt fest, welche Durchgänge geprüft werden.
type VerifyMode string

const (
	VerifyNone   VerifyMode = "none"
	VerifyLast   VerifyMode = "last"
	VerifyAll    VerifyMode = "all"
	VerifySample VerifyMode = "sample"
)

// Options für einen Löschvorgang.
type Options struct {
	Method    Method
	Verify    VerifyMode
	SamplePct float64 // bei VerifySample, z. B. 10
	ChunkSize int
	Start     int64
	End       int64 // 0 = Laufwerksende
	// MaxBadSectors: Abbruch nach so vielen unbeschreibbaren Sektoren (0 = 10000)
	MaxBadSectors int
	// StateFile ermöglicht Fortsetzen nach Unterbrechung.
	StateFile string
	// DriveID: Seriennummer und Modell. Damit gehört ein Stand auch dann zum Laufwerk, wenn es nach dem
	// Anstecken anders heißt. Leer: Es zählt der Gerätename.
	DriveID string
	// StateKey: Schlüssel für den HMAC über die Fortsetzungsdatei. Gesetzt, wird ein Stand ohne
	// gültigen HMAC (verändert, fremd, alt) verworfen – das Löschen beginnt dann von vorn, statt
	// Bereiche als „schon überschrieben“ zu übernehmen.
	StateKey []byte
	Progress *ui.Progress
	Log      func(format string, a ...interface{})
	Stop     *int32 // != 0 → Abbruch
}

// PassResult dokumentiert einen Durchgang.
type PassResult struct {
	Index          int       `json:"index"`
	Pattern        string    `json:"pattern"`
	Started        time.Time `json:"started"`
	Finished       time.Time `json:"finished"`
	BytesWritten   int64     `json:"bytes_written"`
	WriteErrors    []int64   `json:"write_error_offsets,omitempty"`
	Verified       bool      `json:"verified"`
	VerifiedBytes  int64     `json:"verified_bytes,omitempty"`
	VerifyFailures int64     `json:"verify_failed_sectors,omitempty"`
	VerifySamples  []int64   `json:"verify_failed_offsets,omitempty"`
	ThroughputMBs  float64   `json:"throughput_mb_s"`
}

// Result eines Löschvorgangs.
type Result struct {
	Device      string       `json:"device"`
	MethodID    string       `json:"method_id"`
	MethodName  string       `json:"method_name"`
	Start       int64        `json:"range_start"`
	End         int64        `json:"range_end"`
	SectorSize  int          `json:"sector_size"`
	Passes      []PassResult `json:"passes"`
	Started     time.Time    `json:"started"`
	Finished    time.Time    `json:"finished"`
	Success     bool         `json:"success"`
	Error       string       `json:"error,omitempty"`
	BadSectors  []int64      `json:"bad_sector_offsets,omitempty"`
	VerifyMode  string       `json:"verify_mode"`
	Resumed     bool         `json:"resumed,omitempty"`
	FinalSHA256 string       `json:"final_content_sha256,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"` // Einschränkungen, die ins Zertifikat gehören
}

// ---------- Datengeneratoren ----------

type generator interface {
	fill(buf []byte, off int64)
}

type patternGen struct {
	pattern  []byte
	template []byte
	invert   bool
}

func newPatternGen(p []byte, maxChunk int) *patternGen {
	g := &patternGen{pattern: p}
	l := len(p)
	g.template = make([]byte, maxChunk+l)
	for i := range g.template {
		g.template[i] = p[i%l]
	}
	return g
}

func (g *patternGen) fill(buf []byte, off int64) {
	s := int(off % int64(len(g.pattern)))
	copy(buf, g.template[s:s+len(buf)])
}

// randGen erzeugt einen positionsadressierbaren AES-256-CTR-Strom:
// jeder Block lässt sich bei der Verifikation exakt reproduzieren.
type randGen struct {
	block cipher.Block
}

func newRandGen(key []byte) (*randGen, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &randGen{block: b}, nil
}

func (g *randGen) fill(buf []byte, off int64) {
	for i := range buf {
		buf[i] = 0
	}
	start := off / 16
	skip := int(off % 16)
	iv := make([]byte, 16)
	binary.BigEndian.PutUint64(iv[8:], uint64(start))
	ctr := cipher.NewCTR(g.block, iv)
	if skip > 0 {
		tmp := make([]byte, skip)
		ctr.XORKeyStream(tmp, tmp)
	}
	ctr.XORKeyStream(buf, buf)
}

type complementGen struct{ inner generator }

func (g complementGen) fill(buf []byte, off int64) {
	g.inner.fill(buf, off)
	for i := range buf {
		buf[i] = ^buf[i]
	}
}

func makeGenerators(m Method, keys [][]byte, chunk int) ([]generator, error) {
	gens := make([]generator, len(m.Passes))
	for i, p := range m.Passes {
		switch p.Kind {
		case PassPattern:
			gens[i] = newPatternGen(p.Pattern, chunk)
		case PassRandom:
			g, err := newRandGen(keys[i])
			if err != nil {
				return nil, err
			}
			gens[i] = g
		case PassComplement:
			if i == 0 {
				gens[i] = newPatternGen([]byte{0xFF}, chunk)
			} else {
				gens[i] = complementGen{inner: gens[i-1]}
			}
		}
	}
	return gens, nil
}

// ---------- Fortsetzungsdatei ----------

type state struct {
	Device    string     `json:"device"`
	DriveID   string     `json:"drive_id,omitempty"`
	Size      int64      `json:"size"`
	MethodID  string     `json:"method"`
	Start     int64      `json:"start"`
	End       int64      `json:"end"`
	Keys      []string   `json:"keys"`
	Pass      int        `json:"pass"`
	Offset    int64      `json:"offset"`
	Verified  int64      `json:"verified,omitempty"` // Offset == End: bis hierher ist der Durchgang auch schon geprüft
	Result    *Result    `json:"result"`
	Verify    VerifyMode `json:"verify"`
	UpdatedAt time.Time  `json:"updated_at"`
	MAC       string     `json:"mac,omitempty"`
}

// stateMAC: HMAC-SHA256 über den Stand ohne das MAC-Feld.
func stateMAC(key []byte, st *state) string {
	c := *st
	c.MAC = ""
	b, _ := json.Marshal(&c)
	m := hmac.New(sha256.New, key)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

// saveState schreibt den Fortsetzungsstand atomar (erst .tmp, dann umbenennen).
func saveState(path string, st *state, key []byte) error {
	if path == "" {
		return nil
	}
	st.UpdatedAt = time.Now()
	st.MAC = ""
	if len(key) > 0 {
		st.MAC = stateMAC(key, st)
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

func loadState(path string, key []byte) *state {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st state
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	if len(key) > 0 && !hmac.Equal([]byte(st.MAC), []byte(stateMAC(key, &st))) {
		return nil // verändert oder ohne Schlüssel geschrieben: nicht fortsetzen
	}
	return &st
}

// ---------- Engine ----------

// ErrLost: Das Laufwerk antwortet nicht mehr (abgesteckt, Wackelkontakt, Karte gewechselt). Das sind keine
// defekten Sektoren – der Stand bleibt gespeichert, nach dem Anstecken geht es dort weiter.
var ErrLost = errors.New("Laufwerk nicht mehr erreichbar – abgesteckt oder Wackelkontakt? Es ist NICHT vollständig gelöscht. Neu anstecken und das Löschen noch einmal starten")

// ErrAborted signalisiert einen Benutzerabbruch.
var ErrAborted = errors.New("vom Benutzer abgebrochen")

func (o *Options) logf(format string, a ...interface{}) {
	if o.Log != nil {
		o.Log(format, a...)
	}
}

func (o *Options) stopped() bool { return o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 }

// run ist eine laufende Löschung.
type run struct {
	d       disk.Device
	o       Options
	res     *Result
	st      *state
	gens    []generator
	bad     map[int64]bool // nicht überschreibbare oder nicht lesbare Sektoren
	pass    int            // hier geht es los
	offset  int64          // und an dieser Stelle im Durchgang
	checked int64          // bis hierher ist er schon geprüft (0 = noch gar nicht)
}

// Run überschreibt den Bereich mit allen Durchgängen des Verfahrens und prüft ihn. Liegt ein passender
// Fortsetzungsstand vor, geht es dort weiter.
func Run(d disk.Device, o Options) *Result {
	if err := o.normalize(d); err != nil {
		return &Result{Device: d.Path(), Error: err.Error()}
	}
	r, err := newRun(d, o)
	if err != nil {
		r.res.Error = err.Error()
		return r.res
	}
	for i := r.pass; i < len(o.Method.Passes); i++ {
		if err := r.runPass(i); err != nil {
			r.res.Error = err.Error()
			r.res.Finished = time.Now()
			r.res.BadSectors = sortedKeys(r.bad)
			return r.res
		}
		r.save(i+1, o.Start)
	}
	r.finish()
	return r.res
}

// normalize setzt die Standardwerte und prüft den Bereich.
func (o *Options) normalize(d disk.Device) error {
	if o.ChunkSize <= 0 {
		o.ChunkSize = 4 << 20
	}
	ss := sectorSize(d)
	align := 4096
	if ss > align {
		align = ss
	}
	o.ChunkSize = (o.ChunkSize + align - 1) / align * align
	if o.End <= 0 || o.End > d.Size() {
		o.End = d.Size()
	}
	if o.Start%int64(ss) != 0 || (!d.IsFile() && o.End%int64(ss) != 0) {
		return errors.New("Bereich muss an Sektorgrenzen ausgerichtet sein")
	}
	if o.MaxBadSectors <= 0 {
		o.MaxBadSectors = 10000
	}
	if o.Verify == "" {
		o.Verify = VerifyLast
	}
	return nil
}

func sectorSize(d disk.Device) int {
	if ss := d.SectorSize(); ss > 0 {
		return ss
	}
	return 512
}

// newRun beginnt eine Löschung oder übernimmt den gespeicherten Stand. Das Ergebnis ist auch bei einem Fehler gesetzt.
func newRun(d disk.Device, o Options) (*run, error) {
	r := &run{d: d, o: o, bad: map[int64]bool{}, offset: o.Start,
		res: &Result{Device: d.Path(), MethodID: o.Method.ID, MethodName: o.Method.Name, Start: o.Start, End: o.End,
			SectorSize: sectorSize(d), Started: time.Now(), VerifyMode: string(o.Verify)}}
	keys := make([][]byte, len(o.Method.Passes))
	st := loadState(o.StateFile, o.StateKey)
	if st != nil && st.matches(d, o) {
		for i, k := range st.Keys {
			keys[i], _ = hex.DecodeString(k)
		}
		if !stillWritten(d, o, st, keys) {
			o.logf("Auf dem Laufwerk steht nicht, was zuletzt geschrieben wurde – das Löschen beginnt von vorn")
			st = nil
		}
	} else {
		st = nil
	}
	if st != nil {
		r.resume(st)
	} else {
		for i := range keys {
			keys[i] = make([]byte, 32)
			if _, err := rand.Read(keys[i]); err != nil {
				return r, fmt.Errorf("Zufallsquelle: %v", err)
			}
		}
	}
	gens, err := makeGenerators(o.Method, keys, o.ChunkSize)
	if err != nil {
		return r, err
	}
	r.gens = gens
	r.st = &state{Device: d.Path(), DriveID: o.DriveID, Size: d.Size(), MethodID: o.Method.ID, Start: o.Start, End: o.End, Result: r.res, Verify: VerifyMode(r.res.VerifyMode),
		Pass: r.pass, Offset: r.offset}
	for _, k := range keys {
		r.st.Keys = append(r.st.Keys, hex.EncodeToString(k))
	}
	return r, nil
}

// matches: gehört der Stand zu diesem Laufwerk, Verfahren und Bereich? Eine Stelle außerhalb des Bereichs
// (fpt bis 2.13, Teillöschung mit zu vielen defekten Sektoren) würde fremde Daten überschreiben.
func (st *state) matches(d disk.Device, o Options) bool {
	return (st.Device == d.Path() || o.DriveID != "" && st.DriveID == o.DriveID) && st.Size == d.Size() && st.MethodID == o.Method.ID &&
		st.Start == o.Start && st.End == o.End && len(st.Keys) == len(o.Method.Passes) && st.Result != nil &&
		st.Pass >= 0 && st.Pass <= len(o.Method.Passes) && st.Offset >= o.Start && st.Offset <= o.End &&
		(st.Verified == 0 || st.Verified >= o.Start && st.Verified <= o.End)
}

// resume übernimmt den Stand der unterbrochenen Löschung.
func (r *run) resume(st *state) {
	r.pass, r.offset, r.res = st.Pass, st.Offset, st.Result
	r.res.Resumed = true
	r.res.Error = "" // „abgebrochen“ gilt nicht mehr
	// Schlechter geprüfte frühere Durchgänge werden durch eine jetzt strengere Einstellung nicht besser.
	if r.o.Verify != VerifyAll || st.Pass == 0 {
		r.res.VerifyMode = string(r.o.Verify)
	} else if st.Verify != VerifyAll {
		r.res.VerifyMode = string(VerifyLast)
	}
	for _, b := range r.res.BadSectors {
		r.bad[b] = true
	}
	for _, p := range r.res.Passes { // Stand von fpt bis 2.13: defekte Sektoren stehen nur hier
		for _, b := range p.WriteErrors {
			r.bad[b] = true
		}
	}
	if st.Verified > 0 && st.Offset == st.End && (r.o.Verify == VerifyAll || r.o.Verify == VerifyLast) {
		r.checked = st.Verified
		r.o.logf("Setze unterbrochenen Löschvorgang fort: Durchgang %d ist geschrieben, die Prüfung geht bei %s weiter", r.pass+1, ui.SI(r.checked))
		return
	}
	r.o.logf("Setze unterbrochenen Löschvorgang fort: Durchgang %d bei %s", r.pass+1, ui.SI(r.offset))
}

// save merkt sich, wo es nach einer Unterbrechung weitergeht.
func (r *run) save(pass int, off int64) { r.saveChecked(pass, off, 0) }

func (r *run) saveChecked(pass int, off, checked int64) {
	r.st.Pass, r.st.Offset, r.st.Verified = pass, off, checked
	r.res.BadSectors = sortedKeys(r.bad)
	if err := saveState(r.o.StateFile, r.st, r.o.StateKey); err != nil {
		r.o.logf("Fortsetzungsstand nicht gespeichert: %v", err)
	}
}

// runPass schreibt Durchgang i, bringt ihn sicher auf das Laufwerk und prüft ihn, wenn verlangt.
func (r *run) runPass(i int) error {
	o, res, n := r.o, r.res, len(r.o.Method.Passes)
	from, checked := o.Start, int64(0)
	if res.Resumed && i == r.pass && len(res.Passes) > i {
		from, checked = r.offset, r.checked
	} else {
		res.Passes = append(res.Passes[:i], PassResult{Index: i + 1, Pattern: o.Method.Passes[i].String(), Started: time.Now()})
	}
	pr := &res.Passes[i]
	if checked == 0 { // Halbe Prüfungen zählen nur, wenn sie dort weitergehen
		pr.Verified, pr.VerifiedBytes, pr.VerifyFailures, pr.VerifySamples = false, 0, 0, nil
	}
	if from < o.End {
		if err := r.write(i, from, pr); err != nil {
			return err
		}
		r.save(i, o.End)
	}
	if o.Verify == VerifyAll || (o.Verify == VerifyLast || o.Verify == VerifySample) && i == n-1 {
		return r.verify(i, checked, pr)
	}
	return nil
}

// write schreibt Durchgang i ab from und bringt ihn sicher auf das Laufwerk.
func (r *run) write(i int, from int64, pr *PassResult) error {
	o, n := r.o, len(r.o.Method.Passes)
	label := fmt.Sprintf("Durchgang %d/%d (%s)", i+1, n, o.Method.Passes[i].String())
	if o.Progress != nil {
		o.Progress.Reset(label, o.End-o.Start)
		o.Progress.Set(from - o.Start)
	}
	o.logf("%s startet", label)
	t0 := time.Now()
	written, err := writePass(r.d, o, r.gens[i], from, pr, r.bad, func(off int64) { r.save(i, off) })
	pr.BytesWritten += written
	if o.Progress != nil {
		o.Progress.Finish()
	}
	if err != nil {
		r.save(i, r.st.Offset)
		return err
	}
	if err := r.d.Sync(); err != nil {
		if disk.Lost(r.d) {
			return ErrLost
		}
		// Ohne erfolgreiches Sync ist nicht sicher, dass die Daten auf dem Laufwerk angekommen sind.
		return fmt.Errorf(ui.T("Durchgang %d nicht sicher auf das Laufwerk geschrieben (Sync: %v)"), i+1, err)
	}
	pr.Finished = time.Now()
	if el := pr.Finished.Sub(t0).Seconds(); el > 0 {
		pr.ThroughputMBs = float64(written) / el / 1e6
	}
	return nil
}

// verify liest den Durchgang zurück und vergleicht ihn, nach einer Unterbrechung ab checked.
func (r *run) verify(i int, checked int64, pr *PassResult) error {
	o := r.o
	if err := disk.FlushCache(r.d); err != nil {
		const msg = "Cache vor Verifikation %d nicht geleert (%v) – die Prüfung kann aus dem Zwischenspeicher gelesen haben"
		o.logf(msg, i+1, err)
		r.res.Warnings = append(r.res.Warnings, fmt.Sprintf(ui.T(msg), i+1, err))
	}
	label := fmt.Sprintf("Verifikation %d/%d", i+1, len(o.Method.Passes))
	if o.Progress != nil {
		o.Progress.Reset(label, o.End-o.Start)
	}
	o.logf("%s startet", label)
	from := o.Start
	if checked > 0 {
		from = checked
	}
	if err := verifyPass(r.d, o, r.gens[i], from, pr, r.bad, func(off int64) { r.saveChecked(i, o.End, off) }); err != nil {
		return err
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	pr.Verified = true
	if pr.VerifyFailures > 0 {
		o.logf("Verifikation: %d fehlerhafte Sektoren!", pr.VerifyFailures)
	}
	return nil
}

// finish wertet alle Durchgänge aus und räumt den Fortsetzungsstand weg.
func (r *run) finish() {
	res := r.res
	res.Finished = time.Now()
	res.BadSectors = sortedKeys(r.bad)
	for _, pr := range res.Passes {
		if pr.VerifyFailures > 0 {
			res.Error = "Verifikation fehlgeschlagen"
			disk.NoteTrouble(r.d.Path()) // zurückgelesen kam etwas anderes: auch das ist ein Fall für den Fälschungstest
		}
	}
	if len(res.BadSectors) > 0 && res.Error == "" {
		res.Error = fmt.Sprintf("%d Sektoren konnten nicht überschrieben werden", len(res.BadSectors))
	}
	res.Success = res.Error == ""
	if r.o.StateFile == "" {
		return
	}
	if err := os.Remove(r.o.StateFile); err != nil && !os.IsNotExist(err) {
		const msg = "Fortsetzungsstand %s konnte nicht gelöscht werden (%v) – vor der nächsten Löschung dieses Laufwerks bitte von Hand löschen"
		r.o.logf(msg, r.o.StateFile, err)
		res.Warnings = append(res.Warnings, fmt.Sprintf(ui.T(msg), r.o.StateFile, err))
	}
}

func sortedKeys(m map[int64]bool) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out
}

type chunkJob struct {
	off   int64
	buf   []byte
	ready chan struct{} // zu, sobald der Inhalt erzeugt ist
}

// pipeline erzeugt die Datenblöcke neben dem Schreiben, bei Zufall auf mehreren Kernen. Geliefert werden sie der Reihe nach.
func pipeline(o Options, gen generator, from, to int64) (<-chan *chunkJob, chan<- []byte, chan struct{}) {
	w := workers(o, gen)
	nbuf := w + 2
	free := make(chan []byte, nbuf)
	for i := 0; i < nbuf; i++ {
		free <- disk.AlignedBuf(o.ChunkSize)
	}
	out, work := make(chan *chunkJob, nbuf), make(chan *chunkJob, nbuf)
	quit := make(chan struct{})
	for i := 0; i < w; i++ {
		go func() {
			for j := range work {
				gen.fill(j.buf, j.off)
				close(j.ready)
			}
		}()
	}
	go func() {
		defer close(out)
		defer close(work)
		for off := from; off < to; {
			n := int64(o.ChunkSize)
			if to-off < n {
				n = to - off
			}
			var buf []byte
			select {
			case buf = <-free:
			case <-quit:
				return
			}
			j := &chunkJob{off: off, buf: buf[:n], ready: make(chan struct{})}
			work <- j // nie voll: höchstens nbuf Blöcke unterwegs
			out <- j
			off += n
		}
	}()
	return out, free, quit
}

func writePass(d disk.Device, o Options, gen generator, from int64, pr *PassResult, bad map[int64]bool, checkpoint func(int64)) (int64, error) {
	jobs, free, quit := pipeline(o, gen, from, o.End)
	defer close(quit)
	var written int64
	ss := int64(d.SectorSize())
	lastCk := time.Now()
	for j := range jobs {
		<-j.ready
		if o.stopped() {
			if d.Sync() == nil {
				checkpoint(j.off)
			}
			return written, ErrAborted
		}
		if _, err := d.WriteAt(j.buf, j.off); err != nil {
			broken, err := writeSectors(d, *j, ss, o.MaxBadSectors-len(bad))
			if err != nil {
				return written, err
			}
			for _, b := range broken {
				bad[b] = true
			}
			pr.WriteErrors = append(pr.WriteErrors, broken...)
			if len(bad) > o.MaxBadSectors {
				return written, fmt.Errorf("zu viele defekte Sektoren (%d) – Laufwerk physisch vernichten", len(bad))
			}
			if o.Progress != nil {
				o.Progress.SetExtra(ui.Red(fmt.Sprintf(" Fehler: %d", len(bad))))
			}
		}
		written += int64(len(j.buf))
		if o.Progress != nil {
			o.Progress.Set(j.off + int64(len(j.buf)) - o.Start)
		}
		free <- j.buf[:cap(j.buf)]
		if time.Since(lastCk) > checkpointEvery {
			// Erst sichern, dann merken: Beim Abstecken ginge verloren, was nur im Zwischenspeicher steht.
			if d.Sync() == nil {
				checkpoint(j.off + int64(len(j.buf)))
			}
			lastCk = time.Now()
		}
	}
	return written, nil
}

// RandIndex liefert eine nicht vorhersagbare Zahl in [0, n) aus crypto/rand
// (für Stichproben-Positionen bei Verifikation und Kontrolle).
func RandIndex(n int64) int64 {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		panic("Zufallsquelle des Systems nicht verfügbar: " + err.Error())
	}
	return v.Int64()
}
