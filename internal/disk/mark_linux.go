package disk

import (
	"fmt"
	"os"
	"strings"
)

// Mark liefert eine Kennung aller angeschlossenen Laufwerke. Sie ändert sich, sobald eines an- oder
// abgesteckt, umgesteckt, neu partitioniert, ein- oder ausgehängt wird. Gelesen wird nur, was der Kernel
// ohnehin weiß (sysfs) – kein Laufwerk wird geöffnet, schlafende Platten schlafen weiter. So kann die
// Oberfläche alle paar Sekunden nachfragen.
func Mark() string {
	var b strings.Builder
	ents, _ := os.ReadDir("/sys/block")
	for _, e := range ents {
		name := e.Name()
		if skipBlock(name) {
			continue
		}
		sys := "/sys/block/" + name
		size := readStr(sys + "/size")
		if size == "" || size == "0" {
			continue
		}
		// diskseq zählt jedes neu erschienene Laufwerk hoch (ab Linux 5.15); davor verrät ein erneutes
		// Anstecken der Gerätepfad mit seiner fortlaufenden Host-Nummer.
		link, _ := os.Readlink(sys)
		fmt.Fprintf(&b, "%s %s %s %s\n", name, size, readStr(sys+"/diskseq"), link)
		subs, _ := os.ReadDir(sys)
		for _, s := range subs {
			if start := readStr(sys + "/" + s.Name() + "/start"); start != "" {
				fmt.Fprintf(&b, " %s %s %s\n", s.Name(), start, readStr(sys+"/"+s.Name()+"/size"))
			}
		}
	}
	// Die Seriennummern-Verweise legt udev erst kurz nach dem Laufwerk an.
	if ids, err := os.ReadDir("/dev/disk/by-id"); err == nil {
		for _, id := range ids {
			b.WriteString(id.Name() + "\n")
		}
	}
	if m, err := os.ReadFile("/proc/self/mounts"); err == nil {
		for _, l := range strings.Split(string(m), "\n") {
			if f := strings.Fields(l); len(f) > 1 && strings.HasPrefix(f[0], "/dev/") {
				b.WriteString(f[0] + " " + f[1] + "\n")
			}
		}
	}
	return b.String()
}
