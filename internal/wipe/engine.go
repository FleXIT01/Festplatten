package wipe

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sort"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// VerifyMode legt fest, welche Durchgänge geprüft werden.
type VerifyMode string

const (
	VerifyNone   VerifyMode = "none"
	VerifyLast   VerifyMode = "last"
	VerifyAll    VerifyMode = "all"
	VerifySample VerifyMode = "sample"
)

// Options für einen Löschvorgang.
type Options struct {
	Method    Method
	Verify    VerifyMode
	SamplePct float64 // bei VerifySample, z. B. 10
	ChunkSize int
	Start     int64
	End       int64 // 0 = Laufwerksende
	// MaxBadSectors: Abbruch nach so vielen unbeschreibbaren Sektoren (0 = 10000)
	MaxBadSectors int
	// StateFile ermöglicht Fortsetzen nach Unterbrechung.
	StateFile string
	// StateKey: Schlüssel für den HMAC über die Fortsetzungsdatei. Gesetzt, wird ein Stand ohne
	// gültigen HMAC (verändert, fremd, alt) verworfen – das Löschen beginnt dann von vorn, statt
	// Bereiche als „schon überschrieben“ zu übernehmen.
	StateKey []byte
	Progress *ui.Progress
	Log      func(format string, a ...interface{})
	Stop     *int32 // != 0 → Abbruch
}

// PassResult dokumentiert einen Durchgang.
type PassResult struct {
	Index          int       `json:"index"`
	Pattern        string    `json:"pattern"`
	Started        time.Time `json:"started"`
	Finished       time.Time `json:"finished"`
	BytesWritten   int64     `json:"bytes_written"`
	WriteErrors    []int64   `json:"write_error_offsets,omitempty"`
	Verified       bool      `json:"verified"`
	VerifiedBytes  int64     `json:"verified_bytes,omitempty"`
	VerifyFailures int64     `json:"verify_failed_sectors,omitempty"`
	VerifySamples  []int64   `json:"verify_failed_offsets,omitempty"`
	ThroughputMBs  float64   `json:"throughput_mb_s"`
}

// Result eines Löschvorgangs.
type Result struct {
	Device      string       `json:"device"`
	MethodID    string       `json:"method_id"`
	MethodName  string       `json:"method_name"`
	Start       int64        `json:"range_start"`
	End         int64        `json:"range_end"`
	SectorSize  int          `json:"sector_size"`
	Passes      []PassResult `json:"passes"`
	Started     time.Time    `json:"started"`
	Finished    time.Time    `json:"finished"`
	Success     bool         `json:"success"`
	Error       string       `json:"error,omitempty"`
	BadSectors  []int64      `json:"bad_sector_offsets,omitempty"`
	VerifyMode  string       `json:"verify_mode"`
	Resumed     bool         `json:"resumed,omitempty"`
	FinalSHA256 string       `json:"final_content_sha256,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"` // Einschränkungen, die ins Zertifikat gehören
}

// ---------- Datengeneratoren ----------

type generator interface {
	fill(buf []byte, off int64)
}

type patternGen struct {
	pattern  []byte
	template []byte
	invert   bool
}

func newPatternGen(p []byte, maxChunk int) *patternGen {
	g := &patternGen{pattern: p}
	l := len(p)
	g.template = make([]byte, maxChunk+l)
	for i := range g.template {
		g.template[i] = p[i%l]
	}
	return g
}

func (g *patternGen) fill(buf []byte, off int64) {
	s := int(off % int64(len(g.pattern)))
	copy(buf, g.template[s:s+len(buf)])
}

// randGen erzeugt einen positionsadressierbaren AES-256-CTR-Strom:
// jeder Block lässt sich bei der Verifikation exakt reproduzieren.
type randGen struct {
	block cipher.Block
}

func newRandGen(key []byte) (*randGen, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &randGen{block: b}, nil
}

func (g *randGen) fill(buf []byte, off int64) {
	for i := range buf {
		buf[i] = 0
	}
	start := off / 16
	skip := int(off % 16)
	iv := make([]byte, 16)
	binary.BigEndian.PutUint64(iv[8:], uint64(start))
	ctr := cipher.NewCTR(g.block, iv)
	if skip > 0 {
		tmp := make([]byte, skip)
		ctr.XORKeyStream(tmp, tmp)
	}
	ctr.XORKeyStream(buf, buf)
}

