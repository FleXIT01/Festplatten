package disk

import (
	"bufio"
	"io"
	"os"
	"strings"
)

// DropBackingCache verwirft bei Dateisystemen, die ein eigenes Programm bedient (FUSE: NTFS mit ntfs-3g, exFAT mit
// exfat-fuse), den Zwischenspeicher des Laufwerks darunter. Solche Programme lesen nicht am Arbeitsspeicher vorbei,
// auch wenn die Datei so geöffnet wurde – was gerade geschrieben wurde, käme von dort zurück. false: Das ließ sich
// nicht sicherstellen (meist fehlen die Administratorrechte).
func DropBackingCache(dir string) bool {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return true
	}
	defer f.Close()
	fsType, source := mountOf(f, dir)
	if fsType != "fuseblk" && !strings.HasPrefix(fsType, "fuse.") && fsType != "fuse" {
		return true // der Kernel liest selbst: Das Öffnen ohne Zwischenspeicher genügt
	}
	if !strings.HasPrefix(source, "/dev/") {
		return false // z. B. ein Netzlaufwerk über FUSE
	}
	d, err := Open(source, OpenOptions{})
	if err != nil {
		return false
	}
	defer d.Close()
	return FlushCache(d) == nil
}

// mountOf sucht in /proc/self/mountinfo den Einhängepunkt, unter dem dir liegt.
func mountOf(r io.Reader, dir string) (fsType, source string) {
	best := -1
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		left, right, ok := strings.Cut(sc.Text(), " - ")
		l, rf := strings.Fields(left), strings.Fields(right)
		if !ok || len(l) < 5 || len(rf) < 2 {
			continue
		}
		mp := unescapeMount(l[4])
		under := dir == mp || strings.HasPrefix(dir, strings.TrimSuffix(mp, "/")+"/")
		if under && len(mp) >= best { // bei gleichem Ort gilt der zuletzt eingehängte
			best, fsType, source = len(mp), rf[0], unescapeMount(rf[1])
		}
	}
	return fsType, source
}
