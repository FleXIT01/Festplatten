package repair

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func needFFmpeg(t *testing.T) {
	t.Helper()
	for _, x := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(x); err != nil {
			t.Skipf("%s nicht installiert", x)
		}
	}
}

func ff(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// abbrechen simuliert eine Aufnahme, bei der das Gerät ausging: Index (moov) fehlt, mdat hat die
// Länge 0 und der Rest ist mitten in einem Bild abgeschnitten.
func abbrechen(t *testing.T, src, dst string, cut int) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	var mdatOff, moovOff int = -1, -1
	for p := 0; p+8 <= len(b); {
		size := int(binary.BigEndian.Uint32(b[p:]))
		switch string(b[p+4 : p+8]) {
		case "mdat":
			mdatOff = p
		case "moov":
			moovOff = p
		}
		if size < 8 {
			break
		}
		p += size
	}
	if mdatOff < 0 || moovOff < mdatOff {
		t.Fatalf("Testdatei: mdat %d, moov %d", mdatOff, moovOff)
	}
	b = b[:moovOff-cut]
	binary.BigEndian.PutUint32(b[mdatOff:], 0)
	os.WriteFile(dst, b, 0o644)
}

// framemd5 liefert die Prüfsummen der decodierten Bilder (in Darstellungsreihenfolge).
func framemd5(t *testing.T, file, stream string) []string {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-map", "0:"+stream, "-f", "framemd5", "-").Output()
	if err != nil {
		t.Fatalf("framemd5 %s: %v", file, err)
	}
	var sums []string
	for _, l := range strings.Split(string(out), "\n") {
		if l == "" || l[0] == '#' {
			continue
		}
		f := strings.Split(l, ",")
		sums = append(sums, strings.TrimSpace(f[len(f)-1]))
	}
	return sums
}

// completePackets zählt die Videopakete des Originals, die in der abgeschnittenen Datei vollständig liegen.
func completePackets(t *testing.T, orig, broken string) int {
	t.Helper()
	st, _ := os.Stat(broken)
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v", "-show_entries", "packet=pos,size", "-of", "csv=p=0", orig).Output()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var size, pos int64
		if _, err := fmt.Sscanf(strings.TrimSpace(l), "%d,%d", &size, &pos); err != nil {
			t.Fatalf("ffprobe: %q", l)
		}
		if pos+size <= st.Size() {
			n++
		}
	}
	return n
}

func decodeErrors(t *testing.T, file string) string {
	out, _ := exec.Command("ffmpeg", "-v", "error", "-i", file, "-f", "null", "-").CombinedOutput()
	return string(out)
}

