package fsx

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

// Die Images stammen von scripts/f2fstest/mkf2fs.sh: Ein Linux-Kernel in einer
// VM hat sie mit echtem F2FS befüllt (plain: Standard; android: extra_attr,
// flexible_inline_xattr, inode_crtime, Kompression mit LZ4/Zstd/LZO/LZO-RLE)
// und danach Dateien gelöscht. fsck.f2fs meldet beide als sauber.
var f2fsSums = map[string]string{
	"geloescht-gross.txt": "4a296e2fc6083ceb45f02db0608d45f429610cda9e9c7ec8dd14bcee6bd377e7",
	"geloescht-klein.bin": "a9219d4fd565ce0cb94e9684a85be171d288e3ff660de93dbd55e52aa0442a17",
	"gemischt.bin":        "14badfc45e98a4b01730e69dd226231320efede43f0024222e46621fda86de53",
	"gross.bin":           "0b4753331aae29c54fa998aaa89c6e4de9b86aaa8e6d11f5fb5ae50c38d6c66e",
	"inline.txt":          "dba9d4e1e17b1601dcc72221d973aa6dd5a37120a59e90ed41f9fced9e162799",
	"klein.bin":           "a93b9ac2c45a15e989f992a174395b0d67457a0a0fc3b0579e88a8e03db846f3",
	"mittel.txt":          "50d53369f1e903647062ade9becbcfffd5e2228dfd31cf40a3a0995b87a7b709",
	"text.txt":            "2ad517c422cf57785f00690a1d8b5098902282e700293a13f13cba2f3b03f243",
	"leer":                "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
}

func TestF2FS(t *testing.T) {
	type want struct {
		sum  string
		del  bool
		note string
	}
	common := map[string]want{
		"/text.txt":                  {"text.txt", false, ""},
		"/gross.bin":                 {"gross.bin", false, ""}, // 14 MB: Inode, direkte und indirekte Knoten
		"/inline.txt":                {"inline.txt", false, ""},
		"/klein.bin":                 {"klein.bin", false, ""},
		"/leer.txt":                  {"leer", false, ""},
		"/ordner/kurz.txt":           {"inline.txt", false, ""},
		"/ordner/unter/mittel.txt":   {"mittel.txt", false, ""},
		"/geloescht-gross.txt":       {"geloescht-gross.txt", true, ""},
		"/geloescht-klein.bin":       {"geloescht-klein.bin", true, ""},
		"/ordner/weg.bin":            {"geloescht-klein.bin", true, ""},
		"/geloescht-komprimiert.cmp": {"mittel.txt", true, ""},
		"/komprimiert.cmp":           {"text.txt", false, ""},
	}
	for _, img := range []string{"f2fs-plain", "f2fs-android"} {
		t.Run(img, func(t *testing.T) {
			b := loadImg(t, img)
			inf := Detect(memR(b), 0)
			if inf == nil || inf.Type != "F2FS" {
				t.Fatalf("nicht als F2FS erkannt: %+v", inf)
			}
			ls, err := OpenAny(memR(b), 0)
			if err != nil {
				t.Fatal(err)
			}
			files, err := ls.List(false, nil)
			if err != nil {
				t.Fatal(err)
			}
			exp := map[string]want{}
			for k, v := range common {
				exp[k] = v
			}
			if img == "f2fs-android" {
				exp["/komprimiert.cmp"] = want{"text.txt", false, "LZ4"}
				exp["/geloescht-komprimiert.cmp"] = want{"mittel.txt", true, "LZ4"}
				for _, a := range []string{"zstd", "lzo", "lzo-rle"} {
					n := map[string]string{"zstd": "Zstd", "lzo": "LZO", "lzo-rle": "LZO-RLE"}[a]
					exp["/komprimiert-"+a+".cmp"] = want{"text.txt", false, n}
					exp["/nullen-"+a+".cmp"] = want{"gemischt.bin", false, n} // 50 000 Nullbytes: bei LZO-RLE Null-Läufe
				}
			}
			viele := 0
			got := map[string]bool{}
			for _, f := range files {
				if strings.HasPrefix(f.Path, "/viele/") {
					viele++
					if f.Path == "/viele/datei-mit-langem-namen-123.txt" {
						var sb strings.Builder
						if err := f.fs.Recover(f, &sb); err != nil || sb.String() != "Datei 123\n" {
							t.Errorf("%s: %q %v", f.Path, sb.String(), err)
						}
					}
					continue
				}
				if f.Path == "/link" {
					var sb strings.Builder
					f.fs.Recover(f, &sb)
					if sb.String() != "ordner/unter/mittel.txt" {
						t.Errorf("Symlink: %q", sb.String())
					}
					continue
				}
				w, ok := exp[f.Path]
				if !ok {
					t.Errorf("unerwartet: %s (gelöscht=%v)", f.Path, f.Deleted)
					continue
				}
				got[f.Path] = true
				h := sha256.New()
				if err := f.fs.Recover(f, h); err != nil {
					t.Errorf("%s: %v", f.Path, err)
					continue
				}
				if s := hex.EncodeToString(h.Sum(nil)); s != f2fsSums[w.sum] {
					t.Errorf("%s: Inhalt falsch (%d Bytes)", f.Path, f.Size)
				}
				if f.Deleted != w.del {
					t.Errorf("%s: gelöscht=%v", f.Path, f.Deleted)
				}
				if w.del && f.Chance != "gut" {
					t.Errorf("%s: Chance %q", f.Path, f.Chance)
				}
				if !w.del && f.Chance != "vorhanden" {
					t.Errorf("%s: Chance %q", f.Path, f.Chance)
				}
				if w.note != "" && !strings.Contains(f.Note, w.note) {
					t.Errorf("%s: Hinweis %q", f.Path, f.Note)
				}
				if f.Modified.IsZero() {
					t.Errorf("%s: keine Änderungszeit", f.Path)
				}
				if img == "f2fs-android" && f.Created.IsZero() {
					t.Errorf("%s: keine Erstellzeit (inode_crtime)", f.Path)
				}
			}
			for p := range exp {
				if !got[p] {
					t.Errorf("fehlt: %s", p)
				}
			}
			if viele != 300 {
				t.Errorf("%d statt 300 Dateien in /viele (mehrere Verzeichnisblöcke)", viele)
			}
			// nur gelöschte
			dels, _ := ls.List(true, nil)
			n := 0
			for _, f := range dels {
				if !f.Deleted {
					t.Errorf("nicht gelöscht in deletedOnly: %s", f.Path)
				}
				n++
			}
			if n != 4 {
				t.Errorf("%d gelöschte Dateien statt 4", n)
			}
		})
	}
}

