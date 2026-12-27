package xz

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// programm liefert Daten mit vielen x86-Sprüngen: das laufende Testprogramm (x86) und dichte E8/E9-Folgen.
func bcjMuster(t testing.TB) map[string][]byte {
	exe, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(exe) > 3<<20 {
		exe = exe[:3<<20]
	}
	r := rand.New(rand.NewSource(7))
	dicht := make([]byte, 1<<20)
	for i := range dicht { // Sprungbefehle dicht an dicht, mit den heiklen Bytes 00 und FF
		dicht[i] = []byte{0xE8, 0xE9, 0x00, 0xFF, 0xE8, 0x01, 0x80, 0x7F}[r.Intn(8)]
	}
	m := map[string][]byte{"programm": exe, "dicht": dicht, "leer": {}}
	for n := 1; n <= 9; n++ { // sehr kurz: die letzten vier Bytes bleiben, wie sie sind
		m["kurz"+string(rune('0'+n))] = []byte{0xE8, 0xE8, 0, 0, 0, 0xE9, 0xFF, 0xFF, 0xFF}[:n]
	}
	return m
}

// Was das echte xz mit x86-Filter packt, muss Byte für Byte wieder herauskommen.
func TestX86AgainstXZ(t *testing.T) {
	testutil.Need(t, "xz")
	dir := t.TempDir()
	for name, want := range bcjMuster(t) {
		src := filepath.Join(dir, name)
		if err := os.WriteFile(src, want, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"--x86", "--lzma2"}, {"--x86=start=4096", "--lzma2"}, {"--x86=start=4294963200", "--lzma2=preset=1"},
			{"--x86", "--lzma2", "--check=crc32"}, {"--x86", "--lzma2=dict=8KiB", "--block-size=65537"}, {"--x86", "--x86", "--lzma2"},
		} {
			packed, err := exec.Command("xz", append([]string{"-c", "-T1"}, append(args, src)...)...).Output()
			if err != nil {
				t.Fatalf("xz %v: %v", args, err)
			}
			got, err := Decode(packed, 8<<20)
			if err != nil {
				t.Errorf("%s %v: %v", name, args, err)
			} else if !bytes.Equal(got, want) {
				t.Errorf("%s %v: %d statt %d Bytes oder anderer Inhalt", name, args, len(got), len(want))
			}
		}
	}
}

// Alle anderen Filter werden weiter klar abgelehnt, nie stillschweigend falsch entpackt.
func TestOtherFiltersRejected(t *testing.T) {
	testutil.Need(t, "xz")
	src := filepath.Join(t.TempDir(), "a")
	if err := os.WriteFile(src, bcjMuster(t)["dicht"], 0o600); err != nil {
		t.Fatal(err)
	}
	for id, args := range map[uint64][]string{3: {"--delta", "--lzma2"}, 5: {"--powerpc", "--lzma2"}, 6: {"--ia64", "--lzma2"},
		7: {"--arm", "--lzma2"}, 8: {"--armthumb", "--lzma2"}, 9: {"--sparc", "--lzma2"}} {
		packed, err := exec.Command("xz", append([]string{"-c", "-T1"}, append(args, src)...)...).Output()
		if err != nil {
			t.Fatalf("xz %v: %v", args, err)
		}
		_, err = Decode(packed, 8<<20)
		var fe *FilterError
		if !errors.As(err, &fe) || fe.ID != id {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// Der Filter darf bei keiner Eingabe abstürzen oder die Länge ändern.
func FuzzX86(f *testing.F) {
	f.Add([]byte{0xE8, 0xFF, 0xFF, 0xFF, 0xFF, 0xE9, 0, 0, 0, 0}, uint32(0))
	f.Add(bytes.Repeat([]byte{0xE8, 0x00}, 40), uint32(0xFFFFFFF0))
	f.Fuzz(func(t *testing.T, b []byte, start uint32) {
		out := append([]byte{}, b...)
		x86Decode(out, start)
		if len(out) != len(b) || len(b) > 0 && len(b) <= 4 && !bytes.Equal(out, b) {
			t.Fatalf("%x -> %x", b, out)
		}
	})
}