func TestRebuildMP4FromReference(t *testing.T) {
	needFFmpeg(t)
	cases := []struct {
		name    string
		ext     string
		venc    []string
		aenc    []string
		pcm     bool
		reorder bool
	}{
		{"h264-bframes-aac", ".mp4", []string{"-c:v", "libx264", "-preset", "veryfast", "-g", "30", "-bf", "2"}, []string{"-c:a", "aac", "-b:a", "96k"}, false, true},
		{"h264-baseline-pcm-mov", ".mov", []string{"-c:v", "libx264", "-profile:v", "baseline", "-preset", "veryfast", "-g", "25"}, []string{"-c:a", "pcm_s16le"}, true, false},
		{"hevc-bframes", ".mp4", []string{"-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:bframes=3:keyint=30", "-tag:v", "hvc1"}, nil, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			gen := func(name, pattern string, secs string) string {
				p := filepath.Join(dir, name+c.ext)
				args := []string{"-f", "lavfi", "-i", pattern + "=size=320x240:rate=25"}
				if c.aenc != nil {
					args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000")
				}
				args = append(args, "-t", secs, "-pix_fmt", "yuv420p")
				args = append(args, c.venc...)
				args = append(args, c.aenc...)
				ff(t, append(args, p)...)
				return p
			}
			ref := gen("referenz", "testsrc2", "2")
			orig := gen("aufnahme", "testsrc", "6")
			broken := filepath.Join(dir, "kaputt"+c.ext)
			abbrechen(t, orig, broken, 7000)
			if out := decodeErrors(t, broken); out == "" {
				t.Fatal("kaputte Datei lässt sich noch abspielen – Testaufbau falsch")
			}
			fixed := filepath.Join(dir, "repariert"+c.ext)
			info, err := RebuildMP4(broken, ref, fixed)
			if err != nil {
				t.Fatal(err)
			}
			if info.Reordered != c.reorder {
				t.Errorf("Umordnung %v, erwartet %v", info.Reordered, c.reorder)
			}
			if out := decodeErrors(t, fixed); out != "" {
				t.Errorf("Decoder meldet Fehler:\n%s", out)
			}
			want := framemd5(t, orig, "v")
			got := framemd5(t, fixed, "v")
			// Erwartet: genau die Bilder, deren Daten vor der Abbruchstelle vollständig vorliegen.
			if n := completePackets(t, orig, broken); info.Frames != n {
				t.Fatalf("%d Bilder statt %d vollständig vorhandener (Info %+v)", info.Frames, n, info)
			}
			if len(got) != info.Frames || len(got) > len(want) {
				t.Fatalf("%d Bilder decodiert, %d gefunden, Original %d", len(got), info.Frames, len(want))
			}
			// Bildgenau: jedes gerettete Bild gleicht dem Original an derselben Stelle – auch die Reihenfolge.
			// Bei B-Frames fehlen am Abbruch einzelne Bilder dazwischen; verglichen wird der Teil davor.
			n := len(got) - 6
			for i := 0; i < n; i++ {
				if got[i] != want[i] {
					t.Fatalf("Bild %d weicht ab (von %d)", i, n)
				}
			}
			if c.pcm {
				if info.AudioSamples == 0 {
					t.Fatal("PCM-Ton nicht übernommen")
				}
				a1, _ := exec.Command("ffmpeg", "-v", "error", "-i", orig, "-map", "0:a", "-t", "4", "-f", "md5", "-").Output()
				a2, _ := exec.Command("ffmpeg", "-v", "error", "-i", fixed, "-map", "0:a", "-t", "4", "-f", "md5", "-").Output()
				if len(a1) == 0 || !bytes.Equal(a1, a2) {
					t.Errorf("Ton weicht ab: %s / %s", a1, a2)
				}
			} else if c.aenc != nil && (info.AudioSamples != 0 || info.AudioNote == "") {
				t.Errorf("AAC-Ton: %+v", info)
			}
			t.Logf("%s: %d Bilder (%d Schlüsselbilder), %.1f s, Ton %d, übersprungen %d B", c.name, info.Frames, info.Keyframes, info.Seconds, info.AudioSamples, info.Skipped)
		})
	}
}

// Ohne passende Referenz gibt es eine verständliche Fehlermeldung statt einer kaputten Datei.
func TestRebuildMP4Refusals(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	ok := filepath.Join(dir, "heil.mp4")
	ff(t, "-f", "lavfi", "-i", "testsrc=size=160x120:rate=10", "-t", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", ok)
	if _, err := RebuildMP4(ok, ok, filepath.Join(dir, "x.mp4")); err == nil || !strings.Contains(err.Error(), "hat einen Index") {
		t.Errorf("heile Datei: %v", err)
	}
	mpeg4 := filepath.Join(dir, "mpeg4.mp4")
	ff(t, "-f", "lavfi", "-i", "testsrc=size=160x120:rate=10", "-t", "1", "-c:v", "mpeg4", mpeg4)
	broken := filepath.Join(dir, "kaputt.mp4")
	abbrechen(t, ok, broken, 100)
	if _, err := RebuildMP4(broken, mpeg4, filepath.Join(dir, "y.mp4")); err == nil || !strings.Contains(err.Error(), "H.264") {
		t.Errorf("MPEG-4-Referenz: %v", err)
	}
	// Referenz von einem anderen Codec (HEVC) zu H.264-Aufnahme: keine Bilder
	hevc := filepath.Join(dir, "hevc.mp4")
	ff(t, "-f", "lavfi", "-i", "testsrc=size=160x120:rate=10", "-t", "1", "-c:v", "libx265", "-x265-params", "log-level=error", "-tag:v", "hvc1", hevc)
	if _, err := RebuildMP4(broken, hevc, filepath.Join(dir, "z.mp4")); err == nil {
		t.Error("HEVC-Referenz für H.264-Aufnahme angenommen")
	}
}
