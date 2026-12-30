package sysrepair

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/bcd"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// WinSystem ist ein Startbereich mit den Windows, die dazugehören.
type WinSystem struct {
	WinBoot
	Disk  string
	Vols  []*Volume // die Windows-Partitionen
	Boot  *Volume   // nil: hat kein lesbares Dateisystem
	index int       // Partition des Startbereichs, 0: es gibt keinen
	table *part.Table
	dir   string
	point []string
}

func readTable(dev string) (*part.Table, error) {
	d, err := disk.Open(dev, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return part.Read(d)
}

func mountNTFS(v *Volume, dir string, write bool) error {
	var flags uintptr
	if !write {
		flags = syscall.MS_RDONLY
	}
	err := syscall.Mount(v.Dev, dir, "ntfs3", flags, "")
	if errors.Is(err, syscall.ENODEV) {
		return errors.New("der Treiber für NTFS (ntfs3) fehlt – am besten den fpt-Live-Stick verwenden")
	}
	if err != nil && write {
		return fmt.Errorf("%s lässt sich nicht beschreiben (Windows im Ruhezustand oder Dateisystem fehlerhaft): %w", v.Dev, err)
	}
	if err != nil {
		return fmt.Errorf("%s einhängen: %w", v.Dev, err)
	}
	return syscall.Mount("", dir, "", syscall.MS_PRIVATE, "")
}

// FindWindows sucht alle Windows und den Startbereich dazu. Es wird nur gelesen. notes nennt, was sich nicht untersuchen ließ.
func FindWindows(vs Volumes, tmp string) (out []*WinSystem, notes []string, err error) {
	dir, err := os.MkdirTemp(tmp, "fpt-suche")
	if err != nil {
		return nil, nil, err
	}
	defer os.Remove(dir)
	tables := map[string]*part.Table{}
	for _, v := range vs {
		if v.Type == "BitLocker" {
			notes = append(notes, fmt.Sprintf("%s ist mit BitLocker verschlüsselt. Ein Windows darin kann fpt nicht reparieren", v.Dev))
		}
		if v.Type != "NTFS" {
			continue
		}
		if err := mountNTFS(v, dir, false); err != nil {
			notes = append(notes, err.Error())
			continue
		}
		_, e1 := fold(dir, "/Windows/System32")
		_, e2 := fold(dir, "/Windows/Boot")
		if err := syscall.Unmount(dir, 0); err != nil {
			return nil, nil, fmt.Errorf("%s aushängen: %w", v.Dev, err)
		}
		if e1 != nil || e2 != nil {
			continue
		}
		t := tables[v.Disk]
		if t == nil {
			if t, err = readTable(v.Disk); err != nil {
				return nil, nil, err
			}
			tables[v.Disk] = t
		}
		var w *WinSystem
		for _, o := range out {
			if o.Disk == v.Disk {
				w = o
			}
		}
		if w == nil {
			w = &WinSystem{Disk: v.Disk, table: t}
			w.chooseBoot(vs, v)
			out = append(out, w)
		}
		w.Vols = append(w.Vols, v)
	}
	return out, notes, nil
}

func isESPPart(p *part.Partition) bool {
	return p.Type == 0xEF || strings.EqualFold(p.TypeID, "C12A7328-F81F-11D2-BA4B-00A0C93EC93B")
}

// chooseBoot legt fest, wovon der Rechner startet: EFI-Partition, sonst bei MBR die aktive Partition.
func (w *WinSystem) chooseBoot(vs Volumes, win *Volume) {
	w.UEFI = w.table.Kind == "gpt"
	for i := range w.table.Partitions {
		p := &w.table.Partitions[i]
		if isESPPart(p) && (w.index == 0 || w.Boot == nil) {
			w.UEFI, w.index, w.Boot = true, p.Index, vs.at(w.Disk, p.Index)
		}
	}
	if w.UEFI {
		return
	}
	for i := range w.table.Partitions {
		if p := &w.table.Partitions[i]; p.Bootable && !p.Logical {
			w.index = p.Index
		}
	}
	if w.index == 0 { // keine aktive: meist die kleine vor Windows, sonst Windows selbst
		w.index = win.Part
		for i := range w.table.Partitions {
			p := &w.table.Partitions[i]
			v := vs.at(w.Disk, p.Index)
			if v != nil && v.Type == "NTFS" && !p.Logical && p.Index < win.Part && int64(p.Sectors())*int64(w.table.SectorSize) < 2<<30 {
				w.index = p.Index
				break
			}
		}
	}
	w.Boot = vs.at(w.Disk, w.index)
}

func (vs Volumes) at(dev string, n int) *Volume {
	for _, v := range vs {
		if v.Disk == dev && v.Part == n && v.mapper == "" {
			return v
		}
	}
	return nil
}

func (w *WinSystem) partition(n int) *part.Partition {
	for i := range w.table.Partitions {
		if w.table.Partitions[i].Index == n {
			return &w.table.Partitions[i]
		}
	}
	return nil
}

func (w *WinSystem) where(n int) bcd.Partition {
	p := w.partition(n)
	if p == nil {
		return bcd.Partition{}
	}
	if w.table.Kind == "gpt" {
		return bcd.Partition{Disk: bcd.GUID(w.table.DiskGUID), Part: bcd.GUID(p.GUID)}
	}
	return bcd.Partition{MBR: true, Signature: w.table.MBRSig, Offset: p.StartLBA * uint64(w.table.SectorSize)}
}

// Open hängt Windows und Startbereich ein. Windows selbst bleibt schreibgeschützt, außer es ist zugleich der Startbereich.
func (w *WinSystem) Open(tmp string, write bool) (err error) {
	if w.dir, err = os.MkdirTemp(tmp, "fpt-windows"); err != nil {
		return err
	}
	w.Systems, w.Dir = nil, ""
	mount := func(v *Volume, write bool) (string, error) {
		d := filepath.Join(w.dir, fmt.Sprint(len(w.point)))
		if err := os.Mkdir(d, 0o700); err != nil {
			return "", err
		}
		f := func() error { return mountFS(v, d, "", write) }
		if v.Type == "NTFS" {
			f = func() error { return mountNTFS(v, d, write) }
		}
		if err := f(); err != nil {
			_ = os.Remove(d)
			return "", err
		}
		w.point = append(w.point, d)
		return d, nil
	}
	for _, v := range w.Vols {
		d, err := mount(v, write && v == w.Boot)
		if err != nil {
			_ = w.Close()
			return err
		}
		if v == w.Boot {
			w.Dir = d
		}
		w.Systems = append(w.Systems, ReadWinRoot(d, w.where(v.Part)))
	}
	if w.Boot != nil && w.Dir == "" {
		if w.Dir, err = mount(w.Boot, write); err != nil {
			_ = w.Close()
			return err
		}
	}
	w.Where = w.where(w.index)
	return nil
}

// Close hängt alles wieder aus.
func (w *WinSystem) Close() error {
	var first error
	for i := len(w.point) - 1; i >= 0; i-- {
		err := syscall.Unmount(w.point[i], 0)
		if err == nil {
			err = os.Remove(w.point[i])
		}
		if err != nil && first == nil {
			first = fmt.Errorf("%s aushängen: %w", w.point[i], err)
		}
	}
	w.point = nil
	if first == nil {
		first = os.Remove(w.dir)
	}
	return first
}

// Examine untersucht ein geöffnetes Windows. stuck nennt Schäden, die fpt nicht beheben kann.
func (w *WinSystem) Examine() (faults, stuck []string, err error) {
	for _, s := range w.Systems {
		stuck = append(stuck, s.KernelFaults(w.UEFI)...)
	}
	switch {
	case w.index == 0:
		return nil, append(stuck, ui.T("es gibt keine EFI-Partition, von der Windows starten könnte – mit „fpt part add GERÄT --size 300M --type efi --format fat32“ anlegen, dann noch einmal reparieren")), nil
	case w.Boot == nil:
		faults = append(faults, fmt.Sprintf("Partition %d zum Starten hat kein lesbares Dateisystem mehr", w.index))
		if !w.UEFI {
			return nil, append(stuck, faults...), nil
		}
		return faults, stuck, nil
	}
	if faults, err = w.Faults(); err != nil {
		return nil, nil, err
	}
	if w.UEFI {
		return faults, stuck, nil
	}
	s, err := readSector(w.Disk, 0)
	if err != nil {
		return nil, nil, err
	}
	if why := mbrFault(s, w.index); why != "" {
		faults = append(faults, why)
	}
	b, err := readBytes(w.Disk, w.start(w.index), ntfsBoot)
	if err != nil {
		return nil, nil, err
	}
	if !startsWindows(b) {
		why := fmt.Sprintf("der Startcode von Partition %d fehlt", w.index)
		if c, err := w.bootCode(); err != nil {
			return nil, nil, err
		} else if c != nil {
			faults = append(faults, why)
		} else {
			stuck = append(stuck, why+". Den kann hier nur Windows selbst schreiben: vom Windows-Stick starten und „bootsect /nt60 SYS“ ausführen")
		}
	}
	return faults, stuck, nil
}

const ntfsBoot = 8192 // so viel hält NTFS am Anfang für den Startcode frei

func (w *WinSystem) start(n int) int64 {
	return int64(w.partition(n).StartLBA) * int64(w.table.SectorSize)
}

func startsWindows(b []byte) bool {
	return bytes.Contains(b, []byte("BOOTMGR")) || bytes.Contains(b, []byte("B\x00O\x00O\x00T\x00M\x00G\x00R\x00"))
}

// bootCode holt den Startcode von einer anderen NTFS-Partition, die Windows angelegt hat. nil: keiner da.
func (w *WinSystem) bootCode() ([]byte, error) {
	if w.Boot.Type != "NTFS" {
		return nil, nil
	}
	own, err := readBytes(w.Disk, w.start(w.index), ntfsBoot)
	if err != nil {
		return nil, err
	}
	for _, v := range w.Vols {
		b, err := readBytes(w.Disk, w.start(v.Part), ntfsBoot)
		if err != nil {
			return nil, err
		}
		if startsWindows(b) && bytes.Equal(b[11:14], own[11:14]) { // gleiche Sektor- und Blockgröße
			copy(b[3:0x54], own[3:0x54]) // Maße und Kennung der eigenen Partition
			return b, nil
		}
	}
	return nil, nil
}

func readSector(dev string, off int64) ([]byte, error) { return readBytes(dev, off, 512) }

func readBytes(dev string, off int64, n int) ([]byte, error) {
	d, err := disk.Open(dev, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	defer d.Close()
	b := make([]byte, n)
	_, err = disk.NewAlignedReader(d).ReadAt(b, off)
	return b, err
}

// mbrFault prüft den ersten Sektor. GRUB und andere Startprogramme bleiben, wie sie sind.
func mbrFault(s []byte, active int) string {
	known := false
	for _, m := range []string{"GRUB", "LILO", "SYSLINUX", "isolinux", "perating system", "artition"} {
		known = known || bytes.Contains(s[:440], []byte(m))
	}
	if !known && !bytes.Equal(s[:440], mbrCode) {
		return ui.T("der Startcode am Anfang des Laufwerks fehlt oder ist zerstört")
	}
	if active >= 1 && active <= 4 && s[446+16*(active-1)] != 0x80 {
		return ui.T("keine Partition ist als aktiv markiert")
	}
	return ""
}

// fixMBR setzt Startcode und aktive Partition. Tabelle und Kennung des Laufwerks bleiben.
func fixMBR(s []byte, active int) []byte {
	out := append([]byte(nil), s...)
	for i := 0; i < 4; i++ {
		out[446+16*i] = 0
	}
	if active >= 1 && active <= 4 {
		out[446+16*(active-1)] = 0x80
	}
	if mbrFault(out, active) != "" {
		copy(out, mbrCode)
	}
	return out
}

// Repair richtet den Startbereich her. Danach untersucht der Aufrufer noch einmal.
func (w *WinSystem) Repair(now time.Time, log func(string, ...any)) (err error) {
	x, err := Begin(w.Dir, now)
	if err != nil {
		return err
	}
	defer func() {
		if e := x.Close(); err == nil {
			err = e
		}
	}()
	if err := w.WinBoot.Repair(x, now, log); err != nil || w.UEFI {
		return err
	}
	own, err := readBytes(w.Disk, w.start(w.index), ntfsBoot)
	if err != nil {
		return err
	}
	if !startsWindows(own) {
		code, err := w.bootCode()
		if err != nil {
			return err
		}
		if code != nil {
			if err := x.guardArea(w.Disk, Area{w.start(w.index), ntfsBoot}); err != nil {
				return err
			}
			log("Ich schreibe den Startcode von Partition %d neu.", w.index)
			if err := writeAll(w.Disk, w.start(w.index), code); err != nil {
				return err
			}
		}
	}
	s, err := readSector(w.Disk, 0)
	if err != nil || mbrFault(s, w.index) == "" {
		return err
	}
	if err := x.guardArea(w.Disk, Area{0, 512}); err != nil {
		return err
	}
	log("Ich schreibe den Startcode am Anfang des Laufwerks neu.")
	return writeAll(w.Disk, 0, fixMBR(s, w.index))
}

func writeAll(dev string, off int64, b []byte) error {
	f, err := os.OpenFile(dev, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(b, off)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// NeedsFormat: Die EFI-Partition ist da, aber ihr Dateisystem ist zerstört. Auf ihr liegen nur Startdateien.
func (w *WinSystem) NeedsFormat() bool { return w.UEFI && w.index != 0 && w.Boot == nil }

// Format legt das Dateisystem der EFI-Partition neu an und nimmt sie in vs auf.
func (w *WinSystem) Format(vs *Volumes) error {
	p := w.partition(w.index)
	st, err := os.Stat(w.Disk)
	if err != nil {
		return err
	}
	ss := int64(w.table.SectorSize)
	dev, off := PartNode(w.Disk, w.index), int64(0)
	if st.Mode().IsRegular() {
		dev, off = w.Disk, int64(p.StartLBA)*ss
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = fsx.FormatFAT32(f, off, int64(p.Sectors())*ss, int(ss), "EFI", uint32(p.StartLBA)) // #nosec G115 -- nur ein Hinweisfeld im Dateisystem
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	again, err := scanOne(w.Disk, false)
	if err != nil {
		_ = again.Close()
		return err
	}
	w.Boot = again.at(w.Disk, w.index)
	var rest Volumes
	for _, v := range again {
		if v != w.Boot {
			rest = append(rest, v)
		}
	}
	if err := rest.Close(); err != nil {
		return err
	}
	if w.Boot == nil {
		return errors.New("die EFI-Partition ist nach dem Formatieren nicht lesbar")
	}
	*vs = append(*vs, w.Boot)
	return nil
}
