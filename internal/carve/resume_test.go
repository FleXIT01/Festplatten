package carve

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// resumeDisk: 160 MiB mit Fotos, MP3 und PDF über das ganze Laufwerk verteilt.
func resumeDisk(t *testing.T) *testutil.MemDisk {
	m := testutil.NewMemDisk(160 << 20)
	jpg := testJPEG(t, 700, 500)
	mp3 := mp3Frames(400)
	pdf := pdfDoc(30000, false)
	for i, o := 0, int64(1<<20); o+int64(len(jpg)) < int64(len(m.Data)); i, o = i+1, o+(5<<20)+int64(i%7)*4096 {
		switch i % 3 {
		case 0:
			copy(m.Data[o:], jpg)
		case 1:
			copy(m.Data[o:], mp3)
		default:
			copy(m.Data[o:], pdf)
		}
	}
	return m
}

func resumeFormats() []Format { return FormatByExt([]string{"jpg", "mp3", "pdf"}) }

// summary: Funde ohne Ordnerpfad, damit Läufe in verschiedenen Ordnern vergleichbar sind.
func summary(st *Stats) string {
	var b strings.Builder
	for _, f := range st.Files {
		fmt.Fprintf(&b, "%d %d %s %s %s %s\n", f.Offset, f.Size, f.Ext, f.Health, filepath.Base(f.Path), f.SHA256)
	}
	return b.String()
}

func reportBody(t *testing.T, dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "fpt-carve-bericht.csv"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), dir, "DIR")
}

// goneDev: Sobald ein Lesezugriff die Stelle at erreicht, gilt das Laufwerk als abgezogen und
// liefert ab Offset from nichts mehr. Der Auslöser hängt an der Leseposition, nicht an der
// zeitlichen Reihenfolge von Fundmeldungen – so ist der Test auf jedem Rechner gleich.
type goneDev struct {
	*testutil.MemDisk
	at   int64
	from int64
	gone *int32
	mu   sync.Mutex
	fail int64 // kleinste Stelle, an der ein Lesen wirklich scheiterte (0: keine)
}

func (d *goneDev) ReadAt(p []byte, off int64) (int, error) {
	if d.at > 0 && off >= d.at {
		atomic.CompareAndSwapInt32(d.gone, 0, 1)
	}
	if atomic.LoadInt32(d.gone) != 0 && off+int64(len(p)) > d.from {
		at := off
		if at < d.from {
			at = d.from
		}
		d.mu.Lock()
		if d.fail == 0 || at < d.fail {
			d.fail = at
		}
		d.mu.Unlock()
		return 0, errors.New("E/A-Fehler (Gerät entfernt)")
	}
	return d.MemDisk.ReadAt(p, off)
}

