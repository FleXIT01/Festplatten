package carve

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"testing"
)

// testZip baut ein Archiv wie ein Office-Dokument: viele kleine und einige große Einträge,
// gepackt (deflate) und ungepackt (store), mit Datenbeschreibung (wie Office/Java).
func testZip(t *testing.T, seed int64) []byte {
	t.Helper()
	rnd := rand.New(rand.NewSource(seed))
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	words := []string{"Rechnung", "Kunde", "Betrag", "Festplatte", "Datenrettung", "Wien", "Graz", "Linz", "€", "2026"}
	for i := 0; i < 22; i++ {
		method := zip.Deflate
		var data []byte
		switch i % 4 {
		case 0: // ungepacktes Foto (zufällig, nicht komprimierbar)
			method = zip.Store
			data = make([]byte, 20000+rnd.Intn(60000))
			rnd.Read(data)
		case 1: // großes XML
			var b bytes.Buffer
			for b.Len() < 150000+rnd.Intn(100000) {
				fmt.Fprintf(&b, "<w:t>%s %d</w:t>", words[rnd.Intn(len(words))], rnd.Intn(100000))
			}
			data = b.Bytes()
		default:
			data = []byte(fmt.Sprintf("<xml>%d %s</xml>", i, words[i%len(words)]))
		}
		f, err := w.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("word/teil%02d.xml", i), Method: method})
		if err != nil {
			t.Fatal(err)
		}
		f.Write(data)
	}
	w.Close()
	return buf.Bytes()
}

// eocdIndex sucht alle Verzeichnis-Enden (wie die Hauptsuche mit --fragments).
func eocdIndex(img []byte) []int64 {
	var out []int64
	for i := 0; ; {
		k := bytes.Index(img[i:], []byte("PK\x05\x06"))
		if k < 0 {
			return out
		}
		out = append(out, int64(i+k))
		i += k + 1
	}
}

func TestZIPFragments(t *testing.T) {
	a := testZip(t, 1)
	b := testZip(t, 2) // ein anderes Archiv mit gleichen Namen als Störer
	const MB = 1 << 20
	cl := func(n int64) int64 { return n * 32 << 10 }
	n := int64(len(a))
	if n < cl(12) {
		t.Fatalf("Testarchiv zu klein: %d", n)
	}
	cases := []struct {
		name  string
		parts []fragPart
		disk0 int64
		frags int
	}{
		{"3 Stücke aufsteigend", []fragPart{{a, 0, cl(3), 1 * MB}, {a, cl(3), cl(8), 3 * MB}, {a, cl(8), n, 5 * MB}}, 1 * MB, 3},
		{"4 Stücke, eines davor", []fragPart{{a, 0, cl(2), 4 * MB}, {a, cl(2), cl(5), 1*MB + cl(1)}, {a, cl(5), cl(11), 6 * MB}, {a, cl(11), n, 2 * MB}}, 4 * MB, 4},
		{"2 Stücke, Grenze im Verzeichnis-Rest", []fragPart{{a, 0, (n - 4096) / 4096 * 4096, 1 * MB}, {a, (n - 4096) / 4096 * 4096, n, 7 * MB}}, 1 * MB, 2},
	}
	for _, tc := range cases {
		for _, geo := range []bool{true, false} {
			o := fragOpts{}
			name := tc.name
			if geo {
				o = fragOpts{Cluster: 32 << 10, Heap: tc.disk0}
				name += " (Cluster bekannt)"
			}
			t.Run(name, func(t *testing.T) {
				img := buildFragDisk(t, 9*MB, 11, append([]fragPart{{b, 0, int64(len(b)), 8*MB - int64(len(b))/4096*4096 - 8192}}, tc.parts...))
				src := bytes.NewReader(img)
				if intact, ok := zipContiguous(src, tc.disk0, int64(len(img))-tc.disk0); intact && ok {
					t.Fatal("zerstückeltes Archiv gilt am Stück als heil")
				}
				r, ok := reassembleZIP(src, int64(len(img)), tc.disk0, eocdIndex(img), o, nil)
				if !ok {
					t.Fatal("nicht zusammengesetzt")
				}
				got := make([]byte, r.m.size)
				(&fragReader{src, r.m}).ReadAt(got, 0)
				if sha256.Sum256(got) != sha256.Sum256(a) {
					t.Fatalf("Ergebnis weicht ab: %v", r.m.ext)
				}
				if r.frags != tc.frags {
					t.Errorf("%d Stücke statt %d", r.frags, tc.frags)
				}
				t.Logf("%s – %s", r.class(), r.proof)
			})
		}
	}
	img := buildFragDisk(t, 2*MB, 3, []fragPart{{a, 0, n, 4096}})
	if intact, ok := zipContiguous(bytes.NewReader(img), 4096, int64(len(img))-4096); !ok || !intact {
		t.Error("am Stück liegendes Archiv nicht als heil erkannt")
	}
}
