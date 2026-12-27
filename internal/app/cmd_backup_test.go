package app

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/backup"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Ganzer Ablauf: sichern, ändern, wieder sichern, auflisten, prüfen, auf ein Ziel zurückspielen,
// einzelne Dateien holen, als Image exportieren, aufräumen.
func TestSicherungBefehle(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "quelle.img")
	b := make([]byte, 48<<20)
	rand.Read(b)
	os.WriteFile(img, b, 0o644)
	mustOK(t, "part", "create-table", img, "gpt")
	mustOK(t, "part", "add", img, "--size", "36M", "--format", "fat32", "--label", "DATEN")
	repo := filepath.Join(dir, "sicherung")

	out := mustOK(t, "backup", "run", img, repo, "--note", "erste")
	if !strings.Contains(out, "gesichert") || !strings.Contains(out, "Neuer Sicherungsordner") {
		t.Fatalf("erster Lauf:\n%s", out)
	}
	first, _ := os.ReadFile(img)

	// eine Datei auf die FAT-Partition schreiben (über fpt selbst geht das nicht → Bytes im freien Bereich ändern
	// und eine Datei per mtools-freiem Weg simulieren: wir ändern einen belegten Bereich, die Tabelle bleibt)
	f, _ := os.OpenFile(img, os.O_RDWR, 0)
	f.WriteAt(bytes.Repeat([]byte("Z"), 4096), 44<<20) // hinter der Partition: unbekannte Belegung → gesichert
	f.Close()
	second, _ := os.ReadFile(img)
	out = mustOK(t, "backup", "run", img, repo, "--keep-last", "5")
	if !strings.Contains(out, "neu gespeichert (neue Blöcke: 1)") {
		t.Fatalf("zweiter Lauf sollte genau 1 neuen Block speichern:\n%s", out)
	}

	out = mustOK(t, "backup", "list", repo)
	if !strings.Contains(out, "erste") || strings.Count(out, "quelle.img") < 2 {
		t.Fatalf("Liste:\n%s", out)
	}
	if out := mustOK(t, "backup", "check", repo, "--full"); !strings.Contains(out, "in Ordnung") {
		t.Fatalf("Prüfung:\n%s", out)
	}

	// Stand 1 auf ein neues Image zurückspielen: belegte Bereiche gleich, Partitionstabelle gleich
	dst := filepath.Join(dir, "ziel.img")
	os.WriteFile(dst, make([]byte, len(first)), 0o644)
	mustOK(t, "backup", "restore", repo+"@1", dst)
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got[:1<<20], first[:1<<20]) {
		t.Fatal("Partitionstabelle nicht zurückgespielt")
	}
	if !bytes.Equal(got[44<<20:45<<20], first[44<<20:45<<20]) {
		t.Fatal("Stand 1 falsch zurückgespielt")
	}
	// neuester Stand als Image exportieren: genau der Inhalt (frei = Nullen)
	exp := filepath.Join(dir, "export.img")
	mustOK(t, "backup", "export", repo, exp)
	e, _ := os.ReadFile(exp)
	if !bytes.Equal(e[44<<20:45<<20], second[44<<20:45<<20]) || len(e) != len(second) {
		t.Fatal("Export falsch")
	}
	// Stand als Quelle für andere Befehle
	if out := mustOK(t, "os", "sicherung:"+repo); !strings.Contains(strings.ToLower(out), "fat") {
		t.Logf("os auf Sicherung:\n%s", out)
	}
	// Aufbewahrung: nur den letzten behalten
	out = mustOK(t, "backup", "prune", repo, "--keep-last", "1")
	if !strings.Contains(out, "Stände entfernt: 1") {
		t.Fatalf("Aufräumen:\n%s", out)
	}
	if out := mustOK(t, "backup", "check", repo, "--full"); !strings.Contains(out, "Stände: 1,") {
		t.Fatalf("nach Aufräumen:\n%s", out)
	}
	// alter Aufruf „backup create“ = image create
	old := filepath.Join(dir, "alt.img.gz")
	mustOK(t, "backup", "create", img, old)
	if _, err := os.Stat(old); err != nil {
		t.Fatal("backup create (früher image) funktioniert nicht mehr")
	}
}