func TestCarveResume(t *testing.T) {
	m := resumeDisk(t)
	refDir := t.TempDir()
	ref, err := Run(m, Options{OutDir: refDir, Formats: resumeFormats()})
	if err != nil {
		t.Fatal(err)
	}
	if len(ref.Files) < 25 {
		t.Fatalf("nur %d Funde", len(ref.Files))
	}
	if _, _, ok := Unfinished(refDir); ok {
		t.Fatal("nach vollständigem Lauf liegt noch ein Stand")
	}
	want, wantReport := summary(ref), reportBody(t, refDir)

	t.Run("angehalten", func(t *testing.T) {
		dir := t.TempDir()
		var stop int32
		st, err := Run(m, Options{OutDir: dir, Formats: stopAt(resumeFormats(), 40<<20, &stop), Stop: &stop})
		if err != nil || !st.Unfinished {
			t.Fatalf("err %v, unfertig %v", err, st.Unfinished)
		}
		next, _, ok := Unfinished(dir)
		if !ok || next <= 0 || next >= int64(len(m.Data)) {
			t.Fatalf("Stand %d %v", next, ok)
		}
		t.Logf("angehalten bei %d MiB nach %d Funden", next>>20, len(st.Files))
		// ohne --resume nicht überschreiben
		if _, err := Run(m, Options{OutDir: dir, Formats: resumeFormats()}); !errors.Is(err, ErrUnfinished) {
			t.Fatalf("erwartet ErrUnfinished, war %v", err)
		}
		// andere Einstellungen werden abgelehnt
		if _, err := Run(m, Options{OutDir: dir, Formats: FormatByExt([]string{"jpg"}), Resume: true}); err == nil {
			t.Fatal("andere Typen beim Fortsetzen angenommen")
		}
		// anderes Laufwerk wird abgelehnt
		other := resumeDisk(t)
		other.Data[100] ^= 1
		if _, err := Run(other, Options{OutDir: dir, Formats: resumeFormats(), Resume: true}); err == nil {
			t.Fatal("anderes Laufwerk beim Fortsetzen angenommen")
		}
		// Absturz nach dem Stand: Zeilen hinter dem Stand gelten nicht
		f, _ := os.OpenFile(filepath.Join(dir, journalFile), os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString("999,1,jpg,X,,kaputt,00\n123")
		f.Close()
		st2, err := Run(m, Options{OutDir: dir, Formats: resumeFormats(), Resume: true})
		if err != nil {
			t.Fatal(err)
		}
		if st2.Resumed != next {
			t.Fatalf("fortgesetzt bei %d statt %d", st2.Resumed, next)
		}
		if got := summary(st2); got != want {
			t.Fatalf("Funde nach Fortsetzen weichen ab:\n%s\nerwartet:\n%s", got, want)
		}
		if got := strings.ReplaceAll(reportBody(t, dir), dir, "DIR"); got != wantReport {
			t.Fatalf("Bericht weicht ab:\n%s\nerwartet:\n%s", got, wantReport)
		}
		if _, _, ok := Unfinished(dir); ok {
			t.Fatal("Stand nach Abschluss nicht entfernt")
		}
		if _, err := os.Stat(filepath.Join(dir, journalFile)); !os.IsNotExist(err) {
			t.Fatal("Fundliste nach Abschluss nicht entfernt")
		}
	})

	t.Run("Stick abgezogen", func(t *testing.T) {
		dir := t.TempDir()
		var gone int32
		d := &goneDev{MemDisk: m, at: 64 << 20, from: 70<<20 + 12345, gone: &gone}
		st, err := Run(d, Options{OutDir: dir, Formats: resumeFormats()})
		if !errors.Is(err, ErrDeviceGone) {
			t.Fatalf("erwartet ErrDeviceGone, war %v", err)
		}
		if st.Scanned >= int64(len(m.Data)) {
			t.Fatal("Lauf mit Nullen zu Ende gebracht")
		}
		next, _, ok := Unfinished(dir)
		if !ok || d.fail != d.from || next > d.from {
			t.Fatalf("Stand %d hinter der ersten unlesbaren Stelle %d", next, d.fail)
		}
		t.Logf("abgezogen: Stand bei %d MiB, %d Funde bis dahin, Fehler: %v", next>>20, len(st.Files), err)
		atomic.StoreInt32(&gone, 0) // wieder angesteckt
		d.at = 0
		st2, err := Run(d, Options{OutDir: dir, Formats: resumeFormats(), Resume: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := summary(st2); got != want {
			t.Fatalf("Funde nach Fortsetzen weichen ab:\n%s\nerwartet:\n%s", got, want)
		}
	})

	t.Run("neu beginnen", func(t *testing.T) {
		dir := t.TempDir()
		var stop int32 = 0
		n := 0
		Run(m, Options{OutDir: dir, Formats: resumeFormats(), Stop: &stop, OnFound: func(Found) {
			if n++; n == 3 {
				atomic.StoreInt32(&stop, 1)
			}
		}})
		st, err := Run(m, Options{OutDir: dir, Formats: resumeFormats(), Restart: true})
		if err != nil || summary(st) != want {
			t.Fatalf("Neubeginn: %v", err)
		}
		if _, err := Run(m, Options{OutDir: t.TempDir(), Formats: resumeFormats(), Resume: true}); err == nil {
			t.Fatal("Fortsetzen ohne Stand angenommen")
		}
	})
}

// Lässt sich der Bericht nicht schreiben, müssen Stand und Fundliste bleiben – sonst wäre die Liste
// der Funde nach stundenlanger Suche weg.
func TestCarveReportFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "fpt-carve-bericht.csv"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := Run(resumeDisk(t), Options{OutDir: dir, Formats: resumeFormats()})
	if err != nil || len(st.Files) == 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if st.ReportError == "" {
		t.Error("fehlender Bericht nicht gemeldet")
	}
	os.Remove(filepath.Join(dir, "fpt-carve-bericht.csv"))
	st2, err := Run(resumeDisk(t), Options{OutDir: dir, Formats: resumeFormats(), Resume: true})
	if err != nil || summary(st2) != summary(st) || st2.ReportError != "" {
		t.Fatalf("Bericht nicht nachgeholt: %+v %v", st2, err)
	}
	if n := strings.Count(reportBody(t, dir), "\n"); n < len(st.Files) {
		t.Errorf("Bericht hat nur %d Zeilen für %d Funde", n, len(st.Files))
	}
}

// Auch ein Absturz gleich nach dem Start lässt sich fortsetzen.
func TestCarveStateFromStart(t *testing.T) {
	dir, src := t.TempDir(), &testutil.MemDisk{Data: make([]byte, 4<<20)}
	r, err := newRun(src, Options{OutDir: dir, Start: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r.jr.close() // abgestürzt
	if next, _, ok := Unfinished(dir); !ok || next != 1<<20 {
		t.Fatalf("Stand: %d, %t", next, ok)
	}
	if _, err := Run(src, Options{OutDir: dir, Start: 1 << 20, Resume: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := Unfinished(dir); ok {
		t.Fatal("Stand nach dem Ende noch da")
	}
}

// Abgestürzt, als schon alles fertig war: --resume muss das sagen, statt einen fehlenden Stand zu bemängeln.
func TestResumeAfterFinish(t *testing.T) {
	src, dir := &testutil.MemDisk{Data: make([]byte, 1<<20)}, t.TempDir()
	o := Options{OutDir: dir, Formats: resumeFormats()}
	if _, err := Run(src, o); err != nil {
		t.Fatal(err)
	}
	o.Resume = true
	if _, err := Run(src, o); !errors.Is(err, ErrFinished) {
		t.Fatalf("fertiger Lauf: %v", err)
	}
	// Ein unlesbarer Stand ist kein fertiger Lauf
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(src, o); err == nil || errors.Is(err, ErrFinished) {
		t.Fatalf("kaputter Stand: %v", err)
	}
	// Ohne Bericht war nie etwas fertig
	o.OutDir = t.TempDir()
	if _, err := Run(src, o); err == nil || errors.Is(err, ErrFinished) {
		t.Fatalf("leerer Ordner: %v", err)
	}
}
