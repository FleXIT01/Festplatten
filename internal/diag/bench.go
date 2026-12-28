package diag

import (
	"crypto/rand"
	"fmt"
	mrand "math/rand" // nur für Zufallszugriffe beim Geschwindigkeitstest – Vorhersagbarkeit ist hier egal
	"os"
	"path/filepath"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// BenchResult enthält Messwerte (MB/s bzw. IOPS).
type BenchResult struct {
	Target     string  `json:"target"`
	SeqReadMB  float64 `json:"seq_read_mb_s"`
	SeqWriteMB float64 `json:"seq_write_mb_s,omitempty"`
	Rnd4kRIOPS float64 `json:"random_4k_read_iops"`
	Rnd4kWIOPS float64 `json:"random_4k_write_iops,omitempty"`
	Rnd4kRMB   float64 `json:"random_4k_read_mb_s"`
	Rnd4kWMB   float64 `json:"random_4k_write_mb_s,omitempty"`
	AccessMs   float64 `json:"avg_access_ms"`
	Cached     bool    `json:"possibly_cached,omitempty"`
	Link       string  `json:"link,omitempty"`       // Anschluss, z. B. „USB 2 (480 Mbit/s)“
	Assessment string  `json:"assessment,omitempty"` // Einschätzung des Lesetempos
}

// BenchOptions steuern den Benchmark.
type BenchOptions struct {
	Duration time.Duration // pro Test
	Write    bool          // Schreibtests (bei Geräten zerstörend!)
	FileSize int64         // für Verzeichnis-Benchmarks
}

func timed(dur time.Duration, f func() (int64, error)) (int64, int, time.Duration, error) {
	start := time.Now()
	var total int64
	ops := 0
	for time.Since(start) < dur {
		n, err := f()
		if err != nil {
			return total, ops, time.Since(start), err
		}
		total += n
		ops++
	}
	return total, ops, time.Since(start), nil
}

// Bench misst ein geöffnetes Gerät oder eine Testdatei.
func Bench(d disk.Device, o BenchOptions) (*BenchResult, error) {
	if o.Duration <= 0 {
		o.Duration = 5 * time.Second
	}
	r := &BenchResult{Target: d.Path(), Cached: !d.Direct()}
	size := d.Size()
	if size < 64<<20 {
		return nil, fmt.Errorf("Ziel zu klein für einen aussagekräftigen Test")
	}
	const seqBS = 1 << 20
	buf := disk.AlignedBuf(seqBS)
	_, _ = rand.Read(buf)
	rng := mrand.New(mrand.NewSource(time.Now().UnixNano()))
	steps := int64(2)
	if o.Write {
		steps = 4
	}
	p := ui.NewCount("Benchmark", steps)
	step := 0
	next := func(s string) {
		step++
		p.Label = ui.TE(s)
		p.Set(int64(step))
	}
	// Sequentiell schreiben
	if o.Write {
		next("Sequentiell schreiben")
		var off int64
		n, _, el, err := timed(o.Duration, func() (int64, error) {
			if off+seqBS > size {
				off = 0
			}
			k, err := d.WriteAt(buf, off)
			off += seqBS
			return int64(k), err
		})
		if err != nil {
			return nil, err
		}
		_ = d.Sync()
		r.SeqWriteMB = float64(n) / el.Seconds() / 1e6
	}
	// Sequentiell lesen
	next("Sequentiell lesen")
	var off int64
	n, _, el, err := timed(o.Duration, func() (int64, error) {
		if off+seqBS > size {
			off = 0
		}
		k, err := d.ReadAt(buf, off)
		off += seqBS
		return int64(k), err
	})
	if err != nil {
		return nil, err
	}
	r.SeqReadMB = float64(n) / el.Seconds() / 1e6
	// 4K zufällig lesen
	next("4K zufällig lesen")
	b4 := buf[:4096]
	blocks := size / 4096
	n, ops, el, err := timed(o.Duration, func() (int64, error) {
		k, err := d.ReadAt(b4, rng.Int63n(blocks)*4096)
		return int64(k), err
	})
	if err != nil {
		return nil, err
	}
	r.Rnd4kRIOPS = float64(ops) / el.Seconds()
	r.Rnd4kRMB = float64(n) / el.Seconds() / 1e6
	if ops > 0 {
		r.AccessMs = el.Seconds() * 1000 / float64(ops)
	}
	if o.Write {
		next("4K zufällig schreiben")
		n, ops, el, err := timed(o.Duration, func() (int64, error) {
			k, err := d.WriteAt(b4, rng.Int63n(blocks)*4096)
			return int64(k), err
		})
		if err != nil {
			return nil, err
		}
		_ = d.Sync()
		r.Rnd4kWIOPS = float64(ops) / el.Seconds()
		r.Rnd4kWMB = float64(n) / el.Seconds() / 1e6
	}
	p.Finish()
	return r, nil
}

// BenchDir misst ein eingehängtes Dateisystem über eine Testdatei (zerstörungsfrei).
func BenchDir(dir string, o BenchOptions) (*BenchResult, error) {
	if o.FileSize <= 0 {
		o.FileSize = 1 << 30
	}
	path := filepath.Join(dir, fmt.Sprintf(".fpt-bench-%d.tmp", time.Now().UnixNano()))
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer os.Remove(path)
	ui.Info("Lege Testdatei mit %s an ...", ui.IEC(o.FileSize))
	buf := make([]byte, 1<<20)
	_, _ = rand.Read(buf)
	for w := int64(0); w < o.FileSize; w += int64(len(buf)) {
		if _, err := f.Write(buf); err != nil {
			f.Close()
			return nil, err
		}
	}
	_ = f.Sync()
	f.Close()
	d, err := disk.Open(path, disk.OpenOptions{Write: true, Direct: true})
	if err != nil {
		return nil, err
	}
	defer d.Close()
	o.Write = true
	r, err := Bench(d, o)
	if r != nil {
		r.Target = dir
	}
	return r, err
}
