package carve

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/mem"
	"github.com/flexit01/festplatten/internal/ui"
)

const (
	chunkSize = 16 << 20
	// chunkOverlap: so viel über den Block hinaus lesen, damit keine Signatur auf der Grenze verloren geht
	chunkOverlap = 4096
	// deadChunks: so viele Blöcke (je 16 MiB) ganz ohne lesbaren Sektor in Folge gelten als
	// „Laufwerk weg“.
	deadChunks = 4
)

// ErrDeviceGone: Das Laufwerk liefert gar nichts mehr; der Stand ist gesichert.
var ErrDeviceGone = errors.New("Laufwerk antwortet nicht mehr (abgezogen?) – Stand gesichert, später mit --resume fortsetzen")

// run hält den Zustand eines Suchlaufs.
type run struct {
	src disk.Device
	o   Options
	st  *Stats

	dev *lockedDev // src für Auswertung und Vorauslesen zugleich
	ra  *readAhead
	cr  *cacheReader // Puffer über dem gerade gelesenen Block
	ar  Reader       // zum Auswerten der Funde (cr oder ungepuffert)

	base      int64 // Anfang des aktuellen Blocks
	skipUntil int64 // bis hier reicht der letzte Fund; darin wird nicht weitergesucht
	stopped   bool
	dead      int  // Blöcke in Folge, von denen kein einziger Sektor lesbar war
	errStreak bool // Blöcke mit Lesefehlern in Folge: Stand liegt vor dem ersten davon

	groups  []magicGroup
	aligned bool

	// Fundliste und Stand zum Fortsetzen (jr ist nil bei DryRun)
	manifest    [][]string
	jr          *journal
	state       carveState
	t0          time.Time
	lastState   time.Time
	prevElapsed time.Duration

	// Funde, die noch geschrieben oder geprüft werden, in der Reihenfolge auf dem Laufwerk
	pend []*saving
	room chan struct{} // ein Eintrag je MiB, siehe reserve
	sem  chan struct{} // gleichzeitige aufwendige Prüfungen

	// Zerstückelte Dateien
	geo                fsGeoms
	jpegFails          int  // erfolglose Foto-Zusammensetzungen in Folge (verkleinert das Suchfenster)
	wantMoov, wantEocd bool // Verzeichnisse nur merken, wenn das Format gesucht wird
}

// Run durchsucht src nach Dateien.
func Run(src disk.Device, o Options) (*Stats, error) {
	r, err := newRun(src, o)
	if err != nil {
		return nil, err
	}
	if r.jr != nil {
		defer r.jr.close()
	}
	err = r.scan()
	r.ra.stop()
	if ferr := r.flush(true); err == nil {
		err = ferr
	}
	if err != nil {
		return r.st, err
	}
	if err := r.assemble(); err != nil {
		return r.st, err
	}
	return r.st, r.finish()
}

func newRun(src disk.Device, o Options) (*run, error) {
	if len(o.Formats) == 0 {
		o.Formats = Formats
	}
	if o.Align == 0 {
		o.Align = int64(src.SectorSize())
	}
	if o.End <= 0 || o.End > src.Size() {
		o.End = src.Size()
	}
	r := &run{src: src, o: o, st: &Stats{PerType: map[string]int{}}, base: o.Start / 512 * 512, sem: make(chan struct{}, healthWorkers()), room: make(chan struct{}, mem.Fit(saveRoom, 8, 6<<20))}
	if !o.DryRun {
		if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
			return nil, err
		}
		if err := r.openState(); err != nil {
			return nil, err
		}
	}
	r.dev = &lockedDev{Device: src}
	r.ra = newReadAhead(r.dev, o.End, r.search)
	r.ra.skipTo(r.aheadSkip())
	r.cr = newCacheReader(r.dev)
	r.cr.ahead = r.ra.at
	r.ar = r.cr
	if noCache {
		r.ar = disk.NewAlignedReader(src)
	}
	if o.Fragments {
		r.geo = readGeometry(r.ar, src.Size())
	}
	for _, f := range o.Formats {
		r.wantMoov = r.wantMoov || f.Ext == "mp4"
		r.wantEocd = r.wantEocd || f.Ext == "zip"
	}
	// Ausgerichtete Suche (Standard: je Sektor): statt jedes Format einzeln über den
	// ganzen Block zu suchen, wird an jeder in Frage kommenden Position nur das Byte
	// an der Magic-Stelle in einer Tabelle nachgeschlagen – ein Durchlauf statt
	// einem je Format. Ohne Ausrichtung (--unaligned) bleibt die SIMD-Suche je Format.
	r.groups = buildGroups(o.Formats)
	r.aligned = o.Align >= 8 && !forceIndexScan
	r.st.Scanned = r.st.Resumed
	r.t0 = time.Now()
	r.lastState = r.t0
	return r, nil
}

