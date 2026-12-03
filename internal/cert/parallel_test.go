package cert

import (
	"os"
	"os/exec"
	"testing"
)

// 20 getrennte Prozesse schreiben gleichzeitig Zertifikate in denselben Ordner – die Prüfkette muss
// lückenlos bleiben (jede Nummer einmal, jeder Vorgänger stimmt).
func TestParallelProcessesKeepCertChain(t *testing.T) {
	if d := os.Getenv("FPT_CERT_CHILD"); d != "" {
		p := NewPayload("disk-wipe", "t", "t")
		p.Result = "ERFOLGREICH"
		if _, err := WriteChained(d, p); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	dir := t.TempDir()
	keyDir := t.TempDir()
	t.Setenv("FPT_KEY_DIR", keyDir)
	if _, err := LoadOrCreateKey(); err != nil { // Schlüssel vorher anlegen, damit alle denselben nutzen
		t.Fatal(err)
	}
	var cmds []*exec.Cmd
	for i := 0; i < 20; i++ {
		c := exec.Command(os.Args[0], "-test.run", "TestParallelProcessesKeepCertChain")
		c.Env = append(os.Environ(), "FPT_CERT_CHILD="+dir)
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
	entries, intact, err := VerifyChain(dir, "")
	if err != nil || !intact || len(entries) != 20 {
		var probs []string
		for _, e := range entries {
			if e.Problem != "" {
				probs = append(probs, e.Problem)
			}
		}
		t.Fatalf("Prüfkette nach parallelen Zertifikaten: intakt=%v, %d Glieder, %v, %v", intact, len(entries), err, probs)
	}
}