func TestSicherungVerschluesseltBefehle(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "q.img")
	b := make([]byte, 8<<20)
	rand.Read(b)
	os.WriteFile(img, b, 0o644)
	repo := filepath.Join(dir, "s")
	t.Setenv("FPT_KEY", "sehr-geheim-123")
	mustOK(t, "backup", "run", img, repo, "--encrypt", "--all")
	r, err := backup.Open(repo, "")
	if err != backup.ErrPassword || r != nil {
		t.Fatal("verschlüsselter Ordner ohne Kennwort geöffnet")
	}
	t.Setenv("FPT_KEY", "falsch")
	if code, out := runFpt(t, "backup", "list", repo); code == 0 || !strings.Contains(out, "Kennwort") {
		t.Fatalf("falsches Kennwort: %d\n%s", code, out)
	}
	t.Setenv("FPT_KEY", "sehr-geheim-123")
	exp := filepath.Join(dir, "e.img")
	mustOK(t, "backup", "export", repo, exp)
	e, _ := os.ReadFile(exp)
	if sha256.Sum256(e) != sha256.Sum256(b) {
		t.Fatal("verschlüsselte Sicherung nicht bitgleich")
	}
}

func TestSicherungZeitplanDateien(t *testing.T) {
	root := t.TempDir()
	scheduleRoot, jobDirOverride = root, filepath.Join(root, "jobs")
	defer func() { scheduleRoot, jobDirOverride = "", "" }()
	for _, d := range []string{"etc/systemd/system", "etc/cron.d", "Library/LaunchDaemons"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	img := filepath.Join(root, "q.img")
	os.WriteFile(img, make([]byte, 1<<20), 0o644)
	repo := filepath.Join(root, "repo")
	mustOK(t, "backup", "schedule", "add", "nacht", img, repo, "--every", "wöchentlich", "--day", "sa", "--at", "03:15", "--keep-daily", "7")
	j := backupJob{Name: "nacht", Every: "weekly", Day: "sa", At: "03:15", Exe: "/opt/fpt", Source: img, Dir: repo}
	if got := systemdOnCalendar(j); got != "Sat *-*-* 03:15:00" {
		t.Fatalf("OnCalendar %q", got)
	}
	if got := cronLine(j, "/x.json"); !strings.HasPrefix(got, "15 3 * * 6 root '/opt/fpt' backup run-job '/x.json'") {
		t.Fatalf("cron %q", got)
	}
	if got := strings.Join(schtasksArgs(j, `C:\j.json`), " "); !strings.Contains(got, "/SC WEEKLY /D SAT /ST 03:15") || !strings.Contains(got, "/RU SYSTEM") {
		t.Fatalf("schtasks %q", got)
	}
	if p := launchdPlist(j, "/j.json"); !strings.Contains(p, "<key>Weekday</key><integer>6</integer>") {
		t.Fatalf("plist %s", p)
	}
	h := backupJob{Every: "hourly", At: "00:07"}
	if systemdOnCalendar(h) != "*-*-* *:07:00" {
		t.Fatal("stündlich")
	}
	// Eintrag beim Zeitplaner des Systems (Windows: nur der Befehl schtasks, keine Datei)
	entry, want := filepath.Join(root, "etc/systemd/system/fpt-sicherung-nacht.timer"), "Persistent=true"
	if runtime.GOOS == "darwin" {
		entry, want = filepath.Join(root, "Library/LaunchDaemons/at.fpt.sicherung.nacht.plist"), "run-job"
	}
	if runtime.GOOS != "windows" {
		if tm, err := os.ReadFile(entry); err != nil || !strings.Contains(string(tm), want) {
			t.Fatalf("Zeitplan: %v %s", err, tm)
		}
	}
	out := mustOK(t, "backup", "schedule", "list")
	if !strings.Contains(out, "nacht") {
		t.Fatalf("Liste:\n%s", out)
	}
	// geplanter Lauf (so wie ihn der Zeitplaner aufruft)
	out = mustOK(t, "backup", "run-job", filepath.Join(root, "jobs", "nacht.json"))
	if !strings.Contains(out, "gesichert") {
		t.Fatalf("run-job:\n%s", out)
	}
	mustOK(t, "backup", "schedule", "remove", "nacht")
	if _, err := os.Stat(entry); err == nil {
		t.Fatal("Zeitplan nicht entfernt")
	}
	if code, _ := runFpt(t, "backup", "schedule", "add", "../böse", img, repo); code == 0 {
		t.Fatal("ungültiger Name angenommen")
	}
}

func TestOverlayDev(t *testing.T) {
	base := &memDisk{b: bytes.Repeat([]byte{1}, 100)}
	a := &memDisk{b: bytes.Repeat([]byte{2}, 20)}
	c := &memDisk{b: bytes.Repeat([]byte{3}, 10)}
	o := newOverlay(base, []overlayPart{{off: 50, n: 10, dev: c}, {off: 10, n: 20, dev: a}})
	got := make([]byte, 100)
	if _, err := o.ReadAt(got, 0); err != nil {
		t.Fatal(err)
	}
	want := append(append(append(append(bytes.Repeat([]byte{1}, 10), bytes.Repeat([]byte{2}, 20)...), bytes.Repeat([]byte{1}, 20)...), bytes.Repeat([]byte{3}, 10)...), bytes.Repeat([]byte{1}, 40)...)
	if !bytes.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	p := make([]byte, 7)
	o.ReadAt(p, 27)
	if !bytes.Equal(p, []byte{2, 2, 2, 1, 1, 1, 1}) {
		t.Fatalf("Grenze: %v", p)
	}
}

type memDisk struct{ b []byte }

func (m *memDisk) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(m.b)) {
		return 0, io.EOF
	}
	n := copy(p, m.b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
func (m *memDisk) WriteAt(p []byte, off int64) (int, error) { return copy(m.b[off:], p), nil }
func (m *memDisk) Size() int64                              { return int64(len(m.b)) }
func (m *memDisk) SectorSize() int                          { return 512 }
func (m *memDisk) PhysicalSectorSize() int                  { return 512 }
func (m *memDisk) Sync() error                              { return nil }
func (m *memDisk) Close() error                             { return nil }
func (m *memDisk) Path() string                             { return "mem" }
func (m *memDisk) IsFile() bool                             { return true }
func (m *memDisk) Direct() bool                             { return false }
func (m *memDisk) Fd() uintptr                              { return 0 }

// Einzelne Dateien aus einem Stand holen – auch Dateien, die es auf dem Original nicht mehr gibt.
func TestSicherungDateienHolen(t *testing.T) {
	testutil.Need(t, "mcopy")
	dir := t.TempDir()
	img := filepath.Join(dir, "fat.img")
	if out, err := exec.Command("mkfs.vfat", "-C", img, "40000").CombinedOutput(); err != nil {
		t.Skipf("mkfs.vfat: %v %s", err, out)
	}
	doc := filepath.Join(dir, "bericht.txt")
	content := bytes.Repeat([]byte("Wichtiger Bericht 2026\n"), 3000)
	os.WriteFile(doc, content, 0o644)
	if out, err := exec.Command("mcopy", "-i", img, doc, "::/bericht.txt").CombinedOutput(); err != nil {
		t.Fatalf("mcopy: %v %s", err, out)
	}
	repo := filepath.Join(dir, "s")
	out := mustOK(t, "backup", "run", img, repo)
	if !strings.Contains(out, "frei, wird nicht gelesen") {
		t.Fatalf("nur belegte Bereiche erwartet:\n%s", out)
	}
	// Datei auf dem Original löschen – aus der Sicherung muss sie trotzdem kommen
	exec.Command("mdel", "-i", img, "::/bericht.txt").Run()
	outDir := filepath.Join(dir, "geholt")
	mustOK(t, "backup", "files", repo, "--out", outDir)
	var found []byte
	filepath.Walk(outDir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && strings.EqualFold(fi.Name(), "bericht.txt") {
			found, _ = os.ReadFile(p)
		}
		return nil
	})
	if !bytes.Equal(found, content) {
		t.Fatalf("Datei nicht (richtig) aus der Sicherung geholt: %d Bytes", len(found))
	}
}
