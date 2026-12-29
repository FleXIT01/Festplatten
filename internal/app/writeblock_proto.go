package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Schreibschutz-Protokoll: Beim Setzen des Software-Schreibschutzes hält fpt fest, dass er wirkt
// (Status je Partition, abgewiesener Schreibversuch) und nimmt einen Fingerabdruck des Laufwerks
// (SHA-256 über Anfang, Ende und gleichmäßig verteilte Stichproben, auf Wunsch über alles).
// Beim Aufheben wird – noch geschützt – erneut gemessen; daraus entsteht ein signiertes Protokoll
// (wie ein Löschzertifikat: JSON, PDF, HTML, TXT, Prüfkette), prüfbar mit „fpt cert verify“.

type wbSample struct {
	Offset int64  `json:"offset"`
	Length int64  `json:"length"`
	SHA256 string `json:"sha256"`
}

type wbEvent struct {
	Time   time.Time `json:"time"`
	Event  string    `json:"event"`
	Detail string    `json:"detail,omitempty"`
}

type wbState struct {
	Device    string     `json:"device"`
	Model     string     `json:"model,omitempty"`
	Serial    string     `json:"serial,omitempty"`
	Size      int64      `json:"size"`
	OS        string     `json:"os"`
	Method    string     `json:"method"`
	Targets   []string   `json:"targets"`
	Full      bool       `json:"full_hash"`
	Before    []wbSample `json:"before"`
	After     []wbSample `json:"after,omitempty"`
	Probe     string     `json:"write_probe"`
	Events    []wbEvent  `json:"events"`
	Unchanged bool       `json:"unchanged"`
}

const wbSampleLen = 1 << 20

func wbStateDir() string { return filepath.Join(cert.KeyDir(), "schreibschutz") }

func wbStatePath(dev string) string {
	return filepath.Join(wbStateDir(), safeName(disk.ResolvePath(dev))+".json")
}

// wbFingerprint misst Anfang, Ende und 14 gleichmäßig verteilte Stellen (je 1 MiB), mit full das ganze Laufwerk.
func wbFingerprint(d disk.Device, full bool) ([]wbSample, error) {
	size := d.Size()
	var out []wbSample
	if full {
		h := sha256.New()
		p := ui.NewProgress("SHA-256 über das ganze Laufwerk", size)
		buf := make([]byte, 4<<20)
		var off int64
		for off < size {
			n, err := d.ReadAt(buf, off)
			if n > 0 {
				h.Write(buf[:n])
				off += int64(n)
				p.Set(off)
			}
			if err == io.EOF || n == 0 {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("Lesen bei %d: %v", off, err)
			}
		}
		p.Finish()
		return []wbSample{{Offset: 0, Length: off, SHA256: hex.EncodeToString(h.Sum(nil))}}, nil
	}
	seen := map[int64]bool{}
	for i := 0; i < 16; i++ {
		off := (size - wbSampleLen) * int64(i) / 15
		if off < 0 {
			off = 0
		}
		off -= off % 4096
		if seen[off] {
			continue
		}
		seen[off] = true
		n := int64(wbSampleLen)
		if off+n > size {
			n = size - off
		}
		buf := make([]byte, n)
		if _, err := d.ReadAt(buf, off); err != nil && err != io.EOF {
			return nil, fmt.Errorf("Lesen bei %d: %v", off, err)
		}
		s := sha256.Sum256(buf)
		out = append(out, wbSample{Offset: off, Length: n, SHA256: hex.EncodeToString(s[:])})
	}
	return out, nil
}

// wbProbe versucht, den ersten Sektor unverändert zurückzuschreiben. Bei wirksamem Schutz muss das
// abgewiesen werden; gelänge es doch, wären dieselben Bytes geschrieben (der Inhalt bleibt gleich).
func wbProbe(dev string, ss int) (string, bool) {
	r, err := disk.Open(dev, disk.OpenOptions{})
	if err != nil {
		return "nicht prüfbar: " + err.Error(), false
	}
	buf := make([]byte, ss)
	_, rerr := r.ReadAt(buf, 0)
	r.Close()
	if rerr != nil {
		return "nicht prüfbar: " + rerr.Error(), false
	}
	w, err := disk.Open(dev, disk.OpenOptions{Write: true})
	if err != nil {
		return "Öffnen zum Schreiben abgewiesen: " + err.Error(), true
	}
	defer w.Close()
	if _, err := w.WriteAt(buf, 0); err != nil {
		return "Schreibversuch abgewiesen: " + err.Error(), true
	}
	if err := w.Sync(); err != nil {
		return "Schreibversuch abgewiesen (beim Schreiben auf das Gerät): " + err.Error(), true
	}
	return "Schreibversuch NICHT abgewiesen – der Schreibschutz wirkt nicht", false
}

