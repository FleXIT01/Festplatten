package cert

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/flock"
	"os"
	"path/filepath"
	"sort"
)

// ChainLink ist die Position eines Zertifikats in der fortlaufenden Prüfkette.
// Mehrere Löschläufe (z. B. eine Löschstation über einen Tag) bilden so eine
// lückenlose, fälschungssichere Reihe: Jedes Zertifikat nennt den Hash seines
// Vorgängers. Wird ein Zertifikat entfernt, ausgetauscht oder nachträglich
// verändert, bricht die Kette an dieser Stelle nachweisbar.
type ChainLink struct {
	Seq  int    `json:"seq"`            // laufende Nummer, beginnt bei 1
	Prev string `json:"prev,omitempty"` // SHA-256 (hex) des vorigen signierten Payloads; leer beim ersten
}

// Digest liefert den SHA-256 (hex) des signierten Payloads – den Anker der Kette.
// Gehasht wird genau der kompakte JSON-Payload, über den auch die Signatur geht,
// damit der Hash reproduzierbar und unabhängig von Einrückung/Dateiformat ist.
func Digest(env *Envelope) string {
	var c bytes.Buffer
	if err := json.Compact(&c, env.Payload); err != nil {
		h := sha256.Sum256(env.Payload)
		return hex.EncodeToString(h[:])
	}
	h := sha256.Sum256(c.Bytes())
	return hex.EncodeToString(h[:])
}

type chainState struct {
	Seq  int    `json:"seq"`
	Last string `json:"last"`
}

// chainStateFile heißt bewusst nicht *.json, damit es nicht als Zertifikat
// eingelesen wird (Glob *.json in den Lese-Hilfen).
const chainStateFile = ".fpt-chain-state"

func chainPath(dir string) string {
	if dir == "" {
		dir = "."
	}
	return filepath.Join(dir, chainStateFile)
}

func loadChainState(dir string) chainState {
	var s chainState
	if b, err := os.ReadFile(chainPath(dir)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// WriteChained schreibt ein Zertifikat als nächstes Glied der Prüfkette in dir.
// Es setzt Seq/Prev aus dem gespeicherten Kettenzustand, signiert, schreibt die
// Dateien und schreibt den Zustand mit dem Hash dieses Zertifikats fort.
func WriteChained(dir string, p *Payload) ([]string, error) {
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// Kettenstand lesen, Zertifikat schreiben und Stand fortschreiben als Einheit – sonst bekämen zwei
	// gleichzeitige Löschungen (Station, mehrere Prozesse) dieselbe Nummer und denselben Vorgänger.
	unlock, err := flock.Lock(filepath.Join(dir, ".fpt-chain.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	st := loadChainState(dir)
	p.Chain = &ChainLink{Seq: st.Seq + 1, Prev: st.Last}
	files, env, err := writeSigned(dir, p)
	if err != nil {
		return files, err
	}
	next := chainState{Seq: p.Chain.Seq, Last: Digest(env)}
	b, err := json.MarshalIndent(next, "", "  ")
	if err == nil {
		err = atomicfile.Write(chainPath(dir), b, 0o644)
	}
	if err != nil {
		// Das Zertifikat selbst ist gültig, aber das nächste Glied würde die Kette unterbrechen.
		return files, fmt.Errorf("Zertifikat geschrieben, Kettenstand aber nicht gespeichert (%v) – die Prüfkette bricht beim nächsten Zertifikat", err)
	}
	return files, nil
}

// ChainEntry ist ein geprüftes Kettenglied.
type ChainEntry struct {
	File    string
	Seq     int
	SigOK   bool   // Signatur gültig
	LinkOK  bool   // Prev stimmt mit dem Hash des Vorgängers überein
	Problem string // leer, wenn in Ordnung
	Payload *Payload
}

// VerifyChain prüft alle Zertifikate (*.json) in dir als Prüfkette: Jede Signatur
// muss gültig sein, die laufenden Nummern müssen lückenlos sein und jeder
// Prev-Hash muss zum tatsächlichen Hash des Vorgängers passen. trustedPub kann
// leer sein (dann wird nur die eingebettete Signatur geprüft). intact ist true,
// wenn die gesamte Kette unverändert ist.
func VerifyChain(dir, trustedPub string) (entries []ChainEntry, intact bool, err error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, false, err
	}
	for _, f := range matches {
		if filepath.Base(f) == chainStateFile {
			continue
		}
		b, rerr := os.ReadFile(f)
		if rerr != nil {
			continue
		}
		var env Envelope
		if json.Unmarshal(b, &env) != nil || env.Signature == "" || len(env.Payload) == 0 {
			continue // keine Zertifikatsdatei
		}
		e := ChainEntry{File: f}
		p, _, verr := VerifyBytes(b, trustedPub)
		if verr != nil {
			e.Problem = verr.Error()
			e.Payload = p
			entries = append(entries, e)
			continue
		}
		e.SigOK = true
		e.Payload = p
		if p.Chain != nil {
			e.Seq = p.Chain.Seq
		}
		entries = append(entries, e)
	}
	// nach laufender Nummer ordnen (Zertifikate ohne Kette ans Ende)
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i].Seq, entries[j].Seq
		if a == 0 {
			return false
		}
		if b == 0 {
			return true
		}
		return a < b
	})

	intact = true
	var prevDigest string
	expectSeq := 1
	for i := range entries {
		e := &entries[i]
		if !e.SigOK {
			intact = false
			continue
		}
		if e.Payload.Chain == nil {
			e.Problem = "nicht Teil der Prüfkette"
			intact = false
			continue
		}
		if e.Seq != expectSeq {
			e.Problem = fmt.Sprintf("Lücke in der Kette: erwartet Nr. %d, gefunden Nr. %d", expectSeq, e.Seq)
			intact = false
		} else if e.Payload.Chain.Prev != prevDigest {
			if prevDigest == "" {
				e.Problem = "Vorgänger-Hash gesetzt, obwohl erstes Glied"
			} else {
				e.Problem = "Vorgänger-Hash passt nicht – Kette unterbrochen"
			}
			e.LinkOK = false
			intact = false
		} else {
			e.LinkOK = true
		}
		// Hash dieses Gliedes für den Nachfolger neu berechnen (aus den Dateibytes)
		if b, rerr := os.ReadFile(e.File); rerr == nil {
			var env Envelope
			if json.Unmarshal(b, &env) == nil {
				prevDigest = Digest(&env)
			}
		}
		expectSeq++
	}
	return entries, intact, nil
}
