//go:build linux

package resize

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/loopdev"
)

func flushBuffers(path string) { loopdev.FlushBuffers(path) }

// SystemTools nutzt die Linux-Werkzeuge (e2fsprogs, ntfs-3g, xfsprogs, btrfs-progs, util-linux) über
// ein Loop-Gerät auf genau dem Bereich der Partition.
type SystemTools struct {
	Log func(string)
}

// Available meldet, ob die Werkzeuge für ein Dateisystem vorhanden sind (sonst die fehlenden Programme).
func Available(fs string) []string {
	var need []string
	switch normFS(fs) {
	case "ext2", "ext3", "ext4":
		need = []string{"e2fsck", "resize2fs", "dumpe2fs"}
	case "ntfs":
		need = []string{"ntfsresize"}
	case "xfs":
		need = []string{"xfs_growfs", "xfs_repair"}
	case "btrfs":
		need = []string{"btrfs"}
	case "linux-swap":
		need = []string{"mkswap"}
	}
	var miss []string
	for _, n := range need {
		if _, err := exec.LookPath(n); err != nil {
			miss = append(miss, n)
		}
	}
	return miss
}

func (t SystemTools) log(s string) {
	if t.Log != nil && strings.TrimSpace(s) != "" {
		t.Log(strings.TrimSpace(s))
	}
}

func (t SystemTools) attach(r Region, ro bool) (string, func(), error) {
	dev, err := loopdev.Attach(r.Path, r.Off, r.Size, ro)
	if err != nil {
		return "", nil, err
	}
	return dev, func() { loopdev.Detach(dev) }, nil
}

func runTool(name string, stdin string, args ...string) (string, int, error) {
	cmd := ownGroup(exec.Command(name, args...))
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			return out.String(), -1, fmt.Errorf("%s: %v", name, err)
		}
	}
	return out.String(), code, nil
}

func fail(name string, code int, out string) error {
	out = strings.TrimSpace(out)
	if len(out) > 2000 {
		out = "…" + out[len(out)-2000:]
	}
	return fmt.Errorf("%s endete mit Fehler %d:\n%s", name, code, out)
}

// e2fsck -f -y: 0 = sauber, 1 = Fehler behoben, ≥ 4 = Fehler geblieben.
func (t SystemTools) e2fsck(dev string, readOnly bool) error {
	arg := "-y"
	if readOnly {
		arg = "-n"
	}
	out, code, err := runTool("e2fsck", "", "-f", arg, dev)
	if err != nil {
		return err
	}
	if code > 1 {
		return fail("e2fsck", code, out)
	}
	if code == 1 {
		t.log("e2fsck hat kleine Fehler behoben.")
	}
	return nil
}

var reNTFSMin = regexp.MustCompile(`You might resize at (\d+) bytes`)
var reE2Min = regexp.MustCompile(`minimum size of the filesystem: (\d+)`)
var reE2BS = regexp.MustCompile(`(?m)^Block size:\s+(\d+)`)
var reBtrfsMin = regexp.MustCompile(`^(\d+) bytes`)

