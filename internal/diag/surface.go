// Package diag enthält Oberflächentest, Benchmark und Fälschungserkennung.
package diag

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Buckets der Lesezeit (wie bei Victoria/HD Tune).
var Buckets = []time.Duration{5 * time.Millisecond, 20 * time.Millisecond, 50 * time.Millisecond, 150 * time.Millisecond, 500 * time.Millisecond}

// BucketNames für die Ausgabe.
var BucketNames = []string{"< 5 ms", "< 20 ms", "< 50 ms", "< 150 ms", "< 500 ms", "≥ 500 ms", "Fehler"}

// SurfaceOptions für den Oberflächentest.
type SurfaceOptions struct {
	BlockSize int
	Start     int64
	End       int64
	// Mode: "read" (zerstörungsfrei), "verify" (lesen + erneut lesen und vergleichen),
	// "write" (zerstörend: Muster schreiben, lesen, vergleichen), "refresh" (lesen und
	// zurückschreiben, frischt schwache Sektoren auf), "remap" (unlesbare Sektoren
	// mit Nullen überschreiben, um die Neuzuweisung auszulösen).
	Mode     string
	Progress *ui.Progress
	Stop     *int32
	OnBad    func(off int64, err error)
}

// SurfaceResult enthält die Statistik.
type SurfaceResult struct {
	Stopped    bool          `json:"stopped,omitempty"` // abgebrochen: nur der Anfang ist geprüft
	Histogram  []int64       `json:"histogram"`
	BadBlocks  []int64       `json:"bad_offsets"`
	SlowBlocks []int64       `json:"slow_offsets"`
	Remapped   []int64       `json:"remapped_offsets,omitempty"`
	Mismatch   []int64       `json:"mismatch_offsets,omitempty"`
	Flaky      []int64       `json:"flaky_offsets,omitempty"` // erst beim zweiten Versuch lesbar oder umgekehrt
	Bytes      int64         `json:"bytes"`
	Elapsed    time.Duration `json:"elapsed"`
	MinRate    float64       `json:"min_mb_s"`
	MaxRate    float64       `json:"max_mb_s"`
	AvgRate    float64       `json:"avg_mb_s"`
	RatePoints []float64     `json:"rate_curve_mb_s"`
	BlockSize  int           `json:"block_size"`
	Verdict    string        `json:"verdict"`
}

func bucket(d time.Duration) int {
	for i, b := range Buckets {
		if d < b {
			return i
		}
	}
	return len(Buckets)
}

