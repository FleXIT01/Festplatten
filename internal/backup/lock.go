package backup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Sperre: verhindert, dass zwei Läufe (Sicherung, Aufräumen) gleichzeitig im Ordner arbeiten.
// Die Datei wird jede Minute erneuert; älter als staleAfter gilt sie als verwaist (Absturz).
var staleAfter = 10 * time.Minute

type lockInfo struct {
	Host string `json:"host"`
	PID  int    `json:"pid"`
	What string `json:"what"`
	Time string `json:"time"`
}

// Lock sperrt den Ordner; die Rückgabe gibt die Sperre wieder frei.
func (r *Repo) Lock(what string) (func(), error) {
	p := filepath.Join(r.Dir, "sperre")
	host, _ := os.Hostname()
	info := lockInfo{Host: host, PID: os.Getpid(), What: what}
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
		fi, serr := os.Stat(p)
		if serr == nil && time.Since(fi.ModTime()) > staleAfter {
			os.Remove(p) // verwaist
			continue
		}
		var old lockInfo
		if b, e := os.ReadFile(p); e == nil {
			json.Unmarshal(b, &old)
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
