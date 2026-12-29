package carve

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
)

// deferFrag entscheidet, ob ein Fund erst am Ende (nach der ganzen Suche) zusammengesetzt wird:
// Videos, deren Bilder am Stück nicht zum Inhaltsverzeichnis passen oder deren
// Inhaltsverzeichnis nicht direkt folgt, und ZIP-Archive, die am Stück nicht vollständig sind.
func deferFrag(r Reader, f *Format, off, max int64) bool {
	switch f.Ext {
	case "mp4":
		if h := rd(r, off, 12); len(h) == 12 {
			switch string(h[8:12]) {
			case "heic", "heix", "mif1", "msf1", "avif", "crx ":
				return false // Bilder ohne Videospur
			}
		}
		if intact, ok := mp4Contiguous(r, off, max, 64); ok {
			return !intact
		}
		// Inhaltsverzeichnis lesbar, passt aber nicht zu den Daten am Stück (z. B. reichen die
		// Bilddaten über das Ende des Bereichs) – oder Bilddaten ohne folgendes Verzeichnis.
		// Misslingt das Zusammensetzen später, wird wie bisher am Stück herausgeschrieben.
		moov, _, mdat, _, _, _ := mp4Top(r, off, max)
		if moov >= 0 {
			_, _, err := readMoov(r, off+moov)
			return err == nil
		}
		return mdat >= 0
	case "zip":
		intact, ok := zipContiguous(r, off, max)
		return !(ok && intact)
	}
	return false
}

// writeFragFound schreibt eine zusammengesetzte Datei in den Ausgabeordner.
func writeFragFound(src Reader, r *fragResult, off int64, ext, typ, group, outDir string) (Found, error) {
	fd := Found{Offset: off, Size: r.m.size, Ext: ext, Type: typ, Health: "zusammengesetzt", Class: r.class(), Proof: r.proof}
	dir := filepath.Join(outDir, group, ext)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fd, err
	}
	fd.Path = filepath.Join(dir, fmt.Sprintf("f%012d.%s", off/512, ext))
	h, err := writeFragFile(src, r.m, fd.Path)
	if err != nil {
		return fd, fmt.Errorf("Schreiben von %s: %v", fd.Path, err)
	}
	fd.SHA256 = h
	return fd, nil
}

// runPending setzt die zurückgestellten Funde zusammen. Was nicht gelingt, wird wie bisher am
// Stück herausgeschrieben (Klasse Original). Liefert die Lage der weiteren Bruchstücke (dort
// gefundene „Dateien“ sind Teile der zusammengesetzten) in state.Claims. Wird angehalten, bleibt in
// state.Pending, was noch fehlt.
func runPending(ar Reader, src interface{ Size() int64 }, o Options, geo fsGeoms, state *carveState, st *Stats, add func(Found)) (stopped bool, err error) {
	stop := func() bool { return o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 }
	inClaim := func(off int64) bool {
		for _, c := range state.Claims {
			if off >= c.Disk && off < c.Disk+c.Len {
				return true
			}
		}
		return false
	}
	fmtOf := func(ext string) *Format {
		for i := range o.Formats {
			if o.Formats[i].Ext == ext {
				return &o.Formats[i]
			}
		}
		return nil
	}
	for i, p := range state.Pending {
		if stop() {
			state.Pending = state.Pending[i:]
			return true, nil
		}
		if o.Progress != nil {
			o.Progress.SetExtra(fmt.Sprintf(" | zerstückelte Dateien zusammensetzen %d/%d", i+1, len(state.Pending)))
		}
		f := fmtOf(p.Fmt)
		if f == nil || inClaim(p.Off) {
			continue
		}
		var r *fragResult
		ok := false
		switch p.Fmt {
		case "mp4":
			r, ok = reassembleMP4(ar, src.Size(), p.Off, state.Moovs, geo.opts(p.Off, o.FragWindow), stop)
		case "zip":
			r, ok = reassembleZIP(ar, src.Size(), p.Off, state.Eocds, geo.opts(p.Off, o.FragWindow), stop)
		}
		if !ok && stop() { // abgebrochen, nicht gescheitert: beim Fortsetzen noch einmal
			state.Pending = state.Pending[i:]
			return true, nil
		}
		if ok && r.frags > 1 {
			ext, typ := p.Fmt, f.Name+" (aus Bruchstücken zusammengesetzt)"
			if _, kind := SafeLength(f, &fragReader{ar, r.m}, 0, r.m.size); kind != "" {
				ext = kind
			}
			fd, err := writeFragFound(ar, r, p.Off, ext, typ, groupOf(ext, f.Group), o.OutDir)
			if err != nil {
				return false, err
			}
			add(fd)
			state.Claims = append(state.Claims, r.m.ext[1:]...)
			continue
		}
		// nicht zusammensetzbar: am Stück wie bisher
		l, kind := SafeLength(f, ar, p.Off, p.Max)
		if l <= 0 || l < o.MinSize {
			st.Rejected++
			continue
		}
		ext := f.Ext
		if kind != "" {
			ext = kind
		}
		fd := Found{Offset: p.Off, Size: l, Ext: ext, Type: f.Name, Class: ClassOriginal}
		dir := filepath.Join(o.OutDir, groupOf(ext, f.Group), ext)
		_ = os.MkdirAll(dir, 0o755)
		fd.Path = filepath.Join(dir, fmt.Sprintf("f%012d.%s", p.Off/512, ext))
		h, err := extract(ar, p.Off, l, fd.Path)
		if err != nil {
			return false, fmt.Errorf("Schreiben von %s: %v", fd.Path, err)
		}
		fd.SHA256 = h
		fd.Health = checkHealth(fd.Path, ext)
		fd.Proof = healthProof(fd.Health)
		add(fd)
	}
	state.Pending = nil
	return false, nil
}