// Surface führt den Oberflächentest aus.
func Surface(d disk.Device, o SurfaceOptions) (*SurfaceResult, error) {
	if o.BlockSize <= 0 {
		o.BlockSize = 1 << 20
	}
	ss := int64(d.SectorSize())
	o.BlockSize = int((int64(o.BlockSize) + ss - 1) / ss * ss)
	if o.End <= 0 || o.End > d.Size() {
		o.End = d.Size()
	}
	if o.Start < 0 || o.Start >= o.End {
		return nil, fmt.Errorf("nichts zu prüfen: leeres Laufwerk oder leerer Bereich")
	}
	res := &SurfaceResult{Histogram: make([]int64, len(BucketNames)), BlockSize: o.BlockSize}
	t := &surfaceTest{d: d, o: o, res: res, buf: disk.AlignedBuf(o.BlockSize), buf2: disk.AlignedBuf(o.BlockSize)}
	if o.Mode == "write" {
		k := make([]byte, 16)
		_, _ = rand.Read(k)
		t.stream, _ = aes.NewCipher(k)
		t.pat = disk.AlignedBuf(o.BlockSize)
	}
	t0 := time.Now()
	span := o.End - o.Start
	curve := newRateCurve(res, span, int64(o.BlockSize))
	for off := o.Start; off < o.End; {
		if o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 {
			res.Stopped = true
			break
		}
		n := int64(o.BlockSize)
		if o.End-off < n {
			n = o.End - off
		}
		ok := t.block(off, n)
		if disk.Lost(d) { // abgesteckt: Was jetzt nicht liest, ist nicht defekt
			return res, errors.New("Laufwerk nicht mehr erreichbar – abgesteckt oder Wackelkontakt? Der Test wurde nicht fertig")
		}
		off += n
		if !ok {
			continue
		}
		res.Bytes += n
		curve.add(n, off >= o.End)
		if o.Progress != nil {
			o.Progress.Set(off - o.Start)
			o.Progress.SetExtra(fmt.Sprintf(" | defekt %d, langsam %d", len(res.BadBlocks), len(res.SlowBlocks)))
		}
	}
	if o.Mode == "write" || o.Mode == "refresh" || o.Mode == "remap" {
		if err := d.Sync(); err != nil {
			return res, fmt.Errorf("Geschriebenes ist nicht sicher auf dem Laufwerk (Sync: %v)", err)
		}
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res.Elapsed = time.Since(t0)
	if s := res.Elapsed.Seconds(); s > 0 {
		res.AvgRate = float64(res.Bytes) / s / 1e6
	}
	res.Verdict = res.verdict(span)
	return res, nil
}

// surfaceTest prüft Block für Block und trägt das Ergebnis in res ein.
type surfaceTest struct {
	d              disk.Device
	o              SurfaceOptions
	res            *SurfaceResult
	buf, buf2, pat []byte
	stream         cipher.Block // nur "write": Muster aus einem Zufallsschlüssel
}

func (t *surfaceTest) bad(off int64, err error) {
	t.res.BadBlocks = append(t.res.BadBlocks, off)
	if t.o.OnBad != nil {
		t.o.OnBad(off, err)
	}
}

func (t *surfaceTest) fillPattern(off int64, b []byte) {
	for i := range b {
		b[i] = 0
	}
	iv := make([]byte, 16)
	binary.BigEndian.PutUint64(iv[8:], uint64(off/16))
	cipher.NewCTR(t.stream, iv).XORKeyStream(b, b)
}

// block prüft n Bytes ab off; false: Schon das Schreiben ging nicht, gelesen wurde nichts.
func (t *surfaceTest) block(off, n int64) bool {
	if t.o.Mode == "write" {
		t.fillPattern(off, t.pat[:n])
		if _, err := t.d.WriteAt(t.pat[:n], off); err != nil {
			t.res.Histogram[len(Buckets)+1]++
			t.bad(off, err)
			return false
		}
	}
	b := t.buf[:n]
	start := time.Now()
	_, err := t.d.ReadAt(b, off)
	el := time.Since(start)
	if err != nil && disk.Lost(t.d) {
		return false
	}
	if err != nil {
		t.res.Histogram[len(Buckets)+1]++
		if !t.locate(off, n) {
			t.res.Flaky = append(t.res.Flaky, off)
		}
		return true
	}
	bi := bucket(el)
	t.res.Histogram[bi]++
	if bi >= 4 {
		t.res.SlowBlocks = append(t.res.SlowBlocks, off)
	}
	switch t.o.Mode {
	case "verify":
		if _, err := t.d.ReadAt(t.buf2[:n], off); err != nil {
			t.res.Flaky = append(t.res.Flaky, off)
		} else if !bytes.Equal(b, t.buf2[:n]) {
			t.res.Mismatch = append(t.res.Mismatch, off)
		}
	case "write":
		if !bytes.Equal(b, t.pat[:n]) {
			t.res.Mismatch = append(t.res.Mismatch, off)
		}
	case "refresh":
		if _, err := t.d.WriteAt(b, off); err != nil {
			t.bad(off, err)
		}
	}
	return true
}

// locate grenzt einen unlesbaren Block sektorweise ein; bei "remap" überschreibt es die defekten Sektoren.
// false: Beim zweiten Versuch war alles lesbar.
func (t *surfaceTest) locate(off, n int64) (found bool) {
	ss := int64(t.d.SectorSize())
	sec := t.buf2[:ss]
	for s := off; s < off+n; s += ss {
		_, err := t.d.ReadAt(sec, s)
		if err == nil {
			continue
		}
		if disk.Lost(t.d) {
			return true
		}
		found = true
		t.bad(s, err)
		if t.o.Mode != "remap" {
			continue
		}
		if _, err := t.d.WriteAt(disk.AlignedBuf(int(ss)), s); err != nil {
			continue
		}
		if _, err := t.d.ReadAt(sec, s); err == nil {
			t.res.Remapped = append(t.res.Remapped, s)
		}
	}
	return found
}

// rateCurve: Geschwindigkeitsverlauf mit etwa 200 Messpunkten über das Laufwerk.
type rateCurve struct {
	res          *SurfaceResult
	every, bytes int64
	start        time.Time
}

func newRateCurve(res *SurfaceResult, span, block int64) *rateCurve {
	c := &rateCurve{res: res, every: span / 200, start: time.Now()}
	if c.every < block {
		c.every = block
	}
	return c
}

func (c *rateCurve) add(n int64, last bool) {
	c.bytes += n
	if c.bytes < c.every && !last {
		return
	}
	if el := time.Since(c.start).Seconds(); el > 0 {
		r := float64(c.bytes) / el / 1e6
		if len(c.res.RatePoints) == 0 || r < c.res.MinRate {
			c.res.MinRate = r
		}
		if r > c.res.MaxRate {
			c.res.MaxRate = r
		}
		c.res.RatePoints = append(c.res.RatePoints, r)
	}
	c.bytes, c.start = 0, time.Now()
}

func (r *SurfaceResult) verdict(span int64) string {
	switch {
	case len(r.BadBlocks) > 0 && len(r.Remapped) < len(r.BadBlocks):
		return fmt.Sprintf("DEFEKT: %d unlesbare Sektoren – Daten sichern (fpt rescue) und Laufwerk ersetzen", len(r.BadBlocks)-len(r.Remapped))
	case len(r.Mismatch) > 0:
		return fmt.Sprintf("DEFEKT: %d Blöcke liefern falsche Daten", len(r.Mismatch))
	case len(r.Flaky) > 0:
		return fmt.Sprintf("VORSICHT: %d Blöcke ließen sich nicht jedes Mal lesen – Daten sichern und Laufwerk beobachten", len(r.Flaky))
	case r.Histogram[5] > 0:
		return fmt.Sprintf("VORSICHT: %d sehr langsame Blöcke (≥ 500 ms) – beginnender Verschleiß möglich", r.Histogram[5])
	case r.Histogram[4] > 10:
		return fmt.Sprintf("BEOBACHTEN: %d langsame Blöcke (150–500 ms)", r.Histogram[4])
	case r.Stopped:
		return fmt.Sprintf("UNVOLLSTÄNDIG: abgebrochen nach %d %% – bis dahin keine Fehler", r.Bytes*100/span)
	}
	return "GUT: keine Fehler gefunden"
}
