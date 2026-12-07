package carve

import (
	"bytes"
	"crypto/sha256"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// fragDiskImage legt Dateien in Bruchstücken auf ein Abbild. parts: je Bruchstück
// (Datei, Dateioffset-Ende des Stücks, Datenträgerposition). Der Rest ist Zufall.
type fragPart struct {
	file    []byte
	from    int64
	to      int64
	diskPos int64
}

func buildFragDisk(t *testing.T, size int64, seed int64, parts []fragPart) []byte {
	t.Helper()
	img := make([]byte, size)
	rand.New(rand.NewSource(seed)).Read(img)
	for _, p := range parts {
		if p.diskPos+(p.to-p.from) > size {
			t.Fatalf("Bruchstück passt nicht aufs Abbild")
		}
		copy(img[p.diskPos:], p.file[p.from:p.to])
	}
	return img
}

// moovIndex sucht alle moov-Boxen (wie die Hauptsuche mit --fragments).
func moovIndex(img []byte) []int64 {
	var out []int64
	for i := 0; ; {
		k := bytes.Index(img[i:], []byte("moov"))
		if k < 0 {
			return out
		}
		p := i + k - 4
		if p >= 0 && isMoovAt(img[p:]) {
			out = append(out, int64(p))
		}
		i += k + 1
	}
}

func readVideo(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "video", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestMP4Fragments zerlegt echte, mit ffmpeg erzeugte Videos (H.264 mit AAC-Ton, Inhalts-
// verzeichnis hinten bzw. vorne, H.265 in MOV) an Clustergrenzen in mehrere Bruchstücke, verteilt
// sie mit fremden Daten dazwischen – darunter ein anderes Video derselben Art – und setzt sie
// wieder zusammen. Das Ergebnis muss bitgleich sein.
func TestMP4Fragments(t *testing.T) {
	a := readVideo(t, "a-h264.mp4")
	b := readVideo(t, "b-h264-faststart.mp4")
	c := readVideo(t, "c-hevc.mov")
	const MB = 1 << 20
	cl := func(n int64) int64 { return n * 32 << 10 } // Cluster zu 32 KiB
	cases := []struct {
		name   string
		file   []byte
		parts  []fragPart
		disk0  int64
		frags  int
		decoys []fragPart
	}{
		{"H.264, moov hinten, 3 Stücke aufsteigend", a, []fragPart{
			{a, 0, cl(4), 1 * MB},
			{a, cl(4), cl(9), 3*MB + cl(1)},
			{a, cl(9), int64(len(a)), 5 * MB},
		}, 1 * MB, 3, []fragPart{{b, 0, int64(len(b)), 1*MB + cl(4)}}},
		{"H.264, moov hinten, Stück davor", a, []fragPart{
			{a, 0, cl(6), 4 * MB},
			{a, cl(6), cl(11), 1*MB + cl(3)},
			{a, cl(11), int64(len(a)), 6 * MB},
		}, 4 * MB, 3, nil},
		{"H.264 faststart (moov vorne), 4 Stücke", b, []fragPart{
			{b, 0, cl(3), 2 * MB},
			{b, cl(3), cl(7), 3 * MB},
			{b, cl(7), cl(12), 5*MB + cl(2)},
			{b, cl(12), int64(len(b)), 7 * MB},
		}, 2 * MB, 4, []fragPart{{a, 0, int64(len(a)), 2*MB + cl(3)}}},
		{"H.264, Schlussstück mit moov vor dem Anfang", a, []fragPart{
			{a, 0, cl(5), 5 * MB},
			{a, cl(5), int64(len(a)), 1*MB + cl(7)},
		}, 5 * MB, 2, nil},
		{"H.265 MOV, 2 Stücke", c, []fragPart{
			{c, 0, cl(2), 1 * MB},
			{c, cl(2), int64(len(c)), 2*MB + 4096},
		}, 1 * MB, 2, nil},
	}
	for _, tc := range cases {
		for _, geo := range []bool{true, false} {
			tc := tc
			name := tc.name + " (Geometrie unbekannt)"
			o := fragOpts{}
			if geo {
				name = tc.name + " (Cluster 32 KiB laut Dateisystem)"
				o = fragOpts{Cluster: 32 << 10, Heap: tc.disk0}
			}
			t.Run(name, func(t *testing.T) {
				img := buildFragDisk(t, 9*MB, 7, append(tc.decoys, tc.parts...))
				src := bytes.NewReader(img)
				// am Stück gelesen ist das Video kaputt
				if intact, ok := mp4Contiguous(src, tc.disk0, int64(len(img))-tc.disk0, 0); intact && ok {
					t.Fatal("zerstückeltes Video gilt am Stück als heil")
				}
				r, ok := reassembleMP4(src, int64(len(img)), tc.disk0, moovIndex(img), o, nil)
				if !ok {
					t.Fatal("nicht zusammengesetzt")
				}
				got := make([]byte, r.m.size)
				if _, err := (&fragReader{src, r.m}).ReadAt(got, 0); err != nil {
					t.Fatal(err)
				}
				if sha256.Sum256(got) != sha256.Sum256(tc.file) {
					t.Fatalf("Ergebnis weicht ab (Größe %d statt %d, Stücke %v)", len(got), len(tc.file), r.m.ext)
				}
				if r.frags != tc.frags {
					t.Errorf("%d Stücke, erwartet %d", r.frags, tc.frags)
				}
				if geo && r.class() != ClassReconstructed {
					t.Errorf("mit bekannter Clustergröße muss das Ergebnis belegt sein: %s", r.proof)
				}
				t.Logf("Klasse %s – %s", r.class(), r.proof)
			})
		}
	}
	// Am Stück liegende Videos gelten als heil.
	for _, f := range [][]byte{a, b, c} {
		img := buildFragDisk(t, 2*MB, 3, []fragPart{{f, 0, int64(len(f)), 4096}})
		if intact, ok := mp4Contiguous(bytes.NewReader(img), 4096, int64(len(img))-4096, 0); !ok || (!intact && bytes.Contains(f[:64], []byte("ftyp"))) {
			// moov hinten: am Stück lesbar, wenn das Inhaltsverzeichnis direkt folgt
			if !ok {
				t.Errorf("am Stück liegendes Video nicht erkannt")
			} else {
				t.Errorf("am Stück liegendes Video gilt als kaputt")
			}
		}
	}
}