// ---------- Stand sichern und fortsetzen ----------

// openState legt die Fundliste im Ausgabeordner an oder nimmt einen abgebrochenen Lauf wieder auf.
func (r *run) openState() error {
	o := &r.o
	r.state = carveState{Version: 1, Size: r.src.Size(), Head: headHash(r.src), Options: optionsKey(*o)}
	old, err := readState(o.OutDir)
	switch {
	case err == nil && o.Resume:
		return r.resume(old)
	case err == nil && !o.Restart:
		return fmt.Errorf("%w: %s (Stand %s von %s) – fortsetzen mit --resume oder neu beginnen mit --restart",
			ErrUnfinished, o.OutDir, ui.SI(old.Next-o.Start), ui.SI(old.Size))
	case o.Resume:
		if _, rerr := os.Stat(filepath.Join(o.OutDir, ReportFile)); rerr == nil && os.IsNotExist(err) {
			return ErrFinished
		}
		return fmt.Errorf("in %s liegt kein abgebrochener Lauf zum Fortsetzen", o.OutDir)
	}
	if r.jr, _, err = openJournal(o.OutDir, 0); err != nil {
		return err
	}
	r.state.Next = r.base
	return writeState(o.OutDir, &r.state) // auch ein Absturz gleich am Anfang lässt sich fortsetzen
}

// stateDue: anfangs nach 1, 2, 4 und 8 Sekunden, danach alle stateEvery.
func (r *run) stateDue() bool {
	wait := time.Since(r.t0) / 2
	if wait < time.Second {
		wait = time.Second
	}
	if wait > stateEvery {
		wait = stateEvery
	}
	return time.Since(r.lastState) >= wait
}

func (r *run) resume(old *carveState) error {
	o, st := &r.o, r.st
	if old.Size != r.state.Size || old.Head != r.state.Head {
		return fmt.Errorf("der abgebrochene Lauf in %s gehört zu einem anderen Laufwerk (Größe bzw. Anfang verschieden)", o.OutDir)
	}
	if old.Options != r.state.Options {
		return fmt.Errorf("der abgebrochene Lauf in %s lief mit anderen Einstellungen (Typen, Ausrichtung …) – bitte dieselben wählen", o.OutDir)
	}
	j, rows, err := openJournal(o.OutDir, old.JournalLen)
	if err != nil {
		return err
	}
	for _, row := range rows {
		fd, err := rowFound(row)
		if err != nil {
			j.close()
			return err
		}
		r.count(fd)
		r.manifest = append(r.manifest, row)
	}
	r.jr = j
	r.state.JournalLen = old.JournalLen
	r.state.Pending, r.state.Moovs, r.state.Eocds = old.Pending, old.Moovs, old.Eocds
	r.state.Claims, r.state.From = old.Claims, old.From
	r.base, r.skipUntil = old.Next, old.SkipUntil
	st.Rejected, st.ZeroBytes = old.Rejected, old.ZeroBytes
	r.prevElapsed = time.Duration(old.ElapsedNS)
	st.Resumed = old.Next - o.Start
	if o.Progress != nil {
		o.Progress.Resume(st.Resumed)
	}
	return nil
}

