package app

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/csvsafe"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/thumbcache"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "thumbs", aliases: []string{"vorschaubilder", "thumbcache"}, group: "Datenrettung",
		short: "Vorschaubilder aus Windows und Linux retten – zeigt auch längst gelöschte und überschriebene Fotos",
		usage: `thumbs QUELLE [AUSGABEORDNER]
       QUELLE: Laufwerk oder Abbild (durchsucht alles, auch gelöschte Bereiche), eine thumbcache_*.db
       oder ein Ordner (z. B. ein geretteter Benutzerordner). Windows legt die Vorschaubilder unter
       %LocalAppData%\Microsoft\Windows\Explorer ab (Vista bis 11, bis 2560 Pixel), Linux
       (GNOME, KDE, XFCE …) unter ~/.cache/thumbnails – dort samt Pfad des Originals.`,
		run: cmdThumbs})
}

var errThumbsStopped = errors.New("abgebrochen")

func thumbsWindows(v int) string {
	switch v {
	case 0:
		return "Linux"
	case 20:
		return "Vista"
	case 21:
		return "7"
	}
	return "8–11"
}

func cmdThumbs(args []string) error {
	c := find("thumbs")
	fset := flags(c)
	pos, err := parse(fset, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	out := "fpt-vorschaubilder"
	if len(pos) > 1 {
		out = pos[1]
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	rep, err := createReport(filepath.Join(out, "fpt-vorschaubilder.csv"))
	if err != nil {
		return err
	}
	defer func() {
		if rep != nil {
			_ = rep.finish(false)
		}
	}()
	t := &thumbsJob{out: out, w: csv.NewWriter(rep), seen: map[string]string{}, nl: atomicfile.NewNachlauf()}
	defer t.nl.Wait()
	_ = t.w.Write([]string{"quelle", "offset", "system", "kennung", "original_geaendert", "breite", "hoehe", "typ", "groesse", "datei", "sha256"})
	if st, serr := os.Stat(pos[0]); serr == nil && st.IsDir() {
		err = t.scanDir(pos[0])
	} else {
		dev, oerr := openRead(pos[0], false)
		if oerr != nil {
			return oerr
		}
		defer dev.Close()
		err = t.scanDevice(pos[0], dev)
	}
	for _, f := range t.nl.Wait() { // erst alle Bilder sichern, dann gilt die Liste als fertig
		if err == nil {
			err = f.Err
		}
	}
	t.w.Flush()
	if werr := t.w.Error(); werr != nil && err == nil {
		err = werr
	}
	if ferr := rep.finish(err == nil); err == nil {
		err = ferr
	}
	rep = nil
	ui.Printf("  Vorschaubilder gefunden: %d, verschiedene gespeichert: %d, in %s (doppelt: %d)\n", t.total, len(t.seen), out, t.dups)
	if t.total > t.origs {
		ui.Info("Vorschaubilder aus Windows zeigen den Inhalt, nicht den Dateinamen. Die Kennung im Dateinamen verbindet Bilder derselben Datei in verschiedenen Größen.")
	}
	if t.origs > 0 {
		ui.Info("Vorschaubilder aus Linux mit Pfad und Änderungszeit des Originals: %d (Spalten kennung und original_geaendert in fpt-vorschaubilder.csv).", t.origs)
	}
	if errors.Is(err, errThumbsStopped) {
		return fmt.Errorf("abgebrochen, Vorschaubilder bis dahin: %d", t.total)
	}
	return err
}

// thumbsJob speichert gefundene Vorschaubilder in out und führt die Liste dazu.
type thumbsJob struct {
	out                string
	w                  *csv.Writer
	seen               map[string]string // SHA-256 → Dateiname
	total, dups, origs int
	nl                 *atomicfile.Nachlauf
}

func (t *thumbsJob) save(src string) func(thumbcache.Entry, []byte) error {
	return func(e thumbcache.Entry, data []byte) error {
		if stopped() {
			return errThumbsStopped
		}
		t.total++
		h := sha256.Sum256(data)
		sum := hex.EncodeToString(h[:])
		name, dup := t.seen[sum]
		if dup {
			t.dups++
		} else {
			name = e.Name()
			if _, err := os.Stat(filepath.Join(t.out, name)); err == nil || t.nl.Taken(filepath.Join(t.out, name)) {
				name = strings.TrimSuffix(name, "."+e.Ext) + "_" + sum[:8] + "." + e.Ext
			}
			p := filepath.Join(t.out, name)
			if err := disk.GuardOutput(p); err != nil {
				return err
			}
			if err := t.nl.Write(p, data, 0o644); err != nil {
				return err
			}
			t.seen[sum] = name
		}
		mt := ""
		if !e.MTime.IsZero() {
			mt = e.MTime.Format(time.RFC3339)
		}
		if e.Version == 0 {
			t.origs++
		}
		return t.w.Write(csvsafe.Row([]string{src, strconv.FormatInt(e.Offset, 10), thumbsWindows(e.Version), e.ID, mt,
			strconv.Itoa(e.Width), strconv.Itoa(e.Height), e.Ext, strconv.FormatInt(e.DataLen, 10), name, sum}))
	}
}

func (t *thumbsJob) scanDir(src string) error {
	files := 0
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
		if stopped() {
			return errThumbsStopped
		}
		if werr != nil || d.IsDir() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		head := make([]byte, 24)
		n, _ := io.ReadFull(f, head)
		fi, err := f.Stat()
		if err != nil {
			return nil
		}
		switch {
		case thumbcache.IsCacheFile(head[:n]):
			files++
			ui.Info("Lese %s", p)
		case thumbcache.IsPNG(head[:n]) && fi.Size() <= 16<<20: // Linux-Vorschaubild?
		default:
			return nil
		}
		return thumbcache.Scan(f, fi.Size(), t.save(p), nil)
	})
	if files == 0 && t.total == 0 && err == nil {
		ui.Warn("Keine Vorschaubilder im Ordner gefunden. Tipp: das ganze Laufwerk angeben – dann werden auch gelöschte Reste durchsucht.")
	}
	return err
}

func (t *thumbsJob) scanDevice(src string, dev disk.Device) error {
	ui.Info("Durchsuche %s (%s) nach Vorschaubildern – auch gelöschte Bereiche …", dev.Path(), ui.SI(dev.Size()))
	p := ui.NewProgress("Vorschaubilder", dev.Size())
	defer p.Finish()
	return thumbcache.Scan(dev, dev.Size(), t.save(src), func(n int64) error {
		if stopped() {
			return errThumbsStopped
		}
		p.Set(n)
		p.SetExtra(fmt.Sprintf(" | %d gefunden", t.total))
		return nil
	})
}
