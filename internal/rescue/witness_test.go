package rescue

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Zeugenstellen: Bei überwiegend leeren Daten treffen Stichproben aus der Quelle fast nur Nullbereiche.
// Die Zeugen liegen dagegen genau auf den Nutzdaten – ein genulltes Ziel derselben Größe fällt auf.
func TestWitnessesDetectZeroedSparseTarget(t *testing.T) {
	const size = 8 << 20
	src := testutil.NewMemDisk(size)
	for _, off := range []int64{1<<20 + 40960, 5<<20 + 12288} {
		rand.Read(src.Data[off : off+4096])
	}
	dst := testutil.NewMemDisk(size)
	mapFile := filepath.Join(t.TempDir(), "r.map")
	if _, err := Run(src, dst, Options{MapFile: mapFile}); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMap(mapFile, size)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Witnesses) != 2 { // je Abschnitt (256 KiB) höchstens ein Zeuge, nur Sektoren mit Inhalt
		t.Fatalf("%d Zeugen, erwartet 2: %+v", len(m.Witnesses), m.Witnesses)
	}
	for _, w := range m.Witnesses {
		if w.Pos != 1<<20+40960 && w.Pos != 5<<20+12288 {
			t.Errorf("Zeuge bei %d liegt nicht am Anfang der Nutzdaten", w.Pos)
		}
	}
	// Unverändertes Ziel: Fortsetzen geht durch.
	if _, err := Run(src, dst, Options{MapFile: mapFile}); err != nil {
		t.Fatalf("unverändertes Ziel abgelehnt: %v", err)
	}
	// Genulltes Ziel gleicher Größe: muss abgelehnt werden.
	for i := range dst.Data {
		dst.Data[i] = 0
	}
	if _, err := Run(src, dst, Options{MapFile: mapFile}); !errors.Is(err, ErrMapMismatch) {
		t.Fatalf("genulltes Ziel nicht erkannt: %v", err)
	}
}

// Die Zeugenzeile übersteht Speichern/Laden; kaputte Einträge machen die Map nicht unbrauchbar, und
// GNU ddrescue sieht nur eine Kommentarzeile.
func TestWitnessLineRoundTrip(t *testing.T) {
	m := NewMap(1 << 20)
	sec := make([]byte, 512)
	sec[7] = 1
	m.NoteWitness(4096, append(make([]byte, 512), sec...), 512) // erster Sektor leer → Zeuge beim zweiten
	if len(m.Witnesses) != 1 || m.Witnesses[0].Pos != 4608 {
		t.Fatalf("Zeugen: %+v", m.Witnesses)
	}
	m.NoteWitness(8192, sec, 512) // gleicher Abschnitt → kein zweiter Zeuge
	if len(m.Witnesses) != 1 {
		t.Fatalf("zweiter Zeuge im selben Abschnitt: %+v", m.Witnesses)
	}
	p := filepath.Join(t.TempDir(), "r.map")
	if err := m.Save(p, ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "\n"+witnessPrefix) {
		t.Fatalf("Zeugenzeile fehlt:\n%s", b)
	}
	os.WriteFile(p, []byte(strings.Replace(string(b), witnessPrefix, witnessPrefix+"kaputt 0x1:x:y ", 1)), 0o644)
	l, err := LoadMap(p, 1<<20)
	if err != nil || len(l.Witnesses) != 1 || l.Witnesses[0] != m.Witnesses[0] {
		t.Fatalf("geladen: %+v, %v", l.Witnesses, err)
	}
}

// Eine Map, die außerhalb von --start/--end Bereiche nur pro forma als erledigt führt, darf beim
// Fortsetzen nicht als „Ziel passt nicht“ gelten.
func TestResumeWithStartIsNotFlagged(t *testing.T) {
	const size = 2 << 20
	src := testutil.NewMemDisk(size)
	rand.Read(src.Data)
	dst := testutil.NewMemDisk(size)
	mapFile := filepath.Join(t.TempDir(), "r.map")
	o := Options{MapFile: mapFile, Start: 1 << 20}
	if _, err := Run(src, dst, o); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(src, dst, o); err != nil {
		t.Fatalf("Fortsetzen mit --start abgelehnt: %v", err)
	}
}
