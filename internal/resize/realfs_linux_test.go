//go:build linux

package resize

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/flexit01/festplatten/internal/loopdev"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
)

func needRoot(t *testing.T, tools ...string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("braucht root (Loop-Geräte)")
	}
	if _, err := os.Stat("/dev/loop-control"); err != nil {
		t.Skip("keine Loop-Geräte")
	}
	testutil.Need(t, tools...)
}

func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

// onRegion hängt den Bereich einer Partition als Loop-Gerät an und ruft f damit auf.
func onRegion(t *testing.T, img string, startMiB, sizeMiB int64, f func(dev string)) {
	t.Helper()
	dev, err := loopdev.Attach(img, startMiB*mib, sizeMiB*mib, false)
	if err != nil {
		t.Fatal(err)
	}
	defer loopdev.Detach(dev)
	f(dev)
}

func partAt(t *testing.T, img string, idx int) (startMiB, sizeMiB int64) {
	t.Helper()
	d := openRW(t, img)
	defer d.Close()
	tb, err := part.Read(d)
	if err != nil {
		t.Fatal(err)
	}
	p := findPart(tb, idx)
	return int64(p.StartLBA) * 512 / mib, int64(p.Sectors()) * 512 / mib
}

func mountRW(t *testing.T, dev, fstype string, f func(mnt string)) {
	t.Helper()
	mnt := t.TempDir()
	if err := syscall.Mount(dev, mnt, fstype, 0, ""); err != nil {
		t.Fatalf("mount %s: %v", fstype, err)
	}
	defer syscall.Unmount(mnt, 0)
	f(mnt)
}

func randomFiles(t *testing.T, n int, size int) map[string][]byte {
	files := map[string][]byte{}
	for i := 0; i < n; i++ {
		b := make([]byte, size+i*4099)
		rand.Read(b)
		files[filepath.Join("ordner", strings.Repeat("x", i%7)+"datei"+string(rune('a'+i))+".bin")] = b
	}
	return files
}

