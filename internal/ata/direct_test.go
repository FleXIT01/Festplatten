package ata

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/testutil"
)

func TestDirectDeviceWithRescue(t *testing.T) {
	src := testutil.NewMemDisk(4 << 20)
	rand.Read(src.Data)
	calls, maxN := 0, 0
	x := &DirectDevice{Device: src, Timeout: 50 * time.Millisecond, mode: "ata"}
	x.test = func(lba uint64, n int, b []byte) error {
		calls++
		if n > maxN {
			maxN = n
		}
		if lba <= 3000 && 3000 < lba+uint64(n) {
			time.Sleep(60 * time.Millisecond) // hängender Sektor → Timeout
			return errors.New("Timeout")
		}
		copy(b, src.Data[lba*512:(lba+uint64(n))*512])
		return nil
	}
	dst := testutil.NewMemDisk(4 << 20)
	st, err := rescue.Run(x, dst, rescue.Options{BlockSize: 256 << 10})
	if err != nil {
		t.Fatal(err)
	}
	if maxN > 128 {
		t.Fatalf("Befehle zu groß: %d Sektoren", maxN)
	}
	if st.Bad != 512 || x.Timeouts.Load() == 0 {
		t.Fatalf("defekt %d, Timeouts %d", st.Bad, x.Timeouts.Load())
	}
	if !bytes.Equal(dst.Data[:3000*512], src.Data[:3000*512]) || !bytes.Equal(dst.Data[3001*512:], src.Data[3001*512:]) {
		t.Fatal("Daten falsch")
	}
}
