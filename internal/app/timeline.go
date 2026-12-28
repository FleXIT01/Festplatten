package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/ui"
)

type tlEntry struct {
	f   *fsx.FileEntry
	off int64
	fs  string
}

// usnEntry ist ein Eintrag des NTFS-Änderungsjournals für die Zeitachse.
type usnEntry struct {
	r   fsx.USNRecord
	off int64
}

func epoch(t time.Time) int64 {
	if t.IsZero() || t.Unix() < 0 {
		return 0
	}
	return t.Unix()
}

// writeTimeline schreibt Bodyfile (TSK 3.x) und/oder eine CSV-Zeitachse.
func writeTimeline(tl []tlEntry, usn []usnEntry, bodyfile, csvPath, htmlPath string) error {
	for _, p := range []string{bodyfile, csvPath, htmlPath} {
		if p == "" {
			continue
		}
		if err := disk.GuardOutput(p); err != nil { // zuerst prüfen: auf gesperrten Zielen auch keinen Ordner anlegen
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
	}
	if bodyfile != "" {
		if err := writeBodyfile(tl, bodyfile); err != nil {
			return err
		}
	}
	if csvPath == "" && htmlPath == "" {
		return nil
	}
	evs := timelineEvents(tl, usn)
	if csvPath != "" {
		if err := writeTimelineCSV(evs, csvPath); err != nil {
			return err
		}
	}
	if htmlPath != "" {
		return writeTimelineHTML(evs, htmlPath)
	}
	return nil
}

// bodyName ist der Pfad in der Schreibweise des Bodyfiles.
func (e tlEntry) bodyName() string {
	n := strings.ReplaceAll(e.f.Path, "|", "?")
	if !strings.HasPrefix(n, "/") {
		n = "/" + n
	}
	if e.off > 0 {
		n = fmt.Sprintf("[@%d]%s", e.off, n)
	}
	if e.f.Deleted {
		n += " (deleted)"
	}
	return n
}

func writeBodyfile(tl []tlEntry, bodyfile string) error {
	var b strings.Builder
	for _, e := range tl {
		mode := "r/r---------"
		if e.f.Dir {
			mode = "d/d---------"
		}
		// MD5|Name|Inode|Modus|UID|GID|Größe|atime|mtime|ctime|crtime
		fmt.Fprintf(&b, "0|%s|%d|%s|0|0|%d|%d|%d|%d|%d\n", e.bodyName(), e.f.ID, mode, e.f.Size,
			epoch(e.f.Accessed), epoch(e.f.Modified), epoch(e.f.Changed), epoch(e.f.Created))
	}
	if err := writeOutput(bodyfile, []byte(b.String()), 0o644); err != nil {
		return err
	}
	ui.OK("Bodyfile, Einträge: %d, %s (z. B. mactime -b %s -d > zeitachse.csv)", len(tl), bodyfile, bodyfile)
	caseFile("Bodyfile (Zeitstempel) erstellt", bodyfile, nil)
	return nil
}

// tlEvent ist eine Zeile der Zeitachse.
type tlEvent struct {
	t    time.Time
	macb []byte
	e    tlEntry
	what string // Ereignis aus dem Änderungsjournal
}

// timelineEvents ordnet alle Zeitstempel. Gleiche Zeiten eines Eintrags ergeben eine Zeile.
func timelineEvents(tl []tlEntry, usn []usnEntry) []tlEvent {
	var evs []tlEvent
	for _, e := range tl {
		m := map[int64]*tlEvent{}
		var order []int64
		for i, t := range []time.Time{e.f.Modified, e.f.Accessed, e.f.Changed, e.f.Created} {
			if t.IsZero() || t.Unix() <= 0 {
				continue
			}
			k := t.UnixNano()
			if m[k] == nil {
				m[k] = &tlEvent{t: t, macb: []byte("...."), e: e}
				order = append(order, k)
			}
			m[k].macb[i] = "macb"[i]
		}
		for _, k := range order {
			evs = append(evs, *m[k])
		}
	}
	for _, u := range usn {
		p := u.r.Path
		if p == "" {
			p = u.r.Name
		}
		evs = append(evs, tlEvent{t: u.r.Time, macb: []byte("USN."), what: fsx.ReasonText(u.r.Reason),
			e: tlEntry{f: &fsx.FileEntry{ID: u.r.FileRef, Path: p, Name: u.r.Name}, off: u.off, fs: "NTFS-Journal"}})
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].t.Before(evs[j].t) })
	return evs
}

func writeTimelineCSV(evs []tlEvent, csvPath string) error {
	var b strings.Builder
	b.WriteString("\ufeffZeit;MACB;Gr\u00f6\u00dfe;Gel\u00f6scht;Pfad;Dateisystem;Inode;Ereignis\n")
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	for _, x := range evs {
		del := "nein"
		if x.e.f.Deleted {
			del = "ja"
		}
		if x.what != "" {
			del = ""
		}
		fmt.Fprintf(&b, "%s;%s;%d;%s;%s;%s;%d;%s\n", x.t.Local().Format("2006-01-02 15:04:05"), string(x.macb), x.e.f.Size, del,
			q(x.e.f.Path), x.e.fs, x.e.f.ID, q(x.what))
	}
	if err := writeOutput(csvPath, []byte(b.String()), 0o644); err != nil {
		return err
	}
	ui.OK("Zeitachse, Ereignisse: %d, %s (m = geändert, a = Zugriff, c = Metadaten, b = erstellt)", len(evs), csvPath)
	caseFile("Zeitachse (CSV) erstellt", csvPath, nil)
	return nil
}

func writeTimelineHTML(evs []tlEvent, htmlPath string) error {
	var rows strings.Builder
	esc := func(s string) string {
		s = strings.ReplaceAll(s, "&", "&amp;")
		s = strings.ReplaceAll(s, "<", "&lt;")
		return strings.ReplaceAll(s, ">", "&gt;")
	}
	for _, x := range evs {
		del := ""
		if x.e.f.Deleted {
			del = " class=\"del\""
		}
		fs := x.e.fs
		if x.what != "" {
			fs += ": " + x.what
		}
		fmt.Fprintf(&rows, "<tr%s><td>%s</td><td class=\"macb\">%s</td><td class=\"r\">%d</td><td>%s</td><td>%s</td></tr>\n",
			del, x.t.Local().Format("2006-01-02 15:04:05"), string(x.macb), x.e.f.Size, esc(x.e.f.Path), esc(fs))
	}
	html := timelineHTMLHead + rows.String() + timelineHTMLTail
	if err := writeOutput(htmlPath, []byte(html), 0o644); err != nil {
		return err
	}
	ui.OK("Durchsuchbare Zeitachse, Ereignisse: %d, %s (im Browser öffnen)", len(evs), htmlPath)
	caseFile("Zeitachse (HTML) erstellt", htmlPath, nil)
	return nil
}
