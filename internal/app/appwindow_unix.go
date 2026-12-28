//go:build !windows

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/ui"
)

// deskUser ist der angemeldete Benutzer, wenn fpt mit erhöhten Rechten
// (sudo, pkexec oder macOS-Administratorabfrage) für ihn läuft.
type deskUser struct {
	name     string
	uid, gid int
	home     string
}

func desktopUser() *deskUser {
	if os.Geteuid() != 0 {
		return nil
	}
	u := &deskUser{name: os.Getenv("SUDO_USER"), uid: -1, gid: -1}
	if v := os.Getenv("FPT_DESKTOP_USER"); v != "" {
		u.name = v
	}
	for _, k := range []string{"SUDO_UID", "PKEXEC_UID", "FPT_DESKTOP_UID"} {
		if n, err := strconv.Atoi(os.Getenv(k)); err == nil {
			u.uid = n
		}
	}
	for _, k := range []string{"SUDO_GID", "FPT_DESKTOP_GID"} {
		if n, err := strconv.Atoi(os.Getenv(k)); err == nil {
			u.gid = n
		}
	}
	if u.uid <= 0 {
		return nil
	}
	if b, err := os.ReadFile("/etc/passwd"); err == nil { // Linux: Name, Gruppe, Heimatordner
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Split(l, ":")
			if len(f) >= 6 && f[2] == strconv.Itoa(u.uid) && (u.name == "" || u.name == f[0]) {
				u.name, u.home = f[0], f[5]
				if u.gid < 0 {
					u.gid, _ = strconv.Atoi(f[3])
				}
				break
			}
		}
	}
	if u.home == "" {
		u.home = os.Getenv("FPT_DESKTOP_HOME")
	}
	if u.home == "" && runtime.GOOS == "darwin" && u.name != "" {
		u.home = "/Users/" + u.name
	}
	return u
}

// asDesktopUser startet ein Programm als der Benutzer, der fpt mit erhöhten
// Rechten gestartet hat – Browser laufen dann in seiner grafischen Sitzung.
func asDesktopUser(name string, args ...string) *exec.Cmd {
	u := desktopUser()
	if u == nil {
		return exec.Command(name, args...)
	}
	env := []string{"env"}
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	if u.home != "" {
		env = append(env, "HOME="+u.home)
	}
	if runtime.GOOS == "linux" {
		env = append(env, sessionEnv("/proc", u.uid)...)
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" { // Umgebung wurde bereinigt
			if _, err := os.Stat("/tmp/.X11-unix/X0"); err == nil {
				env = append(env, "DISPLAY=:0")
			}
		}
		rt := "/run/user/" + strconv.Itoa(u.uid)
		if st, err := os.Stat(rt); err == nil && st.IsDir() {
			env = append(env, "XDG_RUNTIME_DIR="+rt)
			if os.Getenv("WAYLAND_DISPLAY") == "" {
				if m, _ := filepath.Glob(rt + "/wayland-*"); len(m) > 0 && !strings.HasSuffix(m[0], ".lock") {
					env = append(env, "WAYLAND_DISPLAY="+filepath.Base(m[0]))
				}
			}
			if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
				if _, err := os.Stat(rt + "/bus"); err == nil {
					env = append(env, "DBUS_SESSION_BUS_ADDRESS=unix:path="+rt+"/bus")
				}
			}
		}
	}
	who := u.name
	if who == "" {
		who = "#" + strconv.Itoa(u.uid)
	}
	cmdline := append(env, append([]string{name}, args...)...)
	if _, err := exec.LookPath("sudo"); err != nil {
		if _, err := exec.LookPath("runuser"); err == nil && u.name != "" {
			return exec.Command("runuser", append([]string{"-u", u.name, "--"}, cmdline...)...)
		}
	}
	return exec.Command("sudo", append([]string{"-u", who, "--"}, cmdline...)...)
}

// chownTree übergibt das Browserprofil dem angemeldeten Benutzer.
func chownTree(dir string) error {
	u := desktopUser()
	if u == nil || u.gid < 0 {
		return nil
	}
	_ = os.Chown(filepath.Dir(dir), u.uid, u.gid)
	return filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			_ = os.Chown(p, u.uid, u.gid)
		}
		return nil
	})
}

