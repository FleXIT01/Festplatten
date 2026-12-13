//go:build linux

package resize

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/loopdev"
)

// ProbeNeed schätzt, wie viel Platz die Schattenkopie voraussichtlich braucht: Verschieben schreibt die ganze
// Partition neu, Verkleinern höchstens den abgeschnittenen Teil (dort liegende Daten wandern nach vorn) samt
// Verwaltungsdaten, Vergrößern nur Verwaltungsdaten für den neuen Bereich (Bitmaps, Inode-Tabellen, ≤ 1/32).
func ProbeNeed(pl *Plan) int64 {
	ss := int64(pl.SectorSize)
	var n int64 = 64 << 20
	for _, s := range pl.Steps {
		from, to := int64(s.From.Sectors())*ss, int64(s.To.Sectors())*ss
		switch s.Kind {
		case StepMove:
			n += to
		case StepShrink:
			if from > to {
				n += from - to
			}
			n += 16 << 20
		case StepGrow:
			if to > from {
				n += (to - from) / 32
			}
			n += 16 << 20
		}
	}
	return n
}

// probeWorst ist die Obergrenze (alles, was der Plan überhaupt schreiben könnte) – so groß wird die
// Hilfsdatei angelegt; sie ist „dünn“ und belegt nur, was tatsächlich geschrieben wird.
func probeWorst(pl *Plan) int64 {
	ss := int64(pl.SectorSize)
	var n int64 = 64 << 20
	for _, s := range pl.Steps {
		switch s.Kind {
		case StepMove, StepShrink, StepGrow:
			n += int64(s.To.Sectors()) * ss
		}
	}
	return n
}

// ProbeAvailable prüft, ob ein Probelauf möglich ist; sonst der Grund.
func ProbeAvailable(pl *Plan, dir string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("braucht Administratorrechte")
	}
	if _, err := exec.LookPath("dmsetup"); err != nil {
		return fmt.Errorf("dmsetup fehlt")
	}
	exec.Command("modprobe", "dm_snapshot").Run()
	// den Kernel fragen: /dev/mapper/control kann es auch ohne Treiber geben
	out, err := exec.Command("dmsetup", "targets").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "snapshot") {
		return fmt.Errorf("device-mapper mit „snapshot“ fehlt im Kernel (Modul dm_snapshot)")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return err
	}
	free := int64(st.Bavail) * int64(st.Bsize)
	if need := ProbeNeed(pl); free < need {
		return fmt.Errorf("zu wenig Platz für die Schattenkopie in %s (%s frei, bis zu %s nötig) – mit --probe-dir einen Ordner auf einem anderen Laufwerk angeben", dir, humanBytes(free), humanBytes(need))
	}
	return nil
}

