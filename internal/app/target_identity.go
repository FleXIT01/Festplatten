package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// identity beschreibt einen Datenträger oder eine Datei möglichst unverwechselbar: Seriennummer bei
// Laufwerken, sonst Gerät:Inode, sonst der absolute Pfad.
func identity(path string) string {
	p := disk.ResolvePath(path)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real // /dev/disk/by-id/… und andere Aliase auf das eigentliche Gerät zurückführen
	}
	if inf := disk.FindInfo(p); inf != nil && inf.Serial != "" {
		return "sn:" + inf.Serial
	}
	if id := disk.FileID(p); id != "" {
		return "id:" + id
	}
	if abs, err := filepath.Abs(p); err == nil {
		return "pfad:" + abs
	}
	return "pfad:" + p
}

// sameTarget meldet, ob zwei Pfade (auch über Aliase/Verknüpfungen) dieselbe Datei bzw. dasselbe Gerät sind.
func sameTarget(a, b string) (bool, error) {
	ra, rb := disk.ResolvePath(a), disk.ResolvePath(b)
	sa, errA := os.Stat(ra)
	sb, errB := os.Stat(rb)
	if errA == nil && errB == nil && os.SameFile(sa, sb) {
		return true, nil
	}
	if errA != nil || errB != nil {
		return false, nil
	}
	ia, ib := identity(ra), identity(rb)
	return ia == ib && ia != "", nil
}

// rescueBinding: Zuordnung einer Rettungs-Mapdatei zu genau dieser Quelle und diesem Ziel.
func rescueBinding(srcPath string, src disk.Device, dstPath string) string {
	return fmt.Sprintf("quelle=%s/%d ziel=%s", identity(srcPath), src.Size(), identity(dstPath))
}

// checkImageTarget: Images entstehen nur als Dateien, nie auf der Quelle selbst und nie auf einem Laufwerk
// (dorthin schreibt „fpt clone“ mit allen Schutzprüfungen). E01/VHD/LUKS überschreiben kein vorhandenes Abbild.
func checkImageTarget(src, dst string) error {
	if same, _ := sameTarget(src, dst); same {
		return fmt.Errorf("Quelle und Ziel sind dieselbe Datei bzw. dasselbe Laufwerk – das würde die Quelle zerstören")
	}
	st, err := os.Stat(disk.ResolvePath(dst))
	if err != nil {
		return nil // neue Datei
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s ist keine normale Datei – Images werden nur als Datei angelegt; auf ein Laufwerk schreibt „fpt clone“ (mit Schutzprüfungen)", dst)
	}
	l := strings.ToLower(dst)
	if strings.HasSuffix(l, ".e01") || strings.HasSuffix(l, ".vhd") || strings.HasSuffix(l, ".luks") {
		return fmt.Errorf("%s gibt es schon – bitte einen neuen Namen wählen oder die alte Datei zuerst löschen", dst)
	}
	return nil
}
