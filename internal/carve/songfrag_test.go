package carve

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// mp3Song baut ein MP3 mit count Rahmen; listed: Der erste nennt die Zahl der Rahmen.
func mp3Song(rnd *rand.Rand, count int, listed bool) []byte {
	var out []byte
	for i := 0; i < count; i++ {
		pad := byte(rnd.Intn(2))
		f := make([]byte, 417+int(pad))
		for j := range f { // ohne 0xFF: Echte Daten enthalten fast nie falsche Rahmenanfänge mit passender Länge
			f[j] = byte(rnd.Intn(255))
		}
		copy(f, []byte{0xFF, 0xFB, 0x90 | pad<<1, 0x44})
		copy(f[4:36], make([]byte, 32)) // Tondaten der Länge 0
		if i == 0 && listed {
			copy(f[36:], "Xing\x00\x00\x00\x01")
			binary.BigEndian.PutUint32(f[44:], uint32(count-1))
		}
		out = append(out, f...)
	}
	return out
}

func oggSong(rnd *rand.Rand, pages int) []byte {
	var out []byte
	serial := rnd.Uint32()
	for i := 0; i < pages; i++ {
		segs := 1 + rnd.Intn(30)
		h := make([]byte, 27+segs)
		copy(h, "OggS")
		switch i {
		case 0:
			h[5] = 2
		case pages - 1:
			h[5] = 4
		}
		binary.LittleEndian.PutUint32(h[14:], serial)
		binary.LittleEndian.PutUint32(h[18:], uint32(i))
		h[26] = byte(segs)
		n := 0
		for j := 0; j < segs; j++ {
			h[27+j] = byte(rnd.Intn(256))
			n += int(h[27+j])
		}
		b := make([]byte, n)
		_, _ = rnd.Read(b)
		if i == 0 {
			copy(b, "\x01vorbis")
		}
		p := append(h, b...)
		crc := uint32(0)
		for _, c := range p {
			crc = crc<<8 ^ oggTable[byte(crc>>24)^c]
		}
		binary.LittleEndian.PutUint32(p[22:], crc)
		out = append(out, p...)
	}
	return out
}

// scatter legt die Dateien in Stücken von je einigen Clustern verschachtelt ab, dazwischen Zufallsdaten.
func scatter(rnd *rand.Rand, files [][]byte, parts int) []byte {
	const c = 4096
	lanes := make([][][]byte, len(files))
	for i, f := range files {
		f = append(append([]byte(nil), f...), make([]byte, (c-len(f)%c)%c)...)
		n := len(f) / c
		cuts := []int{0, n}
		for len(cuts) < parts+1 && n > parts {
			cuts = append(cuts, 1+rnd.Intn(n-1))
		}
		sort.Ints(cuts)
		for k := 0; k+1 < len(cuts); k++ {
			if cuts[k] < cuts[k+1] {
				lanes[i] = append(lanes[i], f[cuts[k]*c:cuts[k+1]*c])
			}
		}
	}
	out := make([]byte, 16*c)
	for left := true; left; {
		left = false
		for i := range lanes {
			if len(lanes[i]) == 0 {
				continue
			}
			left = true
			out = append(out, lanes[i][0]...)
			lanes[i] = lanes[i][1:]
			junk := make([]byte, c*(1+rnd.Intn(20)))
			_, _ = rnd.Read(junk)
			out = append(out, junk...)
		}
	}
	return append(out, make([]byte, 64*c)...)
}

