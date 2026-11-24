package wim

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func writeParts(t *testing.T, src []byte, limit int64, dir string) []Part {
	parts, err := PlanSplit(bytes.NewReader(src), int64(len(src)), limit, "install.swm")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range parts {
		var b bytes.Buffer
		if _, err := io.Copy(&b, p.Reader(bytes.NewReader(src))); err != nil {
			t.Fatal(err)
		}
		if int64(b.Len()) != p.Size {
			t.Fatalf("%s: %d statt %d Bytes", p.Name, b.Len(), p.Size)
		}
		if p.Size > limit {
			t.Fatalf("%s überschreitet Grenze", p.Name)
		}
		os.WriteFile(filepath.Join(dir, p.Name), b.Bytes(), 0o644)
	}
	return parts
}

func TestSplitStructure(t *testing.T) {
	src, err := os.ReadFile("testdata/klein.wim")
	if err != nil {
		t.Fatal(err)
	}
	inf, err := Inspect(bytes.NewReader(src), int64(len(src)))
	if err != nil || inf.Images != 2 || inf.Compression != "LZX" {
		t.Fatalf("%+v %v", inf, err)
	}
	dir := t.TempDir()
	parts := writeParts(t, src, 120000, dir)
	if len(parts) < 3 || parts[0].Name != "install.swm" || parts[1].Name != "install2.swm" {
		t.Fatalf("Teile: %d", len(parts))
	}
	orig, _ := open(bytes.NewReader(src), int64(len(src)))
	total := 0
	for i, p := range parts {
		b, _ := os.ReadFile(filepath.Join(dir, p.Name))
		h := b[:headerSize]
		if binary.LittleEndian.Uint16(h[40:]) != uint16(i+1) || binary.LittleEndian.Uint16(h[42:]) != uint16(len(parts)) ||
			binary.LittleEndian.Uint32(h[16:])&flagSpanned == 0 {
			t.Fatalf("Kopf von Teil %d falsch", i+1)
		}
		lt := parseRes(h[48:])
		for o := lt.off; o < lt.off+lt.size; o += entrySize {
			e := parseRes(b[o:])
			if binary.LittleEndian.Uint16(b[o+24:]) != uint16(i+1) {
				t.Fatal("Teilnummer im Eintrag falsch")
			}
			if e.flags&resMetadata != 0 && i != 0 {
				t.Fatal("Metadaten nicht in Teil 1")
			}
			// Inhalt identisch mit Original (über SHA-1-Feld zuordnen)
			for _, oe := range orig.entries {
				if bytes.Equal(oe.raw[30:50], b[o+30:o+50]) && !bytes.Equal(src[oe.res.off:oe.res.off+oe.res.size], b[e.off:e.off+e.size]) {
					t.Fatal("Ressourceninhalt verändert")
				}
			}
			total++
		}
	}
	if total != len(orig.entries) {
		t.Fatalf("%d von %d Ressourcen", total, len(orig.entries))
	}
}

// Prüfung mit wimlib (falls installiert): Integrität und Entpacken des geteilten Images.
func TestSplitWithWimlib(t *testing.T) {
	if _, err := exec.LookPath("wimlib-imagex"); err != nil {
		t.Skip("wimlib-imagex fehlt")
	}
	src, _ := os.ReadFile("testdata/klein.wim")
	dir := t.TempDir()
	writeParts(t, src, 120000, dir)
	ref := filepath.Join(dir, "install*.swm")
	if out, err := exec.Command("wimlib-imagex", "verify", filepath.Join(dir, "install.swm"), "--ref="+ref).CombinedOutput(); err != nil {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	for _, img := range []string{"1", "2"} {
		a, b := filepath.Join(dir, "a"+img), filepath.Join(dir, "b"+img)
		if out, err := exec.Command("wimlib-imagex", "apply", filepath.Join(dir, "install.swm"), img, a, "--ref="+ref).CombinedOutput(); err != nil {
			t.Fatalf("apply: %v\n%s", err, out)
		}
		os.WriteFile(filepath.Join(dir, "orig.wim"), src, 0o644)
		if out, err := exec.Command("wimlib-imagex", "apply", filepath.Join(dir, "orig.wim"), img, b).CombinedOutput(); err != nil {
			t.Fatalf("apply orig: %v\n%s", err, out)
		}
		if out, err := exec.Command("diff", "-r", a, b).CombinedOutput(); err != nil {
			t.Fatalf("Unterschiede: %s", out)
		}
	}
}

func TestRejects(t *testing.T) {
	if _, err := PlanSplit(bytes.NewReader([]byte("kein wim")), 8, 0, "x.swm"); err == nil {
		t.Fatal("Müll akzeptiert")
	}
	src, _ := os.ReadFile("testdata/klein.wim")
	if _, err := PlanSplit(bytes.NewReader(src), int64(len(src)), 1000, "x.swm"); err == nil {
		t.Fatal("zu kleine Teilgröße akzeptiert")
	}
}

func FuzzPlan(f *testing.F) {
	src, _ := os.ReadFile("testdata/klein.wim")
	f.Add(src)
	f.Fuzz(func(t *testing.T, b []byte) {
		parts, err := PlanSplit(bytes.NewReader(b), int64(len(b)), 1<<20, "a.swm")
		if err != nil {
			return
		}
		for _, p := range parts {
			io.Copy(io.Discard, p.Reader(bytes.NewReader(b)))
		}
	})
}
