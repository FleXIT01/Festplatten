// Package fall führt eine Fallakte mit lückenlosem Protokoll (Chain of Custody):
// jeder Eintrag enthält den SHA-256 des vorherigen (Hash-Kette) – nachträgliches
// Ändern, Löschen oder Einfügen fällt beim Prüfen auf. Beim Abschluss wird der
// Endstand mit dem Ed25519-Schlüssel von fpt signiert.
//
// Ordner einer Fallakte:
//
//	fall.json        Fallangaben
//	protokoll.jsonl  ein Eintrag je Zeile, verkettet
//	abschluss.json   Signatur über den Endstand (nach „abschließen“)
package fall

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/flock"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Case sind die Fallangaben.
type Case struct {
	ID          string    `json:"aktenzeichen"`
	Title       string    `json:"titel,omitempty"`
	Examiner    string    `json:"bearbeiter,omitempty"`
	Org         string    `json:"organisation,omitempty"`
	Description string    `json:"beschreibung,omitempty"`
	Created     time.Time `json:"angelegt"`
}

// Entry ist ein Protokolleintrag.
type Entry struct {
	Seq  int               `json:"nr"`
	Time time.Time         `json:"zeit"`
	Type string            `json:"art"` // fall, beweis, uebergabe, notiz, befehl, ergebnis, datei, abschluss
	User string            `json:"benutzer"`
	Host string            `json:"rechner"`
	Text string            `json:"text"`
	Data map[string]string `json:"daten,omitempty"`
	Prev string            `json:"vorher"`
	Hash string            `json:"hash,omitempty"`
}

// Seal ist die Abschluss-Signatur.
type Seal struct {
	LastHash  string    `json:"letzter_hash"`
	Entries   int       `json:"eintraege"`
	CaseHash  string    `json:"fall_json_sha256"`
	Time      time.Time `json:"zeit"`
	PublicKey string    `json:"public_key"`
	Signature string    `json:"signatur"`
}

const (
	caseFile  = "fall.json"
	logFile   = "protokoll.jsonl"
	sealFile  = "abschluss.json"
	genesisID = "0000000000000000000000000000000000000000000000000000000000000000"
)

var mu sync.Mutex

