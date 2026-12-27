package diag

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// FakeResult beschreibt das Ergebnis der Echtheitsprüfung.
type FakeResult struct {
	Claimed  int64   `json:"claimed_bytes"`
	Real     int64   `json:"real_bytes"`
	Fake     bool    `json:"fake"`
	BadBytes int64   `json:"bad_bytes"`
	WriteMBs float64 `json:"write_mb_s,omitempty"`
	ReadMBs  float64 `json:"read_mb_s,omitempty"`
	Detail   string  `json:"detail"`
	FirstBad int64   `json:"first_bad_offset"`
	Lost     int     `json:"lost_blocks,omitempty"` // schnelle Probe: Prüfblöcke, die sich nicht wiederherstellen ließen
	// Defect: Prüfstellen lassen sich nicht lesen oder beschreiben, dahinter geht es aber weiter – kein Hinweis auf
	// gefälschte Kapazität, trotzdem kaputt.
	Defect bool `json:"defect,omitempty"`
	// Silent: Das Laufwerk antwortet nach einem Zugriff gar nicht mehr. Wie groß es wirklich ist, bleibt offen.
	Silent bool `json:"unresponsive,omitempty"`
	// Unsure (volle Prüfung): Alles stimmt, kam aber vielleicht nur aus dem Arbeitsspeicher.
	Unsure bool `json:"unproven,omitempty"`
}

// blockPattern füllt b mit einem eindeutigen, aus dem Offset abgeleiteten
// Muster (AES-CTR, schnell genug für volle Laufwerksgeschwindigkeit).
func blockPattern(b []byte, off int64, nonce uint64) {
	var key [16]byte
	binary.LittleEndian.PutUint64(key[:], nonce)
	binary.LittleEndian.PutUint64(key[8:], ^nonce)
	blk, _ := aes.NewCipher(key[:])
	iv := make([]byte, 16)
	binary.BigEndian.PutUint64(iv[8:], uint64(off/16))
	for i := range b {
		b[i] = 0
	}
	cipher.NewCTR(blk, iv).XORKeyStream(b, b)
	binary.LittleEndian.PutUint64(b, uint64(off))
}

const probeBlock = 64 << 10

// probePoints: exponentiell und gleichmäßig verteilte Prüfpunkte samt Anfang und letztem Block, aufsteigend.
func probePoints(size int64) []int64 {
	pts := map[int64]bool{0: true}
	for p := int64(1 << 20); p < size; p *= 2 {
		pts[p/probeBlock*probeBlock] = true
		if q := p + p/2; q < size {
			pts[q/probeBlock*probeBlock] = true
		}
	}
	for i := int64(1); i < 64; i++ {
		pts[size*i/64/probeBlock*probeBlock] = true
	}
	pts[(size-probeBlock)/probeBlock*probeBlock] = true
	var offs []int64
	for p := range pts {
		if p >= 0 && p+probeBlock <= size {
			offs = append(offs, p)
		}
	}
	sort.Slice(offs, func(a, b int) bool { return offs[a] < offs[b] })
	return offs
}