func writeFiles(t *testing.T, mnt string, files map[string][]byte) {
	for name, b := range files {
		p := filepath.Join(mnt, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func checkFiles(t *testing.T, mnt string, files map[string][]byte) {
	t.Helper()
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(mnt, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("Datei %s nach dem Umbau falsch oder fehlt (%v)", name, err)
		}
	}
}

// TestRealExtNTFSSwap: ext4 verkleinern, NTFS nach links schieben und vergrößern, Swap nach rechts
// schieben – mit echtem resize2fs/ntfsresize/mkswap und einem Abbruch mitten im Verschieben.
func TestRealExtNTFSSwap(t *testing.T) {
	needRoot(t, "mkfs.ext4", "e2fsck", "resize2fs", "dumpe2fs", "mkfs.ntfs", "ntfsresize", "ntfscp", "ntfscat", "mkswap")
	img := mkImage(t, 400*mib, "label: gpt\nstart=1MiB, size=100MiB\nstart=101MiB, size=100MiB, type=EBD0A0A2-B9E5-4433-87C0-68B6B72699C7\nstart=201MiB, size=32MiB, type=0657FD6D-A4AB-43C4-84E5-0933C84B4F4F\n")
	extFiles := randomFiles(t, 12, 1<<20)
	onRegion(t, img, 1, 100, func(dev string) {
		sh(t, "mkfs.ext4", "-q", "-F", "-L", "daten", dev)
		mountRW(t, dev, "ext4", func(mnt string) { writeFiles(t, mnt, extFiles) })
	})
	ntfsData := make([]byte, 7<<20+123)
	rand.Read(ntfsData)
	src := filepath.Join(t.TempDir(), "gross.bin")
	os.WriteFile(src, ntfsData, 0o644)
	onRegion(t, img, 101, 100, func(dev string) {
		sh(t, "mkfs.ntfs", "-q", "-F", "-f", "-L", "Windows", "-p", "206848", dev)
		sh(t, "ntfscp", "-f", dev, src, "gross.bin")
	})
	onRegion(t, img, 201, 32, func(dev string) { sh(t, "mkswap", "-L", "tausch", "-U", "11111111-2222-3333-4444-555555555555", dev) })

	d := openRW(t, img)
	tb, err := part.Read(d)
	if err != nil {
		t.Fatal(err)
	}
	tools := SystemTools{Log: func(s string) { t.Log(s) }}
	minSize := func(p part.Partition) (int64, error) {
		return tools.MinSize(p.FS.Type, Region{img, int64(p.StartLBA) * 512, int64(p.Sectors()) * 512})
	}
	// zu klein verkleinern wird abgelehnt
	if _, err := NewPlan(img, d.Size(), tb, []Want{{Index: 1, Sectors: 4 * mib / 512}}, minSize); err == nil || !strings.Contains(err.Error(), "mindestens") {
		t.Fatalf("zu klein nicht abgelehnt: %v", err)
	}
	pl, err := NewPlan(img, d.Size(), tb, []Want{
		{Index: 1, Sectors: 60 * mib / 512},
		{Index: 2, Start: 61 * mib / 512, Sectors: 150 * mib / 512},
		{Index: 3, Start: 220 * mib / 512},
	}, minSize)
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, s := range pl.Steps {
		kinds = append(kinds, s.Kind+":"+string(rune('0'+s.Index)))
	}
	t.Log(strings.Join(kinds, " "))
	want := "verkleinern:1 verschieben:2 verschieben:3 vergroessern:2 pruefen:1 pruefen:2"
	if strings.Join(kinds, " ") != want {
		t.Fatalf("Reihenfolge %v, erwartet %s", kinds, want)
	}
	j := filepath.Join(t.TempDir(), "umbau.json")
	d = openRW(t, img)
	err = Run(d, pl, Options{Journal: j, Verify: true, Tools: tools, StopAfter: 2, Log: func(s string) { t.Log(s) }})
	d.Close()
	if err != ErrStopped {
		t.Fatalf("Abbruch erwartet, bekam %v", err)
	}
	d = openRW(t, img)
	if err := Resume(d, Options{Journal: j, Verify: true, Tools: tools, Log: func(s string) { t.Log(s) }}); err != nil {
		t.Fatal(err)
	}
	d.Close()

	s, n := partAt(t, img, 1)
	if s != 1 || n != 60 {
		t.Fatalf("p1 bei %d MiB, %d MiB", s, n)
	}
	onRegion(t, img, s, n, func(dev string) {
		sh(t, "e2fsck", "-f", "-n", dev)
		mountRW(t, dev, "ext4", func(mnt string) { checkFiles(t, mnt, extFiles) })
	})
	s, n = partAt(t, img, 2)
	if s != 61 || n != 150 {
		t.Fatalf("p2 bei %d MiB, %d MiB", s, n)
	}
	onRegion(t, img, s, n, func(dev string) {
		out := sh(t, "ntfsresize", "--info", "--force", "--no-progress-bar", dev)
		if !strings.Contains(out, "Current volume size: 157286") { // 150 MiB minus Sicherungssektor
			t.Logf("ntfsresize --info:\n%s", out)
		}
		got, err := exec.Command("ntfscat", "-f", dev, "gross.bin").Output()
		if err != nil || !bytes.Equal(got, ntfsData) {
			t.Fatalf("NTFS-Datei nach dem Umbau falsch: %v", err)
		}
		// hidden sectors müssen auf den neuen Anfang zeigen
		b := make([]byte, 512)
		f, _ := os.Open(dev)
		f.ReadAt(b, 0)
		f.Close()
		if hs := uint32(b[0x1C]) | uint32(b[0x1D])<<8 | uint32(b[0x1E])<<16 | uint32(b[0x1F])<<24; hs != 61*mib/512 {
			t.Fatalf("NTFS hidden sectors %d statt %d", hs, 61*mib/512)
		}
	})
	s, n = partAt(t, img, 3)
	if s != 220 || n != 32 {
		t.Fatalf("p3 bei %d MiB, %d MiB", s, n)
	}
	onRegion(t, img, s, n, func(dev string) {
		out := sh(t, "blkid", "-p", dev)
		if !strings.Contains(out, "11111111-2222-3333-4444-555555555555") || !strings.Contains(out, `LABEL="tausch"`) {
			t.Fatalf("Swap verloren: %s", out)
		}
	})
	if st, err := ReadJournal(j); err != nil || !st.Finished {
		t.Fatalf("Journal: %+v %v", st, err)
	}
}

// TestRealBtrfsXFS: btrfs verkleinern und verschieben, XFS vergrößern.
func TestRealBtrfsXFS(t *testing.T) {
	needRoot(t, "mkfs.btrfs", "btrfs", "mkfs.xfs", "xfs_growfs", "xfs_repair")
	img := mkImage(t, 2048*mib, "label: gpt\nstart=1MiB, size=600MiB\nstart=700MiB, size=320MiB\n")
	bf := randomFiles(t, 6, 2<<20)
	xf := randomFiles(t, 6, 1<<20)
	onRegion(t, img, 1, 600, func(dev string) {
		sh(t, "mkfs.btrfs", "-q", "-f", "-L", "bt", dev)
		mountRW(t, dev, "btrfs", func(mnt string) { writeFiles(t, mnt, bf) })
	})
	onRegion(t, img, 700, 320, func(dev string) {
		sh(t, "mkfs.xfs", "-q", "-f", "-L", "xf", dev)
		mountRW(t, dev, "xfs", func(mnt string) { writeFiles(t, mnt, xf) })
	})
	d := openRW(t, img)
	tb, _ := part.Read(d)
	tools := SystemTools{Log: func(s string) { t.Log(s) }}
	minSize := func(p part.Partition) (int64, error) {
		return tools.MinSize(p.FS.Type, Region{img, int64(p.StartLBA) * 512, int64(p.Sectors()) * 512})
	}
	if _, err := NewPlan(img, d.Size(), tb, []Want{{Index: 2, Sectors: 310 * mib / 512}}, minSize); err == nil || !strings.Contains(err.Error(), "nicht verkleinern") {
		t.Fatalf("XFS verkleinern nicht abgelehnt: %v", err)
	}
	pl, err := NewPlan(img, d.Size(), tb, []Want{
		{Index: 1, Start: 50 * mib / 512, Sectors: 400 * mib / 512},
		{Index: 2, Sectors: 900 * mib / 512},
	}, minSize)
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	d = openRW(t, img)
	if err := Run(d, pl, Options{Verify: true, Tools: tools, Log: func(s string) { t.Log(s) }}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	s, n := partAt(t, img, 1)
	if s != 50 || n != 400 {
		t.Fatalf("p1 bei %d/%d", s, n)
	}
	onRegion(t, img, s, n, func(dev string) {
		sh(t, "btrfs", "check", "--readonly", dev)
		mountRW(t, dev, "btrfs", func(mnt string) { checkFiles(t, mnt, bf) })
	})
	s, n = partAt(t, img, 2)
	if s != 700 || n != 900 {
		t.Fatalf("p2 bei %d/%d", s, n)
	}
	onRegion(t, img, s, n, func(dev string) {
		sh(t, "xfs_repair", "-n", dev)
		mountRW(t, dev, "xfs", func(mnt string) {
			checkFiles(t, mnt, xf)
			var st syscall.Statfs_t
			syscall.Statfs(mnt, &st)
			if int64(st.Blocks)*int64(st.Bsize) < 800*mib {
				t.Fatalf("XFS nicht vergrößert: %d Byte", int64(st.Blocks)*int64(st.Bsize))
			}
		})
	})
}

func TestLastLineNTFS(t *testing.T) {
	out := "ntfsresize v2022.10.3\\nSuccessfully resized NTFS on device '/dev/loop0'.\\nYou can go on to shrink the device for example with Linux fdisk.\\ncan recover the partition table by TestDisk or Parted's rescue mode.\\n"
	if got := lastLine(strings.ReplaceAll(out, `\n`, "\n")); got != "Successfully resized NTFS on device '/dev/loop0'." {
		t.Fatal(got)
	}
	if got := lastLine("a\nb\n"); got != "b" {
		t.Fatal(got)
	}
}

func TestDevNum(t *testing.T) {
	// Vergleichswerte aus os.makedev (glibc)
	for _, c := range []struct {
		maj, min uint32
		want     int
	}{{253, 0, 64768}, {8, 1, 2049}, {259, 300, 1114924}} {
		if got := devNum(c.maj, c.min); got != c.want {
			t.Errorf("devNum(%d,%d) = %d, erwartet %d", c.maj, c.min, got, c.want)
		}
	}
}

// TestRealExFATFuse: exFAT von mkfs.exfat, Dateien über das echte exFAT-Programm (FUSE) geschrieben – Daten
// hinten, Lücken, eine fragmentierte Datei –, dann verkleinern und stark vergrößern; fsck.exfat und der
// unabhängige Leser müssen nach jedem Schritt alles finden.
func TestRealExFATFuse(t *testing.T) {
	needRoot(t, "mkfs.exfat", "fsck.exfat", "mount.exfat-fuse", "losetup")
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("kein FUSE")
	}
	img := filepath.Join(t.TempDir(), "ex.img")
	sh(t, "truncate", "-s", "100M", img)
	sh(t, "mkfs.exfat", img)
	mnt := t.TempDir()
	withMounted := func(f func()) {
		dev := strings.TrimSpace(sh(t, "losetup", "-f", "--show", img))
		defer exec.Command("losetup", "-d", dev).Run()
		sh(t, "mount.exfat-fuse", dev, mnt)
		defer exec.Command("umount", mnt).Run()
		f()
	}
	withMounted(func() {
		os.WriteFile(filepath.Join(mnt, "fill"), make([]byte, 55<<20), 0o644)
		for i := 0; i < 40; i++ {
			d := filepath.Join(mnt, "Ordner äöü "+string(rune('A'+i%5)))
			os.MkdirAll(d, 0o755)
			b := make([]byte, (i*37)%500<<10)
			rand.Read(b)
			os.WriteFile(filepath.Join(d, "Datei "+string(rune('a'+i%26))+string(rune('0'+i/26))+".bin"), b, 0o644)
		}
		os.Remove(filepath.Join(mnt, "fill"))
		fr, _ := os.OpenFile(filepath.Join(mnt, "fragmentiert.bin"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		for i := 0; i < 30; i++ {
			b := make([]byte, 150000)
			rand.Read(b)
			fr.Write(b)
			fr.Sync()
		}
		fr.Close()
	})
	f, err := os.OpenFile(img, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := fatFiles(t, f, 0)
	if len(want) < 40 {
		t.Fatalf("nur %d Dateien gelesen", len(want))
	}
	for _, mib := range []int64{30, 3000, 40} {
		if st, _ := f.Stat(); st.Size() < mib<<20 {
			f.Truncate(mib << 20)
		}
		if err := FATResize(f, 0, mib<<20, nil); err != nil {
			t.Fatalf("%d MiB: %v", mib, err)
		}
		f.Truncate(mib << 20)
		if out, err := exec.Command("fsck.exfat", "-n", img).CombinedOutput(); err != nil {
			t.Fatalf("fsck.exfat nach %d MiB: %v\n%s", mib, err, out)
		}
		sameFiles(t, want, fatFiles(t, f, 0))
	}
	// und das echte exFAT-Programm liest danach alles
	withMounted(func() {
		n := 0
		filepath.Walk(mnt, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				n++
			}
			return nil
		})
		if n != len(want) {
			t.Fatalf("FUSE sieht %d Dateien statt %d", n, len(want))
		}
	})
}

// TestRealFAT32Tools: FAT32 von mkfs.vfat, mit mtools gefüllt (Daten hinten), verkleinern und vergrößern;
// fsck.fat muss jedes Mal sauber sein.
func TestRealFAT32Tools(t *testing.T) {
	testutil.Need(t, "mkfs.vfat", "fsck.fat", "mcopy", "mdel")
	os.Setenv("MTOOLS_SKIP_CHECK", "1")
	dir := t.TempDir()
	img := filepath.Join(dir, "f.img")
	sh(t, "truncate", "-s", "100M", img)
	sh(t, "mkfs.vfat", "-F", "32", "-s", "1", img)
	fill := filepath.Join(dir, "fill")
	os.WriteFile(fill, make([]byte, 60<<20), 0o644)
	sh(t, "mcopy", "-i", img, fill, "::/fill")
	for i := 0; i < 25; i++ {
		p := filepath.Join(dir, "datei_mit_langem_namen_"+string(rune('a'+i))+".bin")
		b := make([]byte, i*40000)
		rand.Read(b)
		os.WriteFile(p, b, 0o644)
		sh(t, "mcopy", "-i", img, p, "::/")
	}
	sh(t, "mdel", "-i", img, "::/fill")
	f, err := os.OpenFile(img, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := fatFiles(t, f, 0)
	for _, mib := range []int64{36, 400, 70} {
		if st, _ := f.Stat(); st.Size() < mib<<20 {
			f.Truncate(mib << 20)
		}
		if err := FATResize(f, 0, mib<<20, nil); err != nil {
			t.Fatalf("%d MiB: %v", mib, err)
		}
		f.Truncate(mib << 20)
		if out, err := exec.Command("fsck.fat", "-n", img).CombinedOutput(); err != nil {
			t.Fatalf("fsck.fat nach %d MiB: %v\n%s", mib, err, out)
		}
		sameFiles(t, want, fatFiles(t, f, 0))
	}
}

func TestFatFsckBenign(t *testing.T) {
	label := "fsck.fat 4.2 (2021-01-31)\nThere is no label in boot sector, but there is volume label 'FATDAT' stored in root directory\n  Auto-copying volume label from root directory to boot sector.\nLeaving filesystem unchanged.\n/dev/loop0: 156 files, 8670/152576 clusters\n"
	if !fatFsckBenign(label) {
		t.Fatal("Windows-Datenträgername muss als harmlos gelten")
	}
	if !fatFsckBenign("fsck.fat 4.2 (2021-01-31)\nVolume label 'B_RO' stored in root directory is not valid.\n  Auto-removing label.\n\nLeaving filesystem unchanged.\n/dev/loop0: 3 files, 5/100 clusters\n") {
		t.Fatal("Umlaut im Namen muss als harmlos gelten")
	}
	bad := "fsck.fat 4.2 (2021-01-31)\n/A.TXT\n  File size is 4096 bytes, cluster chain length is 0 bytes.\n  Truncating file to 0 bytes.\nLeaving filesystem unchanged.\n/dev/loop0: 3 files, 5/100 clusters\n"
	if fatFsckBenign(bad) {
		t.Fatal("echter Fehler darf nicht als harmlos gelten")
	}
	if fatFsckBenign("") {
		t.Fatal("leere Ausgabe ist kein Befund")
	}
}
