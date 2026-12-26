package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Verschlüsseln mit den Bordmitteln des Systems: BitLocker (Windows) und APFS (macOS).

func stopRequested() bool { return atomic.LoadInt32(&Stop) != 0 }

var reLetter = regexp.MustCompile(`^(?:\\\\[.?]\\)?([A-Za-z]):\\?$`)

// blPS führt ein PowerShell-Skript aus; Kennwort und Laufwerk kommen über die Umgebung, nie in die Befehlszeile.
func blPS(vol, pw, script string) (string, error) {
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; $m=$env:FPT_BL_VOL\n"+
			"try {\n"+script+"\n} catch { Write-Output ('FEHLER ' + $_.Exception.Message); exit 1 }")
	c.Env = append(os.Environ(), "FPT_BL_VOL="+vol, "FPT_KEY="+pw)
	hideWindow(c)
	out, err := c.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		if i := strings.LastIndex(s, "FEHLER "); i >= 0 {
			s = s[i+len("FEHLER "):]
		}
		return "", fmt.Errorf("Windows meldet: %s", s)
	}
	return s, nil
}

// bitlockerVolume liefert den Laufwerksbuchstaben („E:“) zu einer Angabe wie E: oder \\.\PhysicalDrive2.
func bitlockerVolume(target string) (string, error) {
	if m := reLetter.FindStringSubmatch(target); m != nil {
		return strings.ToUpper(m[1]) + ":", nil
	}
	p := disk.ResolvePath(target)
	i := strings.LastIndex(strings.ToLower(p), "physicaldrive")
	if i < 0 {
		return "", fmt.Errorf("BitLocker braucht ein Laufwerk mit Buchstaben, z. B. E:")
	}
	n, err := strconv.Atoi(p[i+len("physicaldrive"):])
	if err != nil {
		return "", fmt.Errorf("BitLocker braucht ein Laufwerk mit Buchstaben, z. B. E:")
	}
	out, err := blPS("", "", fmt.Sprintf("Get-Partition -DiskNumber %d -ErrorAction SilentlyContinue | Where-Object { $_.DriveLetter } | ForEach-Object { [string]$_.DriveLetter }", n))
	if err != nil {
		return "", err
	}
	switch l := strings.Fields(out); len(l) {
	case 1:
		return strings.ToUpper(l[0]) + ":", nil
	case 0:
		return "", fmt.Errorf("auf dem Laufwerk ist nichts mit einem Laufwerksbuchstaben – zuerst eine Partition anlegen und formatieren")
	default:
		return "", fmt.Errorf("auf dem Laufwerk gibt es mehrere Partitionen (%s) – eine davon angeben, z. B. %s:", strings.Join(l, ", "), l[0])
	}
}

// bitlockerTarget liefert den Laufwerksbuchstaben zum Ziel und prüft, ob dahinter das bestätigte Laufwerk steckt.
func bitlockerTarget(target string) (vol string, inf *disk.Info, err error) {
	if vol, err = bitlockerVolume(target); err != nil {
		return
	}
	if err = ensureSameDrive(disk.ResolvePath(target), nil, nil); err != nil { // bestätigt war das Laufwerk, nicht der Buchstabe
		return
	}
	if inf, err = checkWritable(vol, false); err != nil {
		return
	}
	return vol, inf, stillSame(inf)
}

