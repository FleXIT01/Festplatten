package imaging

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ordered"
	"github.com/flexit01/festplatten/internal/ui"
)

// Klonen: mehrere Lese- und Schreibaufträge gleichzeitig (SSD/NVMe brauchen Warteschlangentiefe), große
// Blöcke, Prüfsumme streng in Reihenfolge. Vorübergehende Fehler (USB-Aussetzer) werden wiederholt; der
// erste Block mit der Partitionstabelle wird zuletzt geschrieben, damit das Betriebssystem während des
// Kopierens keine halbfertigen Partitionen einbindet; ein abgebrochener Lauf lässt sich fortsetzen.

const (
	defaultCloneBlock = 8 << 20
	tableArea         = 1 << 20 // MBR/GPT liegen im ersten MiB
)

var checkpointEvery int64 = 1 << 30 // Fortsetzungsstand höchstens alle 1 GiB

// ErrStopped: vom Benutzer abgebrochen.
var ErrStopped = errors.New("abgebrochen")

// cloneState ist der Fortsetzungsstand eines Klonvorgangs.
type cloneState struct {
	Version    int    `json:"version"`
	SrcID      string `json:"src"`
	DstID      string `json:"dst"`
	Size       int64  `json:"size"`
	BlockSize  int    `json:"block_size"`
	UnusedSum  string `json:"unused"`
	TableLast  bool   `json:"table_last"`
	Offset     int64  `json:"offset"` // bis hierhin geschrieben, gesichert und gehasht
	Hash       []byte `json:"hash"`   // Zwischenstand SHA-256 bei Offset
	FirstSum   string `json:"first,omitempty"`
	ReadErrors int64  `json:"read_errors"`
	Skipped    int64  `json:"skipped"`
	Updated    string `json:"updated"`
	MAC        string `json:"mac,omitempty"`
}

func (st *cloneState) mac(key []byte) string {
	c := *st
	c.MAC = ""
	b, _ := json.Marshal(&c)
	m := hmac.New(sha256.New, key)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

func saveCloneState(path string, st *cloneState, key []byte) error {
	st.Updated = time.Now().UTC().Format(time.RFC3339)
	st.MAC = ""
	if len(key) > 0 {
		st.MAC = st.mac(key)
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

func loadCloneState(path string, key []byte) *cloneState {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st cloneState
	if json.Unmarshal(b, &st) != nil || st.Version != 1 {
		return nil
	}
	if len(key) > 0 && !hmac.Equal([]byte(st.MAC), []byte(st.mac(key))) {
		return nil
	}
	return &st
}

func unusedSum(rs [][2]int64) string {
	h := sha256.New()
	for _, r := range rs {
		fmt.Fprintf(h, "%d+%d;", r[0], r[1])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// deviceGone: Fehler, nach denen Wiederholen nichts bringt (Laufwerk abgesteckt, Gerät verschwunden).
func deviceGone(err error) bool {
	var en syscall.Errno
	if errors.As(err, &en) && (en == syscall.ENODEV || en == syscall.ENXIO) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no such device") || strings.Contains(s, "device not configured") ||
		strings.Contains(s, "file already closed") || strings.Contains(s, "device does not exist") || strings.Contains(s, "device is not connected")
}

// errLost: Quelle oder Ziel ist nicht mehr angesteckt. Der Text gehört zu deviceGone (no such device).
var errLost = fmt.Errorf("Laufwerk nicht mehr erreichbar – abgesteckt oder Wackelkontakt? (%w)", syscall.ENODEV)

var retryDelay = 500 * time.Millisecond

// readBlock liest einen Block. Fehler werden (USB-Aussetzer) wiederholt; bleibt es dabei und ist
// skip erlaubt, wird sektorweise gelesen und Unlesbares mit Nullen gefüllt.
func readBlock(src disk.Device, b []byte, off int64, skip bool, errs *int64) error {
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * retryDelay)
		}
		if err = disk.ReadFull(src, b, off); err == nil || deviceGone(err) {
			break
		}
		if disk.Lost(src) {
			return errLost
		}
	}
	if err == nil || !skip || deviceGone(err) {
		return err
	}
	ss := src.SectorSize()
	for s := 0; s < len(b); s += ss {
		e := s + ss
		if e > len(b) {
			e = len(b)
		}
		if disk.ReadFull(src, b[s:e], off+int64(s)) != nil {
			for i := s; i < e; i++ {
				b[i] = 0
			}
			*errs++
		}
	}
	return nil
}

// writeBlock schreibt mit Wiederholung bei vorübergehenden Fehlern.
func writeBlock(dst disk.Device, b []byte, off int64) error {
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * 2 * retryDelay)
		}
		if _, err = dst.WriteAt(b, off); err == nil || deviceGone(err) {
			return err
		}
		if disk.Lost(dst) { // Linux meldet beim Schreiben auf ein abgestecktes Laufwerk nur „kein Platz mehr“
			return errLost
		}
	}
	return err
}

