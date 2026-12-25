package backup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Sperre: verhindert, dass zwei Läufe (Sicherung, Aufräumen) gleichzeitig im Ordner arbeiten.
// Die Datei wird jede Minute erneuert; älter als staleAfter gilt sie als verwaist (Absturz). Stammt sie nachweislich von
// diesem Rechner und läuft der Prozess nicht mehr, sofort – der Ordner kann aber auch auf einem gemeinsamen NAS liegen.
var staleAfter = 10 * time.Minute

type lockInfo struct {
	Host string `json:"host"`
	Boot string `json:"boot,omitempty"` // siehe bootID; ältere Fassungen schreiben sie nicht
	PID  int    `json:"pid"`
	What string `json:"what"`
	Time string `json:"time"`
}

// orphaned meldet, ob der Prozess, der die Sperre angelegt hat, sicher nicht mehr läuft.
func (l lockInfo) orphaned(host, boot string) bool {
	return boot != "" && l.Boot == boot && l.Host == host && l.PID > 0 && processGone(l.PID)
}

// removeStale entfernt die als verwaist erkannte Sperre – aber nur genau diese: Ein anderer Lauf kann sie eben erst
// entfernt und seine eigene angelegt haben.
func removeStale(p string, seen []byte) {
	tmp := fmt.Sprintf("%s.alt-%d", p, os.Getpid())
	if os.Rename(p, tmp) != nil {
		return
	}
	if b, err := os.ReadFile(tmp); err == nil && !bytes.Equal(b, seen) {
		if os.Link(tmp, p) != nil { // legt nur an, wenn dort nichts liegt
			_ = os.Rename(tmp, p)
			return
		}
	}
	_ = os.Remove(tmp)
}

// Lock sperrt den Ordner; die Rückgabe gibt die Sperre wieder frei.
func (r *Repo) Lock(what string) (func(), error) {
	p := filepath.Join(r.Dir, "sperre")
	host, _ := os.Hostname()
	info := lockInfo{Host: host, Boot: bootID(), PID: os.Getpid(), What: what}
	write := func(flag int) error {
		info.Time = nowUTC()
		b, _ := json.Marshal(info)
		f, err := os.OpenFile(p, flag, 0o644)
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
	for try := 0; try < 2; try++ {
		err := write(os.O_CREATE | os.O_EXCL | os.O_WRONLY)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return nil, err
		}
		var old lockInfo
		b, rerr := os.ReadFile(p)
		if rerr == nil {
			_ = json.Unmarshal(b, &old)
		}
		fi, serr := os.Stat(p)
		if try == 0 && rerr == nil && serr == nil && (time.Since(fi.ModTime()) > staleAfter || old.orphaned(host, info.Boot)) {
			removeStale(p, b)
			continue
		}
		return nil, fmt.Errorf("Sicherungsordner wird gerade benutzt (%s, Rechner %s, Prozess %d) – warten oder, falls kein Lauf mehr aktiv ist, die Datei %s löschen", old.What, old.Host, old.PID, p)
	}
	stop := make(chan struct{})
	var once sync.Once
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				write(os.O_WRONLY | os.O_TRUNC)
			}
		}
	}()
	return func() {
		once.Do(func() {
			close(stop)
			os.Remove(p)
		})
	}, nil
}