type complementGen struct{ inner generator }

func (g complementGen) fill(buf []byte, off int64) {
	g.inner.fill(buf, off)
	for i := range buf {
		buf[i] = ^buf[i]
	}
}

func makeGenerators(m Method, keys [][]byte, chunk int) ([]generator, error) {
	gens := make([]generator, len(m.Passes))
	for i, p := range m.Passes {
		switch p.Kind {
		case PassPattern:
			gens[i] = newPatternGen(p.Pattern, chunk)
		case PassRandom:
			g, err := newRandGen(keys[i])
			if err != nil {
				return nil, err
			}
			gens[i] = g
		case PassComplement:
			if i == 0 {
				gens[i] = newPatternGen([]byte{0xFF}, chunk)
			} else {
				gens[i] = complementGen{inner: gens[i-1]}
			}
		}
	}
	return gens, nil
}

// ---------- Fortsetzungsdatei ----------

type state struct {
	Device    string     `json:"device"`
	Size      int64      `json:"size"`
	MethodID  string     `json:"method"`
	Start     int64      `json:"start"`
	End       int64      `json:"end"`
	Keys      []string   `json:"keys"`
	Pass      int        `json:"pass"`
	Offset    int64      `json:"offset"`
	Result    *Result    `json:"result"`
	Verify    VerifyMode `json:"verify"`
	UpdatedAt time.Time  `json:"updated_at"`
	MAC       string     `json:"mac,omitempty"`
}

