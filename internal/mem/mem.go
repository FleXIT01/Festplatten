// Package mem richtet den Speicherbedarf nach dem, was gerade frei ist. Auf einem Raspberry Pi oder einem alten Rechner
// beendet das System ein Programm, das zu viel nimmt, mitten im Auftrag. Gemessen wird laufend: Wird der Speicher knapp,
// geben laufende Aufträge Puffer zurück, und wird wieder etwas frei, nehmen sie sich wieder mehr. An den Ergebnissen ändert
// das nichts, nur am Tempo.
package mem

import (
	"fmt"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"sync"
	"time"
)

const mib = 1 << 20

// state ist eine Messung: Arbeitsspeicher insgesamt, davon noch zu haben, und freier Auslagerungsspeicher.
type state struct{ total, avail, swap int64 }

var (
	// refresh: So lange gilt eine Messung.
	refresh = 100 * time.Millisecond
	// probe misst; ok ist false, wenn das System nichts verrät. In Tests ersetzbar.
	probe = measure

	mu    sync.Mutex
	last  state
	known bool
	at    time.Time
	spent int64 // seit der Messung vergeben, aber darin noch nicht zu sehen

	tight sync.Once
	// OnTight wird einmal aufgerufen, sobald fpt sich wegen wenig Speicher einschränkt.
	OnTight func(free int64)
)

// measure fragt das System. FPT_MEM=MB stellt einen Rechner mit so viel Speicher nach.
func measure() (state, bool) {
	s, ok := system()
	if n, err := strconv.ParseInt(os.Getenv("FPT_MEM"), 10, 64); err == nil && n > 0 && n < 1<<30 {
		f := state{total: n * mib, avail: n*mib - own()}
		if ok && s.avail < f.avail {
			f.avail = s.avail
		}
		s, ok = f, true
	}
	if !ok || s.total <= 0 {
		return state{}, false
	}
	if is32Bit && s.avail > 1<<30 { // mehr passt nicht in den Adressraum
		s.avail = 1 << 30
	}
	if s.avail < 0 {
		s.avail = 0
	}
	return s, true
}

const is32Bit = ^uintptr(0)>>32 == 0

// own ist, was dieser Prozess für Go gerade belegt.
func own() int64 {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	return int64(s[0].Value.Uint64() - s[1].Value.Uint64())
}

// now liefert die aktuelle Lage. mu muss gehalten werden.
func now() (s state, ok bool) {
	every := refresh
	if known && last.avail < 3*last.reserve() {
		every /= 5
	}
	if t := time.Now(); at.IsZero() || t.Sub(at) >= every || t.Before(at) {
		last, known = probe()
		at, spent = t, 0
	}
	s = last
	if s.avail -= spent; s.avail < 0 {
		s.avail = 0
	}
	return s, known
}

// reserve bleibt für das System und alle anderen Programme frei.
func (s state) reserve() int64 {
	r := s.total / 16
	if s.total < 1<<30 { // hier nimmt ein einziges anderes Programm schnell einen großen Teil
		r = s.total / 6
	}
	if r < 32*mib {
		r = 32 * mib
	}
	if r > 256*mib {
		r = 256 * mib
	}
	return r
}

// cushion ist der Abstand, den die Speicherbereinigung hält: Abfall soll nicht den Platz belegen, den gleich jemand braucht.
func (s state) cushion() int64 {
	if c := s.total / 4; c < 256*mib {
		return c
	}
	return 256 * mib
}

// Available ist der freie Arbeitsspeicher in Bytes; ok ist false, wenn er sich nicht feststellen lässt.
func Available() (free int64, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	s, ok := now()
	return s.avail, ok
}

// Low meldet, dass es eng wird: Wer kann, soll jetzt Puffer zurückgeben.
func Low() bool {
	mu.Lock()
	defer mu.Unlock()
	s, ok := now()
	return ok && s.avail < s.reserve()
}

// take vergibt n Bytes, wenn danach noch genug für alle anderen bleibt.
func take(n int64) bool {
	mu.Lock()
	defer mu.Unlock()
	s, ok := now()
	if ok && s.avail-n < s.reserve() {
		return false
	}
	spent += n
	return true
}

