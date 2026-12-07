package fsx

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// Echte Abbilder (erzeugt mit mkfs.vfat/mtools, mkfs.ntfs/ntfscp, mkfs.ext4 -d): vorher mit „alten
// Daten“ gefüllt (je 4 KiB „ALT-nnnnnnn Kontoauszug geheim; …“), schnell formatiert, Dateien
// hineinkopiert: brief.txt 1200 B, foto.bin 5120 B, voll.bin 32768 B, gross.bin 70000 B.
func TestSlackRealImages(t *testing.T) {
	tail := map[string][]byte{"/brief.txt": []byte("Neuer Brief\n"), "/foto.bin": {0xFE, 0xFF}}
	for _, c := range []struct {
		img, fs  string
		unit     int64
		areas    int
		oldData  bool // Slack enthält die alten Daten (mtools schreibt nur die Dateibytes)
		wantLens map[string]int64
	}{
		{"slack-fat12.img.gz", "FAT12", 32768, 3, true, map[string]int64{"/brief.txt": 31568, "/foto.bin": 27648, "/gross.bin": 28304}},
		// Linux schreibt ganze 4-KiB-Seiten: bei 4-KiB-Clustern ist der Slack genullt.
		{"slack-ntfs.img.gz", "NTFS", 4096, 3, false, map[string]int64{"/brief.txt": 2896, "/foto.bin": 3072, "/gross.bin": 3728}},
		{"slack-ext4.img.gz", "ext4", 4096, 3, false, map[string]int64{"/brief.txt": 2896, "/foto.bin": 3072, "/gross.bin": 3728}},
	} {
		img := loadGzImg(t, c.img)
		r := bytes.NewReader(img)
		l, err := OpenAny(r, 0)
		if err != nil {
			t.Fatal(c.img, err)
		}
		res, err := Slack(context.Background(), l)
		if err != nil {
			t.Fatal(c.img, err)
		}
		if res.FS != c.fs || res.Unit != c.unit || res.Files != 4 || res.Skipped != 0 || len(res.Areas) != c.areas {
			t.Fatalf("%s: %+v", c.img, res)
		}
		for _, a := range res.Areas {
			if a.Len != c.wantLens[a.Path] {
				t.Errorf("%s %s: Slack %d, erwartet %d", c.img, a.Path, a.Len, c.wantLens[a.Path])
			}
			// Bytes direkt vor dem Slack sind das Dateiende – beweist die Lage
			if want := tail[a.Path]; want != nil && !bytes.Equal(img[a.Off-int64(len(want)):a.Off], want) {
				t.Errorf("%s %s: vor dem Slack %q, erwartet Dateiende %q", c.img, a.Path, img[a.Off-int64(len(want)):a.Off], want)
			}
			s := img[a.Off : a.Off+a.Len]
			if (a.Off+a.Len)%c.unit != 0 {
				t.Errorf("%s %s: Slack endet nicht an der Clustergrenze", c.img, a.Path)
			}
			if c.oldData && !strings.Contains(string(s), "Kontoauszug geheim") {
				t.Errorf("%s %s: alte Daten fehlen im Slack", c.img, a.Path)
			}
			if !c.oldData && bytes.Count(s, []byte{0}) != len(s) {
				t.Errorf("%s %s: Slack nicht genullt", c.img, a.Path)
			}
		}
	}
}

func TestRunCluster(t *testing.T) {
	runs := []Run{{100, 2}, {-1, 3}, {500, 1}}
	for _, c := range []struct {
		idx  int64
		lcn  int64
		okay bool
	}{{0, 100, true}, {1, 101, true}, {2, 0, false}, {5, 500, true}, {6, 0, false}} {
		if l, ok := runCluster(runs, c.idx); l != c.lcn || ok != c.okay {
			t.Errorf("%d: %d %v", c.idx, l, ok)
		}
	}
}
