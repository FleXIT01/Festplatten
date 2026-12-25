package backup

import (
	"bytes"
	"crypto/sha256"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

func init() { kdfTime, kdfMem = 1, 64 } // Tests schnell

type memDev struct {
	b       []byte
	failAt  int64 // Lesefehler bei diesem Offset (-1 = aus)
	reads   atomic.Int32
	onReads func(int)
}

func (m *memDev) ReadAt(p []byte, off int64) (int, error) {
	n := int(m.reads.Add(1))
	if f := m.onReads; f != nil {
		f(n)
	}
	if m.failAt >= 0 && off <= m.failAt && m.failAt < off+int64(len(p)) {
		return 0, os.ErrInvalid
	}
	return copy(p, m.b[off:]), nil
}
func (m *memDev) WriteAt(p []byte, off int64) (int, error) { return copy(m.b[off:], p), nil }
func (m *memDev) Size() int64                              { return int64(len(m.b)) }
func (m *memDev) SectorSize() int                          { return 512 }
func (m *memDev) PhysicalSectorSize() int                  { return 512 }
func (m *memDev) Sync() error                              { return nil }
func (m *memDev) Close() error                             { return nil }
func (m *memDev) Path() string                             { return "mem" }
func (m *memDev) IsFile() bool                             { return true }
func (m *memDev) Direct() bool                             { return false }
func (m *memDev) Fd() uintptr                              { return 0 }

var _ disk.Device = (*memDev)(nil)

func testData(size int, seed int64) []byte {
	b := make([]byte, size)
	r := rand.New(rand.NewSource(seed))
	// gemischt: zufällig, komprimierbar, Nullen
	for off := 0; off < size; off += 64 << 10 {
		end := off + 64<<10
		if end > size {
			end = size
		}
		switch (off / (64 << 10)) % 4 {
		case 0:
			r.Read(b[off:end])
		case 1:
			for i := off; i < end; i++ {
				b[i] = byte("fpt sicherung "[i%14])
			}
		case 2: // Nullen
		case 3:
			r.Read(b[off:end])
		}
	}
	return b
}

func readAll(t *testing.T, d disk.Device) []byte {
	t.Helper()
	out := make([]byte, d.Size())
	// in ungeraden Stücken lesen (prüft Blockgrenzen)
	for off := int64(0); off < d.Size(); {
		n := int64(77777)
		if off+n > d.Size() {
			n = d.Size() - off
		}
		if _, err := d.ReadAt(out[off:off+n], off); err != nil {
			t.Fatal(err)
		}
		off += n
	}
	return out
}

func roundtrip(t *testing.T, pw string) {
	dir := t.TempDir()
	r, err := Init(dir, pw, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	src := &memDev{b: testData(3<<20+12345, 1), failAt: -1}
	s1, err := r.Run(src, Options{Source: "/dev/test"})
	if err != nil {
		t.Fatal(err)
	}
	if s1.Stats.NewChunks == 0 || s1.Stats.ZeroBytes == 0 {
		t.Fatalf("Statistik unplausibel: %+v", s1.Stats)
	}
	// zweiter Lauf mit kleiner Änderung: fast alles wiederverwendet
	copy(src.b[1<<20:], []byte("GEÄNDERT"))
	orig2 := append([]byte(nil), src.b...)
	s2, err := r.Run(src, Options{Source: "/dev/test", Note: "zweiter"})
	if err != nil {
		t.Fatal(err)
	}
	if s2.Stats.NewChunks != 1 {
		t.Fatalf("nach Änderung von 8 Byte %d neue Blöcke statt 1", s2.Stats.NewChunks)
	}
	// neu öffnen (Kennwort!) und beide Stände vergleichen
	r2, err := Open(dir, pw)
	if err != nil {
		t.Fatal(err)
	}
	all, err := r2.Snapshots()
	if err != nil || len(all) != 2 {
		t.Fatalf("Stände: %v %d", err, len(all))
	}
	got := readAll(t, r2.OpenDevice(all[1]))
	if !bytes.Equal(got, orig2) {
		for i := range got {
			if got[i] != orig2[i] {
				t.Fatalf("zweiter Stand weicht ab bei %d (Block %d, id %q)", i, i/(64<<10), all[1].Blocks[i/(64<<10)])
			}
		}
	}
	first := readAll(t, r2.OpenDevice(all[0]))
	if bytes.Equal(first, orig2) || !bytes.Equal(first[:1<<20], orig2[:1<<20]) {
		t.Fatal("erster Stand falsch")
	}
	last, inside := int64(0), int32(0)
	res, err := r2.Check(true, func(done, total int64) { // Meldungen kommen einzeln und der Reihe nach
		if atomic.AddInt32(&inside, 1) != 1 || done != last+1 || done > total {
			t.Errorf("Meldung %d nach %d (von %d) oder gleichzeitig", done, last, total)
		}
		last = done
		time.Sleep(10 * time.Microsecond)
		atomic.AddInt32(&inside, -1)
	}, nil)
	if err != nil || !res.OK() {
		t.Fatalf("Prüfung: %v %+v", err, res)
	}
}

func TestSicherungRundlauf(t *testing.T)               { roundtrip(t, "") }
func TestSicherungRundlaufVerschluesselt(t *testing.T) { roundtrip(t, "geheim!") }

func TestSicherungFalschesKennwort(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(dir, "richtig", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, "falsch"); err != ErrPassword {
		t.Fatalf("falsches Kennwort: %v", err)
	}
	if _, err := Open(dir, ""); err != ErrPassword {
		t.Fatalf("ohne Kennwort: %v", err)
	}
}

func TestSicherungVerschluesseltKeinKlartext(t *testing.T) {
	dir := t.TempDir()
	r, _ := Init(dir, "pw", 64<<10)
	b := bytes.Repeat([]byte("STRENG-GEHEIMER-INHALT "), 20000)
	if _, err := r.Run(&memDev{b: b, failAt: -1}, Options{Source: "geheim-quelle"}); err != nil {
		t.Fatal(err)
	}
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if fi.IsDir() {
			return nil
		}
		c, _ := os.ReadFile(p)
		if bytes.Contains(c, []byte("STRENG-GEHEIM")) || bytes.Contains(c, []byte("geheim-quelle")) {
			t.Errorf("Klartext in %s", p)
		}
		return nil
	})
	// Blocknamen verraten den Inhalt nicht (kein reines SHA-256)
	plain := sha256.Sum256(b[:64<<10])
	if r.Has(string(plain[:])) {
		t.Error("Blockname ist SHA-256 des Klartexts")
	}
}

