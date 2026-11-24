// Package diag enthält Oberflächentest, Benchmark und Fälschungserkennung.
package diag

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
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
	Histogram  []int64       `json:"histogram"`
	BadBlocks  []int64       `json:"bad_offsets"`
	SlowBlocks []int64       `json:"slow_offsets"`
	Remapped   []int64       `json:"remapped_offsets,omitempty"`
	Mismatch   []int64       `json:"mismatch_offsets,omitempty"`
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
	res := &SurfaceResult{Histogram: make([]int64, len(BucketNames)), BlockSize: o.BlockSize}
	buf := disk.AlignedBuf(o.BlockSize)
	buf2 := disk.AlignedBuf(o.BlockSize)
	pat := disk.AlignedBuf(o.BlockSize)
	var stream cipher.Block
	if o.Mode == "write" {
		k := make([]byte, 16)
		_, _ = rand.Read(k)
		stream, _ = aes.NewCipher(k)
	}
	fillPat := func(off int64, b []byte) {
		for i := range b {
			b[i] = 0
		}
		iv := make([]byte, 16)
		binary.BigEndian.PutUint64(iv[8:], uint64(off/16))
		cipher.NewCTR(stream, iv).XORKeyStream(b, b)
	}
	t0 := time.Now()
	// Kurve: 200 Messpunkte über das Laufwerk
	span := o.End - o.Start
	pointEvery := span / 200
	if pointEvery < int64(o.BlockSize) {
		pointEvery = int64(o.BlockSize)
	}
	var segBytes int64
	segStart := time.Now()
	minR, maxR := 1e18, 0.0
	for off := o.Start; off < o.End; {
		if o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 {
			break
		}
		n := int64(o.BlockSize)
		if o.End-off < n {
			n = o.End - off
		}
		b := buf[:n]
		if o.Mode == "write" {
			p := pat[:n]
			fillPat(off, p)
			if _, err := d.WriteAt(p, off); err != nil {
				res.Histogram[len(Buckets)+1]++
				res.BadBlocks = append(res.BadBlocks, off)
				if o.OnBad != nil {
					o.OnBad(off, err)
				}
				off += n
				continue
			}
		}
		t := time.Now()
		_, err := d.ReadAt(b, off)
		el := time.Since(t)
		if err != nil {
			res.Histogram[len(Buckets)+1]++
			// genauer: sektorweise eingrenzen
			for s := int64(0); s < n; s += ss {
				if _, e := d.ReadAt(buf2[:ss], off+s); e != nil {
					res.BadBlocks = append(res.BadBlocks, off+s)
					if o.OnBad != nil {
						o.OnBad(off+s, e)
					}
					if o.Mode == "remap" {
						z := disk.AlignedBuf(int(ss))
						if _, werr := d.WriteAt(z, off+s); werr == nil {
							if _, rerr := d.ReadAt(buf2[:ss], off+s); rerr == nil {
								res.Remapped = append(res.Remapped, off+s)
							}
						}
					}
				}
			}
		} else {
			bi := bucket(el)
			res.Histogram[bi]++
			if bi >= 4 {
				res.SlowBlocks = append(res.SlowBlocks, off)
			}
			switch o.Mode {
			case "verify":
				if _, err := d.ReadAt(buf2[:n], off); err == nil && !bytes.Equal(b, buf2[:n]) {
					res.Mismatch = append(res.Mismatch, off)
				}
			case "write":
				if !bytes.Equal(b, pat[:n]) {
					res.Mismatch = append(res.Mismatch, off)
				}
			case "refresh":
				if _, err := d.WriteAt(b, off); err != nil {
					res.BadBlocks = append(res.BadBlocks, off)
				}
			}
		}
		off += n
		res.Bytes += n
		segBytes += n
		if segBytes >= pointEvery || off >= o.End {
			el := time.Since(segStart).Seconds()
			if el > 0 {
				r := float64(segBytes) / el / 1e6
				res.RatePoints = append(res.RatePoints, r)
				if r < minR {
					minR = r
				}
				if r > maxR {
					maxR = r
				}
			}
			segBytes = 0
			segStart = time.Now()
		}
		if o.Progress != nil {
			o.Progress.Set(off - o.Start)
			o.Progress.SetExtra(fmt.Sprintf(" | defekt %d, langsam %d", len(res.BadBlocks), len(res.SlowBlocks)))
		}
	}
	if o.Mode == "write" || o.Mode == "refresh" || o.Mode == "remap" {
		_ = d.Sync()
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res.Elapsed = time.Since(t0)
	if s := res.Elapsed.Seconds(); s > 0 {
		res.AvgRate = float64(res.Bytes) / s / 1e6
	}
	if maxR > 0 {
		res.MinRate, res.MaxRate = minR, maxR
	}
	switch {
	case len(res.BadBlocks) > 0 && len(res.Remapped) < len(res.BadBlocks):
		res.Verdict = fmt.Sprintf("DEFEKT: %d unlesbare Sektoren – Daten sichern (fpt rescue) und Laufwerk ersetzen", len(res.BadBlocks)-len(res.Remapped))
	case len(res.Mismatch) > 0:
		res.Verdict = fmt.Sprintf("DEFEKT: %d Blöcke liefern falsche Daten", len(res.Mismatch))
	case res.Histogram[5] > 0:
		res.Verdict = fmt.Sprintf("VORSICHT: %d sehr langsame Blöcke (≥ 500 ms) – beginnender Verschleiß möglich", res.Histogram[5])
	case res.Histogram[4] > 10:
		res.Verdict = fmt.Sprintf("BEOBACHTEN: %d langsame Blöcke (150–500 ms)", res.Histogram[4])
	default:
		res.Verdict = "GUT: keine Fehler gefunden"
	}
	return res, nil
}
