package app

import (
	"path/filepath"
	"testing"
	"time"
)

// Abgeschlossene Aufträge überstehen einen Neustart der Oberfläche; „Aus Liste entfernen“ löscht auch im Verlauf.
func TestJobHistory(t *testing.T) {
	t.Setenv("FPT_HISTORY", filepath.Join(t.TempDir(), "verlauf.jsonl"))
	s := &guiServer{jobs: map[string]*job{}}
	for i, id := range []string{"a1", "b2", "c3"} {
		j := &job{ID: id, Title: "Auftrag " + id, Args: []string{"smart", "sim:ata"}, Started: time.Now(), Ended: time.Now(), Done: true, Code: i % 2, lines: []string{"Zeile 1", "Ergebnis " + id}}
		s.remember(j)
	}
	s2 := &guiServer{jobs: map[string]*job{}}
	s2.restoreHistory()
	if len(s2.order) != 3 || s2.jobs["b2"].Code != 1 || s2.jobs["c3"].lines[1] != "Ergebnis c3" || s2.jobs["a1"].Meta["verlauf"] != "1" || !s2.jobs["a1"].Done {
		t.Fatalf("Verlauf nicht wiederhergestellt: %+v", s2.order)
	}
	forgetHistory("b2")
	s3 := &guiServer{jobs: map[string]*job{}}
	s3.restoreHistory()
	if len(s3.order) != 2 || s3.jobs["b2"] != nil {
		t.Fatalf("Entfernen wirkt nicht: %v", s3.order)
	}
	// Obergrenze
	for i := 0; i < historyMax+20; i++ {
		s.remember(&job{ID: "x" + string(rune('A'+i%26)) + string(rune('a'+i/26)), Done: true})
	}
	if n := len(loadHistory()); n != historyMax {
		t.Fatalf("%d Einträge statt %d", n, historyMax)
	}
}
