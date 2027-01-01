package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// isPartition: Partition (oder ein Laufwerk ohne eigene Partitionstabelle) statt eines ganzen Laufwerks.
func isPartition(inf *disk.Info) bool {
	name := inf.Name
	switch runtime.GOOS {
	case "linux":
		_, err := os.Stat("/sys/class/block/" + filepath.Base(inf.Path) + "/partition")
		return err == nil
	case "darwin":
		return regexp.MustCompile(`disk\d+s\d+`).MatchString(name)
	case "windows":
		return !strings.Contains(strings.ToLower(inf.Path), "physicaldrive")
	}
	return false
}

// newBitLocker legt BitLocker selbst an. table: Laufwerk oder Datei bekommt eine Partitionstabelle mit einer
// Partition, denn Windows zeigt Festplatten ohne Tabelle nicht an.
func (e *encryptJob) newBitLocker(d disk.Device, name string, table bool) (*fde.Volume, error) {
	rec := fde.NewRecoveryPassword()
	keyFile, err := saveRecovery(e.keyDir, filepath.Base(name), rec)
	if err != nil {
		return nil, fmt.Errorf("Wiederherstellungsschlüssel nicht gespeichert, nichts verschlüsselt: %w", err)
	}
	off, size := int64(0), d.Size()
	if table {
		kind, ss := "mbr", int64(d.SectorSize())
		if size/ss > 0xFFFFFFFF {
			kind = "gpt"
		}
		t := part.NewTable(d, kind)
		start := uint64(part.Align / ss)
		end := (uint64(size)/uint64(part.Align) - 1) * start // letztes MiB bleibt frei (Sicherung der GPT)
		p := part.Partition{Index: 1, StartLBA: start, EndLBA: end - 1, Type: 0x07, GUID: part.NewGUID()}
		if p.TypeGUID, err = part.GPTType("windows"); err != nil {
			return nil, err
		}
		t.Partitions = []part.Partition{p}
		if err := part.Blank(d, t); err != nil {
			return nil, err
		}
		if err := part.Write(d, t); err != nil {
			return nil, err
		}
		off, size = part.Align, int64(p.Sectors())*ss
	}
	v, err := fde.FormatBitLocker(d, off, size, e.pw, rec, e.cipher)
	if err != nil {
		os.Remove(keyFile) // gehört zu nichts
		return nil, err
	}
	ui.OK("Wiederherstellungsschlüssel gespeichert: %s", keyFile)
	ui.Warn("Diese Datei an einem anderen Ort aufbewahren. Ohne Kennwort und ohne diesen Schlüssel sind die Daten verloren.")
	return v, nil
}

// saveRecovery speichert den Wiederherstellungsschlüssel, bevor irgendetwas verschlüsselt ist.
func saveRecovery(dir, name, rec string) (string, error) {
	if dir == "" {
		dir = "."
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name = regexp.MustCompile(`[^A-Za-z0-9_-]+`).ReplaceAllString(name, "_")
	f := filepath.Join(dir, fmt.Sprintf("BitLocker-Schluessel-%s-%s.txt", name, time.Now().Format("2006-01-02-150405")))
	text := ui.T("BitLocker-Wiederherstellungsschlüssel für Laufwerk") + " " + name + "\r\n" + rec + "\r\n"
	return f, atomicfile.Write(f, []byte(text), 0o600)
}

// ---------- Dateisysteme über das System (Linux: cryptsetup und mkfs) ----------

func (e *encryptJob) system() bool { return e.fs == "ntfs" || e.fs == "ext4" }

// mapperReady prüft vor dem Löschen, ob alles da ist.
func mapperReady(fsName string) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("Dateisystem %q geht nur unter Linux – hier exfat oder fat32 nehmen", fsName)
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("Dateisystem %q braucht Administratorrechte (sudo)", fsName)
	}
	for _, t := range [][2]string{{"cryptsetup", "cryptsetup"}, {"mkfs." + fsName, map[string]string{"ntfs": "ntfs-3g", "ext4": "e2fsprogs"}[fsName]}} {
		if _, err := exec.LookPath(t[0]); err != nil {
			return fmt.Errorf("Programm %s fehlt – installieren mit: sudo apt install %s", t[0], t[1])
		}
	}
	return nil
}

// mapperOpen öffnet ein verschlüsseltes Laufwerk im System (cryptsetup) und liefert den Pfad des offenen Geräts.
func mapperOpen(target, kind, pw, name string, readOnly bool, extra ...string) (string, error) {
	args := []string{"open", "--key-file", "-"}
	switch kind {
	case "veracrypt":
		args = []string{"open", "--type", "tcrypt", "--veracrypt"} // Kennwort als Zeile über die Eingabe
		pw += "\n"
	case "bitlocker":
		args = append(args, "--type", "bitlk")
	default:
		args = append(args, "--type", "luks")
	}
	if readOnly {
		args = append(args, "--readonly")
	}
	c := exec.Command("cryptsetup", append(append(args, extra...), target, name)...)
	c.Stdin = strings.NewReader(pw)
	if out, err := c.CombinedOutput(); err != nil {
		return "", fmt.Errorf("cryptsetup: %s", strings.TrimSpace(string(out)))
	}
	return "/dev/mapper/" + name, nil
}

func mapperClose(name string) error {
	var out []byte
	var err error
	for i := 0; i < 10; i++ { // udev schaut sich das neue Gerät kurz an
		if out, err = exec.Command("cryptsetup", "close", name).CombinedOutput(); err == nil {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("cryptsetup: %s", strings.TrimSpace(string(out)))
}

// systemFormat legt ntfs oder ext4 im schon verschlüsselten Laufwerk an.
func (e *encryptJob) systemFormat(target string) error {
	kind := e.kind
	name := fmt.Sprintf("fpt-neu-%d", os.Getpid())
	node, err := mapperOpen(disk.ResolvePath(target), kind, e.pw, name, false)
	if err != nil {
		return err
	}
	args := []string{"-q", "-F"}
	if e.fs == "ntfs" {
		args = []string{"-Q", "-F"}
	} else if uid, gid, ok := deskOwner(); ok {
		args = append(args, "-E", fmt.Sprintf("root_owner=%d:%d", uid, gid)) // sonst dürfte nur root darauf schreiben
	}
	if e.label != "" {
		args = append(args, "-L", e.label)
	}
	out, err := exec.Command("mkfs."+e.fs, append(args, node)...).CombinedOutput()
	if cerr := mapperClose(name); err == nil && cerr != nil {
		return cerr
	}
	if err != nil {
		return fmt.Errorf("Dateisystem anlegen: %s", strings.TrimSpace(string(out)))
	}
	d, err := disk.Open(target, disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer d.Close()
	var v *fde.Volume
	if e.vera() {
		v, err = fde.OpenVeraCrypt(d, 0, []byte(e.pw), false)
	} else {
		v, err = fde.OpenLUKS(d, 0, []byte(e.pw))
	}
	if err != nil {
		return fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err)
	}
	if i := fsx.Detect(v, 0); i == nil || !strings.EqualFold(i.Type, e.fs) {
		return fmt.Errorf("Gegenprobe: Dateisystem %s nicht gefunden", e.fs)
	}
	ui.OK("%s angelegt, mit dem Kennwort geöffnet und geprüft", fsDisplay(e.fs))
	return nil
}
