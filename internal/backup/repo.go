// Package backup: Sicherungsordner mit blockweiser Deduplizierung. Jeder Stand ist eine vollständige
// Sicherung eines Laufwerks (oder einer Partition), gespeichert werden aber nur Blöcke, die es im Ordner
// noch nicht gibt. Blöcke sind komprimiert und auf Wunsch verschlüsselt (AES-256-GCM, Schlüssel aus dem
// Kennwort per Argon2id). Ein Stand lässt sich als nur lesbares Laufwerk öffnen (Schema „sicherung:“) –
// damit funktionieren Zurückspielen, Dateien herausholen und Export (VHDX) mit den vorhandenen Befehlen.
//
// Aufbau des Ordners:
//
//	fpt-sicherung.json          Einstellungen (Format, Blockgröße, Verschlüsselung)
//	daten/ab/abcdef…            Blöcke (Name = Prüfsumme des Inhalts)
//	staende/JJJJMMTT-hhmmss-ID.stand   Stände (komprimiertes JSON, ggf. verschlüsselt)
//	sperre                      Sperre gegen gleichzeitige Läufe
//
// Robust gegen Abbruch: Blöcke werden erst unter vorläufigem Namen geschrieben, gesichert (fsync) und dann
// umbenannt; der Stand selbst wird zuletzt geschrieben. Ein abgebrochener Lauf hinterlässt höchstens
// unbenutzte Blöcke – der nächste Lauf verwendet sie wieder, „aufräumen“ entfernt übrige.
package backup

import (
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/crypt"
)

const (
	ConfigName   = "fpt-sicherung.json"
	formatV1     = 1
	DefaultChunk = 4 << 20
	// Blockkennungen im Stand: frei (nicht gesichert, beim Zurückspielen übersprungen) bzw. Nullen
	// (belegter Bereich voller Nullen – beim Zurückspielen geschrieben).
	FreeID = ""
	ZeroID = "0"
)

// ErrPassword: Kennwort fehlt oder ist falsch.
var ErrPassword = errors.New("Kennwort falsch oder fehlt (FPT_KEY)")

// Config steht unverschlüsselt im Ordner.
type Config struct {
	Format     int     `json:"format"`
	ID         string  `json:"id"`
	ChunkSize  int     `json:"chunk_size"`
	Compressed bool    `json:"compressed"`
	Encryption *EncCfg `json:"encryption,omitempty"`
	Created    string  `json:"created"`
}

// EncCfg: Parameter der Schlüsselableitung; Check beweist das richtige Kennwort.
type EncCfg struct {
	KDF     string `json:"kdf"` // argon2id
	Salt    []byte `json:"salt"`
	Time    uint32 `json:"time"`
	MemKiB  uint32 `json:"mem_kib"`
	Threads uint32 `json:"threads"`
	Check   []byte `json:"check"`
}

// Repo ist ein geöffneter Sicherungsordner.
type Repo struct {
	Dir   string
	Cfg   Config
	aead  cipher.AEAD
	idKey []byte // HMAC-Schlüssel für Blocknamen (verschlüsselt: Inhalt nicht am Namen erkennbar)
	known sync.Map
}

// IsRepo meldet, ob dir ein Sicherungsordner ist.
func IsRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ConfigName))
	return err == nil
}

// kdfParams: Argon2id mit 64 MiB, 3 Durchgängen – auch auf schwachen Rechnern in ~1 s.
var kdfTime, kdfMem uint32 = 3, 64 << 10

// Init legt einen neuen Sicherungsordner an. password leer = unverschlüsselt.
func Init(dir string, password string, chunk int) (*Repo, error) {
	if chunk <= 0 {
		chunk = DefaultChunk
	}
	if chunk%4096 != 0 || chunk > 64<<20 {
		return nil, fmt.Errorf("Blockgröße muss ein Vielfaches von 4 KiB und höchstens 64 MiB sein")
	}
	if IsRepo(dir) {
		return nil, fmt.Errorf("%s ist bereits ein Sicherungsordner", dir)
	}
	if err := os.MkdirAll(filepath.Join(dir, "daten"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "staende"), 0o755); err != nil {
		return nil, err
	}
	id := make([]byte, 8)
	rand.Read(id)
	cfg := Config{Format: formatV1, ID: hex.EncodeToString(id), ChunkSize: chunk, Compressed: true, Created: nowUTC()}
	r := &Repo{Dir: dir, Cfg: cfg}
	if password != "" {
		salt := make([]byte, 16)
		rand.Read(salt)
		e := &EncCfg{KDF: "argon2id", Salt: salt, Time: kdfTime, MemKiB: kdfMem, Threads: 4}
		if err := r.setKey(password, e); err != nil {
			return nil, err
		}
		chk, err := r.seal([]byte("fpt-sicherung-ok"), []byte("check"))
		if err != nil {
			return nil, err
		}
		e.Check = chk
		r.Cfg.Encryption = e
	}
	b, _ := json.MarshalIndent(r.Cfg, "", "  ")
	if err := atomicfile.Write(filepath.Join(dir, ConfigName), b, 0o644); err != nil {
		return nil, err
	}
	return r, nil
}

