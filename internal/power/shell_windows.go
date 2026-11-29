package power

import (
	"os/exec"
	"syscall"
)

// shellCmd führt s mit cmd.exe aus. Die Befehlszeile wird unverändert übergeben:
// cmd.exe folgt nicht den Anführungszeichen-Regeln, die Go sonst für Windows anwendet,
// daher „/s /c "…"“ (cmd entfernt genau die äußeren Anführungszeichen).
func shellCmd(s string) *exec.Cmd {
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + s + `"`, HideWindow: true}
	return cmd
}
