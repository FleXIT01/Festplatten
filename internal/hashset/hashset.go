// Package hashset filtert bekannte Dateien anhand von Hashlisten (z. B. NSRL der NIST: Betriebssystem- und
// Programmdateien). So bleiben bei Rettung und Carving nur die Dateien übrig, die wirklich interessieren.
package hashset

import (
	"bufio"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"regexp"
	"strings"
)

// Set enthält bekannte Hashwerte (MD5, SHA-1, SHA-256 – gemischt möglich).
type Set struct {
	md5, sha1, sha256 map[string]struct{}
}

var hexRe = regexp.MustCompile(`\b[0-9A-Fa-f]{32}\b|\b[0-9A-Fa-f]{40}\b|\b[0-9A-Fa-f]{64}\b`)

// Load liest eine oder mehrere Hashlisten (Komma-getrennt). Erkannt werden alle Hexwerte der Länge 32/40/64
// je Zeile – damit funktionieren NSRL RDS (NSRLFile.txt: "SHA-1","MD5",…), hashdeep/md5deep-Ausgaben,
// sha256sum-Dateien und einfache Listen. NSRL RDS v3 (SQLite) vorher exportieren:
//
//	sqlite3 RDS.db "SELECT sha1 FROM FILE" > nsrl-sha1.txt
func Load(paths string) (*Set, error) {
	s := &Set{md5: map[string]struct{}{}, sha1: map[string]struct{}{}, sha256: map[string]struct{}{}}
	for _, p := range strings.Split(paths, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "%%%%") || strings.HasPrefix(line, "#") {
				continue
			}
			for _, h := range hexRe.FindAllString(line, -1) {
				s.add(strings.ToLower(h))
			}
		}
		err = sc.Err()
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
	}
	if s.Len() == 0 {
		return nil, fmt.Errorf("keine Hashwerte gefunden in %s", paths)
	}
	return s, nil
}

func (s *Set) add(h string) {
	switch len(h) {
	case 32:
		s.md5[h] = struct{}{}
	case 40:
		s.sha1[h] = struct{}{}
	case 64:
		s.sha256[h] = struct{}{}
	}
}

// Len liefert die Zahl der Hashwerte.
func (s *Set) Len() int { return len(s.md5) + len(s.sha1) + len(s.sha256) }

// Match liest den Inhalt einmal und prüft ihn gegen alle vorhandenen Hasharten.
func (s *Set) Match(r io.Reader) (bool, error) {
	var hs []hash.Hash
	var sets []map[string]struct{}
	if len(s.md5) > 0 {
		hs, sets = append(hs, md5.New()), append(sets, s.md5)
	}
	if len(s.sha1) > 0 {
		hs, sets = append(hs, sha1.New()), append(sets, s.sha1)
	}
	if len(s.sha256) > 0 {
		hs, sets = append(hs, sha256.New()), append(sets, s.sha256)
	}
	ws := make([]io.Writer, len(hs))
	for i, h := range hs {
		ws[i] = h
	}
	if _, err := io.Copy(io.MultiWriter(ws...), r); err != nil {
		return false, err
	}
	for i, h := range hs {
		if _, ok := sets[i][hex.EncodeToString(h.Sum(nil))]; ok {
			return true, nil
		}
	}
	return false, nil
}

// MatchFile prüft eine Datei auf der Festplatte.
func (s *Set) MatchFile(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	return s.Match(f)
}
