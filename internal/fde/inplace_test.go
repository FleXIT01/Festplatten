package fde

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/bits"
	"math/rand"
	"path/filepath"
	"runtime/debug"
	"sync"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// stromDev: ein Laufwerk mit Schreibpuffer. Bis zum Sync steht nichts sicher; beim Stromausfall kommt jeder Sektor des
// Puffers zufällig an oder nicht, in beliebiger Reihenfolge.
type stromDev struct {
	mu      sync.Mutex
	data    []byte
	ss      int
	pending map[int64][]byte
	left    int // Schreib- und Sync-Vorgänge bis zum Ausfall, <0 = nie
	rnd     *rand.Rand
	dead    bool
	ops     int
}

var errStrom = errors.New("Strom weg")

func newStrom(data []byte, ss, left int, seed int64) *stromDev {
	return &stromDev{data: data, ss: ss, pending: map[int64][]byte{}, left: left, rnd: rand.New(rand.NewSource(seed))}
}

func (s *stromDev) tick() error {
	if s.dead {
		return errStrom
	}
	s.ops++
	if s.left == 0 {
		s.dead = true
		for o, b := range s.pending {
			if s.rnd.Intn(2) == 0 {
				copy(s.data[o:], b)
			}
		}
		s.pending = nil
		return errStrom
	}
	s.left--
	return nil
}

func (s *stromDev) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dead {
		return 0, errStrom
	}
	if off%int64(s.ss) != 0 || len(p)%s.ss != 0 {
		return 0, errors.New("Lesezugriff nicht an Sektoren ausgerichtet")
	}
	n := copy(p, s.data[off:])
	for i := int64(0); i < int64(n); i += int64(s.ss) {
		if b, ok := s.pending[off+i]; ok {
			copy(p[i:], b)
		}
	}
	return n, nil
}

func (s *stromDev) WriteAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if off%int64(s.ss) != 0 || len(p)%s.ss != 0 {
		return 0, errors.New("Schreibzugriff nicht an Sektoren ausgerichtet")
	}
	if off+int64(len(p)) > int64(len(s.data)) {
		return 0, errors.New("hinter dem Ende")
	}
	if s.dead {
		return 0, errStrom
	}
	for i := 0; i < len(p); i += s.ss {
		s.pending[off+int64(i)] = append([]byte(nil), p[i:i+s.ss]...)
	}
	return len(p), s.tick()
}

func (s *stromDev) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.tick(); err != nil {
		return err
	}
	for o, b := range s.pending {
		copy(s.data[o:], b)
	}
	s.pending = map[int64][]byte{}
	return nil
}
func (s *stromDev) Size() int64             { return int64(len(s.data)) }
func (s *stromDev) SectorSize() int         { return s.ss }
func (s *stromDev) PhysicalSectorSize() int { return s.ss }
func (s *stromDev) Close() error            { return nil }
func (s *stromDev) Path() string            { return "strom" }
func (s *stromDev) IsFile() bool            { return true }
func (s *stromDev) Direct() bool            { return false }
func (s *stromDev) Fd() uintptr             { return 0 }

var _ disk.Device = (*stromDev)(nil)

type ipCase struct {
	name   string
	kind   string
	cipher string
	size   int
	ss     int
	chunk  int64
	points int // so viele Abbruchstellen (0 = alle)
}

const ipPw = "Pruef-Kennwort-2026"

func (c ipCase) spec() InPlaceSpec {
	s := InPlaceSpec{Kind: c.kind, Cipher: c.cipher, Password: ipPw, LUKS: CreateOptions{Time: 1, Memory: 64, CPUs: 1, PBKDF2: 1000}, FS: "test"}
	s.Prepare = func(d disk.Device, _ *InPlaceSpec) error { // wie das Verkleinern eines Dateisystems
		for _, o := range ipPrep(c) {
			b := make([]byte, 8192)
			if err := disk.ReadFull(d, b, o); err != nil {
				return err
			}
			if _, err := d.WriteAt(ipFlip(b), o); err != nil {
				return err
			}
		}
		return nil
	}
	if c.kind == "bitlocker" {
		s.Recovery = NewRecoveryPassword()
		s.Layout = BDELayoutAt([]int64{5 << 20, 30<<20 + 64<<10, 50 << 20})
	}
	return s
}

func ipPrep(c ipCase) []int64 {
	vol, _ := InPlaceVolSize(c.kind, int64(c.size), c.ss)
	return []int64{0, 1<<20 - 4096, 3 << 20, 3<<20 + 8192, vol&^4095 - 1<<20}
}

func ipFlip(b []byte) []byte {
	for i := range b {
		b[i] ^= 0x5A
	}
	return b
}

