package imaging

import (
	"bytes"
	"crypto/rand"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func TestCloneAndCompressedImage(t *testing.T) {
	src := testutil.NewMemDisk(12 << 20)
	rand.Read(src.Data[:4<<20]) // Rest bleibt Null (gut komprimierbar)
	dst := testutil.NewMemDisk(16 << 20)
	r, err := Clone(src, dst, Options{Verify: true, BlockSize: 1 << 20})
	if err != nil || !r.Verified {
		t.Fatalf("Klonen: %v", err)
	}
	if !bytes.Equal(src.Data, dst.Data[:len(src.Data)]) {
		t.Fatal("Klon weicht ab")
	}
	p := filepath.Join(t.TempDir(), "x.img.gz")
	meta := &Meta{Tool: "test"}
	r1, err := CreateImage(src, p, Options{Compress: true, Verify: true, BlockSize: 1 << 20}, meta)
	if err != nil || !r1.Verified {
		t.Fatalf("Image: %v", err)
	}
	back := testutil.NewMemDisk(12 << 20)
	r2, err := Restore(p, back, Options{Verify: true})
	if err != nil {
		t.Fatal(err)
	}
	if r2.SHA256 != r1.SHA256 || !bytes.Equal(back.Data, src.Data) {
		t.Fatal("Wiederherstellung weicht ab")
	}
	// Defekter Sektor mit SkipErrors
	src.BadRead[100] = true
	r3, err := Clone(src, testutil.NewMemDisk(12<<20), Options{SkipErrors: true})
	if err != nil || r3.ReadErrors != 1 {
		t.Fatalf("SkipErrors: %v, Fehler %d", err, r3.ReadErrors)
	}
}
