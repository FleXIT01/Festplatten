package app

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/flock"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/usb"
)

// Das Live-System läuft im Arbeitsspeicher und vergisst beim Ausschalten alles. Was bleiben soll (Zertifikate, Nachweise,
// Berichte), kopiert fpt nach jedem Auftrag in den Bereich FPT-DATEN des Live-Sticks. Der wird nur für die Kopie eingehängt:
// So darf man den Stick jederzeit abziehen, und es gibt kein halb geschriebenes Dateisystem.

const (
	stickCerts   = "fpt-Zertifikate"
	stickWork    = "fpt-Nachweise"
	stickReports = "fpt-Berichte"
)

var (
	stickMu    sync.Mutex
	stickQueue [][2]string // Ordner am Stick, Datei
	stickTold  bool
)

// keepOnStick merkt Dateien zum Sichern vor; kopiert wird am Ende des Auftrags.
func keepOnStick(folder string, files ...string) {
	if !runningLive() {
		return
	}
	stickMu.Lock()
	defer stickMu.Unlock()
	for _, f := range files {
		if p, err := filepath.Abs(f); err == nil {
			stickQueue = append(stickQueue, [2]string{folder, p})
		}
	}
}

// flushToStick sichert das Vorgemerkte. Was nicht klappt (Stick abgezogen), bleibt für den nächsten Auftrag vorgemerkt,
// auch wenn den ein anderer fpt-Prozess ausführt.
// retry holt auch ohne neue Dateien nach, was früher nicht ging.
func flushToStick(retry bool) {
	stickMu.Lock()
	defer stickMu.Unlock()
	if len(stickQueue) == 0 && !(retry && fileExistsApp(stickOpen())) {
		return
	}
	unlock, err := flock.Lock(filepath.Join(os.TempDir(), ".fpt-stick.lock"))
	if err != nil {
		return
	}
	defer unlock()
	list := stickOpen()
	todo := readQueue(list, stickQueue)
	stickQueue = nil
	n, err := saveToLiveStick(todo)
	if err == nil {
		_ = os.Remove(list)
		_ = os.WriteFile(filepath.Join(os.TempDir(), ".fpt-stick-ok"), nil, 0o600)
		ui.OK("Auf dem fpt-Stick gesichert (Bereich %s): %d Datei(en)", usb.DataLabel, n)
		return
	}
	var b strings.Builder
	for _, q := range todo {
		b.WriteString(q[0] + "\t" + q[1] + "\n")
	}
	_ = os.WriteFile(list, []byte(b.String()), 0o600)
	if !stickTold {
		stickTold = true
		ui.Warn("Nicht auf dem fpt-Stick gesichert: %v", err)
		ui.Info("Zertifikate, Nachweise und Berichte liegen bis zum Ausschalten im Arbeitsspeicher. Auf einen zweiten USB-Stick: Menüpunkt 24 oder „fpt cert save GERÄT“.")
	}
}

// stickSaved: Im Live-System ist alles am Stick, was bleiben soll. Ohne Stick oder mit Rest gilt das nicht.
func stickSaved() bool {
	stickMu.Lock()
	defer stickMu.Unlock()
	if !runningLive() || len(stickQueue) > 0 || fileExistsApp(stickOpen()) {
		return false
	}
	_, err := os.Stat(filepath.Join(os.TempDir(), ".fpt-stick-ok"))
	return err == nil
}

// stickOpen nennt die Dateien, die noch nicht am Stick sind.
func stickOpen() string { return filepath.Join(os.TempDir(), ".fpt-stick-offen") }

// readQueue hängt an, was frühere Aufträge nicht sichern konnten, jede Datei einmal.
func readQueue(list string, now [][2]string) [][2]string {
	var out [][2]string
	seen := map[[2]string]bool{}
	add := func(q [2]string) {
		if !seen[q] && fileExistsApp(q[1]) {
			seen[q] = true
			out = append(out, q)
		}
	}
	if f, err := os.Open(list); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if folder, path, ok := strings.Cut(sc.Text(), "\t"); ok {
				add([2]string{folder, path})
			}
		}
		f.Close()
	}
	for _, q := range now {
		add(q)
	}
	return out
}

// copyChecked kopiert eine Datei und liest sie zurück: Ein billiger oder voller Stick soll nicht unbemerkt scheitern.
func copyChecked(src, destDir string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	out := filepath.Join(destDir, filepath.Base(src))
	if err := writeOutput(out, b, 0o644); err != nil {
		return fmt.Errorf("%s: %v", out, err)
	}
	if got, err := os.ReadFile(out); err != nil || sha256.Sum256(got) != sha256.Sum256(b) {
		return fmt.Errorf("%s: Kopie weicht vom Original ab – anderen Stick verwenden", out)
	}
	return nil
}

// liveKeepsakes sind die Nachweise und Berichte dieses Live-Systems; sie kommen beim Sichern der Zertifikate mit.
func liveKeepsakes() [][2]string {
	if !runningLive() {
		return nil
	}
	var out [][2]string
	for _, d := range [][3]string{{stickWork, workCertDir(), "fpt-nachweis-*"}, {stickReports, recordDir(), recordPattern},
		{stickReports, sysReportDir(), sysReportPattern}, {stickReports, "hwtest-protokolle", "fpt-hwtest-*.json"}} {
		files, _ := filepath.Glob(filepath.Join(d[1], d[2]))
		for _, f := range files {
			out = append(out, [2]string{d[0], f})
		}
	}
	return out
}
