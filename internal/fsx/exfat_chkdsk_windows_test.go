package fsx_test

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/vdisk"
)

const (
	chkOff  = 1 << 20
	chkSize = 98 << 20
)

// exfatSum rechnet die Prüfsumme des Bootbereichs neu und schreibt beide Fassungen.
func exfatSum(d *vhdFile, change func(b []byte)) {
	b := make([]byte, 12*512)
	d.read(chkOff, b)
	change(b)
	var sum uint32
	for i, c := range b[:11*512] {
		if i != 106 && i != 107 && i != 112 {
			sum = (sum<<31 | sum>>1) + uint32(c)
		}
	}
	for i := 11 * 512; i < 12*512; i += 4 {
		binary.LittleEndian.PutUint32(b[i:], sum)
	}
	d.write(chkOff, b)
	d.write(chkOff+12*512, b)
}

type vhdFile struct {
	t    *testing.T
	path string
}

func (v *vhdFile) read(off int64, b []byte) {
	f, err := os.Open(v.path)
	if err == nil {
		_, err = f.ReadAt(b, off)
		f.Close()
	}
	if err != nil {
		v.t.Fatal(err)
	}
}

func (v *vhdFile) write(off int64, b []byte) {
	f, err := os.OpenFile(v.path, os.O_RDWR, 0)
	if err == nil {
		_, err = f.WriteAt(b, off)
		f.Close()
	}
	if err != nil {
		v.t.Fatal(err)
	}
}

func diskpart(t *testing.T, lines ...string) string {
	p := filepath.Join(t.TempDir(), "dp.txt")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\r\n")+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("diskpart", "/s", p).CombinedOutput()
	if err != nil {
		t.Logf("diskpart: %v\n%s", err, out)
	}
	return string(out)
}

// Windows selbst (chkdsk) nimmt an, was FormatExFAT anlegt. Legt virtuelle Laufwerke an und braucht
// Administratorrechte, deshalb nur mit FPT_CHKDSK=1 (Ablauf „Verschlüsselung prüfen“).
func TestExFATChkdsk(t *testing.T) {
	if os.Getenv("FPT_CHKDSK") == "" {
		t.Skip("nur mit FPT_CHKDSK=1")
	}
	dir := t.TempDir()
	// Jedes Laufwerk bekommt seinen eigenen Buchstaben, und die Seriennummer muss die des Abbilds sein: Bleibt
	// eines hängen, prüft chkdsk sonst unbemerkt immer dasselbe.
	check := func(t *testing.T, path string) {
		var sn [4]byte
		(&vhdFile{t, path}).read(chkOff+100, sn[:])
		want := fmt.Sprintf("%02X%02X-%02X%02X", sn[3], sn[2], sn[1], sn[0])
		cmd := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference = 'Stop'
$d = Mount-DiskImage -ImagePath $env:FPT_VHD -PassThru | Get-Disk
try {
  for ($i = 0; $i -lt 20 -and -not ($q = Get-Partition -DiskNumber $d.Number -PartitionNumber 1 -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 250 }
  if (-not [int]$q.DriveLetter) { $q | Add-PartitionAccessPath -AssignDriveLetter; $q = Get-Partition -DiskNumber $d.Number -PartitionNumber 1 }
  $l = "$($q.DriveLetter):"; cmd /c "vol $l"; cmd /c "chkdsk $l"; $e = $LASTEXITCODE
} finally { Dismount-DiskImage -ImagePath $env:FPT_VHD | Out-Null }
exit $e`)
		cmd.Env = append(os.Environ(), "FPT_VHD="+path)
		out, err := cmd.CombinedOutput()
		if !strings.Contains(string(out), want) {
			t.Fatalf("falsches Laufwerk geprüft (erwartet %s): %v\n%s", want, err, out)
		}
		if err != nil {
			t.Errorf("chkdsk: %v\n%s", err, out)
		}
	}
	dump := func(t *testing.T, path string) {
		v := &vhdFile{t, path}
		b := make([]byte, 24*512)
		v.read(chkOff, b)
		le := binary.LittleEndian
		root := int64(le.Uint32(b[88:]))*512 + int64(le.Uint32(b[96:])-2)*512<<b[109]
		r := make([]byte, 128)
		v.read(chkOff+root, r)
		t.Logf("Boot\n%sRoot\n%s", hex.Dump(b[:512]), hex.Dump(r))
	}
	t.Run("Windows", func(t *testing.T) {
		p := filepath.Join(dir, "win.vhd")
		diskpart(t, `create vdisk file="`+p+`" maximum=100 type=fixed`, `select vdisk file="`+p+`"`, "attach vdisk", "create partition primary offset=1024 size=98",
			"format quick fs=exfat", "detach vdisk")
		dump(t, p)
		check(t, p)
	})
	f4 := func(b []byte) {
		for i := 120; i < 510; i++ {
			b[i] = 0xF4
		}
	}
	for i, c := range []struct {
		name   string
		change func(b []byte)
	}{
		{"Windows mit Startcode von fpt", f4},
		{"Windows ohne Partitionsanfang", func(b []byte) { binary.LittleEndian.PutUint64(b[64:], 0) }},
		{"Windows mit neuer Prüfsumme", func(b []byte) {}},
	} {
		i, c := i, c
		t.Run(c.name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(dir, "win.vhd"))
			if err != nil {
				t.Fatal(err)
			}
			b[440] ^= byte(i + 1)
			p := filepath.Join(dir, fmt.Sprintf("w%d.vhd", i))
			if err := os.WriteFile(p, b, 0o600); err != nil {
				t.Fatal(err)
			}
			exfatSum(&vhdFile{t, p}, c.change)
			check(t, p)
		})
	}
	for i, c := range []struct {
		name          string
		label         string
		reserve, tail int64
		change        func(b []byte)
	}{
		{name: "ohne Namen"},
		{name: "mit Namen", label: "TEST"},
		{name: "vorne frei", label: "TEST", reserve: 3 << 20},
		{name: "hinten frei", label: "TEST", tail: 2 << 20},
		{name: "wie bei BitLocker", label: "TEST", reserve: 3 << 20, tail: 2 << 20},
		{name: "ohne Startcode", change: func(b []byte) {
			for i := 120; i < 510; i++ {
				b[i] = 0
			}
		}},
		{name: "Startcode wie Windows", change: func(b []byte) { copy(b[120:], "\x33\xC9\x8E\xD1\xBC\xF0\x7B\x8E\xD9") }},
		{name: "Partitionsanfang", label: "TEST", change: func(b []byte) { binary.LittleEndian.PutUint64(b[64:], chkOff/512) }},
	} {
		i, c := i, c
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(dir, fmt.Sprintf("v%d.vhd", i))
			d, err := vdisk.CreateFixedVHD(p, 100<<20)
			if err != nil {
				t.Fatal(err)
			}
			mbr := make([]byte, 512)
			mbr[440] = byte(i + 1)
			mbr[446+4] = 7
			binary.LittleEndian.PutUint32(mbr[446+8:], chkOff/512)
			binary.LittleEndian.PutUint32(mbr[446+12:], chkSize/512)
			mbr[510], mbr[511] = 0x55, 0xAA
			if _, err := d.WriteAt(mbr, 0); err != nil {
				t.Fatal(err)
			}
			if err := fsx.FormatExFATReserve(d, chkOff, chkSize-c.tail, 512, c.label, 0, c.reserve); err != nil {
				t.Fatal(err)
			}
			d.Close()
			if c.change != nil {
				exfatSum(&vhdFile{t, p}, c.change)
			}
			dump(t, p)
			check(t, p)
		})
	}
}
