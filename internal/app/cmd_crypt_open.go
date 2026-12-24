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

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/ui"
)

// Verschlüsselte Laufwerke mit den Mitteln des Systems öffnen, damit man sie wie jedes andere benutzen kann.

// ---------- Linux ----------

func mapperName(src string) string {
	return "fpt-" + strings.Trim(regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(filepath.Base(src), "-"), "-")
}

func mountDir(name string) string { return "/media/" + name }

func mountLinux(src string, at fde.Found, v *fde.Volume, fsName string, ro bool) error {
	kind, extra := strings.ToLower(v.Kind()), []string{}
	if strings.HasPrefix(kind, "veracrypt") {
		if v.Hidden {
			extra = append(extra, "--tcrypt-hidden")
		}
		if kind != "veracrypt" {
			extra = append(extra, "--tcrypt-system")
		}
		if pim := os.Getenv("FPT_PIM"); pim != "" {
			extra = append(extra, "--veracrypt-pim", pim)
		}
		kind = "veracrypt"
	}
	switch runtime.GOOS {
	case "linux":
	case "darwin":
		return fmt.Errorf("macOS kann %s nicht selbst öffnen – die Dateien mit --files herausholen", v.Kind())
	default:
		return fmt.Errorf("--mount geht hier nicht – die Dateien mit --files herausholen")
	}
	if disk.WriteGuard != nil && disk.WriteGuard(src) != nil {
		ro = true // eingeschränkte Rechtestufe: das Laufwerk bleibt unverändert
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("im System öffnen braucht Administratorrechte (sudo)")
	}
	if _, err := exec.LookPath("cryptsetup"); err != nil {
		return fmt.Errorf("Programm %s fehlt – installieren mit: sudo apt install %s", "cryptsetup", "cryptsetup")
	}
	node, name := disk.ResolvePath(src), mapperName(src)
	if _, err := os.Stat("/dev/mapper/" + name); err == nil {
		if mp := procMounts()["/dev/mapper/"+name]; mp != "" {
			ui.OK("Ist schon geöffnet: %s", mp)
			return nil
		}
	}
	loop := ""
	if !isDev(node) && at.Offset > 0 { // Image mit Partitionen: cryptsetup kennt nur den Anfang
		args := []string{"--find", "--show", "--partscan", "--offset", fmt.Sprint(at.Offset), node}
		if ro {
			args = append([]string{"--read-only"}, args...)
		}
		out, err := exec.Command("losetup", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("losetup: %s", strings.TrimSpace(string(out)))
		}
		loop = strings.TrimSpace(string(out))
		node = loop
	} else if at.Part > 0 {
		node = partitionNode(node, at.Part)
	}
	pw := os.Getenv("FPT_KEY")
	dev, err := mapperOpen(node, kind, pw, name, ro, extra...)
	if loop != "" { // wird frei, sobald das Laufwerk geschlossen ist
		_ = exec.Command("losetup", "--detach", loop).Run()
	}
	if err != nil {
		msg := err.Error()
		if !strings.Contains(msg, "initialize device-mapper") && (strings.Contains(msg, "in use") || strings.Contains(msg, "busy")) {
			return fmt.Errorf("das Laufwerk ist schon geöffnet, vielleicht vom Dateimanager – dort nachsehen (%w)", err)
		}
		return fmt.Errorf("das Kennwort stimmt, das System kann das Laufwerk aber nicht öffnen – die Dateien mit --files herausholen (%w)", err)
	}
	dir := mountDir(name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_ = mapperClose(name)
		return err
	}
	opts := "nosuid,nodev"
	switch strings.ToLower(fsName) {
	case "exfat", "fat32", "fat16", "fat12", "ntfs":
		if uid, gid, ok := deskOwner(); ok {
			opts += fmt.Sprintf(",uid=%d,gid=%d,umask=077", uid, gid)
		}
	}
	try := []string{opts, opts + ",ro"}
	if ro {
		try = try[1:]
	}
	var out []byte
	for i, o := range try {
		if out, err = exec.Command("mount", "-o", o, dev, dir).CombinedOutput(); err == nil {
			if i > 0 {
				ui.Warn("Nur lesend geöffnet – das Dateisystem wurde nicht sauber geschlossen (z. B. Windows-Schnellstart).")
			}
			ui.OK("Geöffnet: %s", dir)
			ui.Info("Fertig? Vor dem Abstecken schließen: fpt unlock %s --lock", src)
			return nil
		}
	}
	_ = os.Remove(dir)
	_ = mapperClose(name)
	return fmt.Errorf("Einhängen: %s", strings.TrimSpace(string(out)))
}

