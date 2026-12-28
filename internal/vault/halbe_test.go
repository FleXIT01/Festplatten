package vault

import (
	"archive/tar"
	"bytes"
	"io"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

type guck struct {
	r    io.Reader
	look func()
}

func (g guck) Read(p []byte) (int, error) {
	g.look()
	if len(p) > 4096 {
		p = p[:4096]
	}
	return g.r.Read(p)
}

// Eine aus dem Tresor geholte Datei bekommt ihren Namen erst, wenn sie ganz da ist.
func TestAuspackenKeineHalbenDateien(t *testing.T) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	data := bytes.Repeat([]byte("Tresor "), 100000)
	for _, n := range []string{"eins.txt", "ordner/zwei.txt"} {
		if err := w.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Size: int64(len(data)), Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	w.Close()
	seen := &testutil.Halbe{Dir: t.TempDir()}
	n, err := untar(guck{&b, seen.Look}, seen.Dir)
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	seen.Check(t)
}
