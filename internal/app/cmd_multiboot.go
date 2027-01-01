package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/usb"
)

type multibootOpts struct {
	systems, isos      string
	assets, bin, label string
	direct, keep       bool
}

// commaList trennt eine Liste mit Kommas; leere Teile fallen weg.
func commaList(s string) (out []string) {
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// multibootSystems sucht die Systeme der Liste und prüft die eigenen Dateien. Geladen wird hier noch nichts.
func multibootSystems(o multibootOpts) (list []usb.System, jobs []*linuxJob, err error) {
	seen := map[string]bool{}
	for _, id := range commaList(o.systems) {
		if seen[id] {
			continue
		}
		seen[id] = true
		e, err := distro.Find(id, "amd64")
		if err != nil {
			return nil, nil, err
		}
		if e.Arch != "amd64" || e.Kind != "iso" {
			return nil, nil, fmt.Errorf("%s läuft nicht auf PCs. Der Multiboot-Stick geht nur für PCs mit Intel oder AMD", e.Name)
		}
		j := &linuxJob{o: linuxOpts{direct: o.direct, keep: o.keep}}
		if j.rel, j.e, err = linuxResolve(id, linuxOpts{arch: "amd64"}); err != nil {
			return nil, nil, err
		}
		j.name = j.rel.File
		size := j.rel.Size
		if size <= 0 {
			s, err := distroClient().Stream(j.rel)
			if err != nil {
				return nil, nil, err
			}
			size = s.Size
			s.Close()
		}
		if size <= 0 {
			return nil, nil, fmt.Errorf("%s: Die Größe des Downloads ist unbekannt. Lade das ISO selbst und gib es mit --iso an", e.Name)
		}
		jobs = append(jobs, j)
		list = append(list, usb.System{Title: linuxTitle(j.e, j.rel), Size: size, Open: j.open, Check: j.checkStream,
			Installer: id == "debian" || id == "kali", Live: strings.HasPrefix(id, "debian-live")})
	}
	for _, x := range commaList(o.isos) {
		s, err := usb.SystemFromISO(x)
		if err != nil {
			return nil, nil, err
		}
		list = append(list, s)
	}
	return list, jobs, nil
}

// checkStream prüft nach einem direkten Download die Prüfsumme.
func (j *linuxJob) checkStream() error {
	if j.stream == nil {
		return nil
	}
	if err := j.stream.Verify(); err != nil {
		return err
	}
	j.streamOK()
	return nil
}

// multibootDownload lädt alles, bevor der Stick gelöscht wird: Bricht ein Download ab, ist noch nichts verloren.
func multibootDownload(list []usb.System, jobs []*linuxJob) error {
	for i, j := range jobs {
		r, err := j.open()
		if err != nil {
			return err
		}
		r.Close()
		s, err := usb.SystemFromISO(j.cached)
		if err != nil {
			return err
		}
		s.Title = list[i].Title
		list[i] = s
	}
	return nil
}

func usbMultiboot(target string, o multibootOpts) error {
	a, err := ensureAssets(o.assets)
	if err != nil {
		return err
	}
	o.direct = o.direct || os.Getenv("FPT_LIVE") == "1"
	list, jobs, err := multibootSystems(o)
	if err != nil {
		return err
	}
	d, inf, err := openForWrite(target, false, false)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := usb.CheckSystems(d.Size(), list); err != nil {
		return err
	}
	for _, s := range list {
		ui.Info("  %s (%s)", s.Title, ui.SI(s.Size))
	}
	if !ui.ConfirmDestructive("JA", "%s wird zum Multiboot-Stick (alle Daten gehen verloren)", describe(inf)) {
		return fmt.Errorf("abgebrochen")
	}
	if !o.direct {
		if err := multibootDownload(list, jobs); err != nil {
			return err
		}
	}
	if err := usb.MakeMultiboot(d, usb.MultibootOptions{Assets: a, Systems: list, Stop: &Stop, BinDir: o.bin, Label: o.label}); err != nil {
		return err
	}
	for _, j := range jobs {
		if j.cached != "" && !o.keep {
			if err := os.Remove(j.cached); err != nil {
				ui.Warn("Zwischendatei nicht gelöscht: %v", err)
			}
		}
	}
	ui.OK("Multiboot-Stick fertig. Systeme im Startmenü: %d", len(list))
	ui.Info("Starten: Stick am Ziel-PC anstecken, einschalten, das Startmenü des PCs öffnen (meist F12, F11, F8 oder Esc) und den Stick wählen. Dann erscheint die Auswahl der Systeme.")
	ui.Info("Weitere ISOs kannst du später in den Ordner „iso“ auf dem Stick kopieren. Dort gehen nur Dateien bis 4 GB, und nicht jedes System startet von dort.")
	return nil
}
