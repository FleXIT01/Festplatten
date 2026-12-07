package carve

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // Registrierung
	_ "image/jpeg" // Registrierung
	_ "image/png"  // Registrierung
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Options steuern das Carving.
type Options struct {
	OutDir     string
	Formats    []Format
	Align      int64 // 0 = Sektor; 1 = jede Position
	Start      int64
	End        int64
	NoSkip     bool // eingebettete Dateien (z. B. Vorschaubilder) auch extrahieren
	MinSize    int64
	DryRun     bool
	Bifragment bool // zweiteilige (zerstückelte) JPEGs zusätzlich zusammenzusetzen versuchen
	// Fragments setzt zerstückelte Dateien zusammen: JPEG (beliebig viele Stücke), MP4/MOV
	// (über das Inhaltsverzeichnis), ZIP/Office (über das zentrale Verzeichnis und CRC-32).
	Fragments  bool
	FragWindow int64 // Suchfenster je Grenze (0 = 1 GiB für Videos/Archive, 32 MiB für Fotos)
	Progress   *ui.Progress
	Stop       *int32
	OnFound    func(Found)
	// Resume setzt einen abgebrochenen Lauf im selben Ausgabeordner fort. Ohne Resume wird ein
	// dort liegender abgebrochener Lauf nicht überschrieben (Fehler ErrUnfinished), außer mit Restart.
	Resume  bool
	Restart bool
}

