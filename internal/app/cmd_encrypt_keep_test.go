package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// keepSetup: schnelle Schlüsselableitung, eigenes Journal, keine Rückfragen.
func keepSetup(t *testing.T) (journal string) {
	t.Helper()
	oldKDF, oldYes := fastKDF, ui.AssumeYes
	fastKDF, ui.AssumeYes = &fde.CreateOptions{Time: 1, Memory: 64, CPUs: 1, PBKDF2: 1000}, true
	t.Cleanup(func() { fastKDF, ui.AssumeYes = oldKDF, oldYes })
	t.Setenv("FPT_KEY", "Pruef-Kennwort-2026")
	t.Setenv("FPT_LIVE", "")
	return t.TempDir()
}

// saveJournal merkt sich das Journal; die Rückgabe legt es wieder hin, mit dem Stand kurz vor dem Ende.
func saveJournal(t *testing.T, dir string) func() {
	t.Helper()
	files := map[string][]byte{}
	l, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range l {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f, ".json") {
			var st fde.InPlaceState
			if err := json.Unmarshal(b, &st); err != nil {
				t.Fatal(err)
			}
			st.Phase, st.Done, st.Check = 3, st.Chunks, ""
			b, _ = json.Marshal(st)
		}
		files[f] = b
	}
	if len(files) < 2 {
		t.Fatalf("Journal unvollständig: %v", l)
	}
	return func() {
		for f, b := range files {
			if err := os.WriteFile(f, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func treeSums(t *testing.T, r fsx.ReaderAt, off int64) map[string][32]byte {
	t.Helper()
	v, err := fsx.OpenFAT(r, off)
	if err != nil {
		t.Fatal(err)
	}
	l, err := v.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][32]byte{}
	for _, e := range l {
		if e.Dir || e.Deleted {
			continue
		}
		var b bytes.Buffer
		if err := v.Recover(e, &b); err != nil {
			t.Fatalf("%s: %v", e.Path, err)
		}
		out[e.Path] = sha256.Sum256(b.Bytes())
	}
	return out
}

// keepImage: Festplatten-Abbild mit einer FAT32-Partition ab 1 MiB und Dateien darin (auch ganz hinten).
func keepImage(t *testing.T, size int64) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "platte.img")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, size); err != nil {
		t.Fatal(err)
	}
	f, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	psize := size - 2<<20
	tb := part.NewTable(f, "mbr")
	if _, err := tb.Add(1<<20, psize, "fat32", ""); err != nil {
		t.Fatal(err)
	}
	if err := part.Write(f, tb); err != nil {
		t.Fatal(err)
	}
	if err := fsx.FormatFAT32(f, 1<<20, psize, 512, "TEST", 2048); err != nil {
		t.Fatal(err)
	}
	w, err := fsx.NewFATWriter(f, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	rnd := rand.New(rand.NewSource(5))
	for i := 0; i < 12; i++ {
		b := make([]byte, 1+rnd.Intn(900000))
		rnd.Read(b)
		dir := fmt.Sprintf("/Ordner %d", i%3)
		if err := w.Mkdir(dir); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteFile(fmt.Sprintf("%s/Datei mit Umlaut ä %02d.bin", dir, i), bytes.NewReader(b), int64(len(b))); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

// openedSums öffnet die verschlüsselte Partition mit dem Kennwort und liest alle Dateien.
func openedSums(t *testing.T, img, kind string) map[string][32]byte {
	t.Helper()
	f, err := disk.Open(img, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var v *fde.Volume
	pw := os.Getenv("FPT_KEY")
	switch kind {
	case "luks":
		v, err = fde.OpenLUKS(f, 1<<20, []byte(pw))
	case "veracrypt":
		v, err = fde.OpenVeraCryptOpts(f, 1<<20, []byte(pw), false, fde.VeraCryptOptions{Hash: "sha512", Cipher: "AES"})
	default:
		v, err = fde.OpenBitLocker(f, 1<<20, fde.Credentials{Password: pw})
	}
	if err != nil {
		t.Fatal(err)
	}
	return treeSums(t, v, 0)
}

func sameSums(t *testing.T, want, got map[string][32]byte) {
	t.Helper()
	if len(want) < 12 || len(got) != len(want) {
		t.Fatalf("%d Dateien statt %d", len(got), len(want))
	}
	for p, h := range want {
		if got[p] != h {
			t.Fatalf("%s verändert", p)
		}
	}
}

func imgSums(t *testing.T, img string) map[string][32]byte {
	t.Helper()
	f, err := os.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return treeSums(t, f, 1<<20)
}

// TestEncryptKeep: Partition verschlüsseln, zwischendurch anhalten, falsches Kennwort, fortsetzen, Dateien vergleichen.
func TestEncryptKeep(t *testing.T) {
	jr := keepSetup(t)
	for _, kind := range []string{"luks", "veracrypt", "bitlocker"} {
		t.Run(kind, func(t *testing.T) {
			img := keepImage(t, 100<<20)
			want := imgSums(t, img)
			typ := kind
			if kind == "bitlocker" {
				typ = "bitlocker-neu" // unter Windows macht „bitlocker“ das System selbst
			}
			start := []string{img, "--keep", "--type", typ, "--journal", jr, "--key-dir", t.TempDir()}
			atomic.StoreInt32(&Stop, 1)
			err := cmdEncrypt(start)
			atomic.StoreInt32(&Stop, 0)
			if err == nil || !strings.Contains(err.Error(), "angehalten") || !strings.Contains(err.Error(), "--resume") {
				t.Fatalf("anhalten: %v", err)
			}
			t.Setenv("FPT_KEY", "falsches-Kennwort")
			if err := cmdEncrypt([]string{img, "--resume", "--journal", jr}); !errors.Is(err, fde.ErrInPlacePassword) {
				t.Fatalf("falsches Kennwort: %v", err)
			} else if !strings.Contains(err.Error(), "NICHT formatieren") || !strings.Contains(err.Error(), "--resume") {
				t.Errorf("falsches Kennwort: Warnung und Fortsetzen-Befehl fehlen: %v", err)
			}
			t.Setenv("FPT_KEY", "Pruef-Kennwort-2026")
			if err := cmdEncrypt([]string{img, "--resume", "--journal", t.TempDir()}); err == nil || !strings.Contains(err.Error(), "NICHT formatieren") {
				t.Fatalf("ohne Journal: %v", err)
			}
			almost := saveJournal(t, jr)
			if err := cmdEncrypt([]string{img, "--resume", "--journal", jr}); err != nil {
				t.Fatal(err)
			}
			sameSums(t, want, openedSums(t, img, kind))
			// Absturz kurz vor dem Ende: Der neue Kopf steht schon, das Journal liegt noch da
			for _, args := range [][]string{start, {img, "--resume", "--journal", jr}, {img, "--resume", "--journal", jr, "--part", "1"}} {
				almost()
				if err := cmdEncrypt(args); err != nil {
					t.Fatalf("Gegenprobe nachholen (%v): %v", args[1:], err)
				}
			}
			sameSums(t, want, openedSums(t, img, kind))
			// Absturz ganz am Ende: fertig, auch das Journal ist weg
			if err := cmdEncrypt([]string{img, "--resume", "--journal", jr}); (err != nil) != (kind == "veracrypt") {
				t.Errorf("schon fertig: %v", err)
			}
			if l, _ := filepath.Glob(filepath.Join(jr, "*")); len(l) != 0 {
				t.Errorf("Journal nicht aufgeräumt: %v", l)
			}
			if err := cmdEncrypt(start); err == nil { // schon verschlüsselt
				t.Error("noch einmal verschlüsselt")
			}
		})
	}
}

// TestEncryptKeepAblehnen: Geht es nicht, bleibt das Abbild Byte für Byte gleich.
func TestEncryptKeepAblehnen(t *testing.T) {
	jr := keepSetup(t)
	hash := func(p string) [32]byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(b)
	}
	img := keepImage(t, 60<<20)
	kaputt := keepImage(t, 60<<20)
	f, err := os.OpenFile(kaputt, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	// eine Verzeichniskette ins Leere zeigen lassen (Eintrag des ersten Ordners in der Wurzel)
	b := make([]byte, 58<<20)
	f.ReadAt(b, 1<<20)
	i := bytes.Index(b, []byte("ORDNER"))
	if i < 0 {
		t.Fatal("Ordner nicht gefunden")
	}
	f.WriteAt([]byte{0xF0, 0xFF}, 1<<20+int64(i)+26)
	f.Close()
	leer := filepath.Join(t.TempDir(), "leer.img")
	os.WriteFile(leer, make([]byte, 40<<20), 0o600)
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"kein Dateisystem", []string{leer, "--keep"}, "kein Dateisystem"},
		{"Partition fehlt", []string{img, "--keep", "--part", "7"}, "gibt es nicht"},
		{"Dateisystem beschädigt", []string{kaputt, "--keep"}, "nicht in Ordnung"},
		{"Journal fehlt", []string{img, "--keep", "--journal", filepath.Join(jr, "gibtsnicht")}, "Journal"},
		{"nichts zu tun", []string{img, "--resume"}, "keine Verschlüsselung unterbrochen"},
		{"FAT32 zu klein für LUKS", []string{keepImage(t, 48<<20), "--keep", "--type", "luks"}, "zu wenig freier Platz"},
	} {
		h := hash(c.args[0])
		args := c.args
		if !strings.Contains(strings.Join(args, " "), "--journal") {
			args = append(args, "--journal", jr)
		}
		if err := cmdEncrypt(args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if hash(c.args[0]) != h {
			t.Errorf("%s: Abbild verändert", c.name)
		}
	}
	if l, _ := filepath.Glob(filepath.Join(jr, "*")); len(l) != 0 {
		t.Errorf("Journal liegt noch da: %v", l)
	}
}
