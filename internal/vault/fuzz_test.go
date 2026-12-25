package vault

import (
	"archive/tar"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzUntar: der Inhalt eines Tresors stammt ggf. von jemand anderem. Beim Entpacken darf nichts
// außerhalb des Zielordners entstehen (../, absolute Pfade, Verknüpfungen) und nichts abstürzen.
func FuzzUntar(f *testing.F) {
	mk := func(entries ...[2]string) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, e := range entries {
			if strings.HasPrefix(e[1], "->") {
				tw.WriteHeader(&tar.Header{Name: e[0], Typeflag: tar.TypeSymlink, Linkname: e[1][2:]})
				continue
			}
			tw.WriteHeader(&tar.Header{Name: e[0], Mode: 0o644, Size: int64(len(e[1])), Typeflag: tar.TypeReg})
			tw.Write([]byte(e[1]))
		}
		tw.Close()
		return buf.Bytes()
	}
	f.Add(mk([2]string{"a/b.txt", "hallo"}))
	f.Add(mk([2]string{"../../ausbruch.txt", "x"}, [2]string{"/etc/passwd2", "y"}))
	f.Add(mk([2]string{"link", "->/tmp"}, [2]string{"link/x.txt", "z"}))
	f.Add(mk([2]string{"..\\..\\win.txt", "w"}, [2]string{"a/../../b", "v"}))
	f.Fuzz(func(t *testing.T, data []byte) {
		root := t.TempDir()
		dest := filepath.Join(root, "ziel")
		os.MkdirAll(dest, 0o755)
		_, _ = untar(bytes.NewReader(data), dest)
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == root || p == dest {
				return nil
			}
			rel, _ := filepath.Rel(dest, p)
			if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				t.Fatalf("Datei außerhalb des Zielordners: %s", p)
			}
			if d.Type()&fs.ModeSymlink != 0 {
				t.Fatalf("Verknüpfung entpackt: %s", p)
			}
			return nil
		})
	})
}
