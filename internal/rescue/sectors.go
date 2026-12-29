package rescue

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/disk"
)

// Kleinarbeit an Fehlerstellen: Trimmen, Scrapen und Wiederholen.
//
// Moderne Festplatten verlieren immer einen ganzen physischen Sektor (meist 4096 Byte), auch wenn sie sich mit
// 512 Byte ansprechen lassen. Jeder Fehlversuch dauert Sekunden und belastet das Laufwerk, deshalb wird mit
// ganzen physischen Sektoren gelesen. Ob die Angabe des Laufwerks stimmt, zeigen die ersten Schäden: Ist dort
// doch ein Teil lesbar, geht es Sektor für Sektor weiter, und es geht nichts verloren.

const (
	growAfter    = 64      // so viele gute Blöcke nacheinander, dann wird mit großen gelesen
	maxBlock     = 1 << 20 // große Blöcke auf gesunden Strecken
	physicalSure = 3       // so oft muss sich die physische Sektorgröße bestätigen
)

// bigBlock ist die Lesegröße auf gesunden Strecken. Mit Wiederbelebung (Recover) bleibt es bei kleinen Blöcken:
// Jeder Hänger kostet dort einen ganzen Aus- und Einschaltvorgang.
func (o *Options) bigBlock() int64 {
	bs := int64(o.BlockSize)
	if big := bs * 16; o.Recover == nil && big <= maxBlock {
		return big
	}
	return bs
}

// physicalSize: physische Sektorgröße, wenn sie ein brauchbares Vielfaches der logischen ist.
func physicalSize(d disk.Device, ss int64) int64 {
	if ps := int64(d.PhysicalSectorSize()); ps > ss && ps <= 64<<10 && ps%ss == 0 {
		return ps
	}
	return ss
}

// readUnit liest höchstens einen physischen Sektor. ok: vollständig gelesen. Ist nur ein Teil lesbar, steht das
// danach schon in der Karte. Unlesbares wird mit bad vermerkt.
func (e *engine) readUnit(pos, n int64, bad bool) (ok bool) {
	if e.readPart(pos, n) {
		return true
	}
	if e.lost != nil {
		return false
	}
	if n == e.ss || e.proven >= physicalSure {
		e.setBad(pos, n, bad)
		return false
	}
	some := false
	for p := pos; p < pos+n && !e.stopped(); p += e.ss {
		if e.readPart(p, e.ss) {
			some = true
		} else {
			e.setBad(p, e.ss, bad)
		}
	}
	if e.stopped() {
		return false
	}
	if some {
		e.ps = e.ss
	} else {
		e.proven++
	}
	return false
}

func (e *engine) readPart(pos, n int64) bool {
	data, _, err := e.read(pos, int(n))
	if err != nil {
		e.readErrs++
		return false
	}
	if werr := e.write(pos, data); werr != nil { // Das Ziel ist voll oder weg: Der Sektor der Quelle ist nicht defekt.
		e.lost = fmt.Errorf("Schreibfehler am Ziel bei %d: %v", pos, werr)
		return false
	}
	e.m.NoteWitness(pos, data, int(e.ss)) // gilt erst mit der nächsten (nach Sync gespeicherten) Map
	e.m.Set(pos, n, Finished)
	return true
}

// setBad vermerkt Defektes – nicht, wenn das Laufwerk oder das Ziel weg ist (e.lost), und nicht noch einmal (bad = false).
func (e *engine) setBad(pos, n int64, bad bool) {
	if e.lost == nil && bad {
		e.m.Set(pos, n, BadSector)
		e.markBad(pos, n)
	}
}

// unitAfter und unitBefore: der nächste physische Sektor ab lo bzw. vor hi, an dessen Grenzen ausgerichtet.
func (e *engine) unitAfter(lo, hi int64) int64 {
	if n := e.ps - lo%e.ps; n < hi-lo {
		return n
	}
	return hi - lo
}

func (e *engine) unitBefore(lo, hi int64) int64 {
	if n := (hi-1)%e.ps + 1; n < hi-lo {
		return n
	}
	return hi - lo
}

var errStopped = fmt.Errorf("abgebrochen")

func (e *engine) stopErr() error {
	if e.lost != nil {
		return e.lost
	}
	return errStopped
}

// trimPass liest Fehlerbereiche von beiden Rändern her ein, bis es nicht mehr geht.
func (e *engine) trimPass() error {
	e.m.CurStatus = NonTrimmed
	for _, r := range e.m.Find(NonTrimmed) {
		lo, hi := r.Pos, r.End()
		for ok := true; ok && lo < hi; {
			if e.stopped() {
				return e.stopErr()
			}
			n := e.unitAfter(lo, hi)
			e.m.CurrentPos = lo
			ok = e.readUnit(lo, n, true)
			lo += n
		}
		for ok := true; ok && lo < hi; {
			if e.stopped() {
				return e.stopErr()
			}
			n := e.unitBefore(lo, hi)
			e.m.CurrentPos = hi - n
			ok = e.readUnit(hi-n, n, true)
			hi -= n
		}
		if e.stopped() {
			return e.stopErr()
		}
		if hi > lo {
			e.m.Set(lo, hi-lo, NonScraped)
		}
		e.progress()
		e.save(false)
	}
	return nil
}

// scrapePass liest verbliebene Bereiche Stück für Stück.
func (e *engine) scrapePass() error {
	e.m.CurStatus = NonScraped
	for _, r := range e.m.Find(NonScraped) {
		for p := r.Pos; p < r.End(); {
			if e.stopped() {
				return e.stopErr()
			}
			n := e.unitAfter(p, r.End())
			e.m.CurrentPos = p
			e.readUnit(p, n, true)
			p += n
			e.progress()
			e.save(false)
		}
	}
	if e.stopped() {
		return e.stopErr()
	}
	return nil
}

// retryPass versucht defekte Stellen erneut.
func (e *engine) retryPass(reverse bool) error {
	e.m.CurStatus = BadSector
	var units []Region
	for _, r := range e.m.Find(BadSector) {
		for p := r.Pos; p < r.End(); {
			n := e.unitAfter(p, r.End())
			units = append(units, Region{Pos: p, Size: n})
			p += n
		}
	}
	for i := range units {
		if e.stopped() {
			return e.stopErr()
		}
		u := units[i]
		if reverse {
			u = units[len(units)-1-i]
		}
		e.m.CurrentPos = u.Pos
		e.readUnit(u.Pos, u.Size, false)
		e.progress()
		e.save(false)
	}
	if e.stopped() {
		return e.stopErr()
	}
	return nil
}
