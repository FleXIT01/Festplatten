// Prüft eine fpt-Ausgabe durch Nachbauen: liest BUILDINFO.txt, baut jede Datei mit
// derselben Go-Version und denselben Optionen aus dem angegebenen Commit neu und
// vergleicht die SHA-256-Prüfsummen. Stimmen alle überein, stammen die Programme
// nachweislich aus diesem Quellcode (reproduzierbarer Build).
//
// Aufruf im Repository (der Commit aus BUILDINFO.txt wird automatisch in einem
// eigenen Arbeitsordner ausgecheckt):
//
//	go run ./scripts/reproduce ORDNER       z. B. dist oder Programm
//
// Die passende Go-Version lädt Go bei Bedarf selbst (GOTOOLCHAIN).
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Aufruf: go run ./scripts/reproduce ORDNER")
		os.Exit(2)
	}
	dir := os.Args[1]
	f, err := os.Open(filepath.Join(dir, "BUILDINFO.txt"))
	if err != nil {
		fail("%v", err)
	}
	defer f.Close()
	var version, commit string
	type entry struct{ name, goos, goarch, goarm, gover, extra, sum string }
	var files []entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) == 0 || strings.HasPrefix(fl[0], "#") {
			continue
		}
		switch fl[0] {
		case "version":
			version = fl[1]
		case "commit":
			commit = fl[1]
		case "file":
			if len(fl) != 8 {
				fail("ungültige Zeile: %s", sc.Text())
			}
			files = append(files, entry{fl[1], fl[2], fl[3], fl[4], fl[5], fl[6], fl[7]})
		}
	}
	dir, _ = filepath.Abs(dir)
	tmp, _ := os.MkdirTemp("", "fpt-reproduce-")
	defer os.RemoveAll(tmp)
	// den Quellcode-Stand aus BUILDINFO.txt unverändert in einem eigenen Arbeitsordner auschecken
	// (eigener lokaler Klon statt Worktree: nur so schreibt Go dieselben Quellcode-Angaben ins Programm)
	src := filepath.Join(tmp, "quelle")
	top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		fail("bitte im fpt-Repository aufrufen")
	}
	for _, c := range [][]string{{"clone", "-q", "--no-checkout", strings.TrimSpace(string(top)), src}, {"-C", src, "checkout", "-q", "--detach", commit}} {
		if b, err := exec.Command("git", c...).CombinedOutput(); err != nil {
			fail("Quellcode-Stand %s nicht verfügbar (git fetch nötig?): %v\n%s", commit, err, b)
		}
	}
	fmt.Printf("Quellcode-Stand %s, Version %s\n\n", commit, version)
	ok := 0
	for _, e := range files {
		out := filepath.Join(tmp, filepath.Base(e.name))
		ld := "-s -w -X github.com/flexit01/festplatten.Version=" + version
		if e.extra != "-" {
			ld += " " + e.extra
		}
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags", ld, "-o", out, "./cmd/fpt")
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+e.goos, "GOARCH="+e.goarch, "GOTOOLCHAIN="+e.gover)
		if e.goarm != "-" {
			cmd.Env = append(cmd.Env, "GOARM="+e.goarm)
		}
		if b, err := cmd.CombinedOutput(); err != nil {
			fail("%s: Bauen fehlgeschlagen: %v\n%s", e.name, err, b)
		}
		got := sum(out)
		status := "✔ bitgleich"
		if got != e.sum {
			status = "✖ ABWEICHUNG"
		} else {
			ok++
		}
		if have := filepath.Join(dir, e.name); fileExists(have) && sum(have) != e.sum {
			status += " – die vorliegende Datei passt NICHT zu BUILDINFO.txt"
			ok--
		}
		fmt.Printf("%-40s %s (%s)\n", e.name, status, e.gover)
	}
	fmt.Printf("\n%d von %d Dateien nachgebaut und bitgleich.\n", ok, len(files))
	if ok != len(files) {
		os.Exit(1)
	}
}

func sum(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil))
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func fail(f string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, "FEHLER: "+f+"\n", a...)
	os.Exit(1)
}