func cloneWorkers(o Options) (r, w int) {
	switch {
	case o.Workers > 0:
		return o.Workers, o.Workers
	case o.Rotational:
		return 2, 2
	}
	return 4, 4
}

// HashDevice berechnet SHA-256 über die ersten size Bytes.
func HashDevice(d disk.Device, size int64, bs int, p *ui.Progress, stop *int32) (string, error) {
	return hashDeviceN(d, size, bs, 4, p, nil, stop)
}

func hashDeviceN(d disk.Device, size int64, bs, workers int, p *ui.Progress, unused [][2]int64, stop *int32) (string, error) {
	h := sha256.New()
	if err := HashInto(d, size, bs, workers, p, unused, stop, h); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type hashBlock struct {
	off int64
	b   []byte
	err error
}

// HashInto rechnet die ersten size Bytes von d in alle hs. Gelesen wird mit mehreren gleichzeitigen Aufträgen,
// gerechnet streng der Reihe nach; Blöcke ganz im freien Bereich zählen als Nullen, ohne gelesen zu werden.
func HashInto(d disk.Device, size int64, bs, workers int, p *ui.Progress, unused [][2]int64, stop *int32, hs ...hash.Hash) error {
	if bs <= 0 {
		bs = defaultCloneBlock
	}
	hashes := ordered.NewHashes(hs...)
	defer hashes.Close()
	free := sync.Pool{New: func() interface{} { return disk.AlignedBuf(bs) }}
	zero := make([]byte, bs)
	offsets := func(emit func(int64) bool) error {
		for off := int64(0); off < size; off += int64(bs) {
			if stopped(stop) {
				return ErrStopped
			}
			if !emit(off) {
				return nil
			}
		}
		return nil
	}
	read := func() func(int64) hashBlock {
		return func(off int64) hashBlock {
			n := int64(bs)
			if size-off < n {
				n = size - off
			}
			if covered(unused, off, n) {
				return hashBlock{off: off, b: zero[:n]}
			}
			b := free.Get().([]byte)[:n]
			return hashBlock{off, b, readBlock(d, b, off, false, nil)}
		}
	}
	// Ein Block wird erst wiederverwendet, wenn er in allen Prüfsummen steckt; so lange läuft das Lesen weiter.
	var prev hashBlock
	var prevDone *sync.WaitGroup
	recycle := func() {
		if prevDone != nil {
			if prevDone.Wait(); &prev.b[0] != &zero[0] {
				free.Put(prev.b[:bs])
			}
		}
	}
	err := ordered.Run(workers, offsets, read, func(k hashBlock) error {
		if k.err != nil {
			return fmt.Errorf("Lesefehler bei %d: %v", k.off, k.err)
		}
		done := hashes.Write(k.b)
		recycle()
		prev, prevDone = k, done
		if p != nil {
			p.Set(k.off + int64(len(k.b)))
		}
		return nil
	})
	if err == nil && p != nil {
		p.Finish()
	}
	return err
}