func (t SystemTools) MinSize(fs string, r Region) (int64, error) {
	dev, done, err := t.attach(r, true)
	if err != nil {
		return 0, err
	}
	defer done()
	switch normFS(fs) {
	case "ext2", "ext3", "ext4":
		out, code, err := runTool("resize2fs", "", "-P", dev)
		if err != nil {
			return 0, err
		}
		m := reE2Min.FindStringSubmatch(out)
		if code != 0 || m == nil {
			return 0, fail("resize2fs -P", code, out)
		}
		info, _, _ := runTool("dumpe2fs", "", "-h", dev)
		bm := reE2BS.FindStringSubmatch(info)
		if bm == nil {
			return 0, fmt.Errorf("Blockgröße nicht lesbar")
		}
		blocks, _ := strconv.ParseInt(m[1], 10, 64)
		bs, _ := strconv.ParseInt(bm[1], 10, 64)
		return blocks * bs, nil
	case "ntfs":
		out, code, err := runTool("ntfsresize", "", "--info", "--force", "--no-progress-bar", dev)
		if err != nil {
			return 0, err
		}
		m := reNTFSMin.FindStringSubmatch(out)
		if m == nil {
			return 0, ntfsErr(code, out)
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return n, nil
	case "btrfs":
		return withMount(dev, "btrfs", true, func(mnt string) (int64, error) {
			out, code, err := runTool("btrfs", "", "inspect-internal", "min-dev-size", mnt)
			if err != nil {
				return 0, err
			}
			m := reBtrfsMin.FindStringSubmatch(strings.TrimSpace(out))
			if code != 0 || m == nil {
				return 0, fail("btrfs inspect-internal min-dev-size", code, out)
			}
			n, _ := strconv.ParseInt(m[1], 10, 64)
			return n, nil
		})
	case "linux-swap":
		return 1 << 20, nil
	}
	return 0, fmt.Errorf("%s kann nicht verkleinert werden", fs)
}

// ntfsErr übersetzt die häufigsten Gründe, warum ntfsresize ablehnt.
func ntfsErr(code int, out string) error {
	l := strings.ToLower(out)
	switch {
	case strings.Contains(l, "hibernat") || strings.Contains(l, "unsafe state"):
		return fmt.Errorf("Windows ist nicht ganz heruntergefahren (Schnellstart oder Ruhezustand). In Windows „Neu starten“ wählen bzw. mit gedrückter Umschalttaste „Herunterfahren“, oder den Schnellstart abschalten – dann erneut versuchen.\n%s", strings.TrimSpace(out))
	case strings.Contains(l, "chkdsk") || strings.Contains(l, "inconsistent") || strings.Contains(l, "dirty"):
		return fmt.Errorf("Das NTFS-Dateisystem muss erst in Windows geprüft werden (chkdsk /f), dann erneut versuchen.\n%s", strings.TrimSpace(out))
	case strings.Contains(l, "bad sector"):
		return fmt.Errorf("Das Laufwerk hat defekte Sektoren – zuerst ein Image ziehen (fpt rescue), nicht umbauen.\n%s", strings.TrimSpace(out))
	}
	return fail("ntfsresize", code, out)
}

func withMount(dev, fstype string, readOnly bool, f func(mnt string) (int64, error)) (int64, error) {
	mnt, err := os.MkdirTemp("", "fpt-umbau-")
	if err != nil {
		return 0, err
	}
	defer os.Remove(mnt)
	var flags uintptr
	if readOnly {
		flags = syscall.MS_RDONLY
	}
	if err := syscall.Mount(dev, mnt, fstype, flags, ""); err != nil {
		return 0, fmt.Errorf("%s einhängen: %v", fstype, err)
	}
	n, ferr := f(mnt)
	if err := syscall.Unmount(mnt, 0); err != nil && ferr == nil {
		ferr = fmt.Errorf("aushängen: %v", err)
	}
	return n, ferr
}

func (t SystemTools) Shrink(fs string, r Region, newSize int64) error {
	switch normFS(fs) {
	case "linux-swap":
		return t.mkswap(Region{r.Path, r.Off, newSize})
	}
	dev, done, err := t.attach(r, false)
	if err != nil {
		return err
	}
	defer done()
	switch normFS(fs) {
	case "ext2", "ext3", "ext4":
		if err := t.e2fsck(dev, false); err != nil {
			return err
		}
		out, code, err := runTool("resize2fs", "", dev, strconv.FormatInt(newSize/1024, 10)+"K")
		if err != nil {
			return err
		}
		if code != 0 {
			return fail("resize2fs", code, out)
		}
		t.log(lastLine(out))
		return nil
	case "ntfs":
		// Probelauf zuerst: lehnt ntfsresize ab, ist noch nichts verändert
		out, code, err := runTool("ntfsresize", "", "--no-action", "--force", "--no-progress-bar", "--size", strconv.FormatInt(newSize, 10), dev)
		if err != nil {
			return err
		}
		if code != 0 {
			return ntfsErr(code, out)
		}
		out, code, err = runTool("ntfsresize", "y\n", "--force", "--no-progress-bar", "--size", strconv.FormatInt(newSize, 10), dev)
		if err != nil {
			return err
		}
		if code != 0 {
			return ntfsErr(code, out)
		}
		t.log(lastLine(out))
		return nil
	case "btrfs":
		_, err := withMount(dev, "btrfs", false, func(mnt string) (int64, error) {
			out, code, err := runTool("btrfs", "", "filesystem", "resize", strconv.FormatInt(newSize, 10), mnt)
			if err == nil && code != 0 {
				err = fail("btrfs filesystem resize", code, out)
			}
			return 0, err
		})
		return err
	}
	return fmt.Errorf("%s kann nicht verkleinert werden", fs)
}

func (t SystemTools) Grow(fs string, r Region) error {
	if normFS(fs) == "linux-swap" {
		return t.mkswap(r)
	}
	dev, done, err := t.attach(r, false)
	if err != nil {
		return err
	}
	defer done()
	switch normFS(fs) {
	case "ext2", "ext3", "ext4":
		if err := t.e2fsck(dev, false); err != nil {
			return err
		}
		out, code, err := runTool("resize2fs", "", dev)
		if err != nil {
			return err
		}
		if code != 0 {
			return fail("resize2fs", code, out)
		}
		t.log(lastLine(out))
		return nil
	case "ntfs":
		out, code, err := runTool("ntfsresize", "y\n", "--force", "--no-progress-bar", dev)
		if err != nil {
			return err
		}
		if code != 0 {
			if strings.Contains(out, "Nothing to do") {
				return nil
			}
			return ntfsErr(code, out)
		}
		t.log(lastLine(out))
		return nil
	case "xfs":
		_, err := withMount(dev, "xfs", false, func(mnt string) (int64, error) {
			out, code, err := runTool("xfs_growfs", "", mnt)
			if err == nil && code != 0 {
				err = fail("xfs_growfs", code, out)
			}
			return 0, err
		})
		return err
	case "btrfs":
		_, err := withMount(dev, "btrfs", false, func(mnt string) (int64, error) {
			out, code, err := runTool("btrfs", "", "filesystem", "resize", "max", mnt)
			if err == nil && code != 0 {
				err = fail("btrfs filesystem resize", code, out)
			}
			return 0, err
		})
		return err
	}
	return fmt.Errorf("%s kann nicht vergrößert werden", fs)
}

// mkswap legt den Auslagerungsbereich mit derselben UUID und Bezeichnung neu an (fstab bleibt gültig).
func (t SystemTools) mkswap(r Region) error {
	f, err := os.Open(r.Path)
	if err != nil {
		return err
	}
	hdr := make([]byte, 4096)
	_, err = f.ReadAt(hdr, r.Off)
	f.Close()
	if err != nil {
		return err
	}
	args := []string{}
	if string(hdr[4086:4096]) == "SWAPSPACE2" {
		u := hdr[1024+12 : 1024+28]
		args = append(args, "-U", fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16]))
		if l := strings.TrimRight(string(hdr[1024+28:1024+44]), "\x00"); l != "" {
			args = append(args, "-L", l)
		}
	}
	dev, done, err := t.attach(r, false)
	if err != nil {
		return err
	}
	defer done()
	out, code, err := runTool("mkswap", "", append(args, dev)...)
	if err != nil {
		return err
	}
	if code != 0 {
		return fail("mkswap", code, out)
	}
	return nil
}

