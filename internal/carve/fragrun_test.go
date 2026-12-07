package carve

import (
	"crypto/sha256"
	"encoding/hex"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// fragRunDisk legt ein Video (Inhaltsverzeichnis hinten), ein Office-artiges ZIP und ein Foto
// mit Neustartmarken je in drei Bruchstücken auf ein Abbild. Dazwischen liegen Reste wie auf
// einem echten Laufwerk: Text, Nullen und Zufall (komprimierte Daten).
func fragRunDisk(t *testing.T) (*testutil.MemDisk, map[string][]byte) {
	t.Helper()
	mp4 := readVideo(t, "a-h264.mp4")
	zp := testZip(t, 11)
	jpg, err := os.ReadFile(filepath.Join("testdata", "jpeg", "rst-camera.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	const MB = 1 << 20
	m := testutil.NewMemDisk(40 * MB)
	rnd := rand.New(rand.NewSource(5))
	text := []byte(strings.Repeat("Rechnung Nr. 4711 – Datenrettung Festplatte, Kunde Wien. ", 80))
	for o := 0; o < len(m.Data); o += 64 << 10 {
		switch (o >> 16) % 3 {
		case 0:
			rnd.Read(m.Data[o : o+64<<10])
		case 1:
			for k := o; k < o+64<<10; k += len(text) {
				copy(m.Data[k:o+64<<10], text)
			}
		}
	}
	cl := func(n int64) int64 { return n * 4096 }
	put := func(f []byte, from, to, at int64) {
		if to > int64(len(f)) {
			to = int64(len(f))
		}
		copy(m.Data[at:], f[from:to])
	}
	// Video: Anfang, dann ein Stück weiter vorne (!), dann der Rest mit dem Inhaltsverzeichnis
	put(mp4, 0, cl(30), 6*MB)
	put(mp4, cl(30), cl(70), 2*MB+cl(3))
	put(mp4, cl(70), int64(len(mp4)), 9*MB+cl(1))
	// ZIP: Bruchstücke mitten in Einträgen
	put(zp, 0, cl(30), 12*MB)
	put(zp, cl(30), cl(75), 17*MB+cl(5))
	put(zp, cl(75), int64(len(zp)), 14*MB+cl(2))
	// Foto mit Neustartmarken
	put(jpg, 0, cl(5), 24*MB)
	put(jpg, cl(5), cl(12), 26*MB+cl(7))
	put(jpg, cl(12), int64(len(jpg)), 25*MB+cl(9))
	return m, map[string][]byte{"mp4": mp4, "zip": zp, "jpg": jpg}
}

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// TestCarveFragmentsRun prüft den ganzen Ablauf: Suche, Zurückstellen, Zusammensetzen am Ende,
// Kennzeichnung, keine Doppelfunde aus den weiteren Bruchstücken – und Fortsetzen nach Abbruch
// mit noch zurückgestellten Funden.
func TestCarveFragmentsRun(t *testing.T) {
	m, want := fragRunDisk(t)
	formats := FormatByExt([]string{"jpg", "mp4", "zip"})

	check := func(t *testing.T, st *Stats) {
		t.Helper()
		got := map[string]Found{}
		for _, f := range st.Files {
			for ext, data := range want {
				if f.SHA256 == sha(data) {
					got[ext] = f
				}
			}
		}
		for ext := range want {
			f, ok := got[ext]
			if !ok {
				var all []string
				for _, f := range st.Files {
					all = append(all, f.Ext+"@"+f.Type+"/"+f.Class)
				}
				t.Fatalf("%s nicht bitgleich zusammengesetzt; Funde: %v", ext, all)
			}
			if f.Class != ClassReconstructed || f.Health != "zusammengesetzt" || f.Proof == "" {
				t.Errorf("%s: Klasse %q, Zustand %q, Nachweis %q", ext, f.Class, f.Health, f.Proof)
			}
			t.Logf("%s: %s", ext, f.Proof)
		}
		// Funde, die in einem weiteren Bruchstück beginnen, wären Teile der zusammengesetzten Datei.
		for _, f := range st.Files {
			if f.Class == ClassOriginal && f.Ext == "zip" {
				t.Errorf("Teil des ZIP doppelt geliefert: %d %s", f.Offset, f.Path)
			}
		}
		b, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(st.Files[0].Path))), "fpt-carve-bericht.csv"))
		if err == nil && !strings.Contains(string(b), ",rekonstruiert,") {
			t.Error("Bericht ohne Klasse „rekonstruiert“")
		}
	}

	t.Run("durchgehend", func(t *testing.T) {
		st, err := Run(m, Options{OutDir: t.TempDir(), Formats: formats, Fragments: true})
		if err != nil {
			t.Fatal(err)
		}
		check(t, st)
		// ohne Zusammensetzen: keine der drei Dateien bitgleich
		st0, err := Run(m, Options{OutDir: t.TempDir(), Formats: formats})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range st0.Files {
			for ext, data := range want {
				if f.SHA256 == sha(data) {
					t.Errorf("%s schon ohne Zusammensetzen heil – Test prüft nichts", ext)
				}
			}
		}
	})

	t.Run("abgebrochen und fortgesetzt", func(t *testing.T) {
		dir := t.TempDir()
		var stop int32
		// Das Video wird früh zurückgestellt; beim ersten Fund (Foto) wird angehalten – der
		// zurückgestellte Fund muss im Stand mitgesichert sein.
		st, err := Run(m, Options{OutDir: dir, Formats: formats, Fragments: true, Stop: &stop, OnFound: func(Found) {
			atomic.StoreInt32(&stop, 1)
		}})
		if err != nil || !st.Unfinished {
			t.Fatalf("err %v, unfertig %v", err, st.Unfinished)
		}
		st2, err := Run(m, Options{OutDir: dir, Formats: formats, Fragments: true, Resume: true})
		if err != nil {
			t.Fatal(err)
		}
		check(t, st2)
	})
}