// stateMAC: HMAC-SHA256 über den Stand ohne das MAC-Feld.
func stateMAC(key []byte, st *state) string {
	c := *st
	c.MAC = ""
	b, _ := json.Marshal(&c)
	m := hmac.New(sha256.New, key)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

// saveState schreibt den Fortsetzungsstand atomar (erst .tmp, dann umbenennen).
func saveState(path string, st *state, key []byte) error {
	if path == "" {
		return nil
	}
	st.UpdatedAt = time.Now()
	st.MAC = ""
	if len(key) > 0 {
		st.MAC = stateMAC(key, st)
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadState(path string, key []byte) *state {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st state
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	if len(key) > 0 && !hmac.Equal([]byte(st.MAC), []byte(stateMAC(key, &st))) {
		return nil // verändert oder ohne Schlüssel geschrieben: nicht fortsetzen
	}
	return &st
}

// ---------- Engine ----------

// ErrAborted signalisiert einen Benutzerabbruch.
var ErrAborted = errors.New("vom Benutzer abgebrochen")

func (o *Options) logf(format string, a ...interface{}) {
	if o.Log != nil {
		o.Log(format, a...)
	}
}

func (o *Options) stopped() bool { return o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 }

// Run führt den Löschvorgang auf einem geöffneten Gerät aus.
func Run(d disk.Device, o Options) *Result {
	if o.ChunkSize <= 0 {
		o.ChunkSize = 4 << 20
	}
	ss := d.SectorSize()
	if ss <= 0 {
		ss = 512
	}
	align := 4096
	if ss > align {
		align = ss
	}
	o.ChunkSize = (o.ChunkSize + align - 1) / align * align
	if o.End <= 0 || o.End > d.Size() {
		o.End = d.Size()
	}
	if o.Start%int64(ss) != 0 || (!d.IsFile() && o.End%int64(ss) != 0) {
		return &Result{Device: d.Path(), Error: "Bereich muss an Sektorgrenzen ausgerichtet sein"}
	}
	if o.MaxBadSectors <= 0 {
		o.MaxBadSectors = 10000
	}
	if o.Verify == "" {
		o.Verify = VerifyLast
	}
	res := &Result{Device: d.Path(), MethodID: o.Method.ID, MethodName: o.Method.Name, Start: o.Start, End: o.End,
		SectorSize: ss, Started: time.Now(), VerifyMode: string(o.Verify)}

	keys := make([][]byte, len(o.Method.Passes))
	firstPass, resumeOff := 0, o.Start
	if st := loadState(o.StateFile, o.StateKey); st != nil && st.Device == d.Path() && st.Size == d.Size() && st.MethodID == o.Method.ID &&
		st.Start == o.Start && st.End == o.End && len(st.Keys) == len(keys) && st.Result != nil {
		for i, k := range st.Keys {
			keys[i], _ = hex.DecodeString(k)
		}
		firstPass, resumeOff = st.Pass, st.Offset
		res = st.Result
		res.Resumed = true
		o.logf("Setze unterbrochenen Löschvorgang fort: Durchgang %d bei %s", firstPass+1, ui.SI(resumeOff))
	} else {
		for i := range keys {
			keys[i] = make([]byte, 32)
			if _, err := rand.Read(keys[i]); err != nil {
				res.Error = "Zufallsquelle: " + err.Error()
				return res
			}
		}
	}
	gens, err := makeGenerators(o.Method, keys, o.ChunkSize)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	st := &state{Device: d.Path(), Size: d.Size(), MethodID: o.Method.ID, Start: o.Start, End: o.End, Result: res, Verify: o.Verify}
	for _, k := range keys {
		st.Keys = append(st.Keys, hex.EncodeToString(k))
	}

	bad := map[int64]bool{}
	for _, b := range res.BadSectors {
		bad[b] = true
	}
	n := len(o.Method.Passes)
	for pi := firstPass; pi < n; pi++ {
		p := o.Method.Passes[pi]
		var pr *PassResult
		if res.Resumed && pi == firstPass && len(res.Passes) > pi {
			pr = &res.Passes[pi]
		} else {
			res.Passes = append(res.Passes[:pi], PassResult{Index: pi + 1, Pattern: p.String(), Started: time.Now()})
			pr = &res.Passes[pi]
			resumeOff = o.Start
		}
		label := fmt.Sprintf("Durchgang %d/%d (%s)", pi+1, n, p.String())
		if o.Progress != nil {
			o.Progress.Reset(label, o.End-o.Start)
			o.Progress.Set(resumeOff - o.Start)
		}
		o.logf("%s startet", label)
		t0 := time.Now()
		written, err := writePass(d, o, gens[pi], resumeOff, pr, bad, func(off int64) {
			st.Pass, st.Offset = pi, off
			if err := saveState(o.StateFile, st, o.StateKey); err != nil {
				o.logf("Fortsetzungsstand nicht gespeichert: %v", err)
			}
		})
		pr.BytesWritten += written
		if o.Progress != nil {
			o.Progress.Finish()
		}
		if err != nil {
			res.Error = err.Error()
			st.Pass = pi
			if err := saveState(o.StateFile, st, o.StateKey); err != nil {
				o.logf("Fortsetzungsstand nicht gespeichert: %v", err)
			}
			res.Finished = time.Now()
			res.BadSectors = sortedKeys(bad)
			return res
		}
		if err := d.Sync(); err != nil {
			// Ohne erfolgreiches Sync ist nicht sicher, dass die Daten auf dem Laufwerk angekommen sind.
			res.Error = fmt.Sprintf(ui.T("Durchgang %d nicht sicher auf das Laufwerk geschrieben (Sync: %v)"), pi+1, err)
			res.Finished = time.Now()
			res.BadSectors = sortedKeys(bad)
			return res
		}
		pr.Finished = time.Now()
		if el := pr.Finished.Sub(t0).Seconds(); el > 0 {
			pr.ThroughputMBs = float64(written) / el / 1e6
		}
		doVerify := o.Verify == VerifyAll || ((o.Verify == VerifyLast || o.Verify == VerifySample) && pi == n-1)
		if doVerify {
			if err := disk.FlushCache(d); err != nil {
				const msg = "Cache vor Verifikation %d nicht geleert (%v) – die Prüfung kann aus dem Zwischenspeicher gelesen haben"
				w := fmt.Sprintf(ui.T(msg), pi+1, err)
				o.logf(msg, pi+1, err)
				res.Warnings = append(res.Warnings, w)
			}
			vlabel := fmt.Sprintf("Verifikation %d/%d", pi+1, n)
			if o.Progress != nil {
				o.Progress.Reset(vlabel, o.End-o.Start)
			}
			o.logf("%s startet", vlabel)
			if err := verifyPass(d, o, gens[pi], pr, bad); err != nil {
				res.Error = err.Error()
				res.Finished = time.Now()
				res.BadSectors = sortedKeys(bad)
				return res
			}
			if o.Progress != nil {
				o.Progress.Finish()
			}
			pr.Verified = true
			if pr.VerifyFailures > 0 {
				o.logf("Verifikation: %d fehlerhafte Sektoren!", pr.VerifyFailures)
			}
		}
		st.Pass, st.Offset = pi+1, o.Start
		if err := saveState(o.StateFile, st, o.StateKey); err != nil {
			o.logf("Fortsetzungsstand nicht gespeichert: %v", err)
		}
	}
	res.Finished = time.Now()
	res.BadSectors = sortedKeys(bad)
	res.Success = true
	for _, pr := range res.Passes {
		if pr.VerifyFailures > 0 {
			res.Success = false
			res.Error = "Verifikation fehlgeschlagen"
		}
	}
	if len(res.BadSectors) > 0 {
		res.Success = false
		if res.Error == "" {
			res.Error = fmt.Sprintf("%d Sektoren konnten nicht überschrieben werden", len(res.BadSectors))
		}
	}
	if o.StateFile != "" {
		if err := os.Remove(o.StateFile); err != nil && !os.IsNotExist(err) {
			const msg = "Fortsetzungsstand %s konnte nicht gelöscht werden (%v) – vor der nächsten Löschung dieses Laufwerks bitte von Hand löschen"
			w := fmt.Sprintf(ui.T(msg), o.StateFile, err)
			o.logf(msg, o.StateFile, err)
			res.Warnings = append(res.Warnings, w)
		}
	}
	return res
}

func sortedKeys(m map[int64]bool) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out
}

type chunkJob struct {
	off int64
	buf []byte
}

// pipeline erzeugt Datenblöcke parallel zum Schreiben (Doppelpufferung).
func pipeline(o Options, gen generator, from, to int64, fill bool) (<-chan chunkJob, chan<- []byte, chan struct{}) {
	const nbuf = 3
	free := make(chan []byte, nbuf)
	for i := 0; i < nbuf; i++ {
		free <- disk.AlignedBuf(o.ChunkSize)
	}
	out := make(chan chunkJob, nbuf)
	quit := make(chan struct{})
	go func() {
		defer close(out)
		for off := from; off < to; {
			n := int64(o.ChunkSize)
			if to-off < n {
				n = to - off
			}
			var buf []byte
			select {
			case buf = <-free:
			case <-quit:
				return
			}
			b := buf[:n]
			if fill {
				gen.fill(b, off)
			}
			select {
			case out <- chunkJob{off: off, buf: b}:
			case <-quit:
				return
			}
			off += n
		}
	}()
	return out, free, quit
}

func writePass(d disk.Device, o Options, gen generator, from int64, pr *PassResult, bad map[int64]bool, checkpoint func(int64)) (int64, error) {
	jobs, free, quit := pipeline(o, gen, from, o.End, true)
	defer close(quit)
	var written int64
	ss := int64(d.SectorSize())
	lastCk := time.Now()
	for j := range jobs {
		if o.stopped() {
			checkpoint(j.off)
			return written, ErrAborted
		}
		if _, err := d.WriteAt(j.buf, j.off); err != nil {
			// sektorweise nachschreiben, defekte Sektoren protokollieren
			for s := int64(0); s < int64(len(j.buf)); s += ss {
				e := s + ss
				if e > int64(len(j.buf)) {
					e = int64(len(j.buf))
				}
				sec := disk.AlignedBuf(int(e - s))
				copy(sec, j.buf[s:e])
				if _, err := d.WriteAt(sec, j.off+s); err != nil {
					bad[j.off+s] = true
					pr.WriteErrors = append(pr.WriteErrors, j.off+s)
					if len(bad) > o.MaxBadSectors {
						return written, fmt.Errorf("zu viele defekte Sektoren (%d) – Laufwerk physisch vernichten", len(bad))
					}
				}
			}
			if o.Progress != nil {
				o.Progress.SetExtra(ui.Red(fmt.Sprintf(" Fehler: %d", len(bad))))
			}
		}
		written += int64(len(j.buf))
		if o.Progress != nil {
			o.Progress.Set(j.off + int64(len(j.buf)) - o.Start)
		}
		free <- j.buf[:cap(j.buf)]
		if time.Since(lastCk) > 10*time.Second {
			checkpoint(j.off + int64(len(j.buf)))
			lastCk = time.Now()
		}
	}
	return written, nil
}

func verifyPass(d disk.Device, o Options, gen generator, pr *PassResult, bad map[int64]bool) error {
	ss := int64(d.SectorSize())
	chunk := int64(o.ChunkSize)
	var offsets []int64
	if o.Verify == VerifySample && o.SamplePct > 0 && o.SamplePct < 100 {
		total := (o.End - o.Start + chunk - 1) / chunk
		want := int64(float64(total) * o.SamplePct / 100)
		if want < 1 {
			want = 1
		}
		// Stichproben mit kryptographischem Zufall: die Prüfstellen dürfen nicht
		// vorhersagbar sein, sonst könnte manipulierte Firmware gezielt nur sie löschen
		pick := map[int64]bool{0: true, total - 1: true}
		for int64(len(pick)) < want && int64(len(pick)) < total {
			pick[RandIndex(total)] = true
		}
		for k := range pick {
			offsets = append(offsets, o.Start+k*chunk)
		}
		sort.Slice(offsets, func(a, b int) bool { return offsets[a] < offsets[b] })
		if o.Progress != nil {
			o.Progress.Reset(fmt.Sprintf("Stichproben-Verifikation %.0f%%", o.SamplePct), int64(len(offsets))*chunk)
		}
	}
	expect := disk.AlignedBuf(o.ChunkSize)
	buf := disk.AlignedBuf(o.ChunkSize)
	check := func(off int64, n int64) error {
		if o.stopped() {
			return ErrAborted
		}
		b := buf[:n]
		e := expect[:n]
		genDone := make(chan struct{})
		go func() { gen.fill(e, off); close(genDone) }()
		_, rerr := d.ReadAt(b, off)
		<-genDone
		if rerr == nil && bytes.Equal(b, e) {
			pr.VerifiedBytes += n
			return nil
		}
		for s := int64(0); s < n; s += ss {
			end := s + ss
			if end > n {
				end = n
			}
			sec := disk.AlignedBuf(int(end - s))
			if rerr != nil {
				if _, err := d.ReadAt(sec, off+s); err != nil {
					bad[off+s] = true
					pr.VerifyFailures++
					continue
				}
			} else {
				copy(sec, b[s:end])
			}
			if !bytes.Equal(sec, e[s:end]) {
				pr.VerifyFailures++
				if len(pr.VerifySamples) < 100 {
					pr.VerifySamples = append(pr.VerifySamples, off+s)
				}
			}
		}
		pr.VerifiedBytes += n
		if o.Progress != nil {
			o.Progress.SetExtra(ui.Red(fmt.Sprintf(" Abweichungen: %d", pr.VerifyFailures)))
		}
		return nil
	}
	if offsets != nil {
		var done int64
		for _, off := range offsets {
			n := chunk
			if o.End-off < n {
				n = o.End - off
			}
			if err := check(off, n); err != nil {
				return err
			}
			done += n
			if o.Progress != nil {
				o.Progress.Set(done)
			}
		}
		return nil
	}
	for off := o.Start; off < o.End; off += chunk {
		n := chunk
		if o.End-off < n {
			n = o.End - off
		}
		if err := check(off, n); err != nil {
			return err
		}
		if o.Progress != nil {
			o.Progress.Set(off + n - o.Start)
		}
	}
	return nil
}

// RandIndex liefert eine nicht vorhersagbare Zahl in [0, n) aus crypto/rand
// (für Stichproben-Positionen bei Verifikation und Kontrolle).
func RandIndex(n int64) int64 {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		panic("Zufallsquelle des Systems nicht verfügbar: " + err.Error())
	}
	return v.Int64()
}