// ProbeRaw prüft ein Rohgerät schnell auf gefälschte Kapazität (wie f3probe).
// Die getesteten Blöcke werden vorher gesichert und danach wiederhergestellt.
//
// Gefälschte Sticks und Karten scheitern hinter ihrer echten Größe auf viele Arten: Sie melden Lese- oder
// Schreibfehler, verschlucken Daten, legen Adressen übereinander oder steigen ganz aus. Nichts davon bricht die
// Prüfung ab – es ist gerade das Ergebnis. Was sich nicht lesen lässt, wird nicht beschrieben.
func ProbeRaw(d disk.Device) (res *FakeResult, err error) {
	size := d.Size()
	if size < 1<<20 {
		return nil, fmt.Errorf("zu klein für die Prüfung (%s) – ist ein Medium eingelegt?", ui.SI(size))
	}
	res = &FakeResult{Claimed: size, Real: size, FirstBad: -1}
	p := &probe{d: d, offs: probePoints(size), backup: map[int64][]byte{}, bad: map[int64]bool{}, ref: -1}
	ui.Info("Sichere %d Prüfblöcke ...", len(p.offs))
	if err := p.save(); err != nil {
		return nil, err
	}
	if p.dead >= 0 {
		res.silent(p.dead)
		return res, nil
	}
	defer func() {
		if p.dead >= 0 {
			p.alive() // vielleicht ist es inzwischen wieder da
		}
		res.Lost = restoreBlocks(d, p.written, p.failed, p.backup, res)
		if err != nil && res.Lost > 0 {
			err = fmt.Errorf("%v; %d Prüfblöcke ließen sich nicht wiederherstellen", err, res.Lost)
		}
	}()
	ui.Info("Schreibe eindeutige Prüfmuster ...")
	nonce := uint64(time.Now().UnixNano())
	writeErr := p.write(nonce)
	if p.dead >= 0 {
		res.silent(p.dead)
		return res, nil
	}
	if len(p.written) == 0 {
		return res, fmt.Errorf("Schreiben nicht möglich (schreibgeschützt oder defekt?): %v", writeErr)
	}
	if err := d.Sync(); err != nil {
		return res, fmt.Errorf("Testmuster nicht vollständig geschrieben (Sync: %v)", err)
	}
	if err := disk.FlushCache(d); err != nil {
		// Ohne geleerten Cache könnte das Zurücklesen aus dem Arbeitsspeicher kommen – eine Fälschung bliebe unentdeckt.
		return res, fmt.Errorf("Cache nicht geleert (%v) – Ergebnis wäre nicht aussagekräftig", err)
	}
	ui.Info("Lese zurück und vergleiche ...")
	limit, detail := probeLimit(d, p.written, nonce)
	res.verdict(p, limit, detail)
	return res, nil
}

// probe ist eine laufende schnelle Prüfung.
type probe struct {
	d       disk.Device
	offs    []int64          // Prüfstellen, aufsteigend
	backup  map[int64][]byte // gesicherter Inhalt
	bad     map[int64]bool   // nicht lesbar oder nicht beschreibbar
	written []int64          // Muster vollständig geschrieben, aufsteigend
	failed  []int64          // Schreiben gescheitert, aufsteigend
	ref     int64            // eine Stelle, die sich lesen ließ (-1: noch keine)
	dead    int64            // ab diesem Zugriff keine Antwort mehr (-1: antwortet)
}

// reviveWait: so lange bekommt ein Laufwerk Zeit, sich nach einem Fehler wieder zu melden.
var reviveWait = time.Second

// alive fragt nach einem Fehler nach, ob das Laufwerk überhaupt noch antwortet. USB-Geräte setzen sich dabei oft
// kurz zurück, deshalb mehrere Versuche.
func (p *probe) alive() bool {
	if p.ref < 0 {
		return true
	}
	b := disk.AlignedBuf(probeBlock)
	for i := 0; ; i++ {
		if disk.ReadFull(p.d, b, p.ref) == nil {
			return true
		}
		if i == 5 {
			return false
		}
		time.Sleep(reviveWait)
	}
}

// save sichert die Prüfstellen. Nach drei Fehlern in Folge wird nur noch die letzte Stelle versucht: Ist auch die
// unlesbar, ist dahinter nichts mehr zu holen, und jeder weitere Versuch könnte Minuten dauern.
func (p *probe) save() error {
	p.dead = -1
	run := 0
	var first error
	for i, o := range p.offs {
		b := disk.AlignedBuf(probeBlock)
		err := disk.ReadFull(p.d, b, o)
		if err == nil {
			p.backup[o], run = b, 0
			if p.ref < 0 {
				p.ref = o
			}
			continue
		}
		if first == nil {
			first = fmt.Errorf("Lesen bei %d: %v", o, err)
		}
		p.bad[o] = true
		if !p.alive() {
			p.dead = o
			return nil
		}
		if run++; run == 3 {
			if p.ref < 0 {
				return first
			}
			last := p.offs[len(p.offs)-1]
			if i+1 < len(p.offs) && disk.ReadFull(p.d, disk.AlignedBuf(probeBlock), last) != nil {
				for _, rest := range p.offs[i+1:] {
					p.bad[rest] = true
				}
				if !p.alive() {
					p.dead = last
				}
				return nil
			}
		}
	}
	if p.ref < 0 {
		return first
	}
	return nil
}

