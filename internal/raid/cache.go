package raid

import (
	"errors"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// cachedMember merkt sich Gelesenes: Die Suche prüft tausende Kombinationen, liest dabei aber immer wieder dieselben
// Stellen. Auf Festplatten entscheiden die Kopfbewegungen über die Dauer. Gelesen wird je Mitglied nur einmal zugleich.
type cachedMember struct {
	disk.Device
	mu    sync.Mutex
	lines map[int64]*cacheLine
}

const (
	lineSize  = 16 << 10
	linePart  = 4 << 10
	lineLimit = 2048 // 32 MiB je Mitglied
)

type cacheLine struct {
	b   []byte
	bad uint16 // je Bit ein unlesbares 4-KiB-Stück
}

var errUnreadable = errors.New("nicht lesbar")

func newCachedMember(d disk.Device) *cachedMember {
	return &cachedMember{Device: d, lines: map[int64]*cacheLine{}}
}

// Close lässt das Mitglied offen: Es gehört dem Aufrufer von Detect.
func (*cachedMember) Close() error { return nil }

func (m *cachedMember) ReadAt(p []byte, off int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if off < 0 || off+int64(len(p)) > m.Size() {
		return m.Device.ReadAt(p, off)
	}
	done := 0
	for done < len(p) {
		at := off + int64(done)
		l, rel := m.line(at/lineSize), int(at%lineSize)
		n := copy(p[done:], l.b[rel:])
		for i := rel / linePart; i <= (rel+n-1)/linePart; i++ {
			if l.bad&(1<<i) != 0 {
				return done, errUnreadable
			}
		}
		done += n
	}
	return done, nil
}

func (m *cachedMember) line(k int64) *cacheLine {
	if l := m.lines[k]; l != nil {
		return l
	}
	n := m.Size() - k*lineSize
	if n > lineSize {
		n = lineSize
	}
	l := &cacheLine{b: disk.AlignedBuf(int(n))}
	if disk.ReadFull(m.Device, l.b, k*lineSize) != nil {
		for i := 0; i*linePart < len(l.b); i++ {
			part := l.b[i*linePart:]
			if len(part) > linePart {
				part = part[:linePart]
			}
			if disk.ReadFull(m.Device, part, k*lineSize+int64(i*linePart)) != nil {
				l.bad |= 1 << i
			}
		}
	}
	if len(m.lines) >= lineLimit {
		for old := range m.lines {
			delete(m.lines, old)
			break
		}
	}
	m.lines[k] = l
	return l
}