func (t SystemTools) Check(fs string, r Region) error {
	dev, done, err := t.attach(r, true)
	if err != nil {
		return err
	}
	defer done()
	var out string
	var code int
	switch normFS(fs) {
	case "ext2", "ext3", "ext4":
		return t.e2fsck(dev, true)
	case "ntfs":
		out, code, err = runTool("ntfsresize", "", "--check", "--force", "--no-progress-bar", dev)
		if err == nil && code != 0 {
			return ntfsErr(code, out)
		}
	case "xfs":
		out, code, err = runTool("xfs_repair", "", "-n", dev)
		if err == nil && code != 0 {
			err = fail("xfs_repair -n", code, out)
		}
	case "btrfs":
		out, code, err = runTool("btrfs", "", "check", "--readonly", dev)
		if err == nil && code != 0 {
			err = fail("btrfs check", code, out)
		}
	case "fat32", "fat16", "fat12", "vfat":
		if _, e := exec.LookPath("fsck.fat"); e != nil {
			return ErrNoTools
		}
		out, code, err = runTool("fsck.fat", "", "-n", dev)
		if err == nil && code != 0 && !fatFsckBenign(out) {
			err = fail("fsck.fat", code, out)
		}
	case "exfat":
		if _, e := exec.LookPath("fsck.exfat"); e != nil {
			return ErrNoTools
		}
		out, code, err = runTool("fsck.exfat", "", "-n", dev)
		if err == nil && code != 0 {
			err = fail("fsck.exfat", code, out)
		}
	}
	return err
}

// lastLine liefert die Erfolgsmeldung eines Werkzeugs: bevorzugt die Zeile mit „Successfully“/„resized“
// (ntfsresize hängt danach noch Hinweise zum Neuanlegen der Partition an, die hier nicht zutreffen –
// fpt passt die Partition selbst an), sonst die letzte Zeile.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "Successfully resized") {
			return strings.TrimSpace(l)
		}
	}
	return lines[len(lines)-1]
}

// fatFsckBenign: fsck.fat meldet auch harmlose Unterschiede als Fehler – vor allem den Datenträgernamen,
// den Windows beim Formatieren nur ins Stammverzeichnis schreibt (im Bootsektor steht „NO NAME“), und das
// „Dirty“-Bit. Beides betrifft keine Daten; alles andere gilt weiter als Fehler.
func fatFsckBenign(out string) bool {
	benign := []*regexp.Regexp{
		regexp.MustCompile(`^fsck\.fat \d`),
		regexp.MustCompile(`^There is no label in boot sector, but there is volume label .* stored in root directory$`),
		regexp.MustCompile(`^There is a label .* in boot sector, but there is no volume label stored in root directory$`),
		regexp.MustCompile(`^Volume label .* stored in root directory and label .* stored in boot sector are different\.?$`),
		regexp.MustCompile(`^Auto-copying volume label from root directory to boot sector\.?$`),
		regexp.MustCompile(`^Auto-removing label from boot sector\.?$`),
		regexp.MustCompile(`^Volume label .* stored in root directory is not valid\.?$`), // Umlaute, fpt bis 2.13
		regexp.MustCompile(`^Auto-removing label\.?$`),
		regexp.MustCompile(`^Dirty bit is set\. Fs was not properly unmounted and some data may be corrupt\.?$`),
		regexp.MustCompile(`^Automatically removing dirty bit\.?$`),
		regexp.MustCompile(`^Leaving filesystem unchanged\.?$`),
		regexp.MustCompile(`^\S+: \d+ files?, \d+/\d+ clusters$`),
	}
	seen := false
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		ok := false
		for _, re := range benign {
			if re.MatchString(l) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
		seen = true
	}
	return seen
}
