package app

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	fpt "github.com/flexit01/festplatten"
)

// Ablaufprotokoll der Oberfläche: Wann sie startet, welche Aufträge wie enden und warum sie sich beendet. Ohne das
// bleibt bei „fpt schließt sich von selbst“ nur Raten. Es steht im Diagnosepaket, ohne Pfade und Kennwörter.

const guiLogMax = 128 << 10

var guiLogMu sync.Mutex

func guiLogPath() string {
	p := historyPath()
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "oberflaeche.log")
}

func guiLog(format string, a ...interface{}) {
	guiLogMu.Lock()
	defer guiLogMu.Unlock()
	p := guiLogPath()
	if p == "" {
		return
	}
	if st, err := os.Stat(p); err == nil && st.Size() > guiLogMax {
		_ = os.Rename(p, p+".alt")
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return // das Protokoll ist ein Zusatz und hält nichts auf
	}
	fmt.Fprintf(f, "%s [%d] %s\n", time.Now().Format("2006-01-02 15:04:05"), os.Getpid(), strings.ReplaceAll(fmt.Sprintf(format, a...), "\n", " | "))
	f.Close()
}

// guiLogTail liefert die letzten Zeilen für das Diagnosepaket.
func guiLogTail(n int) string {
	guiLogMu.Lock()
	defer guiLogMu.Unlock()
	b, _ := os.ReadFile(guiLogPath())
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}

// guardGUI fängt einen Programmfehler in einem Nebenlauf ab: Ein Laufwerk, das Unsinn meldet, darf nicht die ganze
// Oberfläche samt laufenden Aufträgen beenden. Mit defer aufrufen.
func guardGUI(what string) {
	if r := recover(); r != nil {
		guiLog("Programmfehler (%s): %v\n%s", what, r, debug.Stack())
	}
}

// keepRunning: Die Oberfläche hängt nicht am Terminal oder am Programm, das sie gestartet hat. Verschwindet es, ist die
// Ausgabe abgeschnitten; ohne das hier beendet die nächste Meldung fpt, und laufende Aufträge brechen ab.
func keepRunning(window bool) {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE) // statt Ignore: gestartete Programme erben es sonst
	if window {
		signal.Ignore(syscall.SIGHUP)
	}
}

func logGUIStart(o *guiOptions) {
	guiLog("Start fpt %s (Administrator: %v, Fernbedienung: %v, nach Aktualisierung: %v)", fpt.Version, isAdmin(), o.remote, o.resumedAt != nil)
}