// Fit sagt, wie viele von want Arbeitern zu je each Bytes in die Hälfte des freien Speichers passen (ist wenig da: in ein
// Drittel), mindestens aber min.
func Fit(want, min int, each int64) int {
	mu.Lock()
	s, ok := now()
	mu.Unlock()
	if !ok || each <= 0 {
		return want
	}
	part := int64(2)
	if s.avail < 512*mib {
		part = 3
	}
	n := s.avail / part / each
	if n >= int64(want) {
		return want
	}
	if n < int64(min) {
		n = int64(min)
	}
	if int(n) < want {
		saving(s.avail)
	}
	return int(n)
}

func saving(free int64) {
	if OnTight != nil {
		tight.Do(func() { OnTight(free) })
	}
}

// KDF passt den Speicher (KiB) für ein neues Kennwort an diesen Rechner an: höchstens die Hälfte des freien, mindestens
// 64 MiB. Was an Speicher fehlt, gleichen mehr Durchläufe aus.
func KDF(memKiB, passes uint32) (uint32, uint32) {
	const floor = 64 << 10
	free, ok := Available()
	if !ok || memKiB <= floor || free/2 >= int64(memKiB)<<10 {
		return memKiB, passes
	}
	m := uint32(free/2/mib) << 10
	if m < floor {
		m = floor
	}
	if m >= memKiB {
		return memKiB, passes
	}
	return m, uint32((uint64(memKiB)*uint64(passes) + uint64(m) - 1) / uint64(m))
}

// ---------- Große Brocken ----------

var (
	bigMu   sync.Mutex
	bigFree = sync.NewCond(&bigMu)
	bigs    int
)

// Big meldet einen großen Brocken an, etwa ein Foto beim Auspacken oder den Speicher einer Kennwortprüfung. Passt er nicht
// neben die anderen, wartet Big, bis die fertig sind. Ein Fehler kommt nur, wenn er auf diesem Rechner gar nicht geht;
// sonst muss done aufgerufen werden. Wer einen Brocken hält, darf keinen zweiten anmelden.
func Big(n int64) (done func(), err error) {
	bigMu.Lock()
	defer bigMu.Unlock()
	for !take(n) {
		if bigs > 0 {
			bigFree.Wait()
			continue
		}
		debug.FreeOSMemory() // was wir selbst nicht mehr brauchen, zählt sonst als belegt
		mu.Lock()
		at = time.Time{}
		s, ok := now()
		mu.Unlock()
		if ok && n > s.avail+s.swap {
			return nil, fmt.Errorf("zu wenig Arbeitsspeicher: %d MB nötig, %d MB frei", (n+mib-1)/mib, s.avail/mib)
		}
		mu.Lock()
		spent += n // allein geht es sich aus, wenn auch knapp
		mu.Unlock()
		break
	}
	bigs++
	return func() {
		bigMu.Lock()
		bigs--
		bigMu.Unlock()
		bigFree.Broadcast()
	}, nil
}

// ---------- Speicherbereinigung ----------

// Start hält die Grenze der Speicherbereinigung laufend auf dem, was frei ist: Statt zu wachsen, räumt Go dann öfter auf.
// Ein selbst gesetztes GOMEMLIMIT gilt weiter.
func Start() {
	if os.Getenv("GOMEMLIMIT") != "" || !tune(nil) {
		return
	}
	go func() {
		var freed time.Time
		for {
			if free, ok := Available(); ok && free < 1<<30 { // wo es eng werden kann, schneller nachsehen
				time.Sleep(50 * time.Millisecond)
			} else {
				time.Sleep(time.Second)
			}
			tune(&freed)
		}
	}()
}

// tune setzt die Grenze; false, wenn das System nichts verrät.
func tune(freed *time.Time) bool {
	mu.Lock()
	s, ok := now()
	mu.Unlock()
	if !ok {
		return false
	}
	if s.avail < s.reserve() && freed != nil && time.Since(*freed) > 250*time.Millisecond {
		debug.FreeOSMemory()
		*freed = time.Now()
	}
	room := s.avail - s.cushion()
	if room < 0 {
		room = 0
	}
	limit := own() + room
	if limit < 48*mib {
		limit = 48 * mib
	}
	debug.SetMemoryLimit(limit)
	return true
}

// Unwritten ist die Grenze für Daten, die aufs Schreiben warten: ab 1 GiB freiem Speicher keine (0), darunter ein Sechzehntel.
func Unwritten() int64 {
	free, ok := Available()
	if !ok || free >= 1<<30 {
		return 0
	}
	if free < 64*mib {
		return 4 * mib
	}
	return free / 16
}
