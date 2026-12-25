package app

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestCompleteWords(t *testing.T) {
	if got := completeWords([]string{"back"}); !has(got, "backup") {
		t.Fatalf("Befehl: %v", got)
	}
	if got := completeWords([]string{"backup", ""}); !has(got, "run") || !has(got, "restore") {
		t.Fatalf("Unterbefehle: %v", got)
	}
	got := completeWords([]string{"backup", "run", "--ke"})
	if !has(got, "--keep-last") || has(got, "--keep-") {
		t.Fatalf("Optionen: %v", got)
	}
	if got := completeWords([]string{"wipe", "/dev/sdb", "x"}); len(got) != 0 {
		t.Fatalf("Dateinamen sollen der Shell bleiben: %v", got)
	}
	if got := completeWords([]string{"--y"}); !has(got, "--yes") {
		t.Fatalf("globale Option: %v", got)
	}
	// jeder Befehl liefert mindestens --help, keiner bricht ab
	for _, c := range commands {
		if !has(completeWords([]string{c.name, "--"}), "--help") {
			t.Fatalf("%s: kein --help", c.name)
		}
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		if !strings.Contains(mustOK(t, "completion", sh), "__complete") {
			t.Fatalf("%s: Skript ohne __complete", sh)
		}
	}
	if code, _ := runFpt(t, "completion", "tcsh"); code == 0 {
		t.Fatal("unbekannte Shell muss scheitern")
	}
	if code := Run([]string{"__complete", "back"}); code != 0 { // so rufen die Skripte fpt auf
		t.Fatalf("__complete: Exit %d", code)
	}
	if p := "bash"; testutil.Has(t, p) {
		if b, err := exec.Command(p, "-n", "-c", completionBash).CombinedOutput(); err != nil {
			t.Fatalf("bash-Syntax: %v %s", err, b)
		}
	}
}

func TestManPage(t *testing.T) {
	m := manPage("2026-01-02")
	for _, want := range []string{".TH FPT 1 \"2026-01-02\"", ".SH NAME", ".B backup", ".B hwtest", "FPT_KEY"} {
		if !strings.Contains(m, want) {
			t.Fatalf("fehlt %q", want)
		}
	}
	for i, l := range strings.Split(m, "\n") {
		if strings.HasPrefix(l, ".") {
			ok := false
			for _, p := range []string{".TH", ".SH", ".SS", ".TP", ".B ", ".RS", ".RE", ".nf", ".fi", `.\"`} {
				if strings.HasPrefix(l, p) {
					ok = true
				}
			}
			if !ok {
				t.Fatalf("Zeile %d beginnt mit Punkt (wäre ein roff-Befehl): %q", i+1, l)
			}
		}
	}
	if p := "groff"; testutil.Has(t, p) {
		c := exec.Command(p, "-k", "-man", "-Tutf8", "-ww", "-z")
		c.Stdin = strings.NewReader(m)
		if b, err := c.CombinedOutput(); err != nil || len(b) > 0 {
			t.Fatalf("groff meldet: %v %s", err, b)
		}
	}
}
