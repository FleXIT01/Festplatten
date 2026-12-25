package vdisk

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

func TestCreateE01RoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	data := make([]byte, 5<<20+512*3+100) // weder durch Chunk- noch durch Sektorgröße teilbar
	rand.Read(data[:3<<20])               // Rest: Nullen (komprimierbar)
	copy(data[4<<20:], "Ende des Datenträgers")
	os.WriteFile(src, data, 0o644)
	d, err := disk.Open(src, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, tc := range []struct {
		name  string
		level int
		seg   int64
	}{{"schnell", 1, 0}, {"mehrteilig", 6, 1 << 20}, {"unkomprimiert", 0, 2 << 20}} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "beweis.E01")
			res, err := CreateE01(d, out, E01Options{Level: tc.level, SegmentSize: tc.seg,
				Meta: E01Meta{Case: "FALL-2026-17", Evidence: "B1", Description: "USB-Stick Müller", Examiner: "Prüferin", Notes: "Test", Tool: "fpt test"}})
			if err != nil {
				t.Fatal(err)
			}
			padded := append(append([]byte{}, data...), make([]byte, 512-100)...) // E01: ganze Sektoren
			want := md5.Sum(padded)
			if res.MD5 != hex.EncodeToString(want[:]) {
				t.Fatalf("MD5 %s", res.MD5)
			}
			if tc.seg > 0 && len(res.Segments) < 2 {
				t.Fatalf("erwartet mehrere Segmente, %d", len(res.Segments))
			}
			// mit dem eigenen Leser zurücklesen
			dev, _, err := Open(out)
			if err != nil {
				t.Fatal(err)
			}
			if dev.Size() != int64(len(padded)) {
				t.Fatalf("Größe %d statt %d", dev.Size(), len(padded))
			}
			got := make([]byte, len(data))
			if _, err := dev.ReadAt(got, 0); err != nil {
				t.Fatal(err)
			}
			dev.Close()
			if !bytes.Equal(got, data) {
				t.Fatal("Inhalt weicht ab")
			}
			// Referenzwerkzeuge (libewf), falls installiert
			if p := "ewfverify"; testutil.Has(t, p) {
				o, err := exec.Command(p, "-q", out).CombinedOutput()
				if err != nil || !strings.Contains(string(o), "SUCCESS") {
					t.Fatalf("ewfverify: %v\n%s", err, o)
				}
			}
			if p := "ewfinfo"; testutil.Has(t, p) {
				o, _ := exec.Command(p, out).CombinedOutput()
				for _, w := range []string{"FALL-2026-17", "Prüferin", "MD5"} {
					if !strings.Contains(string(o), w) {
						t.Errorf("ewfinfo zeigt %q nicht:\n%s", w, o)
					}
				}
			}
		})
	}
}