func TestSicherungNurBelegt(t *testing.T) {
	dir := t.TempDir()
	r, _ := Init(dir, "", 64<<10)
	src := &memDev{b: testData(1<<20, 2), failAt: -1}
	// Bereich 256K–768K frei, Teilbereich im ersten Block ebenfalls frei
	unused := [][2]int64{{256 << 10, 512 << 10}, {1000, 3000}}
	s, err := r.Run(src, Options{Source: "x", Unused: unused})
	if err != nil {
		t.Fatal(err)
	}
	if s.Stats.SkipBytes != 512<<10 {
		t.Fatalf("übersprungen %d", s.Stats.SkipBytes)
	}
	d := r.OpenDevice(s)
	ur := d.UnusedRanges()
	if len(ur) != 1 || ur[0] != [2]int64{256 << 10, 512 << 10} {
		t.Fatalf("UnusedRanges %v", ur)
	}
	got := readAll(t, d)
	want := append([]byte(nil), src.b...)
	zeroUnused(normalize(unused), want, 0)
	if !bytes.Equal(got, want) {
		t.Fatal("Inhalt weicht ab")
	}
}

func TestSicherungAbbruchUndWeiter(t *testing.T) {
	dir := t.TempDir()
	r, _ := Init(dir, "", 64<<10)
	src := &memDev{b: testData(4<<20, 3), failAt: -1}
	var stop atomic.Bool
	src.onReads = func(n int) {
		if n == 20 {
			stop.Store(true)
		}
	}
	if _, err := r.Run(src, Options{Source: "x", Stop: stop.Load, Workers: 2}); err != ErrStopped {
		t.Fatalf("Abbruch: %v", err)
	}
	if all, _ := r.Snapshots(); len(all) != 0 {
		t.Fatal("abgebrochener Lauf darf keinen Stand hinterlassen")
	}
	before, _ := r.RepoUsage()
	if before == 0 {
		t.Fatal("keine Blöcke vor dem Abbruch gespeichert")
	}
	src.onReads = nil
	s, err := r.Run(src, Options{Source: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Stats.ReusedBytes == 0 {
		t.Fatal("zweiter Lauf hat Blöcke des abgebrochenen Laufs nicht wiederverwendet")
	}
	if !bytes.Equal(readAll(t, r.OpenDevice(s)), src.b) {
		t.Fatal("Inhalt weicht ab")
	}
}

func TestSicherungLesefehlerBricht(t *testing.T) {
	dir := t.TempDir()
	r, _ := Init(dir, "", 64<<10)
	src := &memDev{b: testData(1<<20, 4), failAt: 300 << 10}
	if _, err := r.Run(src, Options{Source: "x", ReadRetries: 1}); err == nil || !strings.Contains(err.Error(), "rescue") {
		t.Fatalf("Lesefehler: %v", err)
	}
	if all, _ := r.Snapshots(); len(all) != 0 {
		t.Fatal("Stand trotz Lesefehler")
	}
}

func TestSicherungBeschaedigungErkannt(t *testing.T) {
	for _, pw := range []string{"", "pw"} {
		dir := t.TempDir()
		r, _ := Init(dir, pw, 64<<10)
		src := &memDev{b: testData(1<<20, 5), failAt: -1}
		s, err := r.Run(src, Options{Source: "x"})
		if err != nil {
			t.Fatal(err)
		}
		var victim, gone string
		for _, id := range s.Blocks {
			if len(id) == 64 {
				if victim == "" {
					victim = id
				} else if id != victim {
					gone = id
					break
				}
			}
		}
		p := r.chunkPath(victim)
		c, _ := os.ReadFile(p)
		c[len(c)/2] ^= 1
		os.WriteFile(p, c, 0o644)
		os.Remove(r.chunkPath(gone))
		res, _ := r.Check(false, nil, nil)
		if len(res.Missing) != 1 || len(res.Damaged) != 0 {
			t.Fatalf("Schnellprüfung: %+v", res)
		}
		res, _ = r.Check(true, nil, nil)
		if len(res.Missing) != 1 || len(res.Damaged) != 1 || len(res.Affected) != 1 {
			t.Fatalf("Vollprüfung: %+v", res)
		}
		buf := make([]byte, 1<<20)
		if _, err := r.OpenDevice(s).ReadAt(buf, 0); err == nil {
			t.Fatal("beschädigter Block wurde gelesen")
		}
	}
}

func TestSicherungAufbewahrenUndAufraeumen(t *testing.T) {
	dir := t.TempDir()
	r, _ := Init(dir, "", 64<<10)
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	src := &memDev{b: testData(512<<10, 6), failAt: -1}
	for d := 0; d < 40; d++ {
		src.b[d*1000] ^= 0xff // jeder Stand etwas anders
		s, err := r.Run(src, Options{Source: "x"})
		if err != nil {
			t.Fatal(err)
		}
		// Zeitpunkt künstlich setzen
		os.Remove(filepath.Join(r.snapDir(), s.Name+snapExt))
		s.Time = base.AddDate(0, 0, d).UTC().Format(time.RFC3339)
		s.Name = ""
		if err := r.SaveSnapshot(s); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := r.Snapshots()
	keep, drop := Retention{Last: 2, Daily: 7, Weekly: 4, Monthly: 3}.Apply(all)
	if len(keep)+len(drop) != 40 || len(keep) < 7 || len(keep) > 14 {
		t.Fatalf("behalten %d, löschen %d", len(keep), len(drop))
	}
	if keep[len(keep)-1] != all[len(all)-1] {
		t.Fatal("neuester Stand muss bleiben")
	}
	for _, s := range drop {
		if err := r.DeleteSnapshot(s.Name); err != nil {
			t.Fatal(err)
		}
	}
	n, _, err := r.GC(false)
	if err != nil || n == 0 {
		t.Fatalf("GC: %d %v", n, err)
	}
	res, _ := r.Check(true, nil, nil)
	if !res.OK() {
		t.Fatalf("nach Aufräumen beschädigt: %+v", res)
	}
	for _, s := range keep {
		if _, err := r.OpenDevice(s).ReadAt(make([]byte, 512<<10), 0); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSicherungSperre(t *testing.T) {
	dir := t.TempDir()
	r, _ := Init(dir, "", 0)
	un, err := r.Lock("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Lock("b"); err == nil {
		t.Fatal("doppelte Sperre")
	}
	un()
	un2, err := r.Lock("c")
	if err != nil {
		t.Fatal(err)
	}
	un2()
	// verwaiste Sperre
	os.WriteFile(filepath.Join(dir, "sperre"), []byte("{}"), 0o644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "sperre"), old, old)
	un3, err := r.Lock("d")
	if err != nil {
		t.Fatalf("verwaiste Sperre: %v", err)
	}
	un3()
}

func TestSicherungSchema(t *testing.T) {
	dir := t.TempDir()
	r, _ := Init(dir, "", 64<<10)
	src := &memDev{b: testData(300<<10, 7), failAt: -1}
	s, _ := r.Run(src, Options{Source: "x"})
	for _, spec := range []string{"sicherung:" + dir, "backup:" + dir + "@" + s.Name, "sicherung:" + dir + "@1", "sicherung:" + dir + "@neuester"} {
		d, err := disk.Open(spec, disk.OpenOptions{})
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if !bytes.Equal(readAll(t, d), src.b) {
			t.Fatalf("%s: Inhalt", spec)
		}
	}
	if _, err := disk.Open("sicherung:"+dir, disk.OpenOptions{Write: true}); err == nil {
		t.Fatal("Schreiben auf Sicherung erlaubt")
	}
	if _, err := disk.Open("sicherung:"+dir+"@9", disk.OpenOptions{}); err == nil {
		t.Fatal("Stand 9 gibt es nicht")
	}
}

func FuzzSicherungStand(f *testing.F) {
	dir := f.TempDir()
	r, _ := Init(dir, "", 64<<10)
	s, _ := r.Run(&memDev{b: testData(200<<10, 8), failAt: -1}, Options{Source: "x"})
	seed, _ := os.ReadFile(filepath.Join(r.snapDir(), s.Name+snapExt))
	f.Add(seed)
	f.Fuzz(func(t *testing.T, b []byte) {
		os.WriteFile(filepath.Join(r.snapDir(), "f"+snapExt), b, 0o644)
		if s, err := r.LoadSnapshot("f"); err == nil {
			d := r.OpenDevice(s)
			buf := make([]byte, 4096)
			for off := int64(0); off < d.Size() && off < 1<<20; off += 64 << 10 {
				d.ReadAt(buf, off)
			}
		}
	})
}
