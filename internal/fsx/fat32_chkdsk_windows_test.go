package fsx_test

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/vdisk"
)

// Windows liest den Namen „Büro“ auf FAT32 richtig, und chkdsk hat nichts auszusetzen.
func TestFAT32Chkdsk(t *testing.T) {
	if os.Getenv("FPT_CHKDSK") == "" {
		t.Skip("nur mit FPT_CHKDSK=1")
	}
	p := filepath.Join(t.TempDir(), "f.vhd")
	d, err := vdisk.CreateFixedVHD(p, 100<<20)
	if err != nil {
		t.Fatal(err)
	}
	mbr := make([]byte, 512)
	mbr[440], mbr[446+4] = 0x32, 0x0C
	binary.LittleEndian.PutUint32(mbr[446+8:], chkOff/512)
	binary.LittleEndian.PutUint32(mbr[446+12:], chkSize/512)
	mbr[510], mbr[511] = 0x55, 0xAA
	if _, err := d.WriteAt(mbr, 0); err != nil {
		t.Fatal(err)
	}
	if err := fsx.FormatFAT32(d, chkOff, chkSize, 512, "Büro", chkOff/512); err != nil {
		t.Fatal(err)
	}
	d.Close()
	cmd := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference = 'Stop'
$d = Mount-DiskImage -ImagePath $env:FPT_VHD -PassThru | Get-Disk
try {
  for ($i = 0; $i -lt 20 -and -not ($q = Get-Partition -DiskNumber $d.Number -PartitionNumber 1 -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 250 }
  if (-not [int]$q.DriveLetter) { $q | Add-PartitionAccessPath -AssignDriveLetter; $q = Get-Partition -DiskNumber $d.Number -PartitionNumber 1 }
  $l = "$($q.DriveLetter):"; $name = ([IO.DriveInfo]$l).VolumeLabel
  "Name: " + (($name.ToCharArray() | ForEach-Object { '{0:X}' -f [int]$_ }) -join ' ')
  cmd /c "chkdsk $l"; $e = $LASTEXITCODE
  if ($name -cne "B$([char]0xDC)RO") { $e = 99 }
} finally { Dismount-DiskImage -ImagePath $env:FPT_VHD | Out-Null }
exit $e`)
	cmd.Env = append(os.Environ(), "FPT_VHD="+p)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}
