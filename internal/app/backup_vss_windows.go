package app

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// liveSnapshot: Sicherung im laufenden Windows – für jedes eingehängte Volume auf dem Laufwerk wird
// eine Schattenkopie (VSS) angelegt und an ihrer Stelle gelesen. So ist die Sicherung in sich stimmig,
// auch wenn Windows währenddessen weiterschreibt. Die Schattenkopien werden danach wieder gelöscht.
func liveSnapshot(src disk.Device, path string) (disk.Device, func(), error) {
	vols := disk.MountedVolumes(path)
	if len(vols) == 0 {
		return src, func() {}, nil
	}
	var ids []string
	cleanup := func() {
		for _, id := range ids {
			ps := fmt.Sprintf(`Get-CimInstance Win32_ShadowCopy -Filter "ID='%s'" | Remove-CimInstance`, id)
			exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps).Run()
		}
	}
	var parts []overlayPart
	for _, v := range vols {
		ps := fmt.Sprintf(`$ErrorActionPreference='Stop'; $r = Invoke-CimMethod -ClassName Win32_ShadowCopy -MethodName Create -Arguments @{Volume='%s\'; Context='ClientAccessible'}; if ($r.ReturnValue -ne 0) { throw "VSS-Fehler $($r.ReturnValue)" }; $s = Get-CimInstance Win32_ShadowCopy -Filter "ID='$($r.ShadowID)'"; Write-Output "$($s.DeviceObject)|$($r.ShadowID)"`, v.Letter)
		out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps).CombinedOutput()
		line := strings.TrimSpace(string(out))
		if i := strings.LastIndex(line, "\n"); i >= 0 {
			line = strings.TrimSpace(line[i+1:])
		}
		f := strings.SplitN(line, "|", 2)
		if err != nil || len(f) != 2 || !strings.HasPrefix(f[0], `\\?\GLOBALROOT\`) {
			cleanup()
			return nil, nil, fmt.Errorf("Schattenkopie für %s fehlgeschlagen: %s (als Administrator ausführen; Dienst „Volumeschattenkopie“ muss laufen)", v.Letter, strings.TrimSpace(string(out)))
		}
		ids = append(ids, f[1])
		d, err := disk.Open(f[0], disk.OpenOptions{})
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		ui.Info("%s: Schattenkopie angelegt – gesichert wird der Stand von jetzt", v.Letter)
		parts = append(parts, overlayPart{off: v.Offset, n: d.Size(), dev: d})
	}
	return newOverlay(src, parts), cleanup, nil
}