func encryptBitLocker(target, keyDir string, full bool) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("BitLocker lässt sich nur unter Windows einrichten – für alle Systeme: --type veracrypt")
	}
	vol, inf, err := bitlockerTarget(target)
	if err != nil {
		return err
	}
	pw, err := askNewPassword("Neues Kennwort (mindestens 8 Zeichen): ")
	if err != nil {
		return err
	}
	ui.Header("Mit BitLocker verschlüsseln")
	if err := stillSame(inf); err != nil { // während der Kennworteingabe umgesteckt?
		return err
	}
	st, err := blPS(vol, "", `if (-not (Get-Command Enable-BitLocker -ErrorAction SilentlyContinue)) { throw 'BitLocker ist hier nicht vorhanden' }
$v = Get-BitLockerVolume -MountPoint $m
Write-Output ([string]$v.VolumeStatus)`)
	if err != nil {
		return fmt.Errorf("%w – Windows Home kann BitLocker nicht einrichten, dort VeraCrypt nehmen", err)
	}
	if st != "FullyDecrypted" {
		return fmt.Errorf("%s ist schon mit BitLocker verschlüsselt oder wird es gerade (%s)", vol, st)
	}
	if keyDir == "" {
		keyDir = "."
	}
	keyDir, err = filepath.Abs(keyDir)
	if err != nil {
		return err
	}
	if strings.EqualFold(filepath.VolumeName(keyDir), vol) {
		return fmt.Errorf("der Wiederherstellungsschlüssel darf nicht auf dem verschlüsselten Laufwerk liegen – mit --key-dir einen Ordner woanders angeben")
	}
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		return err
	}
	// Der Wiederherstellungsschlüssel kommt zuerst und wird gespeichert, bevor irgendetwas verschlüsselt ist.
	rec, err := blPS(vol, "", `$v = Add-BitLockerKeyProtector -MountPoint $m -RecoveryPasswordProtector -WarningAction SilentlyContinue
Write-Output ($v.KeyProtector | Where-Object { $_.KeyProtectorType -eq 'RecoveryPassword' } | Select-Object -Last 1).RecoveryPassword`)
	if err != nil {
		return fmt.Errorf("%w – Windows Home kann BitLocker nicht einrichten, dort VeraCrypt nehmen", err)
	}
	if !regexp.MustCompile(`^\d{6}(-\d{6}){7}$`).MatchString(rec) {
		return fmt.Errorf("Windows meldet: %s", rec)
	}
	undo := func() { // nur den eben angelegten Schutz wieder entfernen
		_, _ = blPS(vol, "", `(Get-BitLockerVolume -MountPoint $m).KeyProtector | Where-Object { $_.RecoveryPassword -eq '`+rec+`' } | ForEach-Object { Remove-BitLockerKeyProtector -MountPoint $m -KeyProtectorId $_.KeyProtectorId | Out-Null }`)
	}
	keyFile := filepath.Join(keyDir, fmt.Sprintf("BitLocker-Schluessel-%s-%s.txt", vol[:1], time.Now().Format("2006-01-02-150405")))
	text := ui.T("BitLocker-Wiederherstellungsschlüssel für Laufwerk") + " " + vol + "\r\n" + rec + "\r\n"
	if err := atomicfile.Write(keyFile, []byte(text), 0o600); err != nil {
		undo()
		return fmt.Errorf("Wiederherstellungsschlüssel nicht gespeichert, nichts verschlüsselt: %w", err)
	}
	used := " -UsedSpaceOnly"
	if full {
		used = ""
	}
	if _, err := blPS(vol, pw, `$p = ConvertTo-SecureString $env:FPT_KEY -AsPlainText -Force
Enable-BitLocker -MountPoint $m -PasswordProtector -Password $p`+used+` -WarningAction SilentlyContinue | Out-Null`); err != nil {
		// Schlüsseldatei nur wegräumen, wenn Windows sicher nichts verschlüsselt hat
		if s, e := blPS(vol, "", `Write-Output ([string](Get-BitLockerVolume -MountPoint $m).VolumeStatus)`); e == nil && s == "FullyDecrypted" {
			undo()
			os.Remove(keyFile)
		}
		return err
	}
	ui.OK("Wiederherstellungsschlüssel gespeichert: %s", keyFile)
	ui.Warn("Diese Datei öffnet das Laufwerk ohne Kennwort – ausdrucken oder an einem sicheren Ort aufheben.")
	p := ui.NewCount("BitLocker verschlüsselt", 100)
	for {
		s, err := blPS(vol, "", `$v = Get-BitLockerVolume -MountPoint $m; Write-Output ([string]$v.VolumeStatus + ' ' + [int]$v.EncryptionPercentage)`)
		if err != nil {
			return err
		}
		f := strings.Fields(s)
		if len(f) == 2 {
			n, _ := strconv.Atoi(f[1])
			p.Set(int64(n))
			if f[0] == "FullyEncrypted" {
				break
			}
		}
		if stopRequested() {
			ui.Info("Windows verschlüsselt im Hintergrund weiter. Das Laufwerk bis dahin angesteckt lassen.")
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	p.Finish()
	ui.OK("%s ist mit BitLocker verschlüsselt, die Daten sind erhalten geblieben", vol)
	ui.Info("Öffnen: unter Windows anstecken und Kennwort eingeben (auch Windows Home), sonst mit fpt unlock.")
	if !full {
		ui.Warn("Früher gelöschte Dateien sind noch nicht überschrieben. Wichtig? Dann mit „fpt wipe-free %s\\“ den freien Platz überschreiben.", vol)
	}
	return nil
}

func encryptAPFS(target, label string, forceSys bool) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("APFS lässt sich nur unter macOS verschlüsseln – für alle Systeme: --type veracrypt")
	}
	d, inf, err := openForWrite(target, forceSys, false)
	if err != nil {
		return err
	}
	d.Close() // nur geprüft, ob es das bestätigte Laufwerk ist – den Rest macht diskutil
	pw, err := askNewPassword("Neues Kennwort (mindestens 8 Zeichen): ")
	if err != nil {
		return err
	}
	ui.Header("Laufwerk verschlüsseln")
	ui.Println("  " + describe(inf))
	if !ui.ConfirmDestructive("LÖSCHEN", "ALLE Daten auf %s werden gelöscht, danach ist es verschlüsselt", inf.Path) {
		return fmt.Errorf("abgebrochen")
	}
	if label == "" {
		label = "Geheim"
	}
	if err := stillSame(inf); err != nil {
		return err
	}
	node := strings.TrimPrefix(strings.TrimPrefix(disk.ResolvePath(target), "/dev/"), "r")
	run := func(stdin string, args ...string) error {
		c := exec.Command("diskutil", args...)
		c.Stdin = strings.NewReader(stdin)
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("diskutil: %s", strings.TrimSpace(string(out)))
		}
		return nil
	}
	ui.Info("macOS formatiert das Laufwerk mit APFS …")
	if regexp.MustCompile(`^disk\d+$`).MatchString(node) {
		err = run("", "eraseDisk", "APFS", label, "GPT", node)
	} else {
		err = run("", "eraseVolume", "APFS", label, node)
	}
	if err != nil {
		return err
	}
	vol, err := apfsVolumeOn(node)
	if err != nil {
		return err
	}
	if err := run(pw, "apfs", "encryptVolume", vol, "-user", "disk", "-stdinpassphrase"); err != nil {
		return err
	}
	for i := 0; ; i++ { // auf einem leeren Volume nach wenigen Sekunden fertig
		out, err := exec.Command("diskutil", "info", "-plist", vol).Output()
		if err != nil {
			return fmt.Errorf("diskutil: %w", err)
		}
		v, _ := disk.ParsePlist(out)
		m, _ := v.(map[string]interface{})
		if on, _ := m["FileVault"].(bool); on {
			break
		}
		if on, _ := m["Encryption"].(bool); on {
			break
		}
		if i >= 60 {
			return fmt.Errorf("Gegenprobe: macOS meldet %s nicht als verschlüsselt", vol)
		}
		time.Sleep(time.Second)
	}
	ui.OK("%s ist verschlüsselt: %s", inf.Path, "APFS")
	ui.Info("Öffnen: am Mac anstecken und Kennwort eingeben. Windows und Linux können das nicht öffnen – dafür --type veracrypt.")
	ui.Warn("Ohne das Kennwort kommt niemand mehr an die Daten – auch fpt nicht. Kennwort sicher aufbewahren.")
	return nil
}