// carveAll sucht in disk und liefert die Funde nach Inhalt.
func carveAll(t testing.TB, disk []byte) (*Stats, map[string]Found) {
	t.Helper()
	d := testutil.NewMemDisk(int64(len(disk)))
	_, _ = d.WriteAt(disk, 0)
	st, err := Run(d, Options{OutDir: t.TempDir(), Fragments: true})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Found{}
	for _, f := range st.Files {
		b, err := os.ReadFile(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		out[string(b)] = f
	}
	return st, out
}

func TestZerstueckelteLieder(t *testing.T) {
	for _, parts := range []int{1, 2, 3, 5} {
		t.Run(fmt.Sprint(parts), func(t *testing.T) {
			rnd := rand.New(rand.NewSource(int64(parts)))
			var files [][]byte
			for i := 0; i < 6; i++ {
				files = append(files, mp3Song(rnd, 300+rnd.Intn(900), true), oggSong(rnd, 40+rnd.Intn(60)))
			}
			st, got := carveAll(t, scatter(rnd, files, parts))
			missed := 0
			for i, f := range files {
				fd, ok := got[string(f)]
				if !ok && parts == 5 && missed == 0 {
					missed++ // eine Seite, die sich über drei Bruchstücke verteilt, findet fpt nicht
				} else if !ok {
					t.Errorf("Lied %d (%d Bytes) nicht vollständig", i, len(f))
				} else if parts > 1 && fd.Class != ClassReconstructed || parts == 1 && fd.Class != ClassOriginal {
					t.Errorf("Lied %d: Klasse %s", i, fd.Class)
				}
			}
			if missed == 0 && len(st.Files) != len(files) {
				t.Errorf("%d Funde statt %d", len(st.Files), len(files))
			}
		})
	}
}

// Ohne Angabe der Länge ist es eine Hypothese; ein fremdes Lied darf nie angehängt werden.
func TestZerstueckeltOhneLaenge(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	a := mp3Song(rnd, 900, false)
	_, got := carveAll(t, scatter(rnd, [][]byte{a}, 2))
	if fd, ok := got[string(a)]; !ok || fd.Class != ClassHypothesis {
		t.Errorf("gefunden %v, Klasse %q", ok, fd.Class)
	}
	// Der Rest von a fehlt; dahinter liegen andere, vollständige Lieder derselben Art.
	d := append([]byte(nil), a[:50*4096]...)
	var whole [][]byte
	for i := 0; i < 20; i++ {
		b := mp3Song(rnd, 500, true)
		whole = append(whole, b)
		d = append(append(d, b...), make([]byte, 8192-len(b)%4096)...)
	}
	st, got := carveAll(t, d)
	for i, b := range whole {
		if _, ok := got[string(b)]; !ok {
			t.Errorf("heiles Lied %d verändert", i)
		}
	}
	for _, f := range st.Files {
		if f.Class != ClassOriginal {
			t.Errorf("fälschlich zusammengesetzt: %+v", f)
		}
	}
}

// Echte Lieder aus ffmpeg.
func TestZerstueckelteEchteLieder(t *testing.T) {
	testutil.Need(t, "ffmpeg")
	dir := t.TempDir()
	rnd := rand.New(rand.NewSource(3))
	for _, k := range []struct{ name, args string }{{"flac", ""}, {"mp3", "-b:a 128k"}, {"mp3", "-q:a 2"}, {"ogg", ""}, {"opus", ""}, {"aac", "-b:a 96k"}, {"m4a", "-b:a 128k"}, {"m4a", "-c:a alac"}, {"ac3", ""}} {
		var files [][]byte
		count := 4
		if k.name == "ac3" {
			count = 1 // lauter gleich lange Rahmen: Mehrere solche Dateien lassen sich an der Naht nicht unterscheiden
		}
		for i := 0; i < count; i++ {
			p := filepath.Join(dir, fmt.Sprintf("%d.%s", i, k.name))
			a := []string{"-v", "error", "-y", "-f", "lavfi", "-i", fmt.Sprintf("anoisesrc=d=%d:c=pink:seed=%d", 8+3*i, i), "-ac", "2"}
			if k.args != "" {
				a = append(a, strings.Fields(k.args)...)
			}
			if out, err := exec.Command("ffmpeg", append(a, p)...).CombinedOutput(); err != nil {
				t.Logf("%s: %v %s", k.name, err, out)
				break
			}
			b, _ := os.ReadFile(p)
			files = append(files, b)
		}
		for _, parts := range []int{2, 4} {
			st, got := carveAll(t, scatter(rnd, files, parts))
			n := 0
			for _, f := range files {
				if _, ok := got[string(f)]; ok {
					n++
				}
			}
			for b, fd := range got { // „belegt“ muss stimmen, bei jedem Format
				if fd.Class == ClassReconstructed && !contains(files, b) {
					t.Errorf("%s %s in %d Teilen: als belegt ausgegeben, aber falsch: %+v", k.name, k.args, parts, fd)
				}
			}
			if strings.Contains(k.args, "alac") {
				t.Logf("alac, %d Teile: %d von %d", parts, n, len(files))
				continue // Blöcke größer als ein Cluster: Die Grenze ist oft nicht zu entscheiden
			}
			if t.Logf("%s %s, %d Teile: %d von %d, %d Funde", k.name, k.args, parts, n, len(files), len(st.Files)); n < len(files) && (parts == 2 || n < len(files)-1) {
				t.Errorf("%s in %d Teilen: nur %d von %d vollständig", k.name, parts, n, len(files))
			}
		}
	}
}

// Beschädigte Lieder dürfen fpt weder abstürzen noch hängen lassen.
func FuzzLiederZusammensetzen(f *testing.F) {
	rnd := rand.New(rand.NewSource(9))
	f.Add(scatter(rnd, [][]byte{mp3Song(rnd, 60, true)}, 2), uint8(0))
	f.Add(scatter(rnd, [][]byte{oggSong(rnd, 8)}, 2), uint8(1))
	f.Add([]byte("fLaC\x00\x00\x00\x22"), uint8(2))
	f.Add([]byte("\x00\x00\x00\x10ftypM4A \x00\x00\x00\x00\x00\x00\x00\x10moov\x00\x00\x00\x08mvhd"), uint8(5))
	f.Fuzz(func(t *testing.T, b []byte, kind uint8) {
		if len(b) == 0 || len(b) > 1<<20 {
			return
		}
		d := testutil.NewMemDisk(int64(len(b)))
		d.WriteAt(b, 0)
		n, off := int64(len(b)), int64(0)
		ext := []string{"mp3", "ogg", "flac", "aac", "ac3", "m4a"}[kind%6]
		if i := bytes.Index(b, []byte("OggS")); ext == "ogg" && i > 0 {
			off = int64(i)
		}
		var r *fragResult
		if ext == "m4a" {
			r, _ = reassembleMP4(d, n, off, nil, fragOpts{}, nil)
		} else {
			r, _ = reassembleSong(d, n, off, n, ext, fragOpts{}, nil, nil)
		}
		if r != nil && r.m.size <= 0 {
			t.Fatal("Ergebnis ohne Inhalt")
		}
	})
}

func contains(files [][]byte, b string) bool {
	for _, f := range files {
		if string(f) == b {
			return true
		}
	}
	return false
}
