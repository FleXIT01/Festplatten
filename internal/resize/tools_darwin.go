//go:build darwin

package resize

import (
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
)

func flushBuffers(path string) {}

func init() {
	for _, fs := range []string{"hfs+", "hfsx", "apfs"} {
		osCaps[fs] = Caps{true, true}
	}
}

// SystemTools nutzt unter macOS diskutil: HFS+ (resizeVolume) und APFS (apfs resizeContainer) verkleinern und
// vergrößern, prüfen mit verifyVolume. Verschieben sowie FAT16/FAT32/exFAT erledigt fpt selbst. Für NTFS,
// ext4, XFS … gibt es unter macOS keine Werkzeuge – dafür das fpt-Live-System.
type SystemTools struct {
	Log func(string)
}

func isMacFS(fs string) bool {
	switch normFS(fs) {
	case "hfs+", "hfsx", "apfs":
		return true
	}
	return false
}

// Available meldet, was für ein Dateisystem unter macOS fehlt.
func Available(fs string) []string {
	switch normFS(fs) {
	case "ntfs", "ext2", "ext3", "ext4", "xfs", "btrfs", "linux-swap":
		return []string{"Linux-Werkzeuge (fpt-Live-System)"}
	}
	return nil
}

// OwnsTable: diskutil passt beim Vergrößern die Partitionstabelle selbst an.
func (SystemTools) OwnsTable(fs string) bool { return isMacFS(fs) }

func (t SystemTools) log(s string) {
	if t.Log != nil && strings.TrimSpace(s) != "" {
		t.Log(strings.TrimSpace(s))
	}
}

var reDiskN = regexp.MustCompile(`^/dev/r?(disk\d+)$`)

// slice liefert die Kennung (diskNsM) der Partition, die bei r.Off beginnt – über fpts eigene Tabelle.
func slice(r Region) (whole, id string, err error) {
	m := reDiskN.FindStringSubmatch(r.Path)
	if m == nil {
		return "", "", fmt.Errorf("unter macOS das Laufwerk als /dev/diskN angeben")
	}
	d, err := disk.Open(r.Path, disk.OpenOptions{})
	if err != nil {
		return "", "", err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return "", "", err
	}
	for _, p := range t.Partitions {
		if int64(p.StartLBA)*int64(t.SectorSize) == r.Off {
			return m[1], fmt.Sprintf("%ss%d", m[1], p.Index), nil
		}
	}
	return "", "", fmt.Errorf("keine Partition bei Byte %d", r.Off)
}

func diskutil(args ...string) (string, error) {
	out, err := ownGroup(exec.Command("diskutil", args...)).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("diskutil %s: %s", strings.Join(args, " "), s)
	}
	return s, nil
}

// diskutilRead ruft eine nur lesende diskutil-Abfrage auf. Nach einer Änderung liest macOS die Partitionen neu ein;
// bis dahin fehlt die Kennung kurz („Could not find disk“), deshalb wird darauf gewartet.
func diskutilRead(args ...string) (string, error) {
	return untilFound(40, 500*time.Millisecond, func() (string, error) { return diskutil(args...) })
}

func untilFound(tries int, pause time.Duration, run func() (string, error)) (string, error) {
	for i := 1; ; i++ {
		out, err := run()
		if err == nil || i >= tries || !strings.Contains(strings.ToLower(out), "could not find disk") {
			return out, err
		}
		time.Sleep(pause)
	}
}

var reBytes = regexp.MustCompile(`\((\d+) Bytes\)`)

// infoBytes liest aus „diskutil info“ eine Zeile wie „Partition Offset: … (N Bytes)“.
func infoBytes(info, key string) (int64, bool) {
	for _, l := range strings.Split(info, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, key+":") {
			if m := reBytes.FindStringSubmatch(l); m != nil {
				n, err := strconv.ParseInt(m[1], 10, 64)
				return n, err == nil
			}
		}
	}
	return 0, false
}

