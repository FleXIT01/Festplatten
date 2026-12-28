package disk

import "sync"

// Ein Laufwerk, das beim Lesen abgesteckt wird, meldet sonst nur noch Lesefehler: Manche Suchläufe liefen dann
// durch, als wäre alles leer, andere hielten das Laufwerk für defekt. Das erste nur lesend geöffnete Laufwerk, das
// verschwindet, wird hier vermerkt.
var (
	lostMu   sync.Mutex
	lostPath string
	lostHook func()
)

// WatchLost beginnt neu zu beobachten. hook wird einmal aufgerufen, sobald ein Laufwerk verschwindet; done beendet
// die Beobachtung und liefert dessen Pfad („“: keines).
func WatchLost(hook func()) (done func() string) {
	lostMu.Lock()
	defer lostMu.Unlock()
	lostPath, lostHook = "", hook
	return func() string {
		lostMu.Lock()
		defer lostMu.Unlock()
		p := lostPath
		lostPath, lostHook = "", nil
		return p
	}
}

// NoteLost vermerkt, dass path beim Lesen abgesteckt wurde.
func NoteLost(path string) {
	lostMu.Lock()
	var hook func()
	if lostPath == "" {
		lostPath, hook = path, lostHook
	}
	lostMu.Unlock()
	if hook != nil {
		hook()
	}
}

// Tolerate: Fehlt d plötzlich, ist das kein Grund anzuhalten – der Aufrufer gleicht es aus (Spiegel, Parität).
func Tolerate(d Device) {
	if x, ok := d.(*dev); ok {
		x.watch = false
	}
}
