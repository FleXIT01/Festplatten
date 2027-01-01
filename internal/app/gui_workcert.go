package app

import (
	"encoding/json"
	"net/http"

	"github.com/flexit01/festplatten/internal/config"
)

// workCertH: Schalter „Nach jedem Auftrag erstellen“ auf der Seite der Arbeitsnachweise.
func (s *guiServer) workCertH(w http.ResponseWriter, r *http.Request) {
	full := s.rights == "" || rightsLevels[s.rights] == 3 // mit eingeschränktem Zugang nur ansehen
	if r.Method == http.MethodPost {
		if !full {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		var in struct{ On bool }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		c, v := config.Load(), "nein"
		if in.On {
			v = "auto"
		}
		err := c.Set("nachweis", v)
		if err == nil {
			err = c.Save()
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
	}
	writeJSON(w, map[string]bool{"on": config.Load().WorkCert != "nein", "fixed": !full})
}
