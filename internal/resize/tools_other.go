//go:build !linux && !windows && !darwin

package resize

import "fmt"

func flushBuffers(path string) {}

// SystemTools gibt es nur unter Linux (und im fpt-Live-System); unter Windows übernimmt die
// Datenträgerverwaltung von Windows das Verkleinern und Vergrößern (siehe WindowsResize).
type SystemTools struct {
	Log func(string)
}

// Available meldet unter Windows/macOS immer „fehlt“.
func Available(fs string) []string {
	if NativeFS(fs) {
		return nil
	}
	return []string{"Linux-Werkzeuge (fpt-Live-System)"}
}

var errNoTools = fmt.Errorf("%w: Partitionen mit Dateisystem umbauen geht hier nur im fpt-Live-System oder unter Linux; unter Windows: fpt part resize mit Windows-Bordmitteln (nur verkleinern/vergrößern)", ErrNoTools)

func (SystemTools) MinSize(fs string, r Region) (int64, error)      { return 0, errNoTools }
func (SystemTools) Shrink(fs string, r Region, newSize int64) error { return errNoTools }
func (SystemTools) Grow(fs string, r Region) error                  { return errNoTools }
func (SystemTools) Check(fs string, r Region) error                 { return errNoTools }