// checkpoint sichert den Stand: alles vor dem aktuellen Block ist fertig und mitgeschrieben.
func (r *run) checkpoint() error {
	if r.jr == nil {
		return nil
	}
	if err := r.flush(true); err != nil {
		return err
	}
	n, err := r.jr.sync()
	if err != nil {
		return fmt.Errorf("Fundliste im Ausgabeordner: %v", err)
	}
	r.state.Next, r.state.SkipUntil, r.state.JournalLen = r.base, r.skipUntil, n
	r.state.Rejected, r.state.ZeroBytes = r.st.Rejected, r.st.ZeroBytes
	r.state.ElapsedNS = int64(r.elapsed())
	r.lastState = time.Now()
	return writeState(r.o.OutDir, &r.state)
}

func (r *run) elapsed() time.Duration { return r.prevElapsed + time.Since(r.t0) }

// ---------- Funde übernehmen ----------

func (r *run) count(fd Found) {
	r.st.Files = append(r.st.Files, fd)
	r.st.PerType[fd.Ext]++
	r.st.Bytes += fd.Size
}

// record schreibt einen schon gezählten Fund in die Liste und meldet ihn.
func (r *run) record(fd Found) {
	row := []string{strconv.FormatInt(fd.Offset, 10), strconv.FormatInt(fd.Size, 10), fd.Ext, fd.Type, fd.Health, fd.Path, fd.SHA256, fd.Class, fd.Proof}
	r.manifest = append(r.manifest, row)
	if r.jr != nil {
		r.jr.add(row)
	}
	if r.o.OnFound != nil {
		r.o.OnFound(fd)
	}
}

func (r *run) add(fd Found) {
	r.count(fd)
	r.record(fd)
}

// flush übernimmt fertig geschriebene Funde; mit wait wartet es auf alle. Ließ sich einer nicht schreiben, ist dort Schluss.
func (r *run) flush(wait bool) error {
	for len(r.pend) > 0 {
		s := r.pend[0]
		if wait {
			<-s.done
		} else {
			select {
			case <-s.done:
			default:
				return nil
			}
		}
		if s.err != nil {
			return fmt.Errorf("Schreiben von %s: %v", s.fd.Path, s.err)
		}
		r.add(s.fd)
		r.pend = r.pend[1:]
	}
	return nil
}

// skipTo: Bis end gehört alles zu einem Fund.
func (r *run) skipTo(end int64) {
	if end > r.skipUntil {
		r.skipUntil = end
		r.ra.skipTo(r.aheadSkip())
	}
}

// aheadSkip: bis hier muss nicht vorausgelesen werden.
func (r *run) aheadSkip() int64 {
	if r.o.NoSkip {
		return 0
	}
	return r.skipUntil
}

func (r *run) stop() bool { return r.o.Stop != nil && atomic.LoadInt32(r.o.Stop) != 0 }

// fragments: zerstückelte Dateien zusammensetzen (braucht einen Ausgabeordner).
func (r *run) fragments() bool { return r.o.Fragments && !r.o.DryRun }

// ---------- Suchen ----------