// Open öffnet einen vorhandenen Sicherungsordner.
func Open(dir string, password string) (*Repo, error) {
	b, err := os.ReadFile(filepath.Join(dir, ConfigName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%s ist kein Sicherungsordner (%s fehlt)", dir, ConfigName)
		}
		return nil, err
	}
	r := &Repo{Dir: dir}
	if err := json.Unmarshal(b, &r.Cfg); err != nil {
		return nil, fmt.Errorf("%s beschädigt: %v", ConfigName, err)
	}
	if r.Cfg.Format != formatV1 {
		return nil, fmt.Errorf("Sicherungsformat %d wird von dieser fpt-Version nicht unterstützt – fpt aktualisieren", r.Cfg.Format)
	}
	if r.Cfg.ChunkSize <= 0 || r.Cfg.ChunkSize > 64<<20 || r.Cfg.ChunkSize%4096 != 0 {
		return nil, fmt.Errorf("%s beschädigt: ungültige Blockgröße", ConfigName)
	}
	if e := r.Cfg.Encryption; e != nil {
		if password == "" {
			return nil, ErrPassword
		}
		if e.KDF != "argon2id" || e.MemKiB > 4<<20 || e.Time > 100 || e.Threads == 0 || e.Threads > 64 {
			return nil, fmt.Errorf("%s: unbekannte Schlüsselableitung", ConfigName)
		}
		if err := r.setKey(password, e); err != nil {
			return nil, err
		}
		if pt, err := r.open(e.Check, []byte("check")); err != nil || string(pt) != "fpt-sicherung-ok" {
			return nil, ErrPassword
		}
	}
	return r, nil
}

// Encrypted meldet, ob der Ordner verschlüsselt ist.
func (r *Repo) Encrypted() bool { return r.aead != nil }

func (r *Repo) setKey(password string, e *EncCfg) error {
	k, err := crypt.Argon2(crypt.Argon2id, []byte(password), e.Salt, e.Time, e.MemKiB, e.Threads, 64)
	if err != nil {
		return err
	}
	c, err := aes.NewCipher(k[:32])
	if err != nil {
		return err
	}
	r.aead, err = cipher.NewGCM(c)
	r.idKey = k[32:]
	return err
}

