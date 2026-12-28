package fsx

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"testing"
)

func evImage(t testing.TB, name string) []byte {
	t.Helper()
	f, err := os.Open("testdata/" + name + ".img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Auf einem richtigen Dateisystem liegt nichts falsch. Sind Stücke vertauscht, fällt das auf.
func TestEvidence(t *testing.T) {
	for name, least := range map[string]int{"ntfs": 100, "slack-ntfs": 100, "e4": 20, "luecken-ext4": 20, "slack-ext4": 12, "luecken-ext2": 2, "fat12": 1, "fat16": 2, "ex": 1, "xfs": 12, "btrfs": 5, "btrfs-zstd": 5} {
		b := evImage(t, name)
		if good, bad := Evidence(bytes.NewReader(b), 0); good < least || bad != 0 {
			t.Errorf("%s: %d richtig, %d falsch (erwartet mindestens %d, 0)", name, good, bad, least)
		}
	}
	for _, name := range []string{"ntfs", "e4", "xfs", "btrfs"} {
		b := evImage(t, name)
		const c = 64 << 10
		for at := 2 * c; at+2*c <= len(b); at += 2 * c { // hinter dem Anfang je zwei Stücke vertauschen
			x := append([]byte(nil), b[at:at+c]...)
			copy(b[at:], b[at+c:at+2*c])
			copy(b[at+c:], x)
		}
		if good, bad := Evidence(bytes.NewReader(b), 0); bad == 0 {
			t.Errorf("%s: vertauschte Stücke nicht bemerkt (%d richtig)", name, good)
		}
	}
}

func FuzzEvidence(f *testing.F) {
	for _, name := range []string{"ntfs", "e4", "fat16", "ex", "xfs", "btrfs"} {
		b := evImage(f, name)
		if len(b) > 256<<10 {
			b = b[:256<<10]
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if good, bad := Evidence(bytes.NewReader(b), 0); good < 0 || bad < 0 {
			t.Fatal(good, bad)
		}
	})
}

// Ein XFS-Superblock mit unmöglicher Sektorgröße darf nichts zum Absturz bringen (Fund aus dem Fuzzing).
func TestEvidenceXFSSektorgroesse(t *testing.T) {
	b := evImage(t, "xfs")
	for _, size := range []uint16{0, 1, 511, 0xFFFF} {
		x := append([]byte(nil), b...)
		x[102], x[103] = byte(size>>8), byte(size)
		Evidence(bytes.NewReader(x), 0)
		if _, err := OpenXFS(bytes.NewReader(x), 0); err == nil {
			t.Errorf("Sektorgröße %d angenommen", size)
		}
	}
}
