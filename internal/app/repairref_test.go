package app

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fpt repair --ref baut einer abgebrochenen Aufnahme (ohne moov) den Index aus einer Referenz neu auf.
func TestRepairWithReference(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg nicht installiert")
	}
	dir := t.TempDir()
	mk := func(name, src, secs string) string {
		p := filepath.Join(dir, name)
		out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", src+"=size=320x240:rate=25", "-t", secs,
			"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", p).CombinedOutput()
		if err != nil {
			t.Fatalf("ffmpeg: %v\n%s", err, out)
		}
		return p
	}
	ref := mk("ref.mp4", "testsrc2", "1")
	orig := mk("urlaub.mp4", "testsrc", "3")
	b, _ := os.ReadFile(orig)
	moov := strings.Index(string(b), "moov") - 4
	mdat := strings.Index(string(b), "mdat") - 4
	b = b[:moov-500]
	binary.BigEndian.PutUint32(b[mdat:], 0)
	broken := filepath.Join(dir, "IMG_0815.MP4")
	os.WriteFile(broken, b, 0o644)
	// Ohne Referenz: Hinweis auf --ref
	if out := mustOK(t, "repair", broken); !strings.Contains(out, "--ref") {
		t.Fatalf("kein Hinweis auf --ref:\n%s", out)
	}
	out := mustOK(t, "repair", broken, "--ref", ref, "--out", filepath.Join(dir, "fertig"))
	if !strings.Contains(out, "Index neu aufgebaut") || !strings.Contains(out, "B-Frames geordnet") {
		t.Fatalf("%s", out)
	}
	fixed := filepath.Join(dir, "fertig", "IMG_0815.MP4")
	if msg, err := exec.Command("ffmpeg", "-v", "error", "-i", fixed, "-f", "null", "-").CombinedOutput(); err != nil || len(msg) > 0 {
		t.Fatalf("repariertes Video nicht abspielbar: %v\n%s", err, msg)
	}
	// Unpassende Referenz (Bild statt Video): Fehler, keine Datei
	png := filepath.Join(dir, "bild.png")
	os.WriteFile(png, []byte("\x89PNG\r\n\x1a\n"), 0o644)
	if code, out := runFpt(t, "repair", broken, "--ref", png, "--out", filepath.Join(dir, "nix")); code == 0 || !strings.Contains(out, "keinen Index") {
		t.Fatalf("unpassende Referenz: Exit %d\n%s", code, out)
	}
}
