package fsx

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// Gegenprobe am Inhalt: Genau die Dateien, die sich nach dem Nullen der Stellen anders lesen, muss DamagedFiles nennen.
func TestDamagedFiles(t *testing.T) {
	need := func(t *testing.T, names ...string) { // t des Untertests: nur dieser entfällt
		for _, n := range names {
			if _, err := exec.LookPath(n); err != nil {
				t.Skip(n + " fehlt")
			}
		}
	}
	run := func(name string, args ...string) {
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	rnd := rand.New(rand.NewSource(7))
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	_ = os.MkdirAll(filepath.Join(src, "ordner"), 0o755)
	for i := 0; i < 40; i++ {
		b := make([]byte, 1000+rnd.Intn(900000))
		rnd.Read(b)
		if err := os.WriteFile(filepath.Join(src, []string{"", "ordner"}[i%2], fmt.Sprintf("datei%02d.bin", i)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	img := filepath.Join(dir, "fs.img")
	for _, kind := range []string{"ext4", "fat32", "ntfs"} {
		t.Run(kind, func(t *testing.T) {
			_ = os.Remove(img)
			if err := os.WriteFile(img, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(img, 64<<20); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "ext4":
				need(t, "mkfs.ext4")
				run("mkfs.ext4", "-q", "-F", "-d", src, img)
			case "ntfs":
				need(t, "mkfs.ntfs", "ntfscp")
				run("mkfs.ntfs", "-q", "-F", "-f", img)
				for i := 0; i < 40; i++ {
					n := fmt.Sprintf("datei%02d.bin", i)
					run("ntfscp", "-f", img, filepath.Join(src, []string{"", "ordner"}[i%2], n), n)
				}
			default:
				need(t, "mkfs.fat", "mcopy")
				run("mkfs.fat", "-F", "32", img)
				run("mcopy", "-s", "-i", img, filepath.Join(src, "ordner"), "::")
				for i := 0; i < 40; i += 2 {
					run("mcopy", "-i", img, filepath.Join(src, fmt.Sprintf("datei%02d.bin", i)), "::")
				}
			}
			fsBytes, err := os.ReadFile(img)
			if err != nil {
				t.Fatal(err)
			}
			const off = 1 << 20
			good := append(make([]byte, off), fsBytes...)
			before := contentSums(t, good, off)
			if len(before) < 40 {
				t.Fatalf("nur %d Dateien", len(before))
			}
			var all [][2]int64
			fs, _ := OpenAny(bytes.NewReader(good), off)
			list, _ := fs.List(false, nil)
			for i, f := range list {
				if rs := fileRanges(fs, f); i%6 == 0 && !f.Dir && len(rs) > 0 {
					all = append(all, [2]int64{rs[len(rs)-1][0] / 512 * 512, 512})
				}
			}
			a, _ := AllocationAt(bytes.NewReader(good), off)
			all = append(all, [2]int64{a.Free[len(a.Free)-1][0], 4096}) // freier Platz: betrifft niemanden
			bad := Merge(all)
			broken := append([]byte(nil), good...)
			for _, r := range bad {
				copy(broken[r[0]:r[0]+r[1]], make([]byte, r[1]))
			}
			var want []string
			for p, s := range contentSums(t, broken, off) {
				if s != before[p] {
					want = append(want, p)
				}
			}
			sort.Strings(want)
			d, err := DamagedFiles(bytes.NewReader(broken), off, bad)
			if err != nil || len(want) < 4 || !reflect.DeepEqual(d.Files, want) || d.Other != 0 {
				t.Fatalf("%v\n%+v\nerwartet %v", err, d, want)
			}
			// FAT bzw. Gruppentabelle: Verwaltungsdaten
			if d, err := DamagedFiles(bytes.NewReader(good), off, [][2]int64{{off + 8192*2, 512}}); err != nil || d.Other != 512 || len(d.Files) != 0 {
				t.Errorf("Verwaltungsdaten: %+v %v", d, err)
			}
		})
	}
}

func contentSums(t *testing.T, b []byte, off int64) map[string]string {
	fs, err := OpenAny(bytes.NewReader(b), off)
	if err != nil {
		t.Fatal(err)
	}
	list, err := fs.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, f := range list {
		if f.Dir || f.Deleted || f.Size == 0 {
			continue
		}
		h := sha256.New()
		if err := fs.(Recoverer).Recover(f, h); err != nil {
			t.Fatalf("%s: %v", f.Path, err)
		}
		m[f.Path] = fmt.Sprintf("%x", h.Sum(nil))
	}
	return m
}
