//go:build windows

package resize

import (
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

func flushBuffers(path string) {}

// SystemTools nutzt unter Windows die Bordmittel (Speicherverwaltung über PowerShell): NTFS verkleinern und
// vergrößern mit Resize-Partition, prüfen mit Repair-Volume. Verschieben sowie FAT16/FAT32/exFAT erledigt
// fpt selbst. Für ext4, XFS, btrfs … gibt es unter Windows keine Werkzeuge – dafür das fpt-Live-System.
type SystemTools struct {
	Log func(string)
}

// Available meldet, was für ein Dateisystem unter Windows fehlt.
func Available(fs string) []string {
	switch normFS(fs) {
	case "", "ntfs":
		return nil
	case "ext2", "ext3", "ext4", "xfs", "btrfs", "linux-swap":
		return []string{"Linux-Werkzeuge (fpt-Live-System)"}
	}
	if NativeFS(fs) {
		return nil
	}
	return nil
}

// OwnsTable: Resize-Partition passt beim NTFS-Vergrößern die Partitionstabelle selbst an.
func (SystemTools) OwnsTable(fs string) bool { return normFS(fs) == "ntfs" }

var rePhysDrive = regexp.MustCompile(`(?i)physicaldrive(\d+)$`)

func diskNumber(path string) (string, error) {
	m := rePhysDrive.FindStringSubmatch(path)
	if m == nil {
		return "", fmt.Errorf("unter Windows das Laufwerk als \\\\.\\PhysicalDriveN angeben")
	}
	return m[1], nil
}

func (t SystemTools) log(s string) {
	if t.Log != nil && strings.TrimSpace(s) != "" {
		t.Log(strings.TrimSpace(s))
	}
}

// ps führt ein PowerShell-Skript aus; es muss mit „OK <Wert>“ enden.
func ps(script string) (string, error) {
	out, err := ownGroup(exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command",
		"$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'\n"+script)).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("Windows meldet: %s", s)
	}
	lines := strings.Split(s, "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if !strings.HasPrefix(last, "OK") {
		return "", fmt.Errorf("Windows meldet: %s", s)
	}
	return strings.TrimSpace(strings.TrimPrefix(last, "OK")), nil
}

// winPart: die Partition an Offset off auf Laufwerk n (der Zwischenspeicher von Windows wird vorher erneuert).
func winPart(n string, off int64) string {
	return fmt.Sprintf(`Update-HostStorageCache
Update-Disk -Number %s
$p = Get-Partition -DiskNumber %s | Where-Object { $_.Offset -eq %d }
if (-not $p) { throw 'Windows sieht an dieser Stelle keine Partition' }
`, n, n, off)
}

// MinSize: kleinste Größe laut Windows (Get-PartitionSupportedSize).
func (t SystemTools) MinSize(fs string, r Region) (int64, error) {
	if normFS(fs) != "ntfs" {
		return 0, errNoTools(fs)
	}
	n, err := diskNumber(r.Path)
	if err != nil {
		return 0, err
	}
	resume := disk.SuspendWrite(r.Path)
	defer resume()
	v, err := ps(winPart(n, r.Off) + fmt.Sprintf(`$s = Get-PartitionSupportedSize -DiskNumber %s -PartitionNumber $p.PartitionNumber
Write-Output ('OK ' + $s.SizeMin)`, n))
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// resizeTo bringt Partition und NTFS mit Resize-Partition auf size Byte (wiederholbar: hat die Partition die
// Größe schon, wird nur das Dateisystem auf die ganze Partition ausgedehnt).
func (t SystemTools) resizeTo(r Region, size int64) error {
	n, err := diskNumber(r.Path)
	if err != nil {
		return err
	}
	resume := disk.SuspendWrite(r.Path)
	script := winPart(n, r.Off) + fmt.Sprintf(`$n = [UInt64]%d
if ($p.Size -ne $n) {
  $s = Get-PartitionSupportedSize -DiskNumber %s -PartitionNumber $p.PartitionNumber
  if ($n -gt $s.SizeMax -and ($n - $s.SizeMax) -lt 4MB) { $n = $s.SizeMax }
  if ($n -lt $s.SizeMin) { throw ('zu klein - mindestens ' + $s.SizeMin + ' Byte') }
  if ($n -gt $s.SizeMax) { throw ('zu groß - höchstens ' + $s.SizeMax + ' Byte') }
  Resize-Partition -DiskNumber %s -PartitionNumber $p.PartitionNumber -Size $n
} else {
  $v = $p | Get-Volume
  if ($v -and $v.Size -lt ($n - 16MB)) {
    $f = Join-Path $env:TEMP 'fpt-diskpart.txt'
    "select disk %s`+"`"+`nselect partition $($p.PartitionNumber)`+"`"+`nextend filesystem" | Out-File -Encoding ascii $f
    $o = diskpart /s $f
    Remove-Item $f
    if ($LASTEXITCODE -ne 0) { throw ('diskpart: ' + ($o -join ' ')) }
  }
}
$p = Get-Partition -DiskNumber %s -PartitionNumber $p.PartitionNumber
Write-Output ('OK ' + $p.Size)`, size, n, n, n, n)
	v, err := ps(script)
	if rerr := resume(); err == nil && rerr != nil {
		err = fmt.Errorf("Laufwerk nach dem Windows-Schritt wieder sperren: %v", rerr)
	}
	if err != nil {
		return err
	}
	got, _ := strconv.ParseInt(v, 10, 64)
	if d := got - size; d > 4<<20 || d < -(4<<20) {
		return fmt.Errorf("Windows hat die Partition auf %d statt %d Byte gebracht", got, size)
	}
	t.log(fmt.Sprintf("Windows: Partition und NTFS sind jetzt %d Byte groß.", got))
	return nil
}

// Shrink verkleinert NTFS samt Tabelleneintrag (Windows verschiebt dabei belegte Cluster selbst).
func (t SystemTools) Shrink(fs string, r Region, newSize int64) error {
	if normFS(fs) != "ntfs" {
		return errNoTools(fs)
	}
	return t.resizeTo(r, newSize)
}

// Grow vergrößert Tabelleneintrag und NTFS auf die Region r.
func (t SystemTools) Grow(fs string, r Region) error {
	if normFS(fs) != "ntfs" {
		return errNoTools(fs)
	}
	return t.resizeTo(r, r.Size)
}

// Check prüft NTFS mit Repair-Volume -Scan (nur lesend); FAT/exFAT prüft fpt selbst.
func (t SystemTools) Check(fs string, r Region) error {
	if normFS(fs) != "ntfs" {
		return errNoTools(fs)
	}
	n, err := diskNumber(r.Path)
	if err != nil {
		return err
	}
	resume := disk.SuspendWrite(r.Path)
	v, err := ps(winPart(n, r.Off) + `$v = $p | Get-Volume
if (-not $v) { throw 'Windows hat das Volume nicht eingebunden' }
$r = Repair-Volume -ObjectId $v.ObjectId -Scan
Write-Output ('OK ' + $r)`)
	if rerr := resume(); err == nil && rerr != nil {
		err = fmt.Errorf("Laufwerk nach der Prüfung wieder sperren: %v", rerr)
	}
	if err != nil {
		return err
	}
	if v != "NoErrorsFound" {
		return fmt.Errorf("Windows-Prüfung (Repair-Volume -Scan): %s – mit chkdsk /f reparieren", v)
	}
	return nil
}

func errNoTools(fs string) error {
	return fmt.Errorf("%w: %s unter Windows – dafür das fpt-Live-System verwenden", ErrNoTools, fs)
}
