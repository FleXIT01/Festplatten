package app

import (
	"bufio"
	"os"
	"strings"
)

// procMounts liefert Gerät → Einhängepunkt aus /proc/mounts.
func procMounts() map[string]string {
	m := map[string]string{}
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) >= 2 && strings.HasPrefix(fl[0], "/dev/") {
			if _, ok := m[fl[0]]; !ok {
				m[fl[0]] = strings.ReplaceAll(fl[1], `\040`, " ")
			}
		}
	}
	return m
}
