//go:build !windows

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// asDesktopUser startet ein Programm als der Benutzer, der fpt per sudo/pkexec
// gestartet hat – Browser laufen dann in seiner grafischen Sitzung.
func asDesktopUser(name string, args ...string) *exec.Cmd {
	user := os.Getenv("SUDO_USER")
	uid := os.Getenv("SUDO_UID")
	if user == "" && os.Getenv("PKEXEC_UID") != "" {
		uid = os.Getenv("PKEXEC_UID")
	}
	if os.Geteuid() != 0 || uid == "" || uid == "0" {
		return exec.Command(name, args...)
	}
	if user == "" {
		user = "#" + uid
	}
	env := []string{"env"}
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" { // sudo hat die Umgebung bereinigt
		if _, err := os.Stat("/tmp/.X11-unix/X0"); err == nil {
			env = append(env, "DISPLAY=:0")
		}
	}
	rt := "/run/user/" + uid
	if st, err := os.Stat(rt); err == nil && st.IsDir() {
		env = append(env, "XDG_RUNTIME_DIR="+rt)
		if os.Getenv("WAYLAND_DISPLAY") == "" {
			if m, _ := filepath.Glob(rt + "/wayland-*"); len(m) > 0 {
				env = append(env, "WAYLAND_DISPLAY="+filepath.Base(m[0]))
			}
		}
	}
	full := append([]string{"-u", user, "--"}, append(env, append([]string{name}, args...)...)...)
	return exec.Command("sudo", full...)
}

func chownTree(dir string) error {
	uid, err1 := strconv.Atoi(os.Getenv("SUDO_UID"))
	gid, err2 := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err1 != nil || err2 != nil {
		return nil
	}
	_ = os.Chown(filepath.Dir(dir), uid, gid)
	return filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			_ = os.Chown(p, uid, gid)
		}
		return nil
	})
}

func hideWindow(cmd *exec.Cmd) {}

func interruptProcess(p *os.Process) { _ = p.Signal(syscall.SIGINT) }

func relaunchElevated(args []string) bool { return false }

func startedByDoubleClick() bool { return false }
