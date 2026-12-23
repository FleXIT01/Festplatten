//go:build windows

package app

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

func asDesktopUser(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }

func chownTree(string) error { return nil }

// Aus PowerShell 7 gestartet, erbt fpt deren Modulpfad. Windows PowerShell, das fpt für BitLocker, Sicherungen und
// Verknüpfungen aufruft, lädt damit die falschen Module und scheitert. Ohne die Variable nimmt sie ihren eigenen Pfad.
func init() { os.Unsetenv("PSModulePath") }

// hideWindow verhindert aufblitzende Konsolenfenster bei Unterprozessen.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

func interruptProcess(p *os.Process) { _ = p.Kill() }

// relaunchElevated startet fpt mit Administratorrechten neu (UAC-Abfrage).
// true = erhöhte Instanz läuft, diese Instanz soll sich beenden.
func relaunchElevated(args []string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	params, _ := syscall.UTF16PtrFromString(strings.Join(q, " "))
	shell := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")
	r, _, _ := shell.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(params)), 0, 1)
	return r > 32 // > 32: erfolgreich gestartet; sonst abgelehnt → ohne Rechte weiter
}

// startedByDoubleClick: fpt ist der einzige Prozess an seiner Konsole – also per
// Doppelklick im Explorer gestartet (nicht aus cmd/PowerShell) – oder es hat gar
// keine Konsole (Fensterprogramm, z. B. Programm\Windows\Festplatten-Toolkit.exe).
func startedByDoubleClick() bool {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	if proc.Find() != nil {
		return false
	}
	ids := make([]uint32, 4)
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(&ids[0])), 4)
	return n <= 1 // 0: keine Konsole, 1: eigene Konsole vom Doppelklick
}

func applyDesktopEnv(string) {}

type deskUser struct {
	name     string
	uid, gid int
	home     string
}

func desktopUser() *deskUser { return nil }