func lockSystem(src string) error {
	switch runtime.GOOS {
	case "windows":
		vol, err := windowsVolume(src)
		if err != nil {
			return err
		}
		if _, err := blPS(vol, "", wmiVolume+`$r = Invoke-CimMethod -InputObject $v -MethodName Lock -Arguments @{ ForceDismount = $true }
if ($r.ReturnValue) { throw ('0x{0:X8}' -f $r.ReturnValue) }`); err != nil {
			return err
		}
		ui.OK("%s ist wieder gesperrt", vol)
		return nil
	case "darwin":
		id, err := macVolume(src)
		if err != nil {
			return err
		}
		if out, err := exec.Command("diskutil", "apfs", "lockVolume", id).CombinedOutput(); err != nil {
			return fmt.Errorf("diskutil: %s", strings.TrimSpace(string(out)))
		}
		ui.OK("%s ist wieder gesperrt", src)
		return nil
	}
	name := mapperName(src)
	if _, err := os.Stat("/dev/mapper/" + name); err != nil {
		return fmt.Errorf("%s ist nicht von fpt geöffnet", src)
	}
	dir := mountDir(name)
	if procMounts()["/dev/mapper/"+name] != "" {
		if out, err := exec.Command("umount", dir).CombinedOutput(); err != nil {
			return fmt.Errorf("lässt sich nicht schließen – ist noch eine Datei davon offen? (%s)", strings.TrimSpace(string(out)))
		}
	}
	_ = os.Remove(dir)
	if err := mapperClose(name); err != nil {
		return err
	}
	ui.OK("Geschlossen: %s kann abgesteckt werden", src)
	return nil
}

// ---------- Windows ----------

// Über WMI statt Unlock-BitLocker: geht auch mit Windows Home.
const wmiVolume = `$v = Get-CimInstance -Namespace root/cimv2/Security/MicrosoftVolumeEncryption -ClassName Win32_EncryptableVolume -Filter "DriveLetter='$m'"
if (-not $v) { throw 'kein BitLocker-Laufwerk' }
`

// windowsVolume: Laufwerksbuchstabe; eine VHD-Datei wird dafür zuerst angesteckt.
func windowsVolume(src string) (string, error) {
	if low := strings.ToLower(src); strings.HasSuffix(low, ".vhd") || strings.HasSuffix(low, ".vhdx") {
		p, err := filepath.Abs(src)
		if err != nil {
			return "", err
		}
		out, err := blPS(p, "", `if (-not (Get-DiskImage -ImagePath $m).Attached) { Mount-DiskImage -ImagePath $m | Out-Null; Start-Sleep 2 }
$n = (Get-DiskImage -ImagePath $m).Number
Get-Partition -DiskNumber $n | Where-Object { $_.DriveLetter } | Select-Object -First 1 | ForEach-Object { [string]$_.DriveLetter }`)
		if err != nil {
			return "", err
		}
		if len(out) != 1 {
			return "", fmt.Errorf("die Datei enthält kein Laufwerk mit Buchstaben")
		}
		return strings.ToUpper(out) + ":", nil
	}
	return bitlockerVolume(src)
}

