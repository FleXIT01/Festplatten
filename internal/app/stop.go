package app

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/ui"
)

// Geordnet anhalten: Ein Auftrag bekommt Stop gesetzt, sichert seinen Zwischenstand und endet selbst. Auslöser sind
// Strg+C, das Schließen des Fensters, das Herunterfahren – und die Oberfläche über die Standardeingabe des Auftrags.
// Signale gibt es dafür unter Windows nicht, und ein hart beendeter Auftrag verliert seinen Zwischenstand.

func installSignal() {
	sigs := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup: soll nach dem Schließen des Terminals weiterlaufen
		sigs = append(sigs, syscall.SIGHUP)
	}
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, sigs...)
	go func() {
		for n := 0; ; n++ {
			sig := <-ch
			if n > 0 {
				os.Exit(130)
			}
			if sig != os.Interrupt { // Herunterfahren, Fenster zu: Danach kommt niemand mehr, der ein zweites Mal drückt
				time.AfterFunc(stopLimit, func() { os.Exit(130) })
			}
			requestStop("Abbruch angefordert – beende geordnet (nochmals Strg+C erzwingt sofortigen Abbruch) ...")
		}
	}()
	if os.Getenv(stopPipeEnv) != "" {
		os.Unsetenv(stopPipeEnv) // gilt nicht für Programme, die der Auftrag selbst startet
		signal.Ignore(syscall.SIGPIPE)
		in := os.Stdin
		if null, err := os.Open(os.DevNull); err == nil {
			os.Stdin = null
			ui.ResetInput()
		}
		go stopFromPipe(in, os.Exit)
	}
}

func requestStop(msg string) {
	atomic.StoreInt32(&Stop, 1)
	fmt.Fprintln(os.Stderr, "\n"+ui.Yellow(ui.T(msg)))
}

// stopLimit: So lange darf ein Auftrag zum Aufräumen brauchen, wenn der Rechner herunterfährt.
const stopLimit = 20 * time.Second

// stopAt liest nach dem Anhalten nichts mehr: So endet auch, was selbst nicht nachfragt, etwa das Einlesen eines
// Dateisystems.
type stopAt struct{ io.ReaderAt }

func (r stopAt) ReadAt(p []byte, off int64) (int, error) {
	if stopped() {
		return 0, imaging.ErrStopped
	}
	return r.ReaderAt.ReadAt(p, off)
}

// stopPipeEnv sagt dem Auftrag, dass die Oberfläche ihn über die Standardeingabe anhält.
const stopPipeEnv = "FPT_STOP_PIPE"

// stopForceAfter: Ein zweites „Anhalten“ erzwingt das Ende, aber nicht schon ein versehentlicher Doppelklick.
const stopForceAfter = 2 * time.Second

// stopFromPipe: Jedes Byte heißt „anhalten“. Endet die Leitung, gibt es die Oberfläche nicht mehr; dann hört auch
// der Auftrag auf, statt unsichtbar weiterzulaufen.
func stopFromPipe(in io.Reader, exit func(int)) {
	var first time.Time
	for b := make([]byte, 1); ; {
		_, err := in.Read(b)
		if first.IsZero() {
			first = time.Now()
			requestStop(ui.N("Abbruch angefordert – beende geordnet ..."))
		} else if err == nil && time.Since(first) > stopForceAfter {
			exit(130)
		}
		if err != nil {
			return
		}
	}
}

// attachStop bereitet den Auftrag vor dem Start auf stop vor.
func (j *job) attachStop() (err error) {
	j.cmd.Env = append(j.cmd.Env, stopPipeEnv+"=1")
	j.stopW, err = j.cmd.StdinPipe()
	return err
}

func (j *job) stop() {
	if j.stopW != nil {
		_, _ = j.stopW.Write([]byte{1}) // schon beendet: nichts zu tun
	}
}

// stopAll hält alle Aufträge an und wartet, bis sie ihren Zwischenstand gesichert haben.
func (s *guiServer) stopAll(max time.Duration) {
	s.mu.Lock()
	var jobs []*job
	for _, j := range s.jobs {
		if j.cmd != nil && !j.isDone() {
			j.stop()
			jobs = append(jobs, j)
		}
	}
	s.mu.Unlock()
	for end := time.Now().Add(max); len(jobs) > 0 && time.Now().Before(end); {
		if jobs[0].isDone() {
			jobs = jobs[1:]
			continue
		}
		time.Sleep(50 * time.Millisecond)
	}
}