func (r *Repo) seal(pt, aad []byte) ([]byte, error) {
	nonce := make([]byte, r.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return r.aead.Seal(nonce, nonce, pt, aad), nil
}

func (r *Repo) open(ct, aad []byte) ([]byte, error) {
	n := r.aead.NonceSize()
	if len(ct) < n+r.aead.Overhead() {
		return nil, errors.New("zu kurz")
	}
	return r.aead.Open(nil, ct[:n], ct[n:], aad)
}

// ChunkID liefert den Namen eines Blocks (Prüfsumme bzw. HMAC bei Verschlüsselung).
func (r *Repo) ChunkID(b []byte) string {
	if r.idKey != nil {
		m := hmac.New(sha256.New, r.idKey)
		m.Write(b)
		return hex.EncodeToString(m.Sum(nil))
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func validID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (r *Repo) chunkPath(id string) string {
	return filepath.Join(r.Dir, "daten", id[:2], id)
}

// Has meldet, ob ein Block schon im Ordner liegt.
func (r *Repo) Has(id string) bool {
	if _, ok := r.known.Load(id); ok {
		return true
	}
	if _, err := os.Stat(r.chunkPath(id)); err == nil {
		r.known.Store(id, struct{}{})
		return true
	}
	return false
}

// LoadIndex liest einmal alle vorhandenen Blocknamen (schneller als einzelne Abfragen).
func (r *Repo) LoadIndex() (int, error) {
	n := 0
	err := r.walkChunks(func(id, _ string) error {
		r.known.Store(id, struct{}{})
		n++
		return nil
	})
	return n, err
}

func (r *Repo) walkChunks(f func(id, path string) error) error {
	dirs, err := os.ReadDir(filepath.Join(r.Dir, "daten"))
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if !d.IsDir() || len(d.Name()) != 2 {
			continue
		}
		es, err := os.ReadDir(filepath.Join(r.Dir, "daten", d.Name()))
		if err != nil {
			return err
		}
		for _, e := range es {
			if validID(e.Name()) {
				if err := f(e.Name(), filepath.Join(r.Dir, "daten", d.Name(), e.Name())); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Put speichert einen Block (falls neu). Liefert, ob er neu war, und die gespeicherte Größe.
func (r *Repo) Put(id string, b []byte) (bool, int, error) {
	if r.Has(id) {
		return false, 0, nil
	}
	buf := packBufs.Get().(*packBuf)
	defer packBufs.Put(buf) // erst nach dem Schreiben: blob zeigt ohne Verschlüsselung in diesen Speicher
	blob, err := r.encode(id, b, buf)
	if err != nil {
		return false, 0, err
	}
	p := r.chunkPath(id)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false, 0, err
	}
	if err := atomicfile.Write(p, blob, 0o644); err != nil {
		return false, 0, err
	}
	r.known.Store(id, struct{}{})
	return true, len(blob), nil
}

// packBuf ist der Arbeitsspeicher zum Packen eines Blocks. Er wird wiederverwendet: Für jeden Block neuen
// Speicher anzulegen und beim Wachsen umzukopieren kostet sonst spürbar Zeit.
type packBuf struct {
	w   *flate.Writer
	out bytes.Buffer
}

var packBufs = sync.Pool{New: func() interface{} { return new(packBuf) }}

// Blockformat: 1 Byte Art (0 = roh, 1 = deflate), dann Inhalt; bei Verschlüsselung alles mit AES-GCM
// (zusätzliche Daten: Blockname – ein vertauschter Block fällt auf). Das Ergebnis gilt nur, bis p wieder
// benutzt wird.
func (r *Repo) encode(id string, b []byte, p *packBuf) ([]byte, error) {
	p.out.Reset()
	p.out.Grow(len(b) + len(b)/128 + 64) // auch nicht Packbares passt, ohne umzuziehen
	packed := false
	if r.Cfg.Compressed {
		p.out.WriteByte(1)
		if p.w == nil {
			p.w, _ = flate.NewWriter(&p.out, flate.BestSpeed)
		} else {
			p.w.Reset(&p.out)
		}
		p.w.Write(b) // in einen bytes.Buffer: keine Fehler
		p.w.Close()
		packed = p.out.Len() < len(b)*15/16
	}
	if !packed {
		p.out.Reset()
		p.out.WriteByte(0)
		p.out.Write(b)
	}
	if r.aead != nil {
		return r.seal(p.out.Bytes(), []byte(id))
	}
	return p.out.Bytes(), nil
}

// Get liest einen Block und prüft ihn gegen seinen Namen.
func (r *Repo) Get(id string, max int) ([]byte, error) {
	if !validID(id) {
		return nil, fmt.Errorf("ungültiger Blockname %q", id)
	}
	blob, err := os.ReadFile(r.chunkPath(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("Block %s… fehlt im Sicherungsordner", id[:12])
		}
		return nil, err
	}
	if r.aead != nil {
		if blob, err = r.open(blob, []byte(id)); err != nil {
			return nil, fmt.Errorf("Block %s… beschädigt (Entschlüsselung fehlgeschlagen)", id[:12])
		}
	}
	if len(blob) < 1 {
		return nil, fmt.Errorf("Block %s… beschädigt (leer)", id[:12])
	}
	var b []byte
	switch blob[0] {
	case 0:
		b = blob[1:]
	case 1:
		z := flate.NewReader(bytes.NewReader(blob[1:]))
		b, err = io.ReadAll(io.LimitReader(z, int64(max)+1))
		z.Close()
		if err != nil {
			return nil, fmt.Errorf("Block %s… beschädigt (%v)", id[:12], err)
		}
	default:
		return nil, fmt.Errorf("Block %s… beschädigt (unbekannte Art %d)", id[:12], blob[0])
	}
	if len(b) > max {
		return nil, fmt.Errorf("Block %s… beschädigt (zu groß)", id[:12])
	}
	if r.ChunkID(b) != id {
		return nil, fmt.Errorf("Block %s… beschädigt (Prüfsumme stimmt nicht)", id[:12])
	}
	return b, nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync() // unter Windows nicht möglich – dort genügt das Umbenennen
		d.Close()
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// cleanTemp entfernt vorläufige Dateien abgebrochener Läufe.
func (r *Repo) cleanTemp() {
	_ = filepath.Walk(r.Dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && strings.Contains(fi.Name(), ".tmp") {
			os.Remove(p)
		}
		return nil
	})
}
