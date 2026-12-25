package ordered

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"errors"
	"runtime"
	"testing"
	"time"
)

func square() func(int) int {
	return func(i int) int {
		if i%7 == 0 {
			time.Sleep(time.Millisecond) // Reihenfolge durcheinanderbringen
		}
		return i * i
	}
}

func count(n int, end error) func(func(int) bool) error {
	return func(emit func(int) bool) error {
		for i := 0; i < n; i++ {
			if !emit(i) {
				return errors.New("emit abgelehnt")
			}
		}
		return end
	}
}

func TestRunOrder(t *testing.T) {
	errEnd := errors.New("Quelle defekt")
	for _, n := range []int{0, 1, 4, 32} {
		for _, end := range []error{nil, errEnd} {
			next := 0
			err := Run(n, count(200, end), square, func(r int) error {
				if r != next*next {
					t.Fatalf("Ergebnis %d an Stelle %d", r, next)
				}
				next++
				return nil
			})
			if err != end || next != 200 {
				t.Errorf("%d Arbeiter: %d Ergebnisse, Fehler %v", n, next, err)
			}
		}
	}
}

// Nach einem Schreibfehler muss alles beendet sein – früher blieben beim Abbild Goroutinen hängen.
func TestRunConsumeError(t *testing.T) {
	before := runtime.NumGoroutine()
	errFull := errors.New("voll")
	for i := 0; i < 50; i++ {
		finished := false
		err := Run(4, func(emit func(int) bool) error {
			defer func() { finished = true }()
			return count(1<<30, nil)(emit)
		}, square, func(r int) error {
			if r >= i*i {
				return errFull
			}
			return nil
		})
		if err != errFull || !finished {
			t.Fatalf("Fehler %v, Erzeuger beendet: %v", err, finished)
		}
	}
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i > 200 {
			t.Fatalf("%d Goroutinen, vorher %d", runtime.NumGoroutine(), before)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHashes(t *testing.T) {
	data := bytes.Repeat([]byte("Festplatte"), 100000)
	a, b := md5.New(), sha256.New()
	x := NewHashes(a, b)
	buf := make([]byte, 777)
	for r := bytes.NewReader(data); ; {
		n, err := r.Read(buf)
		if err != nil {
			break
		}
		x.Write(buf[:n]).Wait() // Puffer wird wiederverwendet
	}
	x.Close()
	if s := md5.Sum(data); !bytes.Equal(a.Sum(nil), s[:]) {
		t.Error("MD5 falsch")
	}
	if s := sha256.Sum256(data); !bytes.Equal(b.Sum(nil), s[:]) {
		t.Error("SHA-256 falsch")
	}
}