// sees prüft, dass macOS die Partition an der erwarteten Stelle sieht (nach einem Verschieben durch fpt).
func sees(id string, off int64) error {
	info, err := diskutilRead("info", id)
	if err != nil {
		return err
	}
	if o, ok := infoBytes(info, "Partition Offset"); ok && o != off {
		return fmt.Errorf("macOS sieht %s noch bei Byte %d statt %d – Laufwerk ab- und wieder anstecken und fortsetzen (--resume)", id, o, off)
	}
	return nil
}

func limitsArgs(fs, id string) []string {
	if normFS(fs) == "apfs" {
		return []string{"apfs", "resizeContainer", id, "limits"}
	}
	return []string{"resizeVolume", id, "limits"}
}

// MinSize: kleinste Größe laut diskutil („Minimum (constrained by …)“).
func (t SystemTools) MinSize(fs string, r Region) (int64, error) {
	if !isMacFS(fs) {
		return 0, errNoTools(fs)
	}
	_, id, err := slice(r)
	if err != nil {
		return 0, err
	}
	resume := disk.SuspendWrite(r.Path)
	defer resume()
	out, err := diskutil(limitsArgs(fs, id)...)
	if err != nil {
		return 0, err
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "Minimum") {
			if m := reBytes.FindStringSubmatch(l); m != nil {
				return strconv.ParseInt(m[1], 10, 64)
			}
		}
	}
	return 0, fmt.Errorf("diskutil nennt keine Mindestgröße: %s", out)
}

// resizeTo bringt Partition und Dateisystem mit diskutil auf size Byte (wiederholbar).
func (t SystemTools) resizeTo(fs string, r Region, size int64) error {
	whole, id, err := slice(r)
	if err != nil {
		return err
	}
	resume := disk.SuspendWrite(r.Path)
	err = func() error {
		if err := sees(id, r.Off); err != nil {
			return err
		}
		// diskutil verändert nur eingehängte Volumes im laufenden Betrieb
		diskutil("mountDisk", whole)
		info, err := diskutilRead("info", id)
		if err != nil {
			return err
		}
		if cur, ok := infoBytes(info, "Disk Size"); ok && cur == size {
			return nil
		}
		sz := strconv.FormatInt(size/512, 10) + "S"
		var out string
		if normFS(fs) == "apfs" {
			out, err = diskutil("apfs", "resizeContainer", id, sz)
		} else {
			out, err = diskutil("resizeVolume", id, sz)
		}
		if err != nil {
			return err
		}
		t.log(lastLine(out))
		info, err = diskutilRead("info", id)
		if err != nil {
			return err
		}
		if cur, ok := infoBytes(info, "Disk Size"); ok && (cur-size > 4<<20 || size-cur > 4<<20) {
			return fmt.Errorf("diskutil hat %s auf %d statt %d Byte gebracht", id, cur, size)
		}
		return nil
	}()
	if rerr := resume(); err == nil && rerr != nil {
		err = fmt.Errorf("Laufwerk nach dem diskutil-Schritt wieder öffnen: %v", rerr)
	}
	return err
}

func (t SystemTools) Shrink(fs string, r Region, newSize int64) error {
	if !isMacFS(fs) {
		return errNoTools(fs)
	}
	return t.resizeTo(fs, r, newSize)
}

func (t SystemTools) Grow(fs string, r Region) error {
	if !isMacFS(fs) {
		return errNoTools(fs)
	}
	return t.resizeTo(fs, r, r.Size)
}

// Check prüft HFS+/APFS mit diskutil verifyVolume; FAT/exFAT prüft fpt selbst.
func (t SystemTools) Check(fs string, r Region) error {
	if !isMacFS(fs) {
		return errNoTools(fs)
	}
	_, id, err := slice(r)
	if err != nil {
		return err
	}
	resume := disk.SuspendWrite(r.Path)
	err = sees(id, r.Off)
	if err == nil {
		_, err = diskutilRead("verifyVolume", id)
	}
	if rerr := resume(); err == nil && rerr != nil {
		err = fmt.Errorf("Laufwerk nach der Prüfung wieder öffnen: %v", rerr)
	}
	return err
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

func errNoTools(fs string) error {
	return fmt.Errorf("%w: %s unter macOS – dafür das fpt-Live-System verwenden", ErrNoTools, fs)
}