// wbStart wird nach dem Setzen des Schutzes aufgerufen.
func wbStart(dev string, targets []string, full bool) error {
	d, err := openRead(dev, false)
	if err != nil {
		return err
	}
	defer d.Close()
	st := &wbState{Device: disk.ResolvePath(dev), Size: d.Size(), OS: runtime.GOOS, Method: wbMethod(), Targets: targets, Full: full}
	if inf := disk.FindInfo(dev); inf != nil {
		st.Model, st.Serial = inf.Model, inf.Serial
	}
	now := time.Now()
	st.Events = append(st.Events, wbEvent{Time: now, Event: "Schreibschutz gesetzt", Detail: fmt.Sprint(targets)})
	for _, t := range targets {
		ro, err := disk.IsReadOnly(t)
		det := "aktiv"
		if err != nil {
			det = "nicht abfragbar: " + err.Error()
		} else if !ro {
			det = "NICHT aktiv"
		}
		st.Events = append(st.Events, wbEvent{Time: time.Now(), Event: "Status " + t, Detail: det})
	}
	probe, ok := wbProbe(dev, d.SectorSize())
	st.Probe = probe
	st.Events = append(st.Events, wbEvent{Time: time.Now(), Event: "Schreibversuch", Detail: probe})
	if !ok {
		ui.Warn("Schreibschutz-Probe: %s", probe)
	} else {
		ui.OK("Schreibschutz-Probe: %s", probe)
	}
	if st.Before, err = wbFingerprint(d, full); err != nil {
		return err
	}
	st.Events = append(st.Events, wbEvent{Time: time.Now(), Event: "Fingerabdruck vorher", Detail: fmt.Sprintf("%d Messstellen", len(st.Before))})
	if err := os.MkdirAll(wbStateDir(), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := atomicfile.Write(wbStatePath(dev), b, 0o600); err != nil {
		return err
	}
	ui.Info("Schreibschutz-Protokoll läuft – beim Aufheben (fpt writeblock %s --off) entsteht ein signiertes Protokoll.", dev)
	return nil
}

// wbFinish misst – noch geschützt – erneut und schreibt das signierte Protokoll.
func wbFinish(dev string) (*wbState, error) {
	b, err := os.ReadFile(wbStatePath(dev))
	if err != nil {
		return nil, nil // kein laufendes Protokoll (Schutz z. B. ohne fpt gesetzt)
	}
	var st wbState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("Schreibschutz-Protokoll beschädigt: %v", err)
	}
	d, err := openRead(dev, false)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if ro, err := disk.IsReadOnly(dev); err == nil {
		st.Events = append(st.Events, wbEvent{Time: time.Now(), Event: "Status vor dem Aufheben", Detail: map[bool]string{true: "aktiv", false: "NICHT aktiv"}[ro]})
	}
	if st.After, err = wbFingerprint(d, st.Full); err != nil {
		return nil, err
	}
	st.Unchanged = len(st.After) == len(st.Before) && d.Size() == st.Size
	for i := range st.After {
		if !st.Unchanged || st.After[i] != st.Before[i] {
			st.Unchanged = false
			break
		}
	}
	st.Events = append(st.Events, wbEvent{Time: time.Now(), Event: "Fingerabdruck nachher", Detail: map[bool]string{true: "identisch", false: "ABWEICHEND"}[st.Unchanged]})
	return &st, nil
}

func wbWriteProtocol(st *wbState, d disk.Device, cm certMeta) error {
	p := cert.NewPayload("write-block", "Festplatten-Toolkit", fpt.Version)
	inf := disk.FindInfo(st.Device)
	if inf == nil {
		inf = &disk.Info{Path: st.Device, Model: st.Model, Serial: st.Serial}
	}
	p.Device = deviceSection(d, inf)
	p.Standard = fmt.Sprintf(ui.N("Software-Schreibschutz des Betriebssystems (%s) mit Fingerabdruck vorher/nachher"), st.Method)
	p.Result = "UNVERÄNDERT"
	if !st.Unchanged {
		p.Result = "VERÄNDERT"
	}
	start, end := st.Events[0].Time, time.Now()
	what := fmt.Sprintf("SHA-256 über %d Stellen zu je 1 MiB (Anfang, Ende, gleichmäßig verteilt)", len(st.Before))
	if st.Full {
		what = "SHA-256 über das ganze Laufwerk: " + st.Before[0].SHA256
	}
	p.Summary = []cert.KV{
		{K: "Ergebnis", V: map[bool]string{true: "Laufwerk während des Schreibschutzes unverändert", false: "Laufwerk hat sich verändert – Fingerabdruck weicht ab"}[st.Unchanged]},
		{K: "Geschützt von", V: start.Format("02.01.2006 15:04:05")},
		{K: "Geschützt bis", V: end.Format("02.01.2006 15:04:05")},
		{K: "Verfahren", V: st.Method},
		{K: "Schreibversuch", V: st.Probe},
		{K: "Fingerabdruck", V: what},
	}
	if !st.Full {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Einschränkung"), V: ui.N("Stichproben – für einen vollständigen Nachweis „fpt writeblock GERÄT --full“ oder das Image mit Prüfsumme verwenden")})
	}
	p.Summary = append(p.Summary, cert.KV{K: ui.N("Einschränkung"), V: ui.N("Software-Schreibschutz – ein Hardware-Schreibblocker bleibt die sicherste Wahl")})
	p.Details, _ = json.Marshal(st)
	return writeCert(cm, p)
}

func wbMethod() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows: Datenträgerattribut READ_ONLY (IOCTL_DISK_SET_DISK_ATTRIBUTES)"
	case "linux":
		return "Linux: Kernel-Schreibschutz (BLKROSET) für Laufwerk und Partitionen"
	}
	return runtime.GOOS
}
