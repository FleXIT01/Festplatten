package resize

import (
	"os/exec"
	"syscall"
	"testing"
)

// Strg+C im Terminal trifft die ganze Prozessgruppe. Hilfsprogramme müssen außerhalb laufen, sonst reißt es
// resize2fs mitten in der Arbeit ab.
func TestToolsOwnGroup(t *testing.T) {
	c := ownGroup(exec.Command("sleep", "10"))
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	g, err := syscall.Getpgid(c.Process.Pid)
	if err != nil || g != c.Process.Pid || g == syscall.Getpgrp() {
		t.Fatalf("Gruppe %d, Programm %d, fpt %d: %v", g, c.Process.Pid, syscall.Getpgrp(), err)
	}
}