// ipCheck: nur mit dem Kennwort öffnen und alles vergleichen.
func ipCheck(t *testing.T, c ipCase, seen map[uint64]bool, dev, orig []byte) {
	t.Helper()
	d := newStrom(dev, c.ss, -1, 0)
	var v *Volume
	var err error
	switch c.kind {
	case "luks":
		v, err = OpenLUKS(d, 0, []byte(ipPw))
	case "veracrypt":
		v, err = OpenVeraCryptOpts(d, 0, []byte(ipPw), false, VeraCryptOptions{Hash: "sha512", Cipher: c.cipher})
	case "bitlocker":
		v, err = OpenBitLocker(d, 0, Credentials{Password: ipPw})
	}
	if err != nil {
		t.Fatalf("öffnen: %v", err)
	}
	vol, _ := InPlaceVolSize(c.kind, int64(c.size), c.ss)
	want := append([]byte(nil), orig[:vol]...)
	for _, o := range ipPrep(c) {
		ipFlip(want[o : o+8192])
	}
	for _, h := range v.holes {
		for i := h[0]; i < h[1]; i++ {
			want[i] = 0
		}
	}
	got := make([]byte, vol)
	if err := disk.ReadFull(v, got, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("Inhalt weicht ab Byte %d ab", i)
			}
		}
	}
	// vom Klartext darf nichts übrig sein (Stichproben: jeder Originalsektor ist einmalig)
	for o := 0; o+c.ss <= len(dev); o += c.ss {
		if seen[binary.LittleEndian.Uint64(dev[o:])] {
			t.Fatalf("Klartext noch auf dem Laufwerk bei Byte %d", o)
		}
	}
}

func ipOrig(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(7)).Read(b)
	return b
}

func TestInPlaceStromausfall(t *testing.T) {
	cases := []ipCase{
		{"luks", "luks", "aes", 26<<20 + 4096, 512, 3 << 20, 0},
		{"luks ohne Ueberlappung", "luks", "aes", 40 << 20, 4096, 16 << 20, 0},
		{"veracrypt", "veracrypt", "AES", 9<<20 + 512, 512, 2 << 20, 14},
		{"veracrypt ein Stueck", "veracrypt", "AES", 9 << 20, 4096, 16 << 20, 8},
		{"bitlocker", "bitlocker", "xts-aes256", 66 << 20, 512, 16 << 20, 14},
		{"bitlocker 4K", "bitlocker", "aes128", 65 << 20, 4096, 16 << 20, 6},
	}
	// Alle Testlaufwerke liegen im Arbeitsspeicher. Als 32-Bit-Programm reichen die 4 GB Adressraum nicht für sechs
	// Fälle gleichzeitig, dort laufen höchstens zwei nebeneinander, und der Speicher wird früher aufgeräumt.
	slots := make(chan struct{}, len(cases))
	if bits.UintSize == 32 {
		slots = make(chan struct{}, 2)
		old := debug.SetGCPercent(25)
		t.Cleanup(func() { debug.SetGCPercent(old) })
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			defer func() { <-slots }()
			orig := ipOrig(c.size)
			seen := map[uint64]bool{}
			for o := 0; o+c.ss <= len(orig); o += c.ss {
				seen[binary.LittleEndian.Uint64(orig[o:])] = true
			}
			spec := c.spec()
			dir := t.TempDir()
			base := filepath.Join(dir, "j")
			// ohne Abbruch, dabei die Vorgänge zählen
			d := newStrom(append([]byte(nil), orig...), c.ss, -1, 1)
			if err := StartInPlace(d, spec, base, InPlaceOptions{chunk: c.chunk}); err != nil {
				t.Fatal(err)
			}
			ipCheck(t, c, seen, d.data, orig)
			if l, _ := filepath.Glob(filepath.Join(dir, "*")); len(l) != 0 {
				t.Errorf("Journal nicht aufgeräumt: %v", l)
			}
			total, step := d.ops, 1
			if c.points > 0 && total > c.points {
				step = total/c.points + 1
			}
			if testing.Short() {
				step *= 4
			}
			rnd := rand.New(rand.NewSource(3))
			tried := 0
			for at := 0; at < total; at += step {
				tried++
				dev := append([]byte(nil), orig...)
				err := StartInPlace(newStrom(dev, c.ss, at, int64(at)), spec, base, InPlaceOptions{chunk: c.chunk})
				if !errors.Is(err, errStrom) || !errors.Is(err, ErrInPlaceGone) {
					t.Fatalf("Abbruch %d: %v", at, err)
				}
				// beim Fortsetzen fällt der Strom noch einmal aus
				for n, left := 0, rnd.Intn(total-at+1); ; n++ {
					if n > 0 {
						left = -1
					}
					err = ResumeInPlace(newStrom(dev, c.ss, left, int64(at*100+n)), base, ipPw, InPlaceOptions{chunk: c.chunk})
					if err == nil || !errors.Is(err, errStrom) {
						break
					}
				}
				if errors.Is(err, ErrInPlaceUntouched) {
					if !bytes.Equal(dev, orig) {
						t.Fatalf("Abbruch %d: angeblich unverändert, stimmt aber nicht", at)
					}
					RemoveInPlaceJournal(base)
					continue
				}
				if err != nil {
					t.Fatalf("Abbruch %d, fortsetzen: %v", at, err)
				}
				ipCheck(t, c, seen, dev, orig)
			}
			t.Logf("%d Abbruchstellen von %d", tried, total)
		})
	}
}
