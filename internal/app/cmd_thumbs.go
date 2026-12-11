package app

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/flexit01/festplatten/internal/csvsafe"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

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
	rep, err := createOutput(filepath.Join(out, "fpt-vorschaubilder.csv"))
	if err != nil {
		return err
	}
	defer rep.Close()
	w := csv.NewWriter(rep)
	_ = w.Write([]string{"quelle", "offset", "system", "kennung", "original_geaendert", "breite", "hoehe", "typ", "groesse", "datei", "sha256"})
	seen := map[string]string{}
	total, dups, origs := 0, 0, 0
	save := func(src string) func(thumbcache.Entry, []byte) error {
		return func(e thumbcache.Entry, data []byte) error {
			if atomic.LoadInt32(&Stop) != 0 {
				return errThumbsStopped
			}
			total++
			h := sha256.Sum256(data)
			sum := hex.EncodeToString(h[:])
			name, dup := seen[sum]
			if dup {
				dups++
			} else {
				name = e.Name()
				if _, err := os.Stat(filepath.Join(out, name)); err == nil {
					name = strings.TrimSuffix(name, "."+e.Ext) + "_" + sum[:8] + "." + e.Ext
				}
				if err := writeOutput(filepath.Join(out, name), data, 0o644); err != nil {
					return err
				}
				seen[sum] = name
			}
			mt := ""
			if !e.MTime.IsZero() {
				mt = e.MTime.Format(time.RFC3339)
			}
			if e.Version == 0 {
				origs++
			}
			return w.Write(csvsafe.Row([]string{src, strconv.FormatInt(e.Offset, 10), thumbsWindows(e.Version), e.ID, mt,
				strconv.Itoa(e.Width), strconv.Itoa(e.Height), e.Ext, strconv.FormatInt(e.DataLen, 10), name, sum}))
		}
	}
	src := pos[0]
	st, statErr := os.Stat(src)
	switch {
	case statErr == nil && st.IsDir():
		files := 0
		err = filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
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
			return thumbcache.Scan(f, fi.Size(), save(p), nil)
		})
		if files == 0 && total == 0 && err == nil {
			ui.Warn("Keine Vorschaubilder im Ordner gefunden. Tipp: das ganze Laufwerk angeben – dann werden auch gelöschte Reste durchsucht.")
		}
	default:
		dev, oerr := openRead(src, false)
		if oerr != nil {
			return oerr
		}
		defer dev.Close()
		ui.Info("Durchsuche %s (%s) nach Vorschaubildern – auch gelöschte Bereiche …", dev.Path(), ui.SI(dev.Size()))
		p := ui.NewProgress("Vorschaubilder", dev.Size())
		err = thumbcache.Scan(dev, dev.Size(), save(src), func(n int64) {
			p.Set(n)
			p.SetExtra(fmt.Sprintf(" | %d gefunden", total))
		})
		p.Finish()
	}
	w.Flush()
	if werr := w.Error(); werr != nil && err == nil {
		err = werr
	}
	ui.Printf("  %d Vorschaubilder gefunden, %d verschiedene gespeichert in %s (%d doppelt)\n", total, len(seen), out, dups)
	if total > origs {
		ui.Info("Vorschaubilder aus Windows zeigen den Inhalt, nicht den Dateinamen. Die Kennung im Dateinamen verbindet Bilder derselben Datei in verschiedenen Größen.")
	}
	if origs > 0 {
		ui.Info("%d Vorschaubilder aus Linux nennen Pfad und Änderungszeit des Originals (Spalten kennung und original_geaendert in fpt-vorschaubilder.csv).", origs)
	}
	if errors.Is(err, errThumbsStopped) {
		return fmt.Errorf("abgebrochen nach %d Vorschaubildern", total)
	}
	return err
}
