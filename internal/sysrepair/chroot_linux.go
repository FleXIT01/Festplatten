package sysrepair

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Inside führt Programme des reparierten Systems aus, als wäre es gestartet.
type Inside struct {
	Root   string
	mounts []string
	made   []string // Verweise unter /dev/disk, die links angelegt hat
}

// Enter bindet ein, was die Programme brauchen: /proc, /sys, /dev, ein leeres /run und das Netz.
func Enter(root string) (*Inside, error) {
	in := &Inside{Root: root}
	do := func(src, dst, typ string, flags uintptr, data string) error {
		full, err := pkgrepo.Rooted(root, dst)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(full, 0o755); err != nil {
			return err
		}
		if err := syscall.Mount(src, full, typ, flags, data); err != nil {
			return fmt.Errorf("%s einhängen: %w", dst, err)
		}
		in.mounts = append(in.mounts, full)
		// Das Aushängen darf nie auf das laufende System durchschlagen.
		return syscall.Mount("", full, "", syscall.MS_PRIVATE|syscall.MS_REC, "")
	}
	err := do("proc", "/proc", "proc", 0, "")
	if err == nil {
		err = do("sysfs", "/sys", "sysfs", 0, "")
	}
	if err == nil {
		err = do("/dev", "/dev", "", syscall.MS_BIND, "")
	}
	if err == nil {
		err = do("tmpfs", "/run", "tmpfs", 0, "mode=755")
	}
	if err == nil {
		err = do("tmpfs", "/tmp", "tmpfs", 0, "mode=1777")
	}
	if err != nil {
		in.Close()
		return nil, err
	}
	if _, err := os.Stat("/dev/pts/ptmx"); err == nil {
		_ = do("/dev/pts", "/dev/pts", "", syscall.MS_BIND, "")
	}
	// EFI-Variablen nur, wenn das laufende System sie hat; ohne sie trägt GRUB sich eben nicht ins BIOS-Menü ein.
	if _, err := os.Stat("/sys/firmware/efi/efivars"); err == nil {
		_ = do("efivarfs", "/sys/firmware/efi/efivars", "efivarfs", 0, "")
	}
	in.network()
	return in, nil
}

// network: /etc/resolv.conf zeigt oft nach /run, das hier leer ist. Dann entsteht die Datei dort und verschwindet wieder.
// Eine echte Datei wird nur überlagert, nicht verändert.
func (in *Inside) network() {
	b, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return
	}
	full, err := pkgrepo.Rooted(in.Root, "/etc/resolv.conf")
	if err != nil {
		return
	}
	run, _ := pkgrepo.Rooted(in.Root, "/run")
	if strings.HasPrefix(full, run+"/") {
		if os.MkdirAll(filepath.Dir(full), 0o755) == nil {
			_ = os.WriteFile(full, b, 0o644)
		}
		return
	}
	tmp := filepath.Join(run, "fpt-resolv.conf")
	if _, err := os.Stat(full); err != nil || os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	if syscall.Mount(tmp, full, "", syscall.MS_BIND, "") == nil {
		in.mounts = append(in.mounts, full)
	}
}

// Run startet ein Programm im System und wartet höchstens limit. Die Ausgabe kommt auch bei einem Fehler zurück.
func (in *Inside) Run(limit time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	prog := ""
	for _, d := range []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
		p := name
		if !strings.HasPrefix(name, "/") {
			p = d + "/" + name
		}
		if full, err := pkgrepo.Rooted(in.Root, p); err == nil {
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				prog = p
				break
			}
		}
	}
	if prog == "" {
		return "", fmt.Errorf("%s fehlt im System", name)
	}
	c := exec.CommandContext(ctx, prog, args...)
	c.Path, c.Err = prog, nil
	c.Dir = "/"
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LC_ALL=C", "TERM=dumb", "DEBIAN_FRONTEND=noninteractive", "SYSTEMD_OFFLINE=1",
		"FK_MACHINE=none"} // flash-kernel (Ubuntu am Raspberry Pi) soll nichts tun, die Startpartition füllt fpt selbst
	for _, k := range []string{"http_proxy", "https_proxy", "no_proxy"} {
		if v := os.Getenv(k); v != "" {
			c.Env = append(c.Env, k+"="+v)
		}
	}
	c.SysProcAttr = &syscall.SysProcAttr{Chroot: in.Root, Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("nach %s abgebrochen", limit)
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", name, err)
	}
	return out.String(), err
}

// Close beendet, was im System noch läuft, und hängt alles wieder aus.
func (in *Inside) Close() error {
	in.stopAll()
	var first error
	for i := len(in.mounts) - 1; i >= 0; i-- {
		err := unmountRetry(in.mounts[i])
		if err != nil && first == nil {
			first = err
		}
	}
	for _, l := range in.made {
		_ = os.Remove(l)
	}
	in.mounts, in.made = nil, nil
	return first
}

// links legt die Verweise auf Kennungen an (/dev/disk/by-uuid), wo sie fehlen. Im Live-System macht das niemand, und ohne
// sie schreiben GRUB und dracut Namen wie /dev/sda3 fest: Nach dem Abstecken des Sticks heißt das Laufwerk oft anders.
func (in *Inside) links(dev string, vs Volumes) error {
	// mkinitcpio und dracut lesen über /dev/fd und /dev/stdin; anderswo legt udev sie an.
	for n, to := range map[string]string{"fd": "/proc/self/fd", "stdin": "/proc/self/fd/0", "stdout": "/proc/self/fd/1", "stderr": "/proc/self/fd/2"} {
		l := filepath.Join(dev, n)
		if _, err := os.Lstat(l); err == nil {
			continue
		}
		if err := os.Symlink(to, l); err != nil {
			return err
		}
		in.made = append(in.made, l)
	}
	for _, v := range vs {
		for dir, id := range map[string]string{"by-uuid": v.UUID, "by-partuuid": v.PartUUID} {
			if id == "" || strings.Contains(id, "/") || !strings.HasPrefix(v.Dev, "/dev/") {
				continue
			}
			l := filepath.Join(dev, "disk", dir, id)
			if _, err := os.Lstat(l); err == nil {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(l), 0o755); err != nil {
				return err
			}
			if err := os.Symlink("../../"+strings.TrimPrefix(v.Dev, "/dev/"), l); err != nil {
				return err
			}
			in.made = append(in.made, l)
		}
	}
	return nil
}

func sleepShort() { time.Sleep(100 * time.Millisecond) }

// stopAll: Pakete starten manchmal Dienste. Beendet wird nur, was dieses System als Wurzel hat.
func (in *Inside) stopAll() {
	if in.Root == "/" || in.Root == "" {
		return
	}
	procs, _ := filepath.Glob("/proc/[0-9]*/root")
	for _, p := range procs {
		if l, err := os.Readlink(p); err == nil && l == in.Root {
			if pid, err := strconv.Atoi(strings.Split(p, "/")[2]); err == nil && pid != os.Getpid() {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	}
}
