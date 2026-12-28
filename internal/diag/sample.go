package diag

import (
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// SampleResult ist das Ergebnis einer Lesestichprobe.
type SampleResult struct {
	Points  int     `json:"points"`            // gelesene Stellen
	Bad     []int64 `json:"bad_offsets"`       // unlesbar
	Slow    []int64 `json:"slow_offsets"`      // brauchten länger als slowRead
	Partial bool    `json:"partial,omitempty"` // Zeit um oder zu viele Fehler: nicht alle Stellen gelesen
	Stopped bool    `json:"-"`
	lastOK  int64   // letzte lesbare Stelle
	anyOK   bool
}

const slowRead = time.Second

// Sample liest points Stellen, gleichmäßig über das ganze Laufwerk verteilt, samt Anfang und Ende. Nach fünf
// unlesbaren Stellen hört es auf: Das Urteil steht fest, und jeder weitere Zugriff schadet einem kranken Laufwerk.
func Sample(d disk.Device, points int, limit time.Duration, p *ui.Progress, stopped func() bool) *SampleResult {
	r := &SampleResult{}
	buf := disk.AlignedBuf(1 << 20)
	if int64(len(buf)) > d.Size() {
		return r
	}
	ss := int64(d.SectorSize())
	last := (d.Size() - int64(len(buf))) / ss
	start := time.Now()
	for i := 0; i < points; i++ {
		if stopped() {
			r.Stopped = true
			return r
		}
		if len(r.Bad) == 5 || time.Since(start) > limit {
			r.Partial = true
			return r
		}
		off := int64(float64(last)*float64(i)/float64(points-1)) * ss
		t := time.Now()
		err := disk.ReadFull(d, buf, off)
		switch {
		case err != nil:
			r.Bad = append(r.Bad, off)
		case time.Since(t) > slowRead:
			r.Slow = append(r.Slow, off)
		}
		if err == nil {
			r.lastOK, r.anyOK = off, true
		}
		r.Points++
		p.Set(int64(i + 1))
	}
	return r
}

const (
	tailSpread = 17                     // Stellen zwischen der ersten unlesbaren und dem Ende
	tailShare  = 10                     // erst wenn mindestens 1/10 des Laufwerks fehlt
	tailTick   = 100 * time.Millisecond // so oft wird während des Lesens nach „Anhalten“ gefragt
)

// TailUnreadable liest hinter der ersten unlesbaren Stelle der Stichprobe nach, ob dort bis zum Ende gar nichts mehr
// kommt – so sehen gefälschte Sticks und Karten aus. Ein Beweis ist das nicht: Ein defektes Laufwerk kann genauso
// aussehen. Höchstens 20 Stellen und höchstens limit lang; „Anhalten“ geht auch, während ein Zugriff hängt.
// pending: Ein Zugriff läuft noch, Close würde auf ihn warten.
func TailUnreadable(d disk.Device, s *SampleResult, limit time.Duration, stopped func() bool) (all, pending bool) {
	size, ss := d.Size(), int64(d.SectorSize())
	if len(s.Bad) == 0 || !s.anyOK || s.lastOK > s.Bad[0] || size-s.Bad[0] < size/tailShare {
		return false, false
	}
	from, end := s.Bad[0], (size-1<<20)/ss*ss
	// Zuerst das Ende, dann eine Stelle, die vorhin ging: Antwortet das Laufwerk gar nicht mehr (abgesteckt,
	// abgestürzt), sagt „unlesbar“ nichts über seine Größe.
	offs, good := []int64{end, s.lastOK}, 1
	for i := int64(1); i <= tailSpread; i++ {
		offs = append(offs, (from+(end-from)/(tailSpread+1)*i)/ss*ss)
	}
	offs = append(offs, s.lastOK)
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(tailTick)
	defer tick.Stop()
	for i, off := range offs {
		if stopped() {
			return false, false
		}
		ch := make(chan error, 1)
		go func(off int64) { ch <- disk.ReadFull(d, disk.AlignedBuf(1<<20), off) }(off)
		for waiting := true; waiting; {
			select {
			case err := <-ch:
				if wantOK := i == good || i == len(offs)-1; (err == nil) != wantOK {
					return false, false
				}
				waiting = false
			case <-deadline.C:
				return i > good, true // Ende unlesbar und Laufwerk antwortet noch: Der Verdacht steht
			case <-tick.C:
				if stopped() {
					return false, true
				}
			}
		}
	}
	return true, false
}
