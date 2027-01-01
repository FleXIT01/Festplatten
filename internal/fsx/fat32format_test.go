package fsx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Auf FAT stehen Namen in DOS-Kodierung. Früher landete UTF-8 darin, Windows zeigte statt „BÜRO“ Zeichensalat.
func TestFATName(t *testing.T) {
	for in, want := range map[string]string{
		"Büro": "B\x9aRO       ", "": "NO NAME    ", "a.b+c": "A_B_C      ", "ÄÖÜÄÖÜÄÖÜÄÖÜ": "\x8e\x99\x9a\x8e\x99\x9a\x8e\x99\x9a\x8e\x99",
		"Łódź": "LODZ       ", "Photos été": "PHOTOS \x90T\x90 ", "日本": "__         ", "Sehr langer Name": "SEHR LANGER",
	} {
		if got := fatName(in); string(got[:]) != want {
			t.Errorf("%q: %q statt %q", in, got, want)
		}
	}
}

func TestFormatFAT32(t *testing.T) {
	for _, c := range []struct {
		size, reserve int64
		bps           int
		label, want   string
	}{{100 << 20, 0, 512, "Büro", "BÜRO"}, {600 << 20, 31 << 20, 512, "Fotos 2026", "FOTOS 2026"}, {1 << 30, 64 << 20, 4096, "", ""}} {
		p := filepath.Join(t.TempDir(), "x.img")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(c.size); err != nil {
			t.Fatal(err)
		}
		if err := FormatFAT32Reserve(f, 0, c.size, c.bps, c.label, 0, c.reserve); err != nil {
			t.Fatal(err)
		}
		if i := Detect(f, 0); i == nil || i.Type != "FAT32" || i.Label != c.want {
			t.Errorf("erkannt: %+v", i)
		}
		f.Close()
		if c.label == "Büro" { // fsck.fat 4.2 lehnt jeden Umlaut im Namen ab, auch von Windows
			continue
		}
		testutil.Need(t, "fsck.fat")
		if out, err := exec.Command("fsck.fat", "-n", p).CombinedOutput(); err != nil {
			t.Errorf("fsck.fat: %v\n%s", err, out)
		}
	}
	// Mehr passt nicht in das 16-Bit-Feld – früher entstand stillschweigend ein kaputtes Dateisystem.
	if FormatFAT32Reserve(nil, 0, 600<<20, 512, "", 0, 32<<20) == nil {
		t.Error("zu große Reserve angenommen")
	}
}

// Der genaue Name muss auch für Linux stimmen, und zwar im Startsektor und im Stammverzeichnis.
func TestFormatFAT32Exact(t *testing.T) {
	testutil.Need(t, "blkid")
	p := filepath.Join(t.TempDir(), "x.img")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(100 << 20); err != nil {
		t.Fatal(err)
	}
	if err := FormatFAT32Exact(f, 0, 100<<20, 512, "system-boot", 0); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("blkid", "-p", "-s", "LABEL", "-o", "value", p).Output(); err != nil || string(out) != "system-boot\n" {
		t.Errorf("%q %v", out, err)
	}
}