// write schreibt die Muster von hinten nach vorne: Steigt ein gefälschter Stick beim Schreiben hinter seiner
// echten Größe aus, ist vorne noch nichts verändert.
func (p *probe) write(nonce uint64) (first error) {
	pat := disk.AlignedBuf(probeBlock)
	for i := len(p.offs) - 1; i >= 0; i-- {
		o := p.offs[i]
		if p.backup[o] == nil {
			continue
		}
		blockPattern(pat, o, nonce)
		if _, err := p.d.WriteAt(pat, o); err != nil {
			if first == nil {
				first = err
			}
			p.bad[o] = true
			p.failed = append([]int64{o}, p.failed...)
			if !p.alive() {
				p.dead = o
				return first
			}
			continue
		}
		p.written = append([]int64{o}, p.written...)
	}
	return first
}

// silent: Das Laufwerk ist beim Zugriff auf off verstummt.
func (r *FakeResult) silent(off int64) {
	r.Silent, r.Fake, r.Real, r.FirstBad = true, true, 0, off
	r.Detail = fmt.Sprintf("Beim Zugriff bei %s hat das Laufwerk aufgehört zu antworten. Das ist typisch für gefälschte Sticks und Karten, möglich sind auch ein Defekt oder ein Wackelkontakt. Abziehen, neu einstecken und noch einmal prüfen.", ui.SI(off))
}

// verdict fasst zusammen: limit ist die erste Stelle mit falschen Daten (< 0: keine), dazu kommen die Stellen, die
// sich nicht lesen oder beschreiben ließen.
func (r *FakeResult) verdict(p *probe, limit int64, detail string) {
	first, n, tail := int64(-1), 0, true
	for _, o := range p.offs {
		switch {
		case p.bad[o]:
			if first < 0 {
				first = o
			}
			n++
		case first >= 0:
			tail = false // dahinter geht es wieder: einzelne kaputte Stelle, keine fehlende Kapazität
		}
	}
	switch {
	case first >= 0 && tail && (limit < 0 || first < limit):
		r.judge(first, fmt.Sprintf("Ab %s lässt sich nichts lesen oder schreiben – dort ist kein Speicher", ui.SI(first)))
	case limit >= 0:
		r.judge(limit, detail)
	case first >= 0:
		r.Defect, r.FirstBad = true, first
		r.Detail = fmt.Sprintf("Unlesbare oder nicht beschreibbare Prüfstellen: %d (erste bei %s). Das Laufwerk ist defekt – Daten sichern und ersetzen.", n, ui.SI(first))
	default:
		r.judge(-1, "")
	}
}

// judge trägt das Urteil ein: Ab limit gehen Daten verloren (< 0: nirgends).
func (r *FakeResult) judge(limit int64, detail string) {
	if limit < 0 {
		r.Detail = "Alle Prüfpunkte korrekt – Kapazität echt"
		return
	}
	r.Fake, r.FirstBad, r.Real, r.Detail = true, limit, limit, detail
	if detail == "" {
		r.Detail = fmt.Sprintf("Daten ab %s gehen verloren", ui.SI(limit))
	}
}

// restoreBlocks schreibt die gesicherten Blöcke zurück, prüft sie und liefert, wie viele nicht mehr stimmen. Hinter
// der echten Kapazität einer Fälschung zählt nichts: Dort lagen nie Daten. Zuerst kommen die wirklich beschriebenen
// Stellen (written), erst danach die, an denen das Schreiben scheiterte (failed): Ein Versuch dort kann das Laufwerk
// verstummen lassen, und dann muss der Rest schon zurück und geprüft sein.
func restoreBlocks(d disk.Device, written, failed []int64, backup map[int64][]byte, res *FakeResult) (lost int) {
	got := disk.AlignedBuf(probeBlock)
	for group, offs := range [][]int64{written, failed} {
		if len(offs) == 0 {
			continue
		}
		refused := map[int64]bool{}
		for _, o := range offs {
			if _, err := d.WriteAt(backup[o], o); err != nil {
				refused[o] = true
			}
		}
		synced := d.Sync() == nil
		_ = disk.FlushCache(d)
		for _, o := range offs {
			if res.Fake && !res.Silent && o >= res.Real {
				break
			}
			err := disk.ReadFull(d, got, o)
			switch {
			case group == 1 && res.Silent && err != nil:
				// Der Zugriff, an dem das Laufwerk verstummt ist: Ob dahinter je Speicher war, weiß niemand.
			case err != nil || !bytes.Equal(got, backup[o]):
				lost++
			case group == 0 && (refused[o] || !synced): // Muster stand da, das Zurückschreiben ging nicht
				lost++
			}
		}
	}
	return lost
}