func (e Entry) computeHash() string {
	e.Hash = ""
	b, _ := json.Marshal(e)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func who() (string, string) {
	u := os.Getenv("FPT_OPERATOR")
	if u == "" {
		if cu, err := user.Current(); err == nil {
			u = cu.Username
		}
	}
	h, _ := os.Hostname()
	return u, h
}

// Create legt eine neue Fallakte an.
func Create(dir string, c Case) error {
	if c.ID == "" {
		return errors.New("Aktenzeichen fehlt")
	}
	if _, err := os.Stat(filepath.Join(dir, caseFile)); err == nil {
		return fmt.Errorf("in %s gibt es bereits eine Fallakte", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	c.Created = time.Now()
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := atomicfile.Write(filepath.Join(dir, caseFile), b, 0o644); err != nil {
		return err
	}
	s := sha256.Sum256(b)
	return Append(dir, "fall", "Fallakte angelegt: "+c.ID, map[string]string{"fall_json_sha256": hex.EncodeToString(s[:]), "titel": c.Title, "bearbeiter": c.Examiner})
}

// Load liest die Fallangaben.
func Load(dir string) (*Case, error) {
	b, err := os.ReadFile(filepath.Join(dir, caseFile))
	if err != nil {
		return nil, fmt.Errorf("keine Fallakte in %s", dir)
	}
	var c Case
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// Sealed meldet, ob die Akte abgeschlossen ist (danach keine Einträge mehr).
func Sealed(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, sealFile))
	return err == nil
}

// lockCase sperrt die Akte prozessübergreifend: Letztes Glied lesen, anhängen und (beim Abschluss)
// versiegeln laufen als Einheit – auch wenn mehrere fpt-Prozesse gleichzeitig Vermerke schreiben.
func lockCase(dir string) (func(), error) {
	mu.Lock()
	unlock, err := flock.Lock(filepath.Join(dir, ".fpt-akte.lock"))
	if err != nil {
		mu.Unlock()
		return nil, err
	}
	return func() { unlock(); mu.Unlock() }, nil
}

// Append hängt einen Eintrag an das Protokoll an.
func Append(dir, typ, text string, data map[string]string) error {
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	unlock, err := lockCase(dir)
	if err != nil {
		return err
	}
	defer unlock()
	return appendLocked(dir, typ, text, data)
}

func appendLocked(dir, typ, text string, data map[string]string) error {
	if Sealed(dir) {
		return errors.New("Fallakte ist abgeschlossen – keine weiteren Einträge möglich")
	}
	entries, _, err := read(dir)
	if err != nil {
		return err
	}
	prev, seq := genesisID, 1
	if n := len(entries); n > 0 {
		prev, seq = entries[n-1].Hash, entries[n-1].Seq+1
	}
	u, h := who()
	e := Entry{Seq: seq, Time: time.Now().UTC().Truncate(time.Millisecond), Type: typ, User: u, Host: h, Text: text, Data: data, Prev: prev}
	e.Hash = e.computeHash()
	b, _ := json.Marshal(e)
	f, err := os.OpenFile(filepath.Join(dir, logFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func read(dir string) ([]Entry, []string, error) {
	f, err := os.Open(filepath.Join(dir, logFile))
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var out []Entry
	var raw []string
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		if s := strings.TrimSpace(line); s != "" {
			var e Entry
			if json.Unmarshal([]byte(s), &e) != nil {
				return nil, nil, fmt.Errorf("Protokollzeile %d unlesbar", len(out)+1)
			}
			out = append(out, e)
			raw = append(raw, s)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return out, raw, nil
}

// Result ist das Ergebnis der Prüfung.
type Result struct {
	Case     *Case
	Entries  []Entry
	Problems []string
	Sealed   bool
	SealOK   bool
	Seal     *Seal
}

// OK meldet eine unversehrte Akte.
func (r *Result) OK() bool { return len(r.Problems) == 0 }

// Verify prüft Hash-Kette, Reihenfolge, Fallangaben und ggf. die Abschluss-Signatur.
func Verify(dir string) (*Result, error) {
	c, err := Load(dir)
	if err != nil {
		return nil, err
	}
	entries, _, err := read(dir)
	if err != nil {
		return &Result{Case: c, Problems: []string{err.Error()}}, nil
	}
	res := &Result{Case: c, Entries: entries}
	prev := genesisID
	var last time.Time
	for i, e := range entries {
		if e.Seq != i+1 {
			res.Problems = append(res.Problems, fmt.Sprintf("Eintrag %d: Nummer %d – Eintrag fehlt oder wurde eingefügt", i+1, e.Seq))
		}
		if e.Prev != prev {
			res.Problems = append(res.Problems, fmt.Sprintf("Eintrag %d: Verkettung unterbrochen (vorheriger Eintrag verändert oder entfernt)", e.Seq))
		}
		if h := e.computeHash(); h != e.Hash {
			res.Problems = append(res.Problems, fmt.Sprintf("Eintrag %d: Inhalt nachträglich verändert", e.Seq))
		}
		if e.Time.Before(last) {
			res.Problems = append(res.Problems, fmt.Sprintf("Eintrag %d: Zeit liegt vor dem vorherigen Eintrag", e.Seq))
		}
		last, prev = e.Time, e.Hash
	}
	if len(entries) > 0 && entries[0].Type == "fall" {
		if b, err := os.ReadFile(filepath.Join(dir, caseFile)); err == nil {
			s := sha256.Sum256(b)
			if want := entries[0].Data["fall_json_sha256"]; want != "" && want != hex.EncodeToString(s[:]) {
				res.Problems = append(res.Problems, "fall.json wurde nach dem Anlegen verändert")
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, sealFile)); err == nil {
		res.Sealed = true
		var s Seal
		if json.Unmarshal(b, &s) != nil {
			res.Problems = append(res.Problems, "Abschluss-Signatur unlesbar")
			return res, nil
		}
		res.Seal = &s
		pub, _ := hex.DecodeString(s.PublicKey)
		sig, _ := hex.DecodeString(s.Signature)
		if len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, sealMessage(s), sig) {
			res.SealOK = true
		} else {
			res.Problems = append(res.Problems, "Abschluss-Signatur ungültig")
		}
		if s.LastHash != prev || s.Entries != len(entries) {
			res.Problems = append(res.Problems, "Protokoll wurde nach dem Abschluss verändert oder ergänzt")
		}
	}
	return res, nil
}

func sealMessage(s Seal) []byte {
	return []byte(fmt.Sprintf("fpt-fallakte|%s|%d|%s|%s", s.LastHash, s.Entries, s.CaseHash, s.Time.UTC().Format(time.RFC3339Nano)))
}

// Close schließt die Akte ab: letzter Eintrag + Ed25519-Signatur über den Endstand.
func Close(dir string, key ed25519.PrivateKey) (*Seal, error) {
	unlock, err := lockCase(dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if Sealed(dir) {
		return nil, errors.New("Fallakte ist bereits abgeschlossen")
	}
	if r, err := Verify(dir); err != nil {
		return nil, err
	} else if !r.OK() {
		return nil, fmt.Errorf("Fallakte ist nicht unversehrt: %s", strings.Join(r.Problems, "; "))
	}
	if err := appendLocked(dir, "abschluss", "Fallakte abgeschlossen", nil); err != nil {
		return nil, err
	}
	entries, _, err := read(dir)
	if err != nil {
		return nil, err
	}
	cb, _ := os.ReadFile(filepath.Join(dir, caseFile))
	ch := sha256.Sum256(cb)
	s := Seal{LastHash: entries[len(entries)-1].Hash, Entries: len(entries), CaseHash: hex.EncodeToString(ch[:]), Time: time.Now().UTC(),
		PublicKey: hex.EncodeToString(key.Public().(ed25519.PublicKey))}
	s.Signature = hex.EncodeToString(ed25519.Sign(key, sealMessage(s)))
	b, _ := json.MarshalIndent(s, "", "  ")
	return &s, atomicfile.Write(filepath.Join(dir, sealFile), b, 0o444)
}

// FileHash berechnet SHA-256 einer Datei (für Einträge über erzeugte Dateien).
func FileHash(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// RenderHTML erzeugt einen druckbaren Bericht.
func RenderHTML(r *Result) string {
	esc := func(s string) string {
		return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
	}
	var b bytes.Buffer
	c := r.Case
	status := `<b style="color:#1a7f37">UNVERSEHRT</b> – Hash-Kette lückenlos`
	if !r.OK() {
		status = `<b style="color:#cf222e">VERÄNDERT / BESCHÄDIGT</b><ul>`
		for _, p := range r.Problems {
			status += "<li>" + esc(p) + "</li>"
		}
		status += "</ul>"
	}
	seal := "nicht abgeschlossen (Einträge weiterhin möglich)"
	if r.Sealed && r.Seal != nil {
		seal = fmt.Sprintf("abgeschlossen am %s, Signatur %s (Schlüssel %s…)", r.Seal.Time.Local().Format("02.01.2006 15:04:05"),
			map[bool]string{true: "gültig", false: "UNGÜLTIG"}[r.SealOK], esc(r.Seal.PublicKey[:16]))
	}
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="de-AT"><head><meta charset="utf-8"><title>Fallakte %s</title>
<style>body{font:14px/1.45 system-ui,sans-serif;margin:32px;color:#1f2328}h1{margin:0 0 4px}table{border-collapse:collapse;width:100%%;margin-top:14px}
td,th{border-bottom:1px solid #d0d7de;padding:6px 8px;text-align:left;vertical-align:top}th{background:#f6f8fa}.m{font-family:ui-monospace,monospace;font-size:12px;word-break:break-all}
.kv td:first-child{width:180px;color:#57606a}@media print{body{margin:10mm}}</style></head><body>
<h1>Fallakte %s</h1><div>%s</div>
<table class="kv"><tr><td>Bearbeiter</td><td>%s</td></tr><tr><td>Organisation</td><td>%s</td></tr><tr><td>Beschreibung</td><td>%s</td></tr>
<tr><td>Angelegt</td><td>%s</td></tr><tr><td>Einträge</td><td>%d</td></tr><tr><td>Prüfung</td><td>%s</td></tr><tr><td>Abschluss</td><td>%s</td></tr></table>
<h2>Protokoll</h2><table><tr><th>Nr</th><th>Zeit (UTC)</th><th>Art</th><th>Benutzer@Rechner</th><th>Vorgang</th></tr>`,
		esc(c.ID), esc(c.ID), esc(c.Title), esc(c.Examiner), esc(c.Org), esc(c.Description), c.Created.Local().Format("02.01.2006 15:04:05"), len(r.Entries), status, seal)
	for _, e := range r.Entries {
		var d strings.Builder
		for _, k := range sortedKeys(e.Data) {
			if e.Data[k] != "" {
				fmt.Fprintf(&d, `<div class="m">%s: %s</div>`, esc(k), esc(e.Data[k]))
			}
		}
		fmt.Fprintf(&b, `<tr><td>%d</td><td>%s</td><td>%s</td><td>%s@%s</td><td>%s%s<div class="m" style="color:#8c959f">#%s</div></td></tr>`,
			e.Seq, e.Time.Format("2006-01-02 15:04:05.000"), esc(e.Type), esc(e.User), esc(e.Host), esc(e.Text), d.String(), e.Hash[:16])
	}
	b.WriteString(`</table><p style="color:#57606a;font-size:12px">Erstellt mit dem Festplatten-Toolkit (fpt). Jeder Eintrag enthält den SHA-256 des vorherigen; prüfen mit <code>fpt fall pruefen ORDNER</code>.</p></body></html>`)
	return b.String()
}

func sortedKeys(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	for i := 1; i < len(k); i++ {
		for j := i; j > 0 && k[j] < k[j-1]; j-- {
			k[j], k[j-1] = k[j-1], k[j]
		}
	}
	return k
}
