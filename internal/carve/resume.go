package carve

import (
	"bufio"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
)

// Fortsetzen nach Abbruch: Im Ausgabeordner liegen während des Laufs der Stand (gleich zu Beginn, dann bis alle 10 s, und beim
// Anhalten) und die laufend mitgeschriebenen Funde. Bricht der Lauf ab – angehalten, Stick
// abgezogen, Absturz, Strom weg –, geht höchstens die Arbeit seit dem letzten Stand verloren.
const (
	StateFile   = "fpt-carve-stand.json"
	journalFile = "fpt-carve-funde.csv"
	ReportFile  = "fpt-carve-bericht.csv"
	stateEvery  = 10 * time.Second
)

// ErrUnfinished: Im Ausgabeordner liegt ein abgebrochener Lauf.
var ErrUnfinished = errors.New("abgebrochener Lauf im Ausgabeordner")

// ErrFinished: Fortsetzen verlangt, aber der Lauf im Ausgabeordner ist schon fertig (Bericht da, kein Stand mehr) –
// etwa wenn fpt genau zwischen dem letzten Schritt und dem Beenden abgestürzt ist.
var ErrFinished = errors.New("Lauf im Ausgabeordner ist schon fertig")

type carveState struct {
	Version    int    `json:"version"`
	Size       int64  `json:"size"`
	Head       string `json:"head"`    // SHA-256 des ersten MiB: dasselbe Laufwerk?
	Options    string `json:"options"` // dieselben Einstellungen?
	Next       int64  `json:"next"`    // hier geht es weiter
	SkipUntil  int64  `json:"skip_until"`
	Rejected   int    `json:"rejected"`
	ZeroBytes  int64  `json:"zero_bytes"`
	JournalLen int64  `json:"journal_len"`
	ElapsedNS  int64  `json:"elapsed_ns"`
	// Zusammensetzen (--fragments): zurückgestellte Funde und gefundene Verzeichnisse
	Pending []pendingFrag `json:"pending,omitempty"`
	Moovs   []int64       `json:"moovs,omitempty"`
	Eocds   []int64       `json:"eocds,omitempty"`
	// Beim Zusammensetzen angehalten: weitere Bruchstücke der schon zusammengesetzten Dateien
	Claims []extent `json:"claims,omitempty"`
	// Mitten im Block angehalten: Treffer davor sind schon erledigt
	From int64 `json:"from,omitempty"`
}

// pendingFrag ist ein Fund, der am Ende zusammengesetzt wird.
type pendingFrag struct {
	Off int64  `json:"off"`
	Fmt string `json:"fmt"`
	Max int64  `json:"max"`
}

// Unfinished meldet, ob im Ordner ein abgebrochener Lauf liegt, und wie weit er kam (Bytes ab Start).
func Unfinished(dir string) (next, size int64, ok bool) {
	st, err := readState(dir)
	if err != nil {
		return 0, 0, false
	}
	return st.Next, st.Size, true
}

func readState(dir string) (*carveState, error) {
	b, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		return nil, err
	}
	var st carveState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("Stand-Datei unlesbar: %v", err)
	}
	return &st, nil
}

func writeState(dir string, st *carveState) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	return atomicfile.Write(filepath.Join(dir, StateFile), b, 0o644)
}

func clearState(dir string) {
	os.Remove(filepath.Join(dir, StateFile))
	os.Remove(filepath.Join(dir, journalFile))
}

// headHash kennzeichnet das Laufwerk (Größe allein genügt nicht: viele Sticks sind gleich groß).
func headHash(src disk.Device) string {
	n := int64(1 << 20)
	if n > src.Size() {
		n = src.Size()
	}
	b := make([]byte, n)
	_ = disk.ReadFull(src, b, 0) // unlesbar: Nullen, auch das ist reproduzierbar
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

// optionsKey: Einstellungen, die das Ergebnis bestimmen – beim Fortsetzen müssen sie gleich sein.
func optionsKey(o Options) string {
	var fs []string
	for _, f := range o.Formats {
		fs = append(fs, f.Ext+"/"+f.Name+"/"+hex.EncodeToString(f.Magic)+"@"+strconv.Itoa(f.MagicAt))
	}
	sort.Strings(fs)
	h := sha256.Sum256([]byte(strings.Join(fs, ",")))
	k := fmt.Sprintf("align=%d start=%d end=%d noskip=%t min=%d bifrag=%t dry=%t types=%x",
		o.Align, o.Start, o.End, o.NoSkip, o.MinSize, o.Bifragment, o.DryRun, h[:8])
	if o.Fragments {
		k += " frag"
	}
	return k
}

// journal schreibt Funde laufend mit (eine CSV-Zeile je Fund, wie im Bericht).
type journal struct {
	f *os.File
	w *bufio.Writer
	c *csv.Writer
}

func openJournal(dir string, keep int64) (*journal, [][]string, error) {
	p := filepath.Join(dir, journalFile)
	var rows [][]string
	flag := os.O_RDWR | os.O_CREATE
	if keep == 0 {
		flag |= os.O_TRUNC
	}
	f, err := os.OpenFile(p, flag, 0o644)
	if err != nil {
		return nil, nil, err
	}
	if keep > 0 {
		// Nur bis zum letzten Stand gilt; was danach kam, wird neu gesucht.
		if err := f.Truncate(keep); err != nil {
			f.Close()
			return nil, nil, err
		}
		r := csv.NewReader(io.LimitReader(f, keep))
		r.FieldsPerRecord = -1 // 7 Spalten (bis 2.5) oder 9 (mit Klasse und Nachweis)
		if rows, err = r.ReadAll(); err != nil {
			f.Close()
			return nil, nil, fmt.Errorf("Fundliste unlesbar: %v", err)
		}
		if _, err := f.Seek(keep, io.SeekStart); err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	w := bufio.NewWriter(f)
	return &journal{f: f, w: w, c: csv.NewWriter(w)}, rows, nil
}

func (j *journal) add(row []string) { _ = j.c.Write(row) }

// sync schreibt alles auf den Datenträger und liefert die Länge.
func (j *journal) sync() (int64, error) {
	j.c.Flush()
	if err := j.c.Error(); err != nil {
		return 0, err
	}
	if err := j.w.Flush(); err != nil {
		return 0, err
	}
	if err := j.f.Sync(); err != nil {
		return 0, err
	}
	return j.f.Seek(0, io.SeekCurrent)
}

func (j *journal) close() { j.f.Close() }

// rowFound macht aus einer Berichtszeile wieder einen Fund.
func rowFound(r []string) (Found, error) {
	if len(r) != 7 && len(r) != 9 {
		return Found{}, fmt.Errorf("Fundliste: ungültige Zeile %q", strings.Join(r, ","))
	}
	off, err1 := strconv.ParseInt(r[0], 10, 64)
	size, err2 := strconv.ParseInt(r[1], 10, 64)
	if err1 != nil || err2 != nil {
		return Found{}, fmt.Errorf("Fundliste: ungültige Zeile %q", strings.Join(r, ","))
	}
	fd := Found{Offset: off, Size: size, Ext: r[2], Type: r[3], Health: r[4], Path: r[5], SHA256: r[6]}
	if len(r) == 9 {
		fd.Class, fd.Proof = r[7], r[8]
	}
	if fd.Class == "" {
		fd.Class = ClassOriginal
		if fd.Health == "zusammengesetzt" {
			fd.Class = ClassReconstructed
		}
	}
	return fd, nil
}