func (r *run) scan() error {
	o, st := &r.o, r.st
	for ; r.base < o.End; r.base += chunkSize {
		if r.stop() {
			r.stopped = true
			return nil
		}
		if !r.errStreak && r.stateDue() {
			if err := r.checkpoint(); err != nil {
				return err
			}
		}
		_, lim := r.ra.span(r.base) // Funde ab lim gehören zum nächsten Block
		if !o.NoSkip && r.base+lim <= r.skipUntil {
			// Der ganze Block liegt in einer bereits gefundenen Datei (z. B. Video): Funde
			// darin würden ohnehin übersprungen – nicht ein zweites Mal lesen.
			st.Scanned = r.base + lim - o.Start
			if o.Progress != nil {
				o.Progress.Set(st.Scanned)
			}
			continue
		}
		res, err := r.chunk()
		if err != nil {
			return err
		}
		moovs, eocds := len(r.state.Moovs), len(r.state.Eocds)
		r.state.Moovs = appendMax(r.state.Moovs, res.moovs)
		r.state.Eocds = appendMax(r.state.Eocds, res.eocds)
		for _, c := range res.cs {
			err := r.examine(c)
			if err == errStopped {
				// Der Block wird beim Fortsetzen noch einmal gelesen, ab diesem Treffer
				r.state.From, r.stopped = c.off, true
				r.state.Moovs, r.state.Eocds = r.state.Moovs[:moovs], r.state.Eocds[:eocds]
				return nil
			}
			if err != nil {
				return err
			}
		}
		st.ZeroBytes += res.zero
		if err := r.flush(false); err != nil {
			return err
		}
		st.Scanned = r.base + lim - o.Start
		if o.Progress != nil {
			o.Progress.Set(st.Scanned)
			o.Progress.SetExtra(fmt.Sprintf(" | %d Dateien (%s)", len(st.Files), ui.SI(st.Bytes)))
		}
	}
	return nil
}

// chunk liefert das Suchergebnis des aktuellen Blocks: vorausgelesen, nach Lesefehlern einzeln, bis wieder ein Block
// ganz lesbar ist.
func (r *run) chunk() (scanned, error) {
	if !r.errStreak {
		if c := r.ra.next(r.base); c.ok {
			r.cr.setChunk(r.base, c.b)
			r.dead = 0
			return c.res, nil
		}
		r.ra.stop()
	}
	n, lim := r.ra.span(r.base)
	b := r.ra.buffer()[:n]
	r.cr.setChunk(0, nil) // nur vollständig gelesene Blöcke als Puffer verwenden
	if r.errStreak && disk.ReadFull(r.dev, b, r.base) == nil {
		r.dead, r.errStreak = 0, false
		r.cr.setChunk(r.base, b)
	} else if err := r.readSectors(b); err != nil {
		return scanned{}, err
	}
	return r.search(r.base, b, lim), nil
}

// readSectors liest den aktuellen Block Sektor für Sektor. Unlesbare werden zu Nullen; antwortet das Laufwerk gar
// nicht mehr, ist das ein Fehler.
func (r *run) readSectors(b []byte) error {
	if !r.errStreak {
		// Stand vor dem fehlerhaften Block: stirbt das Laufwerk gerade, geht es hier weiter.
		if err := r.checkpoint(); err != nil {
			return err
		}
		r.errStreak = true
	}
	good := false
	ss := r.src.SectorSize()
	for s := 0; s+ss <= len(b); s += ss {
		sector := b[s : s+ss]
		if disk.ReadFull(r.dev, sector, r.base+int64(s)) == nil {
			good = true
			continue
		}
		for i := range sector {
			sector[i] = 0
		}
	}
	if good {
		r.dead = 0
		return nil
	}
	if r.dead++; r.dead < deadChunks {
		return nil
	}
	// Laufwerk antwortet gar nicht mehr (abgezogen, abgeschaltet): nicht mit Nullen
	// „fertig“ werden. Der Stand vor dem ersten fehlerhaften Block bleibt stehen.
	if err := r.flush(true); err != nil {
		return err
	}
	r.st.Elapsed = r.elapsed()
	if r.jr == nil {
		return fmt.Errorf("Laufwerk antwortet nicht mehr (abgezogen?) – ab %s ist nichts mehr lesbar", ui.SI(r.base))
	}
	return fmt.Errorf("%w (fortsetzbar ab %s)", ErrDeviceGone, ui.SI(r.state.Next-r.o.Start))
}