// Probe führt den ganzen Plan auf einer Schattenkopie des Laufwerks aus (device-mapper „snapshot“):
// Alle Schreibzugriffe landen in einer Hilfsdatei in dir, das Laufwerk selbst wird nicht verändert.
// Danach werden alle umgebauten Dateisysteme geprüft. Das Laufwerk darf dabei nicht offen sein.
func Probe(path string, size int64, pl *Plan, dir string, opt Options) (err error) {
	if err := ProbeAvailable(pl, dir); err != nil {
		return err
	}
	var cleanup []func()
	defer func() {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}()
	origin := path
	if st, e := os.Stat(path); e == nil && st.Mode().IsRegular() {
		dev, e := loopdev.Attach(path, 0, size, true)
		if e != nil {
			return e
		}
		cleanup = append(cleanup, func() { loopdev.Detach(dev) })
		origin = dev
	}
	cow, err := os.CreateTemp(dir, "fpt-probelauf-*.cow")
	if err != nil {
		return err
	}
	cowPath := cow.Name()
	cow.Close()
	cleanup = append(cleanup, func() { os.Remove(cowPath) })
	cowSize := probeWorst(pl)
	if cowSize > size {
		cowSize = size + 64<<20
	}
	// nur für Tests: Schattenkopie künstlich klein, um den Überlauf zu prüfen
	if v, e := strconv.ParseInt(os.Getenv("FPT_TEST_PROBE_COW"), 10, 64); e == nil && v > 0 {
		cowSize = v
	}
	if err := os.Truncate(cowPath, cowSize); err != nil {
		return err
	}
	cowDev, err := loopdev.Attach(cowPath, 0, cowSize, false)
	if err != nil {
		return err
	}
	cleanup = append(cleanup, func() { loopdev.Detach(cowDev) })
	name := fmt.Sprintf("fpt-probelauf-%d", os.Getpid())
	table := fmt.Sprintf("0 %d snapshot %s %s N 8", size/512, origin, cowDev)
	if out, err := exec.Command("dmsetup", "create", name, "--table", table).CombinedOutput(); err != nil {
		return fmt.Errorf("Schattenkopie anlegen: %v %s", err, strings.TrimSpace(string(out)))
	}
	cleanup = append(cleanup, func() {
		for i := 0; i < 10; i++ {
			if exec.Command("dmsetup", "remove", name).Run() == nil {
				return
			}
			time.Sleep(300 * time.Millisecond)
		}
	})
	exec.Command("udevadm", "settle").Run()
	mapped := "/dev/mapper/" + name
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(mapped); err == nil {
			break
		}
		if i == 5 {
			// ohne udev (Live-System) legt niemand den Geräteknoten an – dann selbst
			if made, err := mapperNode(name, mapped); err != nil {
				return err
			} else if made {
				cleanup = append(cleanup, func() { os.Remove(mapped) })
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	d, err := disk.Open(mapped, disk.OpenOptions{Write: true})
	if err != nil {
		return err
	}
	defer d.Close()
	popt := opt
	popt.Journal = filepath.Join(dir, name+".json")
	cleanup = append(cleanup, func() { os.Remove(popt.Journal); os.Remove(hashPath(popt.Journal)) })
	popt.StopAfter = 0
	cp := *pl
	cp.Steps = append([]Step(nil), pl.Steps...)
	cp.Device = mapped
	overflow := func() bool {
		out, err := exec.Command("dmsetup", "status", name).CombinedOutput()
		return err == nil && (strings.Contains(string(out), "Invalid") || strings.Contains(string(out), "Overflow"))
	}
	if err := Run(d, &cp, popt); err != nil {
		if overflow() {
			return fmt.Errorf("%w (%v)", ErrProbeSpace, err)
		}
		return err
	}
	// die Schattenkopie darf nicht übergelaufen sein
	if overflow() {
		return ErrProbeSpace
	}
	// alle Dateisysteme prüfen, auch die nicht im Plan geprüften
	ss := int64(pl.SectorSize)
	for _, g := range pl.After {
		fs := ""
		for _, b := range pl.Before {
			if b.Index == g.Index {
				fs = b.FS
			}
		}
		if !FSCheckable(fs) {
			continue
		}
		if err := opt.Tools.Check(fs, Region{mapped, int64(g.Start) * ss, int64(g.Sectors()) * ss}); err != nil {
			return fmt.Errorf("nach dem Probelauf: Partition %d (%s): %v", g.Index, fs, err)
		}
	}
	return nil
}

// mapperNode legt /dev/mapper/NAME an, wenn ihn kein udev erzeugt hat: zuerst über dmsetup mknodes, sonst
// selbst aus Major/Minor des device-mapper-Geräts. made sagt, ob fpt den Knoten selbst angelegt hat.
func mapperNode(name, path string) (made bool, err error) {
	exec.Command("dmsetup", "mknodes", name).Run()
	if _, err := os.Stat(path); err == nil {
		return false, nil
	}
	out, err := exec.Command("dmsetup", "info", "-c", "--noheadings", "-o", "major,minor", name).Output()
	if err != nil {
		return false, fmt.Errorf("Schattenkopie: Gerätenummer nicht lesbar: %v", err)
	}
	var maj, min uint32
	if _, err := fmt.Sscanf(strings.TrimSpace(strings.ReplaceAll(string(out), ":", " ")), "%d %d", &maj, &min); err != nil {
		return false, fmt.Errorf("Schattenkopie: Gerätenummer %q unverständlich", strings.TrimSpace(string(out)))
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := syscall.Mknod(path, syscall.S_IFBLK|0o600, devNum(maj, min)); err != nil {
		return false, fmt.Errorf("Schattenkopie: Geräteknoten anlegen: %v", err)
	}
	return true, nil
}

// devNum setzt die Linux-Gerätenummer zusammen (wie makedev in der C-Bibliothek).
func devNum(maj, min uint32) int {
	return int(min&0xff | maj<<8 | (min&^0xff)<<12)
}
