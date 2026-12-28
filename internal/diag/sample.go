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
		r.Points++
		p.Set(int64(i + 1))
	}
	return r
}
