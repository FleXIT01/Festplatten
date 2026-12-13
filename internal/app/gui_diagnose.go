package app

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// supportH liefert das Diagnose-Paket (fpt support) für Fehlermeldungen.
//   - GET: als Download – für die Fernbedienung am Handy/Laptop (auch über die Android-App).
//   - POST (nur lokale Oberfläche): fpt legt die Datei selbst im Download-Ordner ab, wie bei den
//     Zertifikaten, weil der Browser im App-Modus keine eigene Download-Leiste hat.
//
// Das Paket enthält keine Kennwörter, Schlüssel oder Dateiinhalte und ist deshalb mit jeder
// Rechtestufe abrufbar – gerade wer nur „ansehen“ darf, soll ein Problem melden können.
func (s *guiServer) supportH(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	if err := writeDiagnosis(&buf); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	name := diagName(time.Now())
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(buf.Bytes())
	case http.MethodPost:
		if s.allowed != nil {
			http.Error(w, "nur in der lokalen Oberfläche", 403)
			return
		}
		dir := downloadsDir()
		created := !dirExists(dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		dst := uniquePath(filepath.Join(dir, name))
		if err := writeOutput(dst, buf.Bytes(), 0o644); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if u := desktopUser(); u != nil && u.gid >= 0 {
			_ = os.Chown(dst, u.uid, u.gid)
			if created {
				_ = os.Chown(dir, u.uid, u.gid)
			}
		}
		writeJSON(w, map[string]string{"path": dst, "dir": dir})
	default:
		http.Error(w, "GET oder POST erwartet", 405)
	}
}
