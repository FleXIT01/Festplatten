package wim

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

// Die Teile sind Byte für Byte festgehalten, auch bei einem Abbild mit Boot-Verweis (boot.wim):
// ein Umbau an PlanSplit darf daran nichts ändern.
func TestPlanSplitBytegenau(t *testing.T) {
	src, err := os.ReadFile("testdata/klein.wim")
	if err != nil {
		t.Fatal(err)
	}
	w, err := open(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatal(err)
	}
	boot := append([]byte(nil), src...)
	for _, e := range w.entries {
		if e.res.flags&resMetadata != 0 {
			e.res.put(boot[96:])
			binary.LittleEndian.PutUint32(boot[120:], 1)
		}
	}
	for _, c := range []struct {
		name  string
		src   []byte
		limit int64
		want  string
	}{
		{"klein, drei Teile", src, 120000, "install.swm:85856:cc03ab0d6ff96fd5 install2.swm:88810:c76cfd0f62366be1 install3.swm:92810:2977da0532137cfc install4.swm:108320:6383b74125b66e0c"},
		{"ein Teil", src, 0, "install.swm:370666:bfa1b396b78a2dde"},
		{"mit Boot-Verweis", boot, 120000, "install.swm:85856:2bc6407369257d2d install2.swm:88810:c76cfd0f62366be1 install3.swm:92810:2977da0532137cfc install4.swm:108320:6383b74125b66e0c"},
	} {
		parts, err := PlanSplit(bytes.NewReader(c.src), int64(len(c.src)), c.limit, "install.swm")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var got []string
		for _, p := range parts {
			h := sha256.New()
			if _, err := io.Copy(h, p.Reader(bytes.NewReader(c.src))); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			got = append(got, fmt.Sprintf("%s:%d:%x", p.Name, p.Size, h.Sum(nil)[:8]))
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s:\n  %s", c.name, s)
		}
	}
}
