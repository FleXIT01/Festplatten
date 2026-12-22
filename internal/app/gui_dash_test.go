package app

import (
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

func fsImage(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "fsx", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Belegung je Dateisystem gegen die Werte von dumpe2fs, xfs_db, btrfs und ntfsinfo.
func TestBelegungDateisysteme(t *testing.T) {
	for _, c := range []struct {
		img      string
		min, max int64
	}{
		{"e4.img.gz", (2048 - 918) * 1024, (2048 - 918) * 1024},
		{"xfs.img.gz", (76800 - 60319) * 4096, (76800 - 60319) * 4096},
		{"btrfs.img.gz", 299008, 299008},
		{"btrfs-zstd.img.gz", 294912, 294912},
		{"ntfs.img.gz", (2047 - 1408) * 4096, (2047 - 1408) * 4096},
		{"fat16.img.gz", 1, 1 << 20},
		{"fat12.img.gz", 1, 1 << 20},
		{"ex.img.gz", 1, 4 << 20},
	} {
		b := fsImage(t, c.img)
		u := usageOf(&memDisk{b}, nil)
		if u.Unknown != 0 || u.Known != int64(len(b)) || u.Used < c.min || u.Used > c.max || u.Used > u.Known {
			t.Errorf("%s: %+v (Image %d Bytes), erwartet belegt %d–%d", c.img, u, len(b), c.min, c.max)
		}
	}
}

// Verschlüsselte und unbekannte Bereiche gelten nie als belegt oder frei.
func TestBelegungUnbekannt(t *testing.T) {
	luks := make([]byte, 4<<20)
	copy(luks, "LUKS\xba\xbe\x00\x02")
	for name, b := range map[string][]byte{"LUKS": luks, "leer": make([]byte, 4<<20)} {
		u := usageOf(&memDisk{b}, nil)
		if u.Used != 0 || u.Known != 0 || u.Unknown != int64(len(b)) {
			t.Errorf("%s: %+v", name, u)
		}
	}
	// MBR mit ext4 (bekannt) und LUKS (unbekannt)
	e4 := fsImage(t, "e4.img.gz")
	d := make([]byte, 1<<20+len(e4)+len(luks))
	copy(d[1<<20:], e4)
	copy(d[1<<20+len(e4):], luks)
	entry := func(i int, start, n int) {
		e := d[446+16*i:]
		e[4] = 0x83
		binary.LittleEndian.PutUint32(e[8:], uint32(start/512))
		binary.LittleEndian.PutUint32(e[12:], uint32(n/512))
	}
	entry(0, 1<<20, len(e4))
	entry(1, 1<<20+len(e4), len(luks))
	d[510], d[511] = 0x55, 0xAA
	u := usageOf(&memDisk{d}, nil)
	if u.Known != int64(len(e4)) || u.Used != (2048-918)*1024 || u.Unknown != int64(len(luks)) || len(u.Reasons) != 1 {
		t.Errorf("gemischt: %+v", u)
	}
}

// HFS+: Kopf wie von mkfs.hfsplus (Blockgröße 4096, 16384 Blöcke, 16120 frei).
func TestBelegungHFS(t *testing.T) {
	b := make([]byte, 1<<20)
	copy(b[1024:], "H+\x00\x04")
	binary.BigEndian.PutUint32(b[1024+40:], 4096)
	binary.BigEndian.PutUint32(b[1024+44:], 16384)
	binary.BigEndian.PutUint32(b[1024+48:], 16120)
	if n, ok := superblockUsed(&memDisk{b}, 0); !ok || n != (16384-16120)*4096 {
		t.Fatalf("HFS+: %d, %v", n, ok)
	}
}

func TestBelegungEingehaengt(t *testing.T) {
	used, total, ok := disk.MountUsage(t.TempDir())
	if !ok || total <= 0 || used < 0 || used > total {
		t.Fatalf("MountUsage: %d von %d, %v", used, total, ok)
	}
	if _, _, ok := disk.MountUsage(filepath.Join(t.TempDir(), "gibt-es-nicht")); ok {
		t.Fatal("MountUsage meldet Belegung für einen fehlenden Ordner")
	}
}

// Kaputte Superblöcke dürfen keine Fantasiewerte liefern.
func TestBelegungKaputterSuperblock(t *testing.T) {
	b := fsImage(t, "e4.img.gz")
	binary.LittleEndian.PutUint32(b[1024+12:], 1<<31) // mehr frei als vorhanden
	if n, ok := superblockUsed(&memDisk{b}, 0); ok {
		t.Fatalf("mehr freie als vorhandene Blöcke akzeptiert: %d", n)
	}
	if _, ok := superblockUsed(&memDisk{make([]byte, 100)}, 0); ok {
		t.Fatal("zu kleines Laufwerk akzeptiert")
	}
}

func TestSmartVerlauf(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FPT_HISTORY", filepath.Join(dir, "auftragsverlauf.jsonl"))
	t0 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	m := func(dev, serial, health string, h int) monSample {
		return monSample{Time: t0.Add(time.Duration(h) * time.Hour), Device: dev, Model: "M", Serial: serial, Health: health, Temperature: 30 + h%5, HealthPct: 100}
	}
	rememberSmart([]monSample{m("/dev/sda", "A", "GUT", 0), m("/dev/sdb", "", "GUT", 0), {}}) // ohne Seriennummer: nicht zuordenbar
	rememberSmart([]monSample{m("/dev/sda", "A", "GUT", 1)})                                  // zu früh
	rememberSmart([]monSample{m("/dev/sda", "A", "WARNUNG", 2)})                              // Zustand geändert: sofort
	rememberSmart([]monSample{m("/dev/sdc", "A", "WARNUNG", 20), m("/dev/sda", "B", "GUT", 20)})
	if n := len(readSmartHist(smartHistPath())); n != 4 {
		t.Fatalf("%d Messungen gespeichert, erwartet 4", n)
	}
	get := func(q string) (out []monSample) {
		w := httptest.NewRecorder()
		(&guiServer{}).smartHistory(w, httptest.NewRequest("GET", "/api/smart-history?"+q, nil))
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out == nil {
			t.Fatalf("Antwort %q: %v", w.Body, err)
		}
		return
	}
	if l := get("model=M&serial=A"); len(l) != 3 || l[2].Device != "/dev/sdc" { // Gerätepfad gewechselt, Laufwerk dasselbe
		t.Fatalf("Verlauf A: %+v", l)
	}
	if l := get("model=M&serial="); len(l) != 0 {
		t.Fatalf("ohne Seriennummer: %+v", l)
	}
	t.Setenv("FPT_HISTORY", "") // Verlauf abgeschaltet
	rememberSmart([]monSample{m("/dev/sda", "A", "FEHLER", 90)})
	if l := get("model=M&serial=A"); len(l) != 0 {
		t.Fatalf("Verlauf trotz Abschaltung: %+v", l)
	}
}

func TestAusduennen(t *testing.T) {
	l := make([]monSample, 1001)
	for i := range l {
		l[i].PowerOnH = int64(i)
	}
	o := thinSamples(l, 200)
	if len(o) != 200 || o[0].PowerOnH != 0 || o[199].PowerOnH != 1000 {
		t.Fatalf("%d Punkte, %d … %d", len(o), o[0].PowerOnH, o[len(o)-1].PowerOnH)
	}
}

// Verschlechterung aus dem Verlauf: nur echte, neue Veränderungen – und nie zwei Platten vermischen.
func TestSmartVerschlechterung(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	m := func(tag, life int, realloc, crc, stunden int64) monSample {
		return monSample{Time: t0.AddDate(0, 0, tag), Model: "M", Serial: "S", Health: "GUT", HealthPct: life, Reallocated: realloc, CRCErrors: crc, PowerOnH: stunden}
	}
	for _, c := range []struct {
		name string
		l    []monSample
		want string
	}{
		{"eine Messung", []monSample{m(0, 90, 5, 5, 1)}, ""},
		{"unverändert", []monSample{m(0, 90, 5, 5, 1), m(50, 88, 5, 5, 2)}, ""},
		{"Lebensdauer", []monSample{m(0, 90, 0, 0, 1), m(30, 85, 0, 0, 2), m(60, 78, 0, 0, 3)}, "life 90>78 @0"},
		{"Lebensdauer unbekannt", []monSample{m(0, -1, 0, 0, 1), m(60, 40, 0, 0, 3)}, ""},
		{"Lebensdauer plötzlich nicht lesbar", []monSample{m(0, 90, 0, 0, 1), m(60, -1, 0, 0, 3)}, ""},
		{"Lebensdauer über Jahre", []monSample{m(0, 90, 0, 0, 1), m(700, 80, 0, 0, 2), m(1000, 78, 0, 0, 3)}, ""},
		{"neue Sektoren", []monSample{m(0, 90, 0, 0, 1), m(40, 90, 0, 0, 2), m(50, 90, 8, 0, 3)}, "realloc 0>8 @40"},
		{"alte Fehler", []monSample{m(0, 90, 0, 0, 1), m(10, 90, 8, 0, 2), m(200, 90, 8, 0, 3)}, ""},
		{"Kabel", []monSample{m(0, 90, 0, 3, 1), m(10, 90, 0, 9, 2)}, "crc 3>9 @0"},
		{"andere Platte im selben Gehäuse", []monSample{m(0, 90, 0, 0, 9000), m(10, 40, 8, 9, 20), m(11, 40, 8, 9, 21)}, ""},
		{"nach Plattenwechsel", []monSample{m(0, 90, 0, 0, 9000), m(10, 40, 8, 9, 20), m(11, 40, 9, 9, 21)}, "realloc 8>9 @10"},
	} {
		var got []string
		for _, x := range smartChanges(c.l) {
			got = append(got, fmt.Sprintf("%s %d>%d @%d", x.Kind, x.From, x.To, int(x.Since.Sub(t0).Hours()/24)))
		}
		if g := strings.Join(got, ", "); g != c.want {
			t.Errorf("%s: %q, erwartet %q", c.name, g, c.want)
		}
	}
}

func TestSmartChangesSchnittstelle(t *testing.T) {
	t.Setenv("FPT_HISTORY", filepath.Join(t.TempDir(), "v.jsonl"))
	t0 := time.Now().Add(-48 * time.Hour)
	rememberSmart([]monSample{{Time: t0, Model: "M", Serial: "A", Health: "GUT", HealthPct: 90}, {Time: t0, Model: "M", Serial: "B", Health: "GUT", HealthPct: 90}})
	rememberSmart([]monSample{{Time: t0.Add(24 * time.Hour), Model: "M", Serial: "A", Health: "GUT", HealthPct: 70}, {Time: t0.Add(24 * time.Hour), Model: "M", Serial: "B", Health: "GUT", HealthPct: 90}})
	w := httptest.NewRecorder()
	(&guiServer{}).smartChangesH(w, httptest.NewRequest("GET", "/api/smart-changes", nil))
	var out []smartChange
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out) != 1 || out[0].Serial != "A" || out[0].To != 70 {
		t.Fatalf("%s %v", w.Body, err)
	}
}
