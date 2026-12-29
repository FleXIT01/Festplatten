package sanitize

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

const frozenText = "Das BIOS hat das Laufwerk gesperrt („frozen“). Aufheben: unter Linux mit --unfreeze (5 Sekunden Standby) oder das Laufwerk im Betrieb ab- und wieder anstecken"

// Frozen meldet, ob nur die Sperre durch das BIOS das Verfahren verhindert. Bei "auto" muss dafür jedes andere
// Verfahren ausscheiden. Nur dann bringt ein Standby etwas.
func (c *Caps) Frozen(method string) bool {
	if method == "auto" || method == "" {
		if c.Recommend != "" {
			return false
		}
	}
	for _, o := range c.Options {
		if o.Available && o.Blocked == frozenText && (o.ID == method || method == "auto" || method == "") {
			return true
		}
	}
	return false
}

// Unfreeze hebt die Sperre unter Linux mit einem kurzen Standby auf: Dabei wird das Laufwerk stromlos. Der Bildschirm
// wird kurz schwarz – nur aufrufen, wenn das Laufwerk wirklich gesperrt ist (Caps.Frozen).
func Unfreeze(seconds int) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("automatisches Entfrieren nur unter Linux; alternativ SATA-Kabel im Betrieb kurz ab- und anstecken (Hot-Plug)")
	}
	return unfreeze("/sys", seconds)
}

func unfreeze(sys string, seconds int) error {
	if seconds < 3 {
		seconds = 5
	}
	read := func(p string) string {
		b, _ := os.ReadFile(filepath.Join(sys, p))
		return strings.TrimSpace(string(b))
	}
	write := func(p, v string) error { return os.WriteFile(filepath.Join(sys, p), []byte(v), 0) }

	// Vorher prüfen, ob es klappen kann – sonst wird der Bildschirm umsonst schwarz.
	if !strings.Contains(" "+read("power/state")+" ", " mem ") {
		return fmt.Errorf("Dieser Rechner kann nicht in den Standby gehen. %s", ui.T(unfreezeByHand))
	}
	if modes := read("power/mem_sleep"); modes != "" && !strings.Contains(modes, "[deep]") {
		if !strings.Contains(modes, "deep") {
			return fmt.Errorf("Der Standby dieses Rechners lässt das Laufwerk unter Strom, die Sperre bliebe bestehen. %s", ui.T(unfreezeByHand))
		}
		if err := write("power/mem_sleep", "deep"); err != nil {
			return fmt.Errorf("Standby fehlgeschlagen: %v", err)
		}
		if old := modes[strings.Index(modes, "[")+1:]; strings.Contains(old, "]") {
			defer func() { _ = write("power/mem_sleep", old[:strings.Index(old, "]")]) }()
		}
	}
	const alarm = "class/rtc/rtc0/wakealarm"
	_ = write(alarm, "0")
	if err := write(alarm, fmt.Sprintf("+%d", seconds)); err != nil {
		return fmt.Errorf("RTC-Weckzeit setzen: %v", err)
	}
	ui.Info("Der Bildschirm wird jetzt kurz schwarz: Der Rechner geht für %d s in den Standby, um die Sperre des Laufwerks aufzuheben ...", seconds)
	if err := write("power/state", "mem"); err != nil {
		_ = write(alarm, "0") // sonst weckt der Rechner später grundlos auf
		why := err.Error()
		if dev := read("power/suspend_stats/last_failed_dev"); dev != "" && read("power/suspend_stats/last_failed_step") == "suspend" {
			why += ", " + dev
		}
		return fmt.Errorf("Der Rechner konnte nicht in den Standby gehen (%s). Es wurde nichts gelöscht. %s", why, ui.T(unfreezeByHand))
	}
	time.Sleep(wakeWait)
	return nil
}

var wakeWait = 3 * time.Second

const unfreezeByHand = "So geht es von Hand: den Rechner über das Menü in den Standby schicken und wieder aufwecken, danach noch einmal löschen. Oder das Laufwerk mit „Sicher löschen“ überschreiben."