func hideWindow(cmd *exec.Cmd) {}

// hasDesktop: eine grafische Sitzung ist vorhanden.
func hasDesktop() bool {
	return runtime.GOOS == "darwin" || os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// relaunchElevated startet fpt mit Administratorrechten neu – mit der
// Passwortabfrage des Systems (macOS: Administratordialog, Linux: pkexec/polkit).
// true = die erhöhte Instanz hat übernommen, diese Instanz soll sich beenden.
func relaunchElevated(args []string) bool {
	exe, err := os.Executable()
	if err != nil || !hasDesktop() {
		return false
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	ident := []string{
		"FPT_DESKTOP_USER=" + os.Getenv("USER"),
		"FPT_DESKTOP_UID=" + strconv.Itoa(os.Getuid()),
		"FPT_DESKTOP_GID=" + strconv.Itoa(os.Getgid()),
	}
	if h, err := os.UserHomeDir(); err == nil {
		ident = append(ident, "FPT_DESKTOP_HOME="+h)
	}
	switch runtime.GOOS {
	case "darwin":
		osa, err := exec.LookPath("osascript")
		if err != nil {
			return false
		}
		sh := strings.Join(ident, " ") + " TMPDIR=/tmp " + shQuote(exe)
		for _, a := range args {
			sh += " " + shQuote(a)
		}
		sh += " </dev/null >/dev/null 2>&1 &"
		prompt := ui.T("Das Festplatten-Toolkit benötigt Administratorrechte, um auf Laufwerke zuzugreifen.")
		script := `do shell script "` + asEscape(sh) + `" with prompt "` + asEscape(prompt) + `" with administrator privileges`
		return exec.Command(osa, "-e", script).Run() == nil // abgebrochen → ohne Rechte weiter
	case "linux":
		pk, err := exec.LookPath("pkexec")
		if err != nil {
			return false
		}
		env := ident
		for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "LANG"} {
			if v := os.Getenv(k); v != "" {
				env = append(env, k+"="+v)
			}
		}
		cmd := exec.Command(pk, append([]string{exe}, append(args, "--desktop-env", strings.Join(env, "\n"))...)...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		err = cmd.Run()
		ee, isExit := err.(*exec.ExitError)
		if isExit && (ee.ExitCode() == 126 || ee.ExitCode() == 127) {
			return false // Abfrage abgebrochen oder nicht berechtigt → ohne Rechte weiter
		}
		return err == nil || isExit // die erhöhte Instanz lief (ggf. mit Fehlercode)
	}
	return false
}

// applyDesktopEnv übernimmt die von relaunchElevated mitgegebene Sitzungsumgebung
// (pkexec löscht sie); nur bekannte Variablen werden gesetzt.
func applyDesktopEnv(s string) {
	allowed := map[string]bool{"FPT_DESKTOP_USER": true, "FPT_DESKTOP_UID": true, "FPT_DESKTOP_GID": true, "FPT_DESKTOP_HOME": true,
		"DISPLAY": true, "WAYLAND_DISPLAY": true, "XAUTHORITY": true, "DBUS_SESSION_BUS_ADDRESS": true, "XDG_RUNTIME_DIR": true, "LANG": true}
	for _, l := range strings.Split(s, "\n") {
		if i := strings.IndexByte(l, '='); i > 0 && allowed[l[:i]] {
			os.Setenv(l[:i], l[i+1:])
		}
	}
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func asEscape(s string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) }

// startedByDoubleClick: ohne Terminal gestartet – per Doppelklick (Finder,
// Dateimanager) oder als macOS-App (fpt.app).
func startedByDoubleClick() bool {
	if ui.IsTerminal(os.Stdin) || ui.IsTerminal(os.Stdout) {
		return false
	}
	if runtime.GOOS == "darwin" {
		exe, _ := os.Executable()
		return strings.Contains(exe, ".app/Contents/MacOS/")
	}
	return hasDesktop()
}
