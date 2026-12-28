package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// Zehn Laufwerke, eines antwortet nicht: Die Liste und die neun anderen kommen trotzdem sofort.
func TestLaufwerkslisteTraegesHaeltNichtAuf(t *testing.T) {
	frei := make(chan struct{})
	defer func(l func() ([]disk.Info, error), o func(string, bool) (disk.Device, error)) {
		listDisks, openForList = l, o
	}(listDisks, openForList)
	listDisks = func() ([]disk.Info, error) {
		var l []disk.Info
		for i := 0; i < 10; i++ {
			l = append(l, disk.Info{Path: fmt.Sprintf("/test/%d", i), Index: i, Size: 1 << 30})
		}
		return l, nil
	}
	openForList = func(path string, _ bool) (disk.Device, error) {
		if path == "/test/0" {
			<-frei
		}
		return nil, errors.New("nicht lesbar")
	}
	s := &guiServer{}
	srv := httptest.NewServer(http.HandlerFunc(s.disks))
	defer srv.Close()
	client := &http.Client{Timeout: 20 * time.Second} // ohne die Änderung: nichts kommt, der Test endet hier
	res, err := client.Get(srv.URL + "/?stream=1&smart=1")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	next := func(v interface{}) {
		t.Helper()
		if !lines.Scan() {
			t.Fatalf("Strom zu Ende: %v", lines.Err())
		}
		if err := json.Unmarshal(lines.Bytes(), v); err != nil {
			t.Fatalf("%v: %s", err, lines.Text())
		}
	}
	var first []diskRow
	next(&first)
	if len(first) != 10 {
		t.Fatalf("erste Zeile: %d Laufwerke", len(first))
	}
	for i := 0; i < 9; i++ {
		var row diskRow
		next(&row)
		if row.Path == "/test/0" {
			t.Fatal("träges Laufwerk kam vor der Freigabe")
		}
	}
	close(frei)
	var last diskRow
	next(&last)
	if last.Path != "/test/0" || lines.Scan() {
		t.Fatalf("zuletzt %q, danach muss Schluss sein", last.Path)
	}

	// ohne ?stream wie bisher: eine Antwort mit allen, ?only und ?brief gelten weiter
	for query, want := range map[string]int{"/": 10, "/?brief=1": 10, "/?only=/test/3&only=/test/4": 2} {
		r, err := client.Get(srv.URL + query)
		if err != nil {
			t.Fatal(err)
		}
		var rows []diskRow
		if err := json.NewDecoder(r.Body).Decode(&rows); err != nil || len(rows) != want {
			t.Errorf("%s: %d Laufwerke (%v), erwartet %d", query, len(rows), err, want)
		}
		r.Body.Close()
	}
}
