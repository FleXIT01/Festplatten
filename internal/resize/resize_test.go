package resize

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
)

// fakeTools tut nichts – für Tests, die nur Verschieben und Tabelle prüfen.
type fakeTools struct{ calls []string }

func (f *fakeTools) MinSize(fs string, r Region) (int64, error) { return 1 << 20, nil }
func (f *fakeTools) Shrink(fs string, r Region, n int64) error {
	f.calls = append(f.calls, "shrink")
	return nil
}
func (f *fakeTools) Grow(fs string, r Region) error  { f.calls = append(f.calls, "grow"); return nil }
func (f *fakeTools) Check(fs string, r Region) error { f.calls = append(f.calls, "check"); return nil }

const mib = 1 << 20

// mkImage legt eine Image-Datei mit GPT nach sfdisk-Skript an.
func mkImage(t *testing.T, size int64, script string) string {
	t.Helper()
	if _, err := exec.LookPath("sfdisk"); err != nil {
		t.Skip("sfdisk fehlt")
	}
	img := filepath.Join(t.TempDir(), "disk.img")
	f, err := os.Create(img)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(size)
	f.Close()
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sfdisk: %v\n%s", err, out)
	}
	return img
}

func openRW(t *testing.T, img string) disk.Device {
	t.Helper()
	d, err := disk.Open(img, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func fillRandom(t *testing.T, img string, off, n int64) []byte {
	t.Helper()
	b := make([]byte, n)
	rand.Read(b)
	f, err := os.OpenFile(img, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt(b, off); err != nil {
		t.Fatal(err)
	}
	return b
}

func readAt(t *testing.T, img string, off, n int64) []byte {
	t.Helper()
	f, err := os.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b := make([]byte, n)
	if _, err := f.ReadAt(b, off); err != nil {
		t.Fatal(err)
	}
	return b
}

func plan(t *testing.T, img string, wants ...Want) *Plan {
	t.Helper()
	d := openRW(t, img)
	defer d.Close()
	tb, err := part.Read(d)
	if err != nil {
		t.Fatal(err)
	}
	pl, err := NewPlan(img, d.Size(), tb, wants, nil)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

// TestMoveEveryCrashPoint: verschiebt nach links und nach rechts (auch überlappend) und bricht nach jedem
// einzelnen Stück ab; nach dem Fortsetzen müssen die Daten bitgleich an der neuen Stelle stehen.
func TestMoveEveryCrashPoint(t *testing.T) {
	cases := []struct {
		name   string
		script string
		want   Want
		from   int64
	}{
		{"links", "label: gpt\nstart=6MiB, size=5MiB\n", Want{Index: 1, Start: 1 * mib / 512}, 6 * mib},
		{"links-ueberlappend", "label: gpt\nstart=2MiB, size=5MiB\n", Want{Index: 1, Start: 1 * mib / 512}, 2 * mib},
		{"rechts-ueberlappend", "label: gpt\nstart=1MiB, size=5MiB\n", Want{Index: 1, Start: 2 * mib / 512}, 1 * mib},
		{"rechts", "label: gpt\nstart=1MiB, size=5MiB\n", Want{Index: 1, Start: 9 * mib / 512}, 1 * mib},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := mkImage(t, 16*mib, c.script)
			data := fillRandom(t, base, c.from, 5*mib)
			orig, _ := os.ReadFile(base)
			pl := plan(t, base, c.want)
			// Anzahl Stücke ermitteln: ohne Abbruch laufen lassen
			for stop := 1; ; stop++ {
				os.WriteFile(base, orig, 0o600)
				j := filepath.Join(t.TempDir(), "j.json")
				d := openRW(t, base)
				err := Run(d, pl, Options{Journal: j, Verify: true, Tools: &fakeTools{}, StopAfter: stop})
				d.Close()
				finished := err == nil
				if err != nil && err != ErrStopped {
					t.Fatalf("Abbruch nach %d: %v", stop, err)
				}
				if !finished {
					d = openRW(t, base)
					if err := Resume(d, Options{Journal: j, Verify: true, Tools: &fakeTools{}}); err != nil {
						t.Fatalf("Fortsetzen nach %d Stücken: %v", stop, err)
					}
					d.Close()
				}
				got := readAt(t, base, int64(c.want.Start)*512, 5*mib)
				if !bytes.Equal(got, data) {
					t.Fatalf("Abbruch nach %d Stücken: Daten weichen ab", stop)
				}
				d = openRW(t, base)
				tb, err := part.Read(d)
				d.Close()
				if err != nil || tb.Partitions[0].StartLBA != c.want.Start || tb.Partitions[0].Sectors() != 5*mib/512 {
					t.Fatalf("Tabelle nach Abbruch %d: %+v %v", stop, tb, err)
				}
				if st, err := ReadJournal(j); err != nil || !st.Finished {
					t.Fatalf("Journal nicht abgeschlossen: %+v %v", st, err)
				}
				if finished {
					if stop < 2 && c.name != "links" {
						t.Fatalf("zu wenige Stücke (%d) – der Test prüft keine Abbrüche", stop)
					}
					return
				}
			}
		})
	}
}

func TestPlanRejects(t *testing.T) {
	img := mkImage(t, 32*mib, "label: gpt\nstart=1MiB, size=8MiB\nstart=10MiB, size=4MiB\n")
	d := openRW(t, img)
	defer d.Close()
	tb, _ := part.Read(d)
	bad := []struct {
		w    []Want
		want string
	}{
		{[]Want{{Index: 3, Start: 2048}}, "gibt es nicht"},
		{[]Want{{Index: 2, Start: 5 * mib / 512}}, "überschneiden"},
		{[]Want{{Index: 2, Start: 20*mib/512 + 1}}, "ausgerichtet"},
		{[]Want{{Index: 2, Start: 30 * mib / 512}}, "außerhalb"},
		{[]Want{{Index: 1, Sectors: 4 * mib / 512}}, "nicht verkleinern"},
		{[]Want{{Index: 1}}, "nichts zu tun"},
		// Tausch: 1 nach hinten, 2 nach vorn – blockiert sich gegenseitig
		{[]Want{{Index: 1, Start: 6 * mib / 512}, {Index: 2, Start: 1 * mib / 512}}, "blockieren"},
	}
	for _, b := range bad {
		_, err := NewPlan(img, d.Size(), tb, b.w, nil)
		if err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%+v: Fehler %v, erwartet %q", b.w, err, b.want)
		}
	}
}

// TestMoveOrderAvoidsBlocking: zwei Partitionen werden beide nach links geschoben; die zweite kann erst,
// wenn die erste Platz gemacht hat.
func TestMoveOrderAvoidsBlocking(t *testing.T) {
	img := mkImage(t, 32*mib, "label: gpt\nstart=4MiB, size=4MiB\nstart=8MiB, size=4MiB\n")
	d1 := fillRandom(t, img, 4*mib, 4*mib)
	d2 := fillRandom(t, img, 8*mib, 4*mib)
	pl := plan(t, img, Want{Index: 1, Start: 1 * mib / 512}, Want{Index: 2, Start: 5 * mib / 512})
	if len(pl.Steps) != 2 || pl.Steps[0].Index != 1 || pl.Steps[1].Index != 2 {
		t.Fatalf("Reihenfolge: %+v", pl.Steps)
	}
	d := openRW(t, img)
	if err := Run(d, pl, Options{Verify: true, Tools: &fakeTools{}}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if !bytes.Equal(readAt(t, img, 1*mib, 4*mib), d1) || !bytes.Equal(readAt(t, img, 5*mib, 4*mib), d2) {
		t.Fatal("Daten weichen ab")
	}
}

func TestRunRefusesChangedTable(t *testing.T) {
	img := mkImage(t, 32*mib, "label: gpt\nstart=4MiB, size=4MiB\n")
	pl := plan(t, img, Want{Index: 1, Start: 1 * mib / 512})
	cmd := exec.Command("sfdisk", "-q", "--no-reread", img)
	cmd.Stdin = strings.NewReader("label: gpt\nstart=4MiB, size=5MiB\n")
	cmd.Run()
	d := openRW(t, img)
	defer d.Close()
	err := Run(d, pl, Options{Tools: &fakeTools{}})
	if err == nil {
		t.Fatal("geänderte Tabelle nicht erkannt")
	}
}

// TestFixBootExFATAndFAT: nach dem Verschieben stimmen „hidden sectors“ (FAT32) bzw. PartitionOffset und
// Bootprüfsumme (exFAT); fsck.* muss das Ergebnis akzeptieren.
func TestFixBootExFATAndFAT(t *testing.T) {
	for _, fs := range []struct{ mkfs, fsck string }{{"mkfs.exfat", "fsck.exfat"}, {"mkfs.vfat", "fsck.fat"}} {
		t.Run(fs.mkfs, func(t *testing.T) {
			for _, tool := range []string{fs.mkfs, fs.fsck} {
				if _, err := exec.LookPath(tool); err != nil {
					t.Skip(tool + " fehlt")
				}
			}
			img := mkImage(t, 64*mib, "label: gpt\nstart=8MiB, size=40MiB\n")
			part1 := filepath.Join(t.TempDir(), "p.img")
			os.WriteFile(part1, make([]byte, 40*mib), 0o600)
			args := []string{part1}
			if fs.mkfs == "mkfs.vfat" {
				args = []string{"-F", "32", "-h", "16384", part1}
			}
			if out, err := exec.Command(fs.mkfs, args...).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", fs.mkfs, err, out)
			}
			pb, _ := os.ReadFile(part1)
			if fs.mkfs == "mkfs.exfat" {
				binary.LittleEndian.PutUint64(pb[0x40:], 16384)
				binary.LittleEndian.PutUint64(pb[12*512+0x40:], 16384)
				fixChecksumForTest(pb)
			}
			f, _ := os.OpenFile(img, os.O_WRONLY, 0)
			f.WriteAt(pb, 8*mib)
			f.Close()
			pl := plan(t, img, Want{Index: 1, Start: 1 * mib / 512})
			d := openRW(t, img)
			tl := &fakeTools{}
			if err := Run(d, pl, Options{Verify: true, Tools: tl}); err != nil {
				t.Fatal(err)
			}
			d.Close()
			moved := readAt(t, img, 1*mib, 40*mib)
			if fs.mkfs == "mkfs.exfat" {
				if v := binary.LittleEndian.Uint64(moved[0x40:]); v != 2048 {
					t.Fatalf("PartitionOffset %d statt 2048", v)
				}
				if v := binary.LittleEndian.Uint64(moved[12*512+0x40:]); v != 2048 {
					t.Fatalf("Sicherung: PartitionOffset %d statt 2048", v)
				}
			} else {
				if v := binary.LittleEndian.Uint32(moved[0x1C:]); v != 2048 {
					t.Fatalf("hidden sectors %d statt 2048", v)
				}
				if v := binary.LittleEndian.Uint32(moved[6*512+0x1C:]); v != 2048 {
					t.Fatalf("Sicherungs-Bootsektor: hidden sectors %d statt 2048", v)
				}
			}
			out := filepath.Join(t.TempDir(), "check.img")
			os.WriteFile(out, moved, 0o600)
			if o, err := exec.Command(fs.fsck, "-n", out).CombinedOutput(); err != nil {
				t.Fatalf("%s meldet Fehler nach dem Verschieben: %v\n%s", fs.fsck, err, o)
			}
		})
	}
}

func fixChecksumForTest(b []byte) {
	for _, r := range []int{0, 12} {
		sum := exfatBootChecksum(b[r*512:r*512+11*512], 512)
		for i := 0; i < 512; i += 4 {
			binary.LittleEndian.PutUint32(b[(r+11)*512+i:], sum)
		}
	}
}

// TestMoveProgressNeverExceedsTotal: das letzte, kürzere Stück darf die Anzeige nicht über 100 % treiben.
func TestMoveProgressNeverExceedsTotal(t *testing.T) {
	img := mkImage(t, 16*mib, "label: gpt\nstart=1MiB, size=5MiB\n")
	fillRandom(t, img, 1*mib, 5*mib)
	pl := plan(t, img, Want{Index: 1, Start: 3 * mib / 512}) // Versatz 2 MiB → Stücke 2+2+1 MiB
	d := openRW(t, img)
	defer d.Close()
	last := map[string]int64{}
	err := Run(d, pl, Options{Verify: true, Tools: &fakeTools{}, Progress: func(_ int, text string, done, total int64) {
		if done > total {
			t.Errorf("%s: %d von %d", text, done, total)
		}
		last[text] = done
	}})
	if err != nil {
		t.Fatal(err)
	}
	if last["verschieben"] != 5*mib || last["prüfen"] != 5*mib {
		t.Fatalf("Ende der Anzeige: %v", last)
	}
}

// ownerTools bildet Windows nach: Grow passt den Tabelleneintrag selbst an (wie Resize-Partition).
type ownerTools struct {
	fakeTools
	img       string
	sawOldEnd bool
	to        Geom
}

func (o *ownerTools) OwnsTable(fs string) bool { return fs == "ntfs" }
func (o *ownerTools) Grow(fs string, r Region) error {
	d, err := disk.Open(o.img, disk.OpenOptions{Write: true})
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	p := findPart(t, o.to.Index)
	o.sawOldEnd = p.EndLBA != o.to.End
	p.EndLBA = o.to.End
	return part.Write(d, t)
}

// TestGrowTableOwner: Bei Werkzeugen, die die Tabelle selbst anpassen, schreibt fpt sie nicht vorher.
func TestGrowTableOwner(t *testing.T) {
	img := mkImage(t, 32*mib, "label: gpt\nstart=4MiB, size=4MiB\n")
	d := openRW(t, img)
	tb, err := part.Read(d)
	if err != nil {
		t.Fatal(err)
	}
	p := tb.Partitions[0]
	from := Geom{Index: p.Index, Start: p.StartLBA, End: p.EndLBA}
	to := Geom{Index: p.Index, Start: p.StartLBA, End: p.StartLBA + 8*mib/512 - 1}
	pl := &Plan{Version: 1, Device: img, DiskBytes: d.Size(), SectorSize: tb.SectorSize, Kind: tb.Kind, DiskID: DiskID(tb),
		Before: []PartInfo{{Geom: from, FS: "ntfs"}},
		Steps:  []Step{{Kind: StepGrow, Index: p.Index, FS: "ntfs", From: from, To: to}}}
	ot := &ownerTools{img: img, to: to}
	if err := Run(d, pl, Options{Tools: ot}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if !ot.sawOldEnd {
		t.Fatal("fpt hat die Tabelle vor dem Werkzeug geschrieben")
	}
	d = openRW(t, img)
	defer d.Close()
	t2, _ := part.Read(d)
	if q := findPart(t2, p.Index); q.EndLBA != to.End {
		t.Fatalf("Ende %d statt %d", q.EndLBA, to.End)
	}
}