// probeLimit liest die Prüfpunkte zurück. Bei echten Medien liefert jede Adresse ihr eigenes Muster; bei Fälschungen
// zeigen mehrere auf dieselbe Speicherstelle (Wrap-around) oder die Daten sind weg. limit: erste unechte Adresse (< 0: keine).
func probeLimit(d disk.Device, offs []int64, nonce uint64) (limit int64, detail string) {
	limit = -1
	consider := func(o int64) {
		if limit < 0 || o < limit {
			limit = o
		}
	}
	inProbe := map[int64]bool{}
	for _, o := range offs {
		inProbe[o] = true
	}
	got, exp := disk.AlignedBuf(probeBlock), disk.AlignedBuf(probeBlock)
	dups := map[int64]bool{}
	first := map[int64]int64{} // Muster von Adresse … → niedrigste Adresse, die es liefert
	for _, o := range offs {
		if disk.ReadFull(d, got, o) != nil {
			consider(o)
			continue
		}
		src := int64(binary.LittleEndian.Uint64(got))
		if !inProbe[src] {
			consider(o)
			continue
		}
		if blockPattern(exp, src, nonce); !bytes.Equal(got, exp) {
			consider(o)
			continue
		}
		if f, dup := first[src]; dup { // die niedrigste gilt als echt, alle weiteren sind Phantome
			dups[src] = true
			consider(o)
			if detail == "" {
				detail = fmt.Sprintf("Adressen %s und %s landen auf derselben Speicherstelle (Wrap-around)", ui.SI(f), ui.SI(o))
			}
			continue
		}
		first[src] = o
	}
	for src, o := range first {
		if o != src && !dups[src] {
			consider(o)
		}
	}
	return limit, detail
}

const fillFile = 1 << 30 // FAT32 kann höchstens 4 GiB je Datei

// fillTest füllt ein Verzeichnis mit Prüfdateien und liest sie zurück.
type fillTest struct {
	dir   string
	max   int64 // höchstens so viel schreiben (0: bis das Dateisystem voll ist)
	stop  *int32
	nonce uint64
	sizes []int64 // je Prüfdatei
	total int64
	ioErr error // Schreibfehler, der nicht „voll“ heißt
	raw   bool  // alles kam wirklich vom Laufwerk, nicht aus dem Arbeitsspeicher
}

var errStopped = errors.New("abgebrochen")

func (t *fillTest) stopped() bool { return t.stop != nil && atomic.LoadInt32(t.stop) != 0 }

func (t *fillTest) name(i int) string { return filepath.Join(t.dir, fmt.Sprintf("%04d.fpt", i+1)) }

// FillVerify prüft ein eingehängtes Dateisystem vollständig (wie H2testw):
// füllt den freien Platz mit Prüfdateien und liest alles zurück.
func FillVerify(dir string, keep bool, stop *int32) (*FakeResult, error) {
	t := &fillTest{dir: filepath.Join(dir, fmt.Sprintf("fpt-echtheitstest-%d", time.Now().Unix())), stop: stop}
	return t.run(keep)
}

