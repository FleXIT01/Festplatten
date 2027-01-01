//go:build linux

package mem

import (
	"bytes"
	"os"
	"path"
	"strconv"
	"strings"
)

// root ist in Tests ein Ordner mit nachgestellten Dateien.
var root = ""

// system liest, was der Kernel für noch verfügbar hält, und beachtet engere Grenzen für diesen Prozess (Container,
// systemd-Dienst).
func system() (state, bool) {
	var s state
	m := fields(root + "/proc/meminfo")
	s.total, s.avail, s.swap = m["MemTotal:"]<<10, m["MemAvailable:"]<<10, m["SwapFree:"]<<10
	if _, ok := m["MemAvailable:"]; !ok { // Kernel vor 3.14
		s.avail = (m["MemFree:"] + m["Buffers:"] + m["Cached:"] - m["Shmem:"]) << 10
	}
	if s.total == 0 {
		return s, false
	}
	s.avail -= (m["Dirty:"] + m["Writeback:"]) << 10
	b, _ := os.ReadFile(root + "/proc/self/cgroup")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.SplitN(l, ":", 3)
		if len(f) != 3 {
			continue
		}
		switch {
		case f[1] == "": // Fassung 2
			for _, base := range []string{"/sys/fs/cgroup", "/sys/fs/cgroup/unified"} {
				s.groups(base, f[2], "memory.max", "memory.current", "", "file_")
			}
		case hasWord(f[1], "memory"):
			s.groups("/sys/fs/cgroup/memory", f[2], "memory.limit_in_bytes", "memory.usage_in_bytes", "total_", "total_")
		}
	}
	return s, true
}

// groups wendet die Grenzen der Gruppe p und aller darüber an. Zwischengespeicherte Dateien gibt der Kernel bei Bedarf her,
// aber nicht sofort, solange sie noch nicht auf dem Laufwerk stehen.
func (s *state) groups(base, p, limit, usage, prefix, wait string) {
	for p = path.Clean("/" + p); ; p = path.Dir(p) {
		dir := root + base + p
		if max, ok := number(path.Join(dir, limit)); ok && max > 0 && max < s.total {
			used, _ := number(path.Join(dir, usage))
			st := fields(path.Join(dir, "memory.stat"))
			free := max - used + st[prefix+"inactive_file"] + st[prefix+"active_file"] - st[wait+"dirty"] - st[wait+"writeback"]
			if free > max {
				free = max
			}
			if s.total = max; free < s.avail {
				s.avail = free
			}
			s.swap = 0 // ob die Gruppe auslagern darf, ist ungewiss
		}
		if p == "/" {
			return
		}
	}
}

func hasWord(list, w string) bool {
	for _, x := range strings.Split(list, ",") {
		if x == w {
			return true
		}
	}
	return false
}

func number(file string) (int64, bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(string(bytes.TrimSpace(b)), 10, 64)
	return n, err == nil
}

// fields liest Zeilen der Form „Name Zahl“.
func fields(file string) map[string]int64 {
	b, _ := os.ReadFile(file)
	out := map[string]int64{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 {
			if n, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				out[f[0]] = n
			}
		}
	}
	return out
}