// F2FS-Superblock auf einem Offset (Partition) und kaputte Anfänge.
func TestF2FSOffsetAndGarbage(t *testing.T) {
	b := loadImg(t, "f2fs-plain")
	shifted := append(make([]byte, 1<<20), b...)
	ls, err := OpenAny(memR(shifted), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := ls.List(false, nil)
	if len(files) < 300 {
		t.Fatalf("nur %d Dateien mit Offset", len(files))
	}
	bad := append([]byte(nil), b[:8192]...)
	if _, err := OpenF2FS(memR(bad), 0); err == nil {
		t.Fatal("abgeschnittenes Image akzeptiert")
	}
}

// overlayR legt einen kleinen Patch über ein großes Image, ohne es zu kopieren.
type overlayR struct {
	base  []byte
	off   int
	patch []byte
}

func (o overlayR) ReadAt(p []byte, off int64) (int, error) {
	n, err := memR(o.base).ReadAt(p, off)
	for i := 0; i < n; i++ {
		if j := int(off) + i - o.off; j >= 0 && j < len(o.patch) {
			p[i] = o.patch[j]
		}
	}
	return n, err
}

// FuzzF2FS verändert die echten F2FS-Images an zufälligen Stellen (vor allem
// Superblock, Checkpoint, SIT/NAT und Knoten) und prüft, dass nichts abstürzt.
func FuzzF2FS(f *testing.F) {
	imgs := [][]byte{loadImg(f, "f2fs-plain"), loadImg(f, "f2fs-android")}
	for i := range imgs {
		f.Add(uint8(i), uint32(1024), []byte{0xff, 0xff})
		f.Add(uint8(i), uint32(0x200000), []byte{0, 0, 0, 0})
		f.Add(uint8(i), uint32(0xA00000), []byte{0xff, 0xff, 0xff, 0xff})
	}
	f.Fuzz(func(t *testing.T, which uint8, off uint32, patch []byte) {
		base := imgs[int(which)%len(imgs)]
		o := int(off) % len(base)
		r := overlayR{base, o, patch}
		fs, err := OpenF2FS(r, 0)
		if err != nil {
			return
		}
		files, _ := fs.List(false, nil)
		for i, fe := range files {
			if i > 40 {
				break
			}
			_ = fe.fs.Recover(fe, io.Discard)
		}
	})
}