// Found ist eine wiederhergestellte Datei.
type Found struct {
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
	Ext    string `json:"ext"`
	Type   string `json:"type"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Health string `json:"health,omitempty"` // "heil", "beschädigt", "teilweise" oder "" (nicht geprüft)
	// Class sagt, woher die Bytes stammen (ClassOriginal, ClassReconstructed, ClassHypothesis);
	// Proof nennt den Nachweis bzw. was unsicher ist.
	Class string `json:"klasse"`
	Proof string `json:"nachweis,omitempty"`
}

// Klassen geretteter Dateien – getrennt nach Herkunft der Bytes, damit niemand eine
// berechnete Datei für das Original hält:
//   - original: unverändert an einem Stück vom Datenträger gelesen (Position belegt). Ob die
//     Datei vollständig ist, sagt Health.
//   - rekonstruiert: zusammengesetzt oder repariert, und eine unabhängige Prüfung belegt das
//     Ergebnis (Dekoder, Prüfsumme, Inhaltsverzeichnis der Datei).
//   - hypothese: zusammengesetzt oder ergänzt, aber nicht eindeutig belegbar – plausibel,
//     nicht bewiesen. Proof nennt die unsicheren Stellen.
const (
	ClassOriginal      = "original"
	ClassReconstructed = "rekonstruiert"
	ClassHypothesis    = "hypothese"
)

// ClassLabel liefert die lesbare Bezeichnung einer Klasse.
func ClassLabel(c string) string {
	switch c {
	case ClassReconstructed:
		return "Rekonstruiert (belegt)"
	case ClassHypothesis:
		return "Hypothese (unbelegt)"
	}
	return "Originaldaten"
}

// healthProof beschreibt den Nachweis bei unverändert gelesenen Dateien.
func healthProof(h string) string {
	switch h {
	case "heil":
		return "Inhalt vollständig geprüft"
	case "teilweise":
		return "Anfang lesbar, Rest fehlt oder ist fremd"
	case "beschädigt":
		return "Inhalt fehlerhaft"
	}
	return ""
}

// Stats je Typ.
type Stats struct {
	ReportError string // Bericht (CSV) nicht vollständig geschrieben
	Files       []Found
	PerType     map[string]int
	Bytes       int64
	Scanned     int64
	ZeroBytes   int64 // davon nur Nullbytes (4-KiB-Blöcke) – bei SSDs Zeichen für TRIM
	Elapsed     time.Duration
	Rejected    int
	Resumed     int64 // fortgesetzt: so viel war schon erledigt
	Unfinished  bool  // angehalten: Stand gesichert, fortsetzbar
}

func validateImage(src Reader, off int64, ext string) bool {
	switch ext {
	case "jpg", "png", "gif":
		b := rd(src, off, 256<<10)
		_, _, err := image.DecodeConfig(bytes.NewReader(b))
		return err == nil
	}
	return true
}

// forceIndexScan schaltet für Tests auf die alte Suche je Format (Vergleich).
var forceIndexScan bool

// noCache schaltet für Tests den Lesepuffer ab (Vergleich).
var noCache bool

// pendingFound ist ein Fund, dessen Zustandsprüfung noch läuft.
type pendingFound struct {
	fd   Found
	done chan struct{}
}

// healthWorkers begrenzt die gleichzeitigen Zustandsprüfungen (Speicher: ein
// dekodiertes Foto belegt einige 10 MB).
func healthWorkers() int {
	n := runtime.NumCPU()
	lim := 4
	if strconv.IntSize == 32 {
		lim = 2
	}
	if n > lim {
		n = lim
	}
	if n < 1 {
		n = 1
	}
	return n
}

// noAnchor schaltet für Tests die Anker-Optimierung ab (Vergleich).
var noAnchor bool

// anchorOffset liefert die erste Stelle der Signatur, deren Byte weder 00 noch FF
// ist (0, wenn es keine gibt).
func anchorOffset(m []byte) int {
	for i, c := range m {
		if c != 0x00 && c != 0xFF {
			return i
		}
	}
	return 0
}

type cand struct {
	off int64
	idx int // Formatnummer: bei gleicher Position entscheidet die Reihenfolge in Formats
	f   *Format
}

// magicGroup fasst alle Formate mit derselben Magic-Position zusammen; tab
// liefert zum ersten Magic-Byte die Nummern der passenden Formate.
type magicGroup struct {
	at  int
	tab [256][]int
}

func buildGroups(fs []Format) []magicGroup {
	var gs []magicGroup
	for fi := range fs {
		f := &fs[fi]
		if len(f.Magic) == 0 {
			continue
		}
		gi := -1
		for i := range gs {
			if gs[i].at == f.MagicAt {
				gi = i
			}
		}
		if gi < 0 {
			gs = append(gs, magicGroup{at: f.MagicAt})
			gi = len(gs) - 1
		}
		gs[gi].tab[f.Magic[0]] = append(gs[gi].tab[f.Magic[0]], fi)
	}
	return gs
}

// Run durchsucht src nach Dateien.
func Run(src disk.Device, o Options) (*Stats, error) {
	if len(o.Formats) == 0 {
		o.Formats = Formats
	}
	if o.Align == 0 {
		o.Align = int64(src.SectorSize())
	}
	if o.End <= 0 || o.End > src.Size() {
		o.End = src.Size()
	}
	if !o.DryRun {
		if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
			return nil, err
		}
	}
	st := &Stats{PerType: map[string]int{}}
	var manifest [][]string
	// Fortsetzen: Stand und laufend mitgeschriebene Funde im Ausgabeordner
	var jr *journal
	var state carveState
	startBase := o.Start / 512 * 512
	var skipUntil int64
	var prevElapsed time.Duration
	if !o.DryRun {
		state = carveState{Version: 1, Size: src.Size(), Head: headHash(src), Options: optionsKey(o)}
		old, err := readState(o.OutDir)
		switch {
		case err == nil && o.Resume:
			if old.Size != state.Size || old.Head != state.Head {
				return nil, fmt.Errorf("der abgebrochene Lauf in %s gehört zu einem anderen Laufwerk (Größe bzw. Anfang verschieden)", o.OutDir)
			}
			if old.Options != state.Options {
				return nil, fmt.Errorf("der abgebrochene Lauf in %s lief mit anderen Einstellungen (Typen, Ausrichtung …) – bitte dieselben wählen", o.OutDir)
			}
			j, rows, err := openJournal(o.OutDir, old.JournalLen)
			if err != nil {
				return nil, err
			}
			jr = j
			for _, r := range rows {
				fd, err := rowFound(r)
				if err != nil {
					jr.close()
					return nil, err
				}
				st.Files = append(st.Files, fd)
				st.PerType[fd.Ext]++
				st.Bytes += fd.Size
				manifest = append(manifest, r)
			}
			state.JournalLen = old.JournalLen
			state.Pending, state.Moovs, state.Eocds = old.Pending, old.Moovs, old.Eocds
			startBase, skipUntil = old.Next, old.SkipUntil
			st.Rejected, st.ZeroBytes = old.Rejected, old.ZeroBytes
			prevElapsed = time.Duration(old.ElapsedNS)
			st.Resumed = old.Next - o.Start
			if o.Progress != nil {
				o.Progress.Resume(st.Resumed)
			}
		case err == nil && !o.Restart:
			return nil, fmt.Errorf("%w: %s (Stand %s von %s) – fortsetzen mit --resume oder neu beginnen mit --restart",
				ErrUnfinished, o.OutDir, ui.SI(old.Next-o.Start), ui.SI(old.Size))
		case o.Resume:
			return nil, fmt.Errorf("in %s liegt kein abgebrochener Lauf zum Fortsetzen", o.OutDir)
		}
		if jr == nil {
			j, _, err := openJournal(o.OutDir, 0)
			if err != nil {
				return nil, err
			}
			jr = j
		}
		defer jr.close()
	}
	record := func(fd Found) {
		row := []string{strconv.FormatInt(fd.Offset, 10), strconv.FormatInt(fd.Size, 10), fd.Ext, fd.Type, fd.Health, fd.Path, fd.SHA256, fd.Class, fd.Proof}
		manifest = append(manifest, row)
		if jr != nil {
			jr.add(row)
		}
	}
	cr := newCacheReader(src)
	var ar Reader = cr
	if noCache {
		ar = disk.NewAlignedReader(src)
	}
	var geo fsGeoms
	if o.Fragments {
		geo = readGeometry(ar, src.Size())
	}
	jpegFails := 0
	wantMoov, wantEocd := false, false // Verzeichnisse nur merken, wenn das Format gesucht wird
	for _, f := range o.Formats {
		wantMoov = wantMoov || f.Ext == "mp4"
		wantEocd = wantEocd || f.Ext == "zip"
	} // erfolglose Foto-Zusammensetzungen in Folge (verkleinert das Suchfenster)
	// Zustandsprüfung (z. B. Bild vollständig dekodieren) läuft parallel; die Funde
	// werden trotzdem in derselben Reihenfolge übernommen wie früher.
	var pend []*pendingFound
	sem := make(chan struct{}, healthWorkers())
	add := func(fd Found) {
		st.Files = append(st.Files, fd)
		st.PerType[fd.Ext]++
		st.Bytes += fd.Size
		record(fd)
		if o.OnFound != nil {
			o.OnFound(fd)
		}
	}
	flush := func(wait bool) {
		for len(pend) > 0 {
			if wait {
				<-pend[0].done
			} else {
				select {
				case <-pend[0].done:
				default:
					return
				}
			}
			add(pend[0].fd)
			pend = pend[1:]
		}
	}
	defer flush(true)
	t0 := time.Now()
	const chunk = 16 << 20
	maxMagic := 0
	for _, f := range o.Formats {
		if l := len(f.Magic) + f.MagicAt; l > maxMagic {
			maxMagic = l
		}
	}
	buf := disk.AlignedBuf(chunk + 4096)
	// Ausgerichtete Suche (Standard: je Sektor): statt jedes Format einzeln über den
	// ganzen Block zu suchen, wird an jeder in Frage kommenden Position nur das Byte
	// an der Magic-Stelle in einer Tabelle nachgeschlagen – ein Durchlauf statt
	// einem je Format. Ohne Ausrichtung (--unaligned) bleibt die SIMD-Suche je Format.
	groups := buildGroups(o.Formats)
	aligned := o.Align >= 8 && !forceIndexScan
	// checkpoint sichert den Stand: alles vor next ist fertig und mitgeschrieben.
	lastState := time.Now()
	checkpoint := func(next int64) error {
		if jr == nil {
			return nil
		}
		flush(true)
		n, err := jr.sync()
		if err != nil {
			return fmt.Errorf("Fundliste im Ausgabeordner: %v", err)
		}
		state.Next, state.SkipUntil, state.JournalLen = next, skipUntil, n
		state.Rejected, state.ZeroBytes = st.Rejected, st.ZeroBytes
		state.ElapsedNS = int64(prevElapsed + time.Since(t0))
		lastState = time.Now()
		return writeState(o.OutDir, &state)
	}
	if st.Resumed > 0 {
		st.Scanned = st.Resumed
	}
	stopped := false
	dead := 0          // Blöcke in Folge, von denen kein einziger Sektor lesbar war
	errStreak := false // Blöcke mit Lesefehlern in Folge: Stand liegt vor dem ersten davon
	base := startBase
	for ; base < o.End; base += chunk {
		if o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 {
			stopped = true
			break
		}
		if !errStreak && time.Since(lastState) >= stateEvery {
			if err := checkpoint(base); err != nil {
				return st, err
			}
		}
		n := int64(chunk + 4096)
		if base+n > src.Size() {
			n = src.Size() - base
		}
		if !o.NoSkip && base+min64(chunk, n) <= skipUntil {
			// Der ganze Block liegt in einer bereits gefundenen Datei (z. B. Video): Funde
			// darin würden ohnehin übersprungen – nicht ein zweites Mal lesen.
			st.Scanned = base + min64(chunk, n) - o.Start
			if o.Progress != nil {
				o.Progress.Set(st.Scanned)
			}
			continue
		}
		b := buf[:n]
		cr.setChunk(base, b)
		if err := disk.ReadFull(src, b, base); err != nil {
			if !errStreak {
				// Stand vor dem fehlerhaften Block: stirbt das Laufwerk gerade, geht es hier weiter.
				if err := checkpoint(base); err != nil {
					return st, err
				}
				errStreak = true
			}
			cr.setChunk(0, nil) // nur vollständig gelesene Blöcke als Puffer verwenden
			ss := int64(src.SectorSize())
			good := false
			for s := int64(0); s+ss <= n; s += ss {
				if disk.ReadFull(src, b[s:s+ss], base+s) != nil {
					for i := s; i < s+ss; i++ {
						b[i] = 0
					}
				} else {
					good = true
				}
			}
			if !good {
				dead++
				if dead >= deadChunks {
					// Laufwerk antwortet gar nicht mehr (abgezogen, abgeschaltet): nicht mit Nullen
					// „fertig“ werden. Der Stand vor dem ersten fehlerhaften Block bleibt stehen.
					flush(true)
					st.Elapsed = prevElapsed + time.Since(t0)
					if jr == nil {
						return st, fmt.Errorf("Laufwerk antwortet nicht mehr (abgezogen?) – ab %s ist nichts mehr lesbar", ui.SI(base))
					}
					return st, fmt.Errorf("%w (fortsetzbar ab %s)", ErrDeviceGone, ui.SI(state.Next-o.Start))
				}
			} else {
				dead = 0
			}
		} else {
			dead, errStreak = 0, false
		}
		lim := int64(chunk)
		if lim > n {
			lim = n
		}
		st.ZeroBytes += zeroBytes(b[:lim])
		if o.Fragments && !o.DryRun {
			// Inhaltsverzeichnisse (MP4) und Verzeichnis-Enden (ZIP) merken: Sie liegen bei
			// zerstückelten Dateien oft weit vom Anfang entfernt.
			// über lim hinaus lesen, damit eine Kennung auf der Blockgrenze nicht verloren geht
			ov := lim + 8
			if ov > n {
				ov = n
			}
			for i := 0; wantMoov && len(state.Moovs) < 1<<16; {
				k := bytes.Index(b[i:ov], []byte("moov"))
				if k < 0 || int64(i+k-4) >= lim {
					break
				}
				if p := i + k - 4; p >= 0 && isMoovAt(b[p:]) {
					state.Moovs = append(state.Moovs, base+int64(p))
				}
				i += k + 1
			}
			for i := 0; wantEocd && len(state.Eocds) < 1<<16; {
				k := bytes.Index(b[i:ov], []byte("PK\x05\x06"))
				if k < 0 || int64(i+k) >= lim {
					break
				}
				state.Eocds = append(state.Eocds, base+int64(i+k))
				i += k + 1
			}
		}
		var cs []cand
		if aligned {
			p0 := (o.Align - base%o.Align) % o.Align
			for p := p0; p < lim; p += o.Align {
				abs := base + p
				if abs < o.Start || abs >= o.End {
					continue
				}
				for gi := range groups {
					g := &groups[gi]
					q := p + int64(g.at)
					if q >= n {
						continue
					}
					for _, fi := range g.tab[b[q]] {
						f := &o.Formats[fi]
						if e := q + int64(len(f.Magic)); e <= n && bytes.Equal(b[q:e], f.Magic) {
							cs = append(cs, cand{abs, fi, f})
						}
					}
				}
			}
		}
		for fi := range o.Formats {
			if aligned {
				break
			}
			f := &o.Formats[fi]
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
					break
				}
				x := from + i - k // Beginn der vollständigen Signatur
				from += i + 1
				if k > 0 && !bytes.Equal(b[x:x+k], f.Magic[:k]) {
					continue
				}
				pos := int64(x) - int64(f.MagicAt)
				if pos < 0 || pos >= lim {
					if pos >= lim {
						break
					}
					continue
				}
				abs := base + pos
				if abs%o.Align != 0 || abs < o.Start || abs >= o.End {
					continue
				}
				cs = append(cs, cand{abs, fi, f})
			}
		}
		sort.Slice(cs, func(a, c int) bool {
			if cs[a].off != cs[c].off {
				return cs[a].off < cs[c].off
			}
			return cs[a].idx < cs[c].idx
		})
		for _, c := range cs {
			if !o.NoSkip && c.off < skipUntil {
				continue
			}
			max := c.f.Max
			if c.off+max > src.Size() {
				max = src.Size() - c.off
			}
			if o.Fragments && !o.DryRun && deferFrag(ar, c.f, c.off, max) {
				// Zerstückelt (oder Inhaltsverzeichnis weiter hinten): am Ende zusammensetzen.
				state.Pending = append(state.Pending, pendingFrag{Off: c.off, Fmt: c.f.Ext, Max: max})
				continue
			}
			l, kind := SafeLength(c.f, ar, c.off, max)
			// Evtl. ein zerstückelt gespeichertes JPEG: zusammenhängend nicht lesbar oder ohne Ende-Marke.
			bifrag := func() bool {
				if !(o.Bifragment || o.Fragments) || c.f.Ext != "jpg" || c.off < skipUntil {
					return false
				}
				stop := func() bool { return o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 }
				if o.Fragments && !o.DryRun {
					win := o.FragWindow
					if win <= 0 {
						win = 32 << 20
						if jpegFails > 50 {
							win = 2 << 20 // viele Fehlschläge: überschriebene statt zerstückelte Fotos
						}
					}
					if r, ok := reassembleJPEG(ar, src.Size(), c.off, geo.opts(c.off, win), stop); ok && r.frags > 1 {
						jpegFails = 0
						fd, err := writeFragFound(ar, r, c.off, "jpg", "JPEG (aus Bruchstücken zusammengesetzt)", c.f.Group, o.OutDir)
						if err != nil {
							return false
						}
						st.Files = append(st.Files, fd)
						st.PerType["jpg"]++
						st.Bytes += fd.Size
						record(fd)
						if o.OnFound != nil {
							o.OnFound(fd)
						}
						if e := c.off + r.m.ext[0].Len; e > skipUntil {
							skipUntil = e
						}
						return true
					}
					jpegFails++
					if !o.Bifragment {
						return false
					}
				}
				fd, ok := tryBifragment(ar, c.off, max, o, st, stop)
				if !ok {
					return false
				}
				record(fd)
				if o.OnFound != nil {
					o.OnFound(fd)
				}
				if c.off+fd.Size > skipUntil {
					skipUntil = c.off + fd.Size
				}
				return true
			}
			if l <= 0 || l < o.MinSize || !validateImage(ar, c.off, c.f.Ext) {
				if !bifrag() {
					st.Rejected++
				}
				continue
			}
			if (o.Bifragment || o.Fragments) && c.f.Ext == "jpg" {
				// Ohne Ende-Marke zuerst zusammensetzen; sonst bleibt das abgeschnittene Bild.
				if _, whole := jpegScan(ar, c.off, max); !whole && bifrag() {
					continue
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
			if !o.DryRun {
				dir := filepath.Join(o.OutDir, c.f.Group, ext)
				_ = os.MkdirAll(dir, 0o755)
				fd.Path = filepath.Join(dir, fmt.Sprintf("f%012d.%s", c.off/512, ext))
				h, err := extract(ar, c.off, l, fd.Path)
				if err != nil {
					return st, fmt.Errorf("Schreiben von %s: %v", fd.Path, err)
				}
				fd.SHA256 = h
				pf := &pendingFound{fd: fd, done: make(chan struct{})}
				pend = append(pend, pf)
				sem <- struct{}{}
				go func() {
					pf.fd.Health = checkHealth(pf.fd.Path, pf.fd.Ext)
					pf.fd.Proof = healthProof(pf.fd.Health)
					<-sem
					close(pf.done)
				}()
				flush(false)
			} else {
				add(fd)
			}
			if c.off+l > skipUntil {
				skipUntil = c.off + l
			}
		}
		flush(false)
		st.Scanned = base + lim - o.Start
		if o.Progress != nil {
			o.Progress.Set(st.Scanned)
			o.Progress.SetExtra(fmt.Sprintf(" | %d Dateien (%s)", len(st.Files), ui.SI(st.Bytes)))
		}
	}
	flush(true)
	if o.Fragments && !o.DryRun && !stopped && len(state.Pending) > 0 {
		claims, err := runPending(ar, src, o, geo, &state, st, add)
		if err != nil {
			return st, err
		}
		if len(claims) > 0 && !o.NoSkip {
			// Funde mitten in einem weiteren Bruchstück einer zusammengesetzten Datei sind deren
			// Teile (z. B. lokale ZIP-Köpfe) – nicht ein zweites Mal als eigene Datei liefern.
			in := func(f Found) bool {
				if f.Class != ClassOriginal {
					return false
				}
				for _, c := range claims {
					if f.Offset >= c.Disk && f.Offset < c.Disk+c.Len {
						return true
					}
				}
				return false
			}
			drop := map[int64]bool{}
			kept := st.Files[:0]
			for _, f := range st.Files {
				if in(f) {
					drop[f.Offset] = true
					st.PerType[f.Ext]--
					if st.PerType[f.Ext] <= 0 {
						delete(st.PerType, f.Ext)
					}
					st.Bytes -= f.Size
					if f.Path != "" {
						os.Remove(f.Path)
					}
					continue
				}
				kept = append(kept, f)
			}
			st.Files = kept
			rows := manifest[:0]
			for _, r := range manifest {
				if off, err := strconv.ParseInt(r[0], 10, 64); err == nil && drop[off] && (len(r) < 8 || r[7] == ClassOriginal || r[7] == "") {
					continue
				}
				rows = append(rows, r)
			}
			manifest = rows
		}
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	st.Elapsed = prevElapsed + time.Since(t0)
	if stopped {
		if err := checkpoint(base); err != nil {
			return st, err
		}
		st.Unfinished = true
	}
	if !o.DryRun {
		f, err := os.Create(filepath.Join(o.OutDir, "fpt-carve-bericht.csv"))
		if err == nil {
			w := csv.NewWriter(f)
			_ = w.Write([]string{"offset", "groesse", "endung", "typ", "zustand", "datei", "sha256", "klasse", "nachweis"})
			_ = w.WriteAll(manifest) // WriteAll meldet Fehler auch über w.Error()
			w.Flush()
			if err := w.Error(); err != nil {
				st.ReportError = err.Error()
			} else if err := f.Close(); err != nil {
				st.ReportError = err.Error()
			}
			f.Close()
		}
		if !stopped && st.ReportError == "" {
			jr.close()
			clearState(o.OutDir) // vollständig: Bericht ersetzt Stand und Fundliste
		}
	}
	return st, nil
}

// deadChunks: so viele Blöcke (je 16 MiB) ganz ohne lesbaren Sektor in Folge gelten als
// „Laufwerk weg“.
const deadChunks = 4

// ErrDeviceGone: Das Laufwerk liefert gar nichts mehr; der Stand ist gesichert.
var ErrDeviceGone = errors.New("Laufwerk antwortet nicht mehr (abgezogen?) – Stand gesichert, später mit --resume fortsetzen")

func extract(src Reader, off, l int64, path string) (string, error) {
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	const bs = 4 << 20
	buf := make([]byte, bs)
	for p := int64(0); p < l; p += bs {
		n := int64(bs)
		if l-p < n {
			n = l - p
		}
		k, _ := src.ReadAt(buf[:n], off+p)
		for i := k; i < int(n); i++ {
			buf[i] = 0
		}
		h.Write(buf[:n])
		if _, err := f.Write(buf[:n]); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FormatList liefert eine lesbare Liste der Formate.
func FormatList() []string {
	var out []string
	for _, f := range Formats {
		out = append(out, fmt.Sprintf("%-6s %-10s %s", f.Ext, f.Group, f.Name))
	}
	return out
}

var _ = strings.TrimSpace

// checkHealth prüft eine extrahierte Datei auf Unversehrtheit und liefert
// "heil", "beschädigt" oder "teilweise". Nur für Formate mit billiger Prüfung.
func checkHealth(path, ext string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, _ := f.Stat()
	size := int64(0)
	if st != nil {
		size = st.Size()
	}
	switch ext {
	case "jpg", "png", "gif", "bmp":
		if _, _, err := image.Decode(f); err == nil {
			return "heil"
		}
		f.Seek(0, 0)
		if _, _, err := image.DecodeConfig(f); err == nil {
			return "teilweise" // Kopf lesbar, Bilddaten unvollständig
		}
		return "beschädigt"
	case "zip", "docx", "xlsx", "pptx", "odt", "ods", "jar", "apk", "epub":
		zr, err := zip.NewReader(f, size)
		if err != nil {
			return "beschädigt"
		}
		bad := 0
		for _, zf := range zr.File {
			rc, err := zf.Open()
			if err != nil {
				bad++
				continue
			}
			if _, err := io.Copy(io.Discard, rc); err != nil {
				bad++
			}
			rc.Close()
		}
		if bad == 0 {
			return "heil"
		}
		if bad < len(zr.File) {
			return "teilweise"
		}
		return "beschädigt"
	case "gz":
		zr, err := gzip.NewReader(f)
		if err != nil {
			return "beschädigt"
		}
		defer zr.Close()
		if _, err := io.Copy(io.Discard, zr); err != nil {
			return "teilweise"
		}
		return "heil"
	case "bz2":
		if _, err := io.Copy(io.Discard, bzip2.NewReader(f)); err != nil {
			return "teilweise"
		}
		return "heil"
	case "pdf":
		b := make([]byte, size)
		n, _ := io.ReadFull(f, b)
		if bytes.Contains(b[:n], []byte("%%EOF")) {
			return "heil"
		}
		return "teilweise" // kein %%EOF am Ende: abgeschnitten
	case "sqlite":
		h := make([]byte, 100)
		if _, err := io.ReadFull(f, h); err != nil || string(h[:16]) != "SQLite format 3\x00" {
			return "beschädigt"
		}
		ps := int64(binary.BigEndian.Uint16(h[16:]))
		if ps == 1 {
			ps = 65536
		}
		if ps >= 512 && size >= int64(binary.BigEndian.Uint32(h[28:]))*ps {
			return "heil"
		}
		return "teilweise"
	}
	return ""
}

var zeroBlock [4096]byte

// zeroBytes zählt die Bytes in vollständig genullten 4-KiB-Blöcken.
func zeroBytes(b []byte) int64 {
	var z int64
	for len(b) > 0 {
		n := len(zeroBlock)
		if n > len(b) {
			n = len(b)
		}
		if bytes.Equal(b[:n], zeroBlock[:n]) {
			z += int64(n)
		}
		b = b[n:]
	}
	return z
}
