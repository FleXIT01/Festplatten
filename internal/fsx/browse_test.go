package fsx

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// walkBrowser liest über Browser jeden Ordner und jede Datei.
func walkBrowser(t *testing.T, b Browser) map[string]string {
	t.Helper()
	out := map[string]string{}
	var walk func(id uint64, path string, depth int)
	walk = func(id uint64, path string, depth int) {
		es, err := b.ReadDir(id)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, e := range es {
			p := path + "/" + e.Name
			if depth > 20 {
				t.Fatalf("Schleife: %s", p)
			}
			_, err := b.ReadDir(e.ID)
			if err == nil {
				if e.File {
					t.Errorf("%s: Ordner als Datei gemeldet", p)
				}
				walk(e.ID, p, depth+1)
				continue
			}
			if !errors.Is(err, ErrNoDir) {
				t.Errorf("%s: %v", p, err)
			}
			if f, err := b.File(e.ID, e.Name, p); err == nil {
				out[p] = inhalt(f)
			}
		}
	}
	walk(b.Root(), "", 0)
	return out
}

func inhalt(f *FileEntry) string {
	h := sha256.New()
	err := f.WriteContent(h)
	return fmt.Sprintf("%d %x %v", f.Size, h.Sum(nil)[:8], err)
}

// checkBrowse: Der gezielte Weg muss dieselben Dateien mit demselben Inhalt liefern wie die ganze Liste.
func checkBrowse(t *testing.T, open func() (Lister, error)) int {
	t.Helper()
	l, err := open()
	if err != nil {
		t.Fatal(err)
	}
	files, err := l.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, f := range files {
		if !f.Deleted && !f.Dir && !strings.HasPrefix(f.Path, "/$Verwaist") && !(f.ID < 32 && l.Kind() == "NTFS") {
			want[f.Path] = inhalt(f)
		}
	}
	l, _ = open()
	got := walkBrowser(t, l.(Browser))
	var diff []string
	for p, c := range want {
		if got[p] != c {
			diff = append(diff, fmt.Sprintf("%s: Liste %q, gezielt %q", p, c, got[p]))
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok && !strings.HasPrefix(p, "/$Extend") {
			diff = append(diff, p+": nur gezielt gefunden")
		}
	}
	sort.Strings(diff)
	for i, d := range diff {
		if i == 10 {
			t.Errorf("… und %d weitere", len(diff)-10)
			break
		}
		t.Error(d)
	}
	if len(want) == 0 {
		t.Error("keine Dateien im Abbild")
	}
	return len(want)
}

func TestBrowseWieList(t *testing.T) {
	list, _ := filepath.Glob("testdata/*.img.gz")
	n := 0
	for _, p := range list {
		name := strings.TrimSuffix(filepath.Base(p), ".img.gz")
		if strings.HasPrefix(name, "btrfs-t") { // Mehrgeräte-Verbund
			continue
		}
		img := loadImg(t, name)
		open := func() (Lister, error) { return OpenBrowse(bytes.NewReader(img), 0) }
		l, err := open()
		if err != nil {
			continue
		}
		if _, ok := l.(Browser); !ok {
			continue
		}
		n++
		t.Run(name, func(t *testing.T) { t.Logf("%s: %d Dateien", l.Kind(), checkBrowse(t, open)) })
	}
	if n < 6 {
		t.Errorf("nur %d Abbilder geprüft", n)
	}
}

// TestBrowseAPFS: von macOS angelegtes Fusion Drive.
func TestBrowseAPFS(t *testing.T) {
	schnell, langsam := loadSparse(t, "fusion-schnell"), loadSparse(t, "fusion-langsam")
	defer func(old func() []ReaderAt) { APFSFusionMembers = old }(APFSFusionMembers)
	APFSFusionMembers = func() []ReaderAt { return []ReaderAt{langsam} }
	t.Logf("%d Dateien", checkBrowse(t, func() (Lister, error) {
		l, err := OpenAPFS(schnell, 0)
		if err == nil {
			LiveOnly(l)
		}
		return l, err
	}))
}

// TestBrowseGross: volle Ordner und stark zerstückelte Dateien, angelegt von den echten Werkzeugen.
func TestBrowseGross(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("braucht root")
	}
	for _, c := range []struct {
		name  string
		mkfs  []string
		mount []string
	}{
		{"ntfs", []string{"mkntfs", "-Q", "-F", "-c", "4096"}, []string{"ntfs-3g"}},
		{"ext4", []string{"mkfs.ext4", "-q", "-F"}, []string{"mount", "-o", "loop"}},
		{"xfs", []string{"mkfs.xfs", "-q", "-f"}, []string{"mount", "-o", "loop"}},
		{"btrfs", []string{"mkfs.btrfs", "-q", "-f"}, []string{"mount", "-o", "loop"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			img, mnt := filepath.Join(t.TempDir(), "x.img"), t.TempDir()
			if err := os.WriteFile(img, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(img, 400<<20); err != nil {
				t.Fatal(err)
			}
			for _, a := range [][]string{append(c.mkfs, img), append(c.mount, img, mnt)} {
				if out, err := exec.Command(a[0], a[1:]...).CombinedOutput(); err != nil {
					t.Skipf("%s: %v %s", a[0], err, out)
				}
			}
			err := fillBig(mnt)
			if out, uerr := exec.Command("umount", mnt).CombinedOutput(); uerr != nil {
				t.Fatalf("umount: %s", out)
			}
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(img)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if n := checkBrowse(t, func() (Lister, error) { return OpenBrowse(f, 0) }); n < 3000 {
				t.Errorf("nur %d Dateien", n)
			}
		})
	}
}

// fillBig legt einen Ordner mit 3000 Dateien an (danach jede fünfte gelöscht), tiefe Ordner und zwei Dateien, die
// abwechselnd wachsen.
func fillBig(mnt string) error {
	big := filepath.Join(mnt, "Ordner mit vielen Dateien")
	deep := filepath.Join(mnt, "a/b/c/d/e/f")
	for _, d := range []string{big, deep} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	for i := 0; i < 4000; i++ {
		p := filepath.Join(big, fmt.Sprintf("Datei mit langem Namen %05d äöü.txt", i))
		if err := os.WriteFile(p, bytes.Repeat([]byte{byte(i)}, i%3000), 0o644); err != nil {
			return err
		}
	}
	for i := 0; i < 4000; i += 5 {
		if err := os.Remove(filepath.Join(big, fmt.Sprintf("Datei mit langem Namen %05d äöü.txt", i))); err != nil {
			return err
		}
	}
	x, err := os.Create(filepath.Join(deep, "eins"))
	if err != nil {
		return err
	}
	defer x.Close()
	y, err := os.Create(filepath.Join(deep, "zwei"))
	if err != nil {
		return err
	}
	defer y.Close()
	for i := 0; i < 3000; i++ {
		for k, w := range []io.Writer{x, y} {
			if _, err := w.Write(bytes.Repeat([]byte{byte(i + k)}, 4096)); err != nil {
				return err
			}
		}
		if i%3 == 0 {
			_, _ = x.Sync(), y.Sync()
		}
	}
	return nil
}

// FuzzBrowse verändert echte Abbilder und liest sie gezielt: kein Absturz, keine Endlosschleife.
func FuzzBrowse(f *testing.F) {
	var imgs [][]byte
	for _, n := range []string{"ntfs", "slack-ntfs", "e4", "luecken-ext2", "xfs", "btrfs", "f2fs-android"} {
		imgs = append(imgs, loadImg(f, n))
		for _, off := range []uint32{1024, 0x4000, 0x10000, 0x200000} {
			f.Add(uint8(len(imgs)-1), off, []byte{0xff, 0xff, 0xff, 0xff})
		}
	}
	f.Fuzz(func(t *testing.T, which uint8, off uint32, patch []byte) {
		base := imgs[int(which)%len(imgs)]
		l, err := OpenBrowse(overlayR{base, int(off) % len(base), patch}, 0)
		if err != nil {
			return
		}
		fuzzWalk(l)
	})
}

// FuzzBrowseAPFS dasselbe für APFS; verändert wird ein belegter Block.
func FuzzBrowseAPFS(f *testing.F) {
	schnell := loadSparseTB(f, "fusion-schnell")
	var blocks []int64
	for b := range schnell.blk {
		blocks = append(blocks, b)
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i] < blocks[j] })
	f.Add(uint16(0), uint16(32), []byte{0xff})
	f.Fuzz(func(t *testing.T, which, off uint16, patch []byte) {
		b := blocks[int(which)%len(blocks)]
		m := map[int64][]byte{}
		for k, v := range schnell.blk {
			m[k] = v
		}
		x := append([]byte{}, m[b]...)
		copy(x[int(off)%len(x):], patch)
		m[b] = x
		l, err := OpenAPFS(&sparseR{size: schnell.size, blk: m}, 0)
		if err != nil {
			return
		}
		LiveOnly(l)
		fuzzWalk(l)
	})
}

func fuzzWalk(l Lister) {
	b, ok := l.(Browser)
	if !ok {
		return
	}
	todo := []uint64{b.Root()}
	for n := 0; n < 30 && len(todo) > 0; n++ {
		es, _ := b.ReadDir(todo[0])
		todo = todo[1:]
		for i, e := range es {
			if i == 20 {
				break
			}
			todo = append(todo, e.ID)
			if fe, err := b.File(e.ID, e.Name, "/"+e.Name); err == nil && fe.Size < 1<<20 {
				_ = fe.WriteContent(io.Discard)
			}
		}
	}
}
