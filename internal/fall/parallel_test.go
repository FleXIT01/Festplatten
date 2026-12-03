package fall

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
)

// 30 getrennte Prozesse schreiben gleichzeitig Vermerke in dieselbe Akte – die Hash-Kette muss danach
// lückenlos sein (vorher: doppelte Nummern, gebrochene Verknüpfungen).
func TestParallelProcessesKeepChain(t *testing.T) {
	if d := os.Getenv("FPT_FALL_CHILD"); d != "" {
		if err := Append(d, "notiz", "Vermerk aus Prozess "+os.Getenv("FPT_FALL_N"), nil); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	dir := t.TempDir()
	if err := Create(dir, Case{ID: "T-PAR"}); err != nil {
		t.Fatal(err)
	}
	var cmds []*exec.Cmd
	for i := 0; i < 30; i++ {
		c := exec.Command(os.Args[0], "-test.run", "TestParallelProcessesKeepChain")
		c.Env = append(os.Environ(), "FPT_FALL_CHILD="+dir, fmt.Sprintf("FPT_FALL_N=%d", i))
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
	r, err := Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() || len(r.Entries) != 31 {
		t.Fatalf("Akte nach parallelen Vermerken: ok=%v, %d Einträge, Probleme %v", r.OK(), len(r.Entries), r.Problems)
	}
}
