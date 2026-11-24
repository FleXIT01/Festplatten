package netdisk

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/testutil"
)

func start(t *testing.T, d disk.Device) (*Server, string, chan struct{}) {
	s, err := NewServer([]disk.Device{d}, []DevInfo{{Index: 0, Size: d.Size(), Sector: 512}})
	if err != nil {
		t.Fatal(err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	stop := make(chan struct{})
	go s.ServeListener(ln, stop)
	return s, ln.Addr().String(), stop
}

func TestRemoteReadAndRescue(t *testing.T) {
	src := testutil.NewMemDisk(6 << 20)
	rand.Read(src.Data)
	src.BadRead[2000] = true
	s, addr, stop := start(t, src)
	defer close(stop)
	spec := fmt.Sprintf("fpt://%s/0?fp=%s&token=%s", addr, s.Fingerprint, s.Token)
	r, err := Dial(spec)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 100000)
	if _, err := r.ReadAt(b, 12345); err != nil || !bytes.Equal(b, src.Data[12345:12345+100000]) {
		t.Fatalf("Lesen falsch: %v", err)
	}
	if _, err := r.ReadAt(make([]byte, 512), 2000*512); !errors.Is(err, ErrIO) {
		t.Fatalf("defekter Sektor nicht gemeldet: %v", err)
	}
	// Rettung über das Netzwerk: defekter Sektor wird wie lokal behandelt
	dst := testutil.NewMemDisk(6 << 20)
	st, err := rescue.Run(r, dst, rescue.Options{Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if st.Bad != 512 || !bytes.Equal(dst.Data[:2000*512], src.Data[:2000*512]) || !bytes.Equal(dst.Data[2001*512:], src.Data[2001*512:]) {
		t.Fatalf("Netzwerk-Rettung falsch: defekt %d", st.Bad)
	}
	// falscher Schlüssel / falscher Fingerabdruck
	if _, err := Dial(fmt.Sprintf("fpt://%s/0?fp=%s&token=falsch", addr, s.Fingerprint)); err == nil {
		t.Fatal("falscher Schlüssel akzeptiert")
	}
	if _, err := Dial(fmt.Sprintf("fpt://%s/0?fp=%064x&token=%s", addr, 1, s.Token)); err == nil {
		t.Fatal("falscher Fingerabdruck akzeptiert")
	}
}