func (t *fillTest) run(keep bool) (*FakeResult, error) {
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return nil, err
	}
	if !keep {
		defer func() {
			if err := os.RemoveAll(t.dir); err != nil {
				ui.Warn("Prüfdateien in %s ließen sich nicht löschen: %v", t.dir, err)
			}
		}()
	}
	t.nonce = uint64(time.Now().UnixNano())
	res := &FakeResult{FirstBad: -1}
	t0 := time.Now()
	if err := t.write(); err != nil {
		return nil, err
	}
	res.Claimed = t.total
	if el := time.Since(t0).Seconds(); el > 0 {
		res.WriteMBs = float64(t.total) / el / 1e6
	}
	t0 = time.Now()
	good, firstBad, err := t.verify()
	if err != nil {
		return nil, err
	}
	if el := time.Since(t0).Seconds(); el > 0 {
		res.ReadMBs = float64(t.total) / el / 1e6
	}
	res.Real, res.BadBytes, res.FirstBad = good, t.total-good, firstBad
	res.Fake = res.BadBytes > 0 || t.ioErr != nil
	switch {
	case good == 0 && t.ioErr != nil: // nichts kommt zurück, nicht einmal der Anfang: Das Laufwerk ist weg
		res.Silent, res.Real = true, 0
		res.Detail = fmt.Sprintf("Nach %s hat das Laufwerk aufgehört zu antworten. Das ist typisch für gefälschte Sticks und Karten, möglich sind auch ein Defekt oder ein Wackelkontakt. Abziehen, neu einstecken und noch einmal prüfen.", ui.SI(t.total))
	case res.BadBytes > 0:
		res.Detail = fmt.Sprintf("%s von %s fehlerhaft – Medium defekt oder gefälscht (echte Kapazität ca. %s)", ui.SI(res.BadBytes), ui.SI(t.total), ui.SI(good))
	case t.ioErr != nil:
		res.Detail = fmt.Sprintf("Schreibfehler nach %s: %v", ui.SI(t.total), t.ioErr)
	case !t.raw:
		res.Unsure = true
		res.Detail = fmt.Sprintf("%s geschrieben und gelesen – aber vielleicht nur aus dem Arbeitsspeicher. Mit Administratorrechten wiederholen.", ui.SI(t.total))
	default:
		res.Detail = fmt.Sprintf("%s geschrieben und fehlerfrei gelesen", ui.SI(t.total))
	}
	return res, nil
}

// write legt Prüfdateien an, bis nichts mehr geht.
func (t *fillTest) write() error {
	prog := ui.NewProgress("Schreiben", 0)
	defer prog.Finish()
	for i := 0; ; i++ {
		n, err := t.writeFile(i, prog)
		if n > 0 {
			t.sizes = append(t.sizes, n)
		}
		switch {
		case err == errStopped:
			return err
		case err != nil && t.total == 0:
			return fmt.Errorf("Prüfdatei schreiben: %v", err)
		case err != nil && !disk.IsFull(err):
			t.ioErr = err
		}
		if err != nil || t.max > 0 && t.total >= t.max {
			return nil
		}
	}
}

func (t *fillTest) writeFile(i int, prog *ui.Progress) (n int64, err error) {
	f, err := os.Create(t.name(i))
	if err != nil {
		return 0, err
	}
	defer func() {
		if e := f.Sync(); err == nil {
			err = e
		}
		if e := f.Close(); err == nil {
			err = e
		}
	}()
	buf := make([]byte, fillBlock)
	for n < fillFile && (t.max == 0 || t.total < t.max) {
		if t.stopped() {
			return n, errStopped
		}
		blockPattern(buf, t.total, t.nonce)
		k, err := f.Write(buf)
		n += int64(k)
		t.total += int64(k)
		prog.Set(t.total)
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

const fillBlock = 1 << 20

// dropBacking: in Tests ersetzbar.
var dropBacking = func(dir string) bool {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return disk.DropBackingCache(dir)
}

// verify liest alles zurück. Fehlende und unlesbare Teile zählen als verloren.
func (t *fillTest) verify() (good, firstBad int64, err error) {
	prog := ui.NewProgress("Prüfen", t.total)
	defer prog.Finish()
	buf, exp := disk.AlignedBuf(fillBlock), make([]byte, fillBlock)
	firstBad, t.raw = -1, dropBacking(t.dir)
	pos := int64(0)
	for i, size := range t.sizes {
		f, uncached, err := disk.OpenUncached(t.name(i))
		if err == nil && !uncached {
			t.raw = false
		}
		for off := int64(0); off < size; off += fillBlock {
			if t.stopped() {
				if f != nil {
					f.Close()
				}
				return 0, 0, errStopped
			}
			n := size - off
			if n > fillBlock {
				n = fillBlock
			}
			ok := false
			if err == nil {
				// am Dateiende darf ReadAt einen Fehler melden, solange alles da ist
				if k, _ := f.ReadAt(buf, off); int64(k) >= n {
					blockPattern(exp, pos, t.nonce)
					ok = bytes.Equal(buf[:n], exp[:n])
				}
			}
			if ok {
				good += n
			} else if firstBad < 0 {
				firstBad = pos
			}
			pos += n
			prog.Set(pos)
		}
		if err == nil {
			f.Close()
		}
	}
	return good, firstBad, nil
}