// search durchsucht einen Block. Läuft auf mehreren Kernen zugleich und liest nur, was sich im Lauf nicht ändert.
func (r *run) search(base int64, b []byte, lim int64) (res scanned) {
	if r.fragments() {
		// Inhaltsverzeichnisse (MP4) und Verzeichnis-Enden (ZIP) liegen bei zerstückelten Dateien oft weit vom Anfang
		// entfernt. Über lim hinaus suchen, damit eine Kennung auf der Blockgrenze nicht verloren geht.
		d := b[:min64(lim+8, int64(len(b)))]
		if r.wantMoov {
			res.moovs = findDirs(d, base, lim, "moov", 4, isMoovAt) // davor steht die Länge
		}
		if r.wantEocd {
			res.eocds = findDirs(d, base, lim, "PK\x05\x06", 0, nil)
		}
	}
	res.cs = r.candidates(base, b, lim)
	res.zero = zeroBytes(b[:lim])
	return res
}

const maxDirs = 1 << 16

func findDirs(b []byte, base, lim int64, sig string, before int, ok func([]byte) bool) (list []int64) {
	for i := 0; len(list) < maxDirs; {
		k := bytes.Index(b[i:], []byte(sig))
		if k < 0 || int64(i+k-before) >= lim {
			break
		}
		if p := i + k - before; p >= 0 && (ok == nil || ok(b[p:])) {
			list = append(list, base+int64(p))
		}
		i += k + 1
	}
	return list
}

func appendMax(list, more []int64) []int64 {
	if n := maxDirs - len(list); len(more) > n {
		more = more[:n]
	}
	return append(list, more...)
}

// candidates liefert alle Signaturtreffer im Block, nach Position geordnet.
func (r *run) candidates(base int64, b []byte, lim int64) []cand {
	var cs []cand
	if r.aligned {
		cs = r.scanAligned(base, b, lim)
	} else {
		for fi := range r.o.Formats {
			cs = r.scanFormat(cs, fi, base, b, lim)
		}
	}
	sort.Slice(cs, func(a, c int) bool {
		if cs[a].off != cs[c].off {
			return cs[a].off < cs[c].off
		}
		return cs[a].idx < cs[c].idx
	})
	return cs
}

func (r *run) scanAligned(base int64, b []byte, lim int64) (cs []cand) {
	start, end, align, n := r.o.Start, r.o.End, r.o.Align, int64(len(b))
	groups, formats := r.groups, r.o.Formats
	for p := (align - base%align) % align; p < lim; p += align {
		abs := base + p
		if abs < start || abs >= end {
			continue
		}
		for gi := range groups {
			g := &groups[gi]
			q := p + int64(g.at)
			if q >= n {
				continue
			}
			for _, fi := range g.tab[b[q]] {
				f := &formats[fi]
				if e := q + int64(len(f.Magic)); e <= n && bytes.Equal(b[q:e], f.Magic) {
					cs = append(cs, cand{abs, fi, f})
				}
			}
		}
	}
	return cs
}

// scanFormat sucht die Signatur eines Formats an jeder Stelle.
func (r *run) scanFormat(cs []cand, fi int, base int64, b []byte, lim int64) []cand {
	f := &r.o.Formats[fi]
	// Anker: ab dem ersten Byte, das weder 00 noch FF ist, suchen und den
	// Anfang davor vergleichen – in Null-/FF-Bereichen sonst Treffer an jeder Stelle.
	// Ein vollständiger Treffer bei x bedeutet immer den Anker bei x+k, daher
	// ergibt das genau dieselben Fundstellen.
	k := 0
	if !noAnchor {
		k = anchorOffset(f.Magic)
	}
	sep := f.Magic[k:]
	from := k
	for {
		i := bytes.Index(b[from:], sep)
		if i < 0 {
			return cs
		}
		x := from + i - k // Beginn der vollständigen Signatur
		from += i + 1
		if k > 0 && !bytes.Equal(b[x:x+k], f.Magic[:k]) {
			continue
		}
		pos := int64(x) - int64(f.MagicAt)
		if pos >= lim {
			return cs
		}
		abs := base + pos
		if pos < 0 || abs%r.o.Align != 0 || abs < r.o.Start || abs >= r.o.End {
			continue
		}
		cs = append(cs, cand{abs, fi, f})
	}
}

// ---------- Treffer auswerten ----------