// apfsVolumeOn sucht das APFS-Volume, dessen Speicher auf node (disk4 oder disk4s2) liegt.
func apfsVolumeOn(node string) (string, error) {
	out, err := exec.Command("diskutil", "apfs", "list", "-plist").Output()
	if err != nil {
		return "", fmt.Errorf("diskutil apfs list: %w", err)
	}
	return apfsVolumeFrom(out, node)
}

func apfsVolumeFrom(plist []byte, node string) (string, error) {
	v, err := disk.ParsePlist(plist)
	if err != nil {
		return "", err
	}
	m, _ := v.(map[string]interface{})
	cs, _ := m["Containers"].([]interface{})
	for _, c := range cs {
		cm, _ := c.(map[string]interface{})
		stores, _ := cm["PhysicalStores"].([]interface{})
		for _, s := range stores {
			sm, _ := s.(map[string]interface{})
			id := disk.PlistString(sm, "DeviceIdentifier")
			if id != node && !strings.HasPrefix(id, node+"s") {
				continue
			}
			vols, _ := cm["Volumes"].([]interface{})
			for _, x := range vols {
				xm, _ := x.(map[string]interface{})
				if id := disk.PlistString(xm, "DeviceIdentifier"); id != "" {
					return id, nil
				}
			}
		}
	}
	return "", fmt.Errorf("neues APFS-Volume auf %s nicht gefunden", node)
}