func mountWindows(src string) error {
	if disk.WriteGuard != nil { // im System geöffnet ist es beschreibbar, nur lesend geht hier nicht
		if err := disk.WriteGuard(src); err != nil {
			return err
		}
	}
	vol, err := windowsVolume(src)
	if err != nil {
		return fmt.Errorf("%w. Windows öffnet selbst nur BitLocker; aus LUKS und VeraCrypt holt fpt die Dateien mit --files heraus", err)
	}
	pw := os.Getenv("FPT_KEY")
	if pw == "" {
		pw = ui.ReadPassword("BitLocker-Kennwort oder 48-stelliger Wiederherstellungsschlüssel: ")
	}
	method, arg := "UnlockWithPassphrase", "Passphrase"
	if cr := fde.ParseCredential(pw); cr.RecoveryPassword != "" {
		method, arg, pw = "UnlockWithNumericalPassword", "NumericalPassword", cr.RecoveryPassword
	}
	out, err := blPS(vol, pw, wmiVolume+`if ((Invoke-CimMethod -InputObject $v -MethodName GetLockStatus).LockStatus -eq 0) { 'offen'; return }
$r = Invoke-CimMethod -InputObject $v -MethodName `+method+` -Arguments @{ `+arg+` = $env:FPT_KEY }
if (('{0:X8}' -f $r.ReturnValue) -eq '80310027') { throw 'Kennwort' }
if ($r.ReturnValue) { throw ('0x{0:X8}' -f $r.ReturnValue) }`)
	if err != nil {
		if strings.HasSuffix(err.Error(), ": Kennwort") {
			return fde.HintKey(fde.ErrWrongKey)
		}
		return err
	}
	if out == "offen" {
		ui.OK("Ist schon geöffnet: %s", vol)
		return nil
	}
	ui.OK("Geöffnet: %s", vol+`\`)
	ui.Info("Fertig? Wieder sperren: fpt unlock %s --lock", src)
	return nil
}

// ---------- macOS ----------

// macVolume: Kennung des verschlüsselten APFS-Volumes (disk5s1) zu einem Laufwerk.
func macVolume(src string) (string, error) {
	id := strings.TrimPrefix(strings.TrimPrefix(disk.ResolvePath(src), "/dev/"), "r")
	out, err := exec.Command("diskutil", "apfs", "list").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("diskutil: %s", strings.TrimSpace(string(out)))
	}
	return findMacVolume(string(out), id)
}

var (
	reMacStore = regexp.MustCompile(`Physical Store (disk\d+)(s\d+)?`)
	reMacVol   = regexp.MustCompile(`Volume (disk\d+s\d+)`)
	reMacCont  = regexp.MustCompile(`Container (disk\d+)`)
)

// findMacVolume wertet „diskutil apfs list“ aus: erstes mit FileVault geschütztes Volume auf dem Laufwerk id.
func findMacVolume(list, id string) (string, error) {
	cont, stores, vol := "", "", ""
	match := func() bool {
		return id == vol || id == cont || strings.Contains(stores+" ", " "+id+" ") || strings.Contains(stores, " "+id+"s")
	}
	for _, l := range strings.Split(list, "\n") {
		if m := reMacCont.FindStringSubmatch(l); m != nil && strings.Contains(l, "+-- ") {
			cont, stores, vol = m[1], "", ""
		} else if m := reMacStore.FindStringSubmatch(l); m != nil && strings.Contains(l, "+-<") {
			stores += " " + m[1] + m[2]
		} else if m := reMacVol.FindStringSubmatch(l); m != nil && strings.Contains(l, "+->") {
			vol = m[1]
		} else if strings.Contains(l, "FileVault:") && strings.Contains(l, "Yes") && vol != "" && match() {
			return vol, nil
		}
	}
	return "", fmt.Errorf("auf %s ist kein mit FileVault verschlüsseltes Volume", id)
}

func macWithPassword(what string, id string, args ...string) error {
	pw := os.Getenv("FPT_KEY")
	if pw == "" {
		pw = ui.ReadPassword("Kennwort eines Benutzers oder Wiederherstellungsschlüssel: ")
	}
	c := exec.Command("diskutil", append([]string{"apfs", what, id, "-stdinpassphrase"}, args...)...)
	c.Stdin = strings.NewReader(pw)
	if out, err := c.CombinedOutput(); err != nil {
		if strings.Contains(string(out), "incorrect") {
			return fde.HintKey(fde.ErrWrongKey)
		}
		return fmt.Errorf("diskutil: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func mountMac(src string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("FileVault öffnet nur macOS im System – die Dateien mit --files herausholen")
	}
	if disk.WriteGuard != nil { // im System geöffnet ist es beschreibbar, nur lesend geht hier nicht
		if err := disk.WriteGuard(src); err != nil {
			return err
		}
	}
	id, err := macVolume(src)
	if err != nil {
		return err
	}
	if err := macWithPassword("unlockVolume", id); err != nil {
		return err
	}
	out, _ := exec.Command("diskutil", "info", id).Output()
	dir := id
	if m := regexp.MustCompile(`Mount Point:\s+(.+)`).FindStringSubmatch(string(out)); m != nil {
		dir = strings.TrimSpace(m[1])
	}
	ui.OK("Geöffnet: %s", dir)
	ui.Info("Fertig? Wieder sperren: fpt unlock %s --lock", src)
	return nil
}

// ---------- Verschlüsselung entfernen, Daten bleiben ----------

func removeEncryption(src string) error {
	if disk.WriteGuard != nil {
		if err := disk.WriteGuard(src); err != nil {
			return err
		}
	}
	switch runtime.GOOS {
	case "windows":
		if err := mountWindows(src); err != nil {
			return err
		}
		vol, err := windowsVolume(src)
		if err != nil {
			return err
		}
		if _, err := blPS(vol, "", wmiVolume+`$r = Invoke-CimMethod -InputObject $v -MethodName Decrypt
if ($r.ReturnValue) { throw ('0x{0:X8}' -f $r.ReturnValue) }`); err != nil {
			return err
		}
		ui.Info("Windows entschlüsselt %s jetzt, die Daten bleiben erhalten. Laufwerk angesteckt lassen, bis es fertig ist.", vol)
		p := ui.NewProgress("Entschlüsseln", 100)
		defer p.Finish()
		for last := int64(0); ; time.Sleep(2 * time.Second) {
			if stopRequested() {
				ui.Warn("Windows entschlüsselt im Hintergrund weiter.")
				return fmt.Errorf("abgebrochen")
			}
			out, err := blPS(vol, "", wmiVolume+`$s = Invoke-CimMethod -InputObject $v -MethodName GetConversionStatus
'{0} {1}' -f $s.ConversionStatus, $s.EncryptionPercentage`)
			if err != nil {
				return err
			}
			var state, pct int64
			fmt.Sscan(out, &state, &pct)
			if done := 100 - pct; done > last {
				p.Add(done - last)
				last = done
			}
			if state == 0 {
				break
			}
		}
		ui.OK("%s ist nicht mehr verschlüsselt", vol)
		return nil
	case "darwin":
		id, err := macVolume(src)
		if err != nil {
			return err
		}
		if err := macWithPassword("decryptVolume", id, "-user", "disk"); err != nil {
			return err
		}
		ui.OK("macOS entschlüsselt %s im Hintergrund, die Daten bleiben erhalten. Fortschritt: diskutil apfs list", id)
		return nil
	}
	return fmt.Errorf("Verschlüsselung entfernen geht nur für BitLocker unter Windows und FileVault unter macOS. Hier: Dateien mit --files herausholen, dann das Laufwerk neu formatieren")
}

// openedDrive: Ist p der Ort eines von fpt geöffneten Laufwerks? Nur solche darf die Oberfläche im Dateimanager zeigen.
func openedDrive(p string) bool {
	switch runtime.GOOS {
	case "windows":
		return reLetter.MatchString(p)
	case "darwin":
		return filepath.Dir(p) == "/Volumes"
	}
	return strings.HasPrefix(p, "/media/fpt-") && filepath.Dir(p) == "/media"
}