// examine prüft einen Signaturtreffer und übernimmt die Datei, wenn sie echt ist.
func (r *run) examine(c cand) error {
	o := &r.o
	if c.off < r.state.From || !o.NoSkip && c.off < r.skipUntil {
		return nil
	}
	max := min64(c.f.Max, r.src.Size()-c.off)
	if r.fragments() && deferFrag(r.ar, c.f, c.off, max) {
		// Zerstückelt (oder Inhaltsverzeichnis weiter hinten): am Ende zusammensetzen.
		r.state.Pending = append(r.state.Pending, pendingFrag{Off: c.off, Fmt: c.f.Ext, Max: max})
		return nil
	}
	l, kind, split := r.length(c, max)
	if split {
		return nil
	}
	if l <= 0 || l < o.MinSize || !validateImage(r.ar, c.off, c.f.Ext) {
		if r.splitJPEG(c, max) {
			return nil
		}
		if r.triesSplit(c) && r.stop() {
			return errStopped
		}
		r.st.Rejected++
		return nil
	}
	if (o.Bifragment || r.fragments()) && c.f.Ext == "jpg" {
		// Ohne Ende-Marke zuerst zusammensetzen; sonst bleibt das abgeschnittene Bild.
		if _, whole := jpegScan(r.ar, c.off, max); !whole {
			if r.splitJPEG(c, max) {
				return nil
			}
			if r.triesSplit(c) && r.stop() {
				return errStopped
			}
		}
	}
	ext := c.f.Ext
	if kind != "" {
		ext = kind
	}
	if ext == "riff" {
		ext = "avi"
	}
	fd := Found{Offset: c.off, Size: l, Ext: ext, Type: c.f.Name, Class: ClassOriginal}
	if o.DryRun {
		r.add(fd)
	} else if err := r.save(fd, groupOf(fd.Ext, c.f.Group)); err != nil {
		return err
	}
	r.skipTo(c.off + l)
	return nil
}

// length misst den Fund. split: Es ist ein zerstückeltes Lied; es wird am Ende zusammengesetzt.
func (r *run) length(c cand, max int64) (l int64, kind string, split bool) {
	f := c.f
	var fl *flacScan
	if f.Ext == "flac" { // Ergebnis merken: Ein zweiter Durchgang würde alles noch einmal entpacken
		x := *f
		x.Length = func(rr Reader, off, max int64) (int64, string) {
			s := scanFlac(rr, off, max)
			fl = &s
			return s.length(rr, off, max)
		}
		f = &x
	}
	l, kind = SafeLength(f, r.ar, c.off, max)
	if l <= 0 || l < r.o.MinSize || !r.fragments() {
		return l, kind, false
	}
	clean, broken := songBroken(r.ar, c.off, l, max, f.Ext, kind, fl)
	if broken {
		r.state.Pending = append(r.state.Pending, pendingFrag{Off: c.off, Fmt: f.Ext, Max: max})
		r.skipTo(clean)
	}
	return l, kind, broken
}

// errStopped: mitten in einem Fund angehalten – er ist nicht gescheitert, sondern noch offen.
var errStopped = errors.New("angehalten")

func (r *run) triesSplit(c cand) bool {
	return (r.o.Bifragment || r.fragments()) && c.f.Ext == "jpg" && c.off >= r.skipUntil
}

// splitJPEG versucht, ein zerstückelt gespeichertes JPEG zusammenzusetzen – für Treffer, die
// zusammenhängend nicht lesbar sind oder keine Ende-Marke haben.
func (r *run) splitJPEG(c cand, max int64) bool {
	o := &r.o
	if !r.triesSplit(c) {
		return false
	}
	if r.fragments() {
		win := o.FragWindow
		if win <= 0 {
			win = 32 << 20
			if r.jpegFails > 50 {
				win = 2 << 20 // viele Fehlschläge: überschriebene statt zerstückelte Fotos
			}
		}
		if m, ok := reassembleJPEG(r.ar, r.src.Size(), c.off, r.geo.opts(c.off, win), r.stop); ok && m.frags > 1 {
			r.jpegFails = 0
			fd, err := writeFragFound(r.ar, m, c.off, "jpg", "JPEG (aus Bruchstücken zusammengesetzt)", c.f.Group, o.OutDir)
			if err != nil {
				return false
			}
			_ = r.flush(true) // Reihenfolge der Fundliste; einen Schreibfehler meldet der nächste Aufruf
			r.add(fd)
			r.skipTo(c.off + m.m.ext[0].Len)
			return true
		}
		r.jpegFails++
		if !o.Bifragment {
			return false
		}
	}
	_ = r.flush(true)
	fd, ok := tryBifragment(r.ar, c.off, max, *o, r.st, r.stop) // zählt den Fund selbst
	if !ok {
		return false
	}
	r.record(fd)
	r.skipTo(c.off + fd.Size)
	return true
}

