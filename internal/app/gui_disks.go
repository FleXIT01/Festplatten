package app

// Laufwerksliste der Oberfläche. Ein Laufwerk, das langsam antwortet, soll die anderen nicht aufhalten: Die
// Übersicht holt die Liste als Strom (?stream=1) und bekommt jedes Laufwerk, sobald es gelesen ist.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/smart"
)

// listDisks und openForList sind für Tests austauschbar.
var listDisks, openForList = disk.List, openRead

func (s *guiServer) disks(w http.ResponseWriter, r *http.Request) {
	list, err := listDisks()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// Virtuelle Laufwerke (Loop/Snap, eingehängte Abbilder) nur mit ?all=1 oder per Einstellung – echte zuerst.
	q := r.URL.Query()
	list, hidden := disk.Visible(list, q.Get("all") == "1" || showVirtualDrives())
	w.Header().Set("X-Hidden-Virtual", fmt.Sprint(hidden))
	// ?only=PFAD (mehrfach): nur diese Laufwerke lesen. ?brief=1: kein Laufwerk öffnen. Beides für die
	// automatische Erkennung – ein neu angesteckter Stick soll nicht alle anderen Platten aufwecken.
	list = onlyDisks(list, q["only"])
	withSmart := q.Get("smart") == "1"
	if q.Get("stream") == "1" {
		streamDisks(w, r, list, withSmart)
		return
	}
	out := make([]diskRow, len(list))
	var wg sync.WaitGroup
	for i, d := range list {
		out[i] = briefRow(d)
		if q.Get("brief") == "1" {
			continue
		}
		wg.Add(1)
		go func(i int, d disk.Info) {
			defer wg.Done()
			out[i] = readDiskRow(d, withSmart)
		}(i, d)
	}
	wg.Wait()
	writeJSON(w, out)
}

func onlyDisks(list []disk.Info, only []string) []disk.Info {
	if len(only) == 0 {
		return list
	}
	var l []disk.Info
	for _, d := range list {
		for _, p := range only {
			if d.Path == p {
				l = append(l, d)
				break
			}
		}
	}
	return l
}

// briefRow ist ein Laufwerk, wie es das System meldet – ohne es zu öffnen.
func briefRow(d disk.Info) diskRow { return diskRow{Info: d, Media: d.MediaType(), Temp: -1} }

// readDiskRow liest ein Laufwerk (nur lesend): Partitionen, fpt-Live-Stick und auf Wunsch den Zustand.
func readDiskRow(d disk.Info, withSmart bool) (row diskRow) {
	defer guardGUI("Laufwerk lesen")
	row = briefRow(d)
	dev, err := openForList(d.Path, false)
	if err != nil {
		return row
	}
	defer dev.Close()
	if ok, v := liveMediumVersion(dev); ok {
		if v == "" {
			v = "?"
		}
		row.FptLive = v
	}
	if t, err := part.Read(dev); err == nil {
		row.Table = &struct {
			Kind  string    `json:"kind"`
			Parts []partRow `json:"parts"`
		}{t.Kind, partRows(t)}
	}
	if !withSmart {
		return row
	}
	if rep, err := smart.Read(dev); err == nil {
		row.Health, row.Temp = rep.Health, rep.TemperatureC
		if !d.Virtual && rep.Health != "UNBEKANNT" {
			rememberSmart([]monSample{newSample(d.Path, rep, &d)})
		}
	}
	return row
}

// streamDisks schickt zeilenweise JSON: zuerst die ganze Liste, ohne ein Laufwerk zu öffnen, dann jedes Laufwerk
// für sich, sobald es gelesen ist. Ein träges kommt zuletzt und hält die anderen nicht auf.
func streamDisks(w http.ResponseWriter, r *http.Request, list []disk.Info, withSmart bool) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	enc := json.NewEncoder(w)
	send := func(v interface{}) {
		_ = enc.Encode(v) // Seite zu: unten endet die Schleife über den Kontext
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	first := make([]diskRow, len(list))
	rows := make(chan diskRow, len(list)) // gepuffert: kein Leser bleibt hängen, wenn die Seite zugeht
	for i, d := range list {
		first[i] = briefRow(d)
		go func(d disk.Info) { rows <- readDiskRow(d, withSmart) }(d)
	}
	send(first)
	for range list {
		select {
		case row := <-rows:
			send(row)
		case <-r.Context().Done():
			return
		}
	}
}
