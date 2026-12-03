package flock

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// Viele gleichzeitige „Leser-Schreiber“ auf eine Zählerdatei: ohne Sperre gingen Erhöhungen verloren.
func TestLockSerializes(t *testing.T) {
	dir := t.TempDir()
	lock, counter := filepath.Join(dir, ".lock"), filepath.Join(dir, "zaehler")
	os.WriteFile(counter, []byte("0"), 0o644)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, err := Lock(lock)
			if err != nil {
				t.Error(err)
				return
			}
			defer unlock()
			b, _ := os.ReadFile(counter)
			n, _ := strconv.Atoi(string(b))
			os.WriteFile(counter, []byte(strconv.Itoa(n+1)), 0o644)
		}()
	}
	wg.Wait()
	if b, _ := os.ReadFile(counter); string(b) != "50" {
		t.Fatalf("Zähler %s statt 50 – Sperre wirkt nicht", b)
	}
}

// Über Prozessgrenzen: Kindprozesse (dieser Test erneut aufgerufen) zählen in dieselbe Datei.
func TestLockAcrossProcesses(t *testing.T) {
	if os.Getenv("FPT_FLOCK_CHILD") != "" {
		unlock, err := Lock(os.Getenv("FPT_FLOCK_CHILD") + "/.lock")
		if err != nil {
			os.Exit(2)
		}
		c := os.Getenv("FPT_FLOCK_CHILD") + "/zaehler"
		b, _ := os.ReadFile(c)
		n, _ := strconv.Atoi(string(b))
		os.WriteFile(c, []byte(strconv.Itoa(n+1)), 0o644)
		unlock()
		os.Exit(0)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "zaehler"), []byte("0"), 0o644)
	var cmds []*exec.Cmd
	for i := 0; i < 20; i++ {
		c := exec.Command(os.Args[0], "-test.run", "TestLockAcrossProcesses")
		c.Env = append(os.Environ(), "FPT_FLOCK_CHILD="+dir)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
	}
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "zaehler")); string(b) != "20" {
		t.Fatalf("Zähler %s statt 20 – prozessübergreifende Sperre wirkt nicht", b)
	}
}