// ---------- Abschluss ----------

// assemble setzt die zurückgestellten zerstückelten Dateien zusammen.
func (r *run) assemble() error {
	if !r.fragments() || r.stopped {
		return nil
	}
	stopped, err := runPending(r.ar, r.src, r.o, r.geo, &r.state, r.st, r.add)
	if err != nil {
		return err
	}
	if r.stopped = stopped; stopped {
		return nil // Teile erst entfernen, wenn alles zusammengesetzt ist
	}
	if len(r.state.Claims) > 0 && !r.o.NoSkip {
		r.dropParts(r.state.Claims)
	}
	return nil
}

// dropParts entfernt Funde mitten in einem weiteren Bruchstück einer zusammengesetzten Datei: Das sind
// deren Teile (z. B. lokale ZIP-Köpfe) – nicht ein zweites Mal als eigene Datei liefern.
func (r *run) dropParts(claims []extent) {
	st := r.st
	inside := func(off int64) bool {
		for _, c := range claims {
			if off >= c.Disk && off < c.Disk+c.Len {
				return true
			}
		}
		return false
	}
	drop := map[int64]bool{}
	kept := st.Files[:0]
	for _, f := range st.Files {
		if f.Class != ClassOriginal || !inside(f.Offset) {
			kept = append(kept, f)
			continue
		}
		drop[f.Offset] = true
		st.PerType[f.Ext]--
		if st.PerType[f.Ext] <= 0 {
			delete(st.PerType, f.Ext)
		}
		st.Bytes -= f.Size
		if f.Path != "" {
			os.Remove(f.Path)
		}
	}
	st.Files = kept
	rows := r.manifest[:0]
	for _, row := range r.manifest {
		if off, err := strconv.ParseInt(row[0], 10, 64); err == nil && drop[off] && (len(row) < 8 || row[7] == ClassOriginal || row[7] == "") {
			continue
		}
		rows = append(rows, row)
	}
	r.manifest = rows
}

// finish sichert nach einem Abbruch den Stand, sonst ersetzt der Bericht Stand und Fundliste.
func (r *run) finish() error {
	if r.o.Progress != nil {
		r.o.Progress.Finish()
	}
	r.st.Elapsed = r.elapsed()
	if r.stopped {
		if err := r.checkpoint(); err != nil {
			return err
		}
		r.st.Unfinished = true
	}
	if r.o.DryRun {
		return nil
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"offset", "groesse", "endung", "typ", "zustand", "datei", "sha256", "klasse", "nachweis"})
	_ = w.WriteAll(r.manifest) // in den Arbeitsspeicher, kann nicht scheitern
	// Der Bericht muss sicher auf dem Laufwerk sein, bevor der Stand gelöscht wird.
	if err := atomicfile.Write(filepath.Join(r.o.OutDir, ReportFile), b.Bytes(), 0o644); err != nil {
		r.st.ReportError = err.Error()
		if !r.stopped { // Stand am Ende sichern: --resume schreibt dann nur noch den Bericht
			r.state.Pending = nil // schon zusammengesetzt
			_ = r.checkpoint()
		}
		return nil
	}
	if !r.stopped {
		r.jr.close()
		clearState(r.o.OutDir)
	}
	return nil
}
