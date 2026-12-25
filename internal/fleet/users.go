package fleet

// Benutzerkonten der Zentrale 2.0: Rollen, Kunden (Mandanten), Kennwort (Argon2id), optionaler
// zweiter Faktor (TOTP, RFC 6238) und API-Schlüssel. Die alten Zugangsschlüssel gelten weiter.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/crypt"
)

// Rollen
const (
	RoleAdmin  = "verwaltung" // alles, auch Benutzer, Webhooks, Protokoll
	RoleTech   = "techniker"  // ansehen, melden, Aufträge anlegen
	RoleRead   = "lesen"      // nur ansehen und exportieren
	RoleReport = "melden"     // nur Zertifikate und Fortschritt melden (Melde-Adresse)
)

// Roles sind die Rollen, die Benutzer haben können.
var Roles = []string{RoleAdmin, RoleTech, RoleRead}

// Principal ist der angemeldete Benutzer bzw. Zugang einer Anfrage.
type Principal struct {
	Name      string   `json:"name"`
	Role      string   `json:"rolle"`
	Customers []string `json:"kunden,omitempty"` // leer = alle Kunden
	Kind      string   `json:"art"`              // benutzer, schluessel, zugang, sitzung
}

// Can meldet, ob die Rolle eine Aktion darf.
func (p *Principal) Can(action string) bool {
	if p == nil {
		return false
	}
	switch action {
	case "ansehen":
		return p.Role == RoleAdmin || p.Role == RoleTech || p.Role == RoleRead
	case "melden":
		return p.Role == RoleAdmin || p.Role == RoleTech || p.Role == RoleReport
	case "auftrag":
		return p.Role == RoleAdmin || p.Role == RoleTech
	case "verwalten":
		return p.Role == RoleAdmin
	}
	return false
}

// AllCustomers meldet, ob der Zugang alle Kunden sieht.
func (p *Principal) AllCustomers() bool { return p != nil && len(p.Customers) == 0 }

// SeesCustomer meldet, ob ein Kunde für den Zugang sichtbar ist.
func (p *Principal) SeesCustomer(c string) bool {
	if p == nil {
		return false
	}
	if len(p.Customers) == 0 {
		return true
	}
	for _, x := range p.Customers {
		if strings.EqualFold(x, c) {
			return true
		}
	}
	return false
}

// User ist ein Benutzerkonto (benutzer.json).
type User struct {
	Name      string    `json:"name"`
	Role      string    `json:"rolle"`
	Customers []string  `json:"kunden,omitempty"`
	Password  string    `json:"kennwort,omitempty"`       // argon2id$t$m$p$salz$hash (Base64)
	TOTP      string    `json:"zweiter_faktor,omitempty"` // Base32-Geheimnis
	APIHash   string    `json:"api_schluessel,omitempty"` // SHA-256 des API-Schlüssels
	Created   time.Time `json:"angelegt"`
	Disabled  bool      `json:"gesperrt,omitempty"`
}

const userFile = "benutzer.json"

var safeUser = safeName

// Users liefert alle Benutzer (bei jeder Anfrage neu gelesen: Änderungen gelten sofort).
func (s *Server) Users() []User {
	var us []User
	if b, err := os.ReadFile(filepath.Join(s.Dir, userFile)); err == nil {
		_ = json.Unmarshal(b, &us)
	}
	sort.Slice(us, func(i, j int) bool { return us[i].Name < us[j].Name })
	return us
}

// User liefert einen Benutzer.
func (s *Server) User(name string) (User, bool) {
	for _, u := range s.Users() {
		if strings.EqualFold(u.Name, name) {
			return u, true
		}
	}
	return User{}, false
}

func (s *Server) saveUsers(us []User) error {
	b, _ := json.MarshalIndent(us, "", "  ")
	return atomicfile.Write(filepath.Join(s.Dir, userFile), b, 0o600)
}

// UserChange beschreibt eine Änderung an einem Benutzer (leere Felder bleiben).
type UserChange struct {
	Role        string
	Customers   []string
	SetCustomer bool // Customers übernehmen (auch leer = alle)
	Password    string
	NewTOTP     bool // neues Geheimnis für den zweiten Faktor
	NoTOTP      bool
	NewAPIKey   bool
	Disable     *bool
}

// UserResult enthält einmalig angezeigte Geheimnisse.
type UserResult struct {
	User    User
	TOTPURI string // otpauth://… für die Code-App
	APIKey  string
	Created bool
}

// SetUser legt einen Benutzer an oder ändert ihn.
func (s *Server) SetUser(name string, ch UserChange, by string) (*UserResult, error) {
	name = strings.TrimSpace(name)
	if !safeUser.MatchString(name) || strings.EqualFold(name, "zentrale") {
		return nil, errors.New("Benutzername: 1–40 Buchstaben, Ziffern, Leerzeichen, . _ -")
	}
	if ch.Role != "" && !validRole(ch.Role) {
		return nil, fmt.Errorf("Rolle %q unbekannt – %s", ch.Role, strings.Join(Roles, ", "))
	}
	for _, c := range ch.Customers {
		if !safeName.MatchString(c) {
			return nil, fmt.Errorf("Kunde %q: 1–40 Buchstaben, Ziffern, Leerzeichen, . _ -", c)
		}
	}
	if ch.Password != "" && len([]rune(ch.Password)) < 10 {
		return nil, errors.New("Kennwort zu kurz – mindestens 10 Zeichen")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	us := s.Users()
	idx := -1
	for i, u := range us {
		if strings.EqualFold(u.Name, name) {
			idx = i
		}
	}
	res := &UserResult{}
	if idx < 0 {
		if ch.Role == "" {
			return nil, errors.New("neuer Benutzer: Rolle angeben (--rolle " + strings.Join(Roles, "|") + ")")
		}
		if ch.Password == "" && !ch.NewAPIKey {
			return nil, errors.New("neuer Benutzer: Kennwort oder API-Schlüssel nötig")
		}
		us = append(us, User{Name: name, Created: time.Now().UTC()})
		idx, res.Created = len(us)-1, true
	}
	u := &us[idx]
	var what []string
	if ch.Role != "" && ch.Role != u.Role {
		if u.Role == RoleAdmin && ch.Role != RoleAdmin && countAdmins(us) == 1 {
			return nil, errors.New("das ist der letzte Benutzer mit Rolle „verwaltung“ – zuerst einen anderen anlegen")
		}
		u.Role = ch.Role
		what = append(what, "Rolle "+ch.Role)
	}
	if ch.SetCustomer {
		u.Customers = ch.Customers
		if len(ch.Customers) == 0 {
			what = append(what, "Kunden: alle")
		} else {
			what = append(what, "Kunden: "+strings.Join(ch.Customers, ", "))
		}
	}
	if ch.Password != "" {
		u.Password = hashPassword(ch.Password)
		what = append(what, "Kennwort gesetzt")
	}
	if ch.NewTOTP {
		sec := make([]byte, 20)
		_, _ = rand.Read(sec)
		u.TOTP = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sec)
		res.TOTPURI = fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=%s", url.PathEscape("fpt Zentrale:"+u.Name), u.TOTP, url.QueryEscape("fpt Zentrale"))
		what = append(what, "zweiter Faktor eingerichtet")
	}
	if ch.NoTOTP && u.TOTP != "" {
		u.TOTP = ""
		what = append(what, "zweiter Faktor entfernt")
	}
	if ch.NewAPIKey {
		k := make([]byte, 24)
		_, _ = rand.Read(k)
		res.APIKey = "fptk_" + hex.EncodeToString(k)
		h := sha256.Sum256([]byte(res.APIKey))
		u.APIHash = hex.EncodeToString(h[:])
		what = append(what, "neuer API-Schlüssel")
	}
	if ch.Disable != nil && *ch.Disable != u.Disabled {
		if *ch.Disable && u.Role == RoleAdmin && countAdmins(us) == 1 {
			return nil, errors.New("der letzte Benutzer mit Rolle „verwaltung“ kann nicht gesperrt werden")
		}
		u.Disabled = *ch.Disable
		if u.Disabled {
			what = append(what, "gesperrt")
			s.dropSessions(u.Name)
		} else {
			what = append(what, "entsperrt")
		}
	}
	if err := s.saveUsers(us); err != nil {
		return nil, err
	}
	act := "benutzer.geaendert"
	if res.Created {
		act = "benutzer.angelegt"
	}
	s.audit(by, act, u.Name, strings.Join(what, "; "), "")
	res.User = *u
	return res, nil
}

func countAdmins(us []User) int {
	n := 0
	for _, u := range us {
		if u.Role == RoleAdmin && !u.Disabled {
			n++
		}
	}
	return n
}

func validRole(r string) bool {
	for _, x := range Roles {
		if x == r {
			return true
		}
	}
	return false
}

// RemoveUser löscht einen Benutzer.
func (s *Server) RemoveUser(name, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	us := s.Users()
	for i, u := range us {
		if strings.EqualFold(u.Name, name) {
			if u.Role == RoleAdmin && countAdmins(us) == 1 && len(us) > 1 {
				return errors.New("das ist der letzte Benutzer mit Rolle „verwaltung“ – zuerst einen anderen anlegen")
			}
			us = append(us[:i], us[i+1:]...)
			if err := s.saveUsers(us); err != nil {
				return err
			}
			s.dropSessions(u.Name)
			s.audit(by, "benutzer.entfernt", u.Name, "", "")
			return nil
		}
	}
	return fmt.Errorf("Benutzer %q gibt es nicht", name)
}

// ---------- Kennwort (Argon2id) ----------

const pwT, pwM, pwP = 2, 19 * 1024, 1 // OWASP-Empfehlung für Argon2id

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	h, _ := crypt.Argon2(crypt.Argon2id, []byte(pw), salt, pwT, pwM, pwP, 32)
	e := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("argon2id$%d$%d$%d$%s$%s", pwT, pwM, pwP, e(salt), e(h))
}

func checkPassword(stored, pw string) bool {
	f := strings.Split(stored, "$")
	if len(f) != 6 || f[0] != "argon2id" {
		return false
	}
	var t, m, p uint32
	if _, err := fmt.Sscan(f[1]+" "+f[2]+" "+f[3], &t, &m, &p); err != nil || t == 0 || t > 10 || m < 8 || m > 64*1024 || p == 0 || p > 16 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(f[4])
	want, err2 := base64.RawStdEncoding.DecodeString(f[5])
	if err1 != nil || err2 != nil || len(want) == 0 || len(want) > 64 {
		return false
	}
	got, err := crypt.Argon2(crypt.Argon2id, []byte(pw), salt, t, m, p, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// ---------- zweiter Faktor (TOTP) ----------

func totpCode(secret string, t time.Time) (string, bool) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimRight(secret, "=")))
	if err != nil || len(key) == 0 {
		return "", false
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(t.Unix()/30))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	o := sum[len(sum)-1] & 0xf
	v := binary.BigEndian.Uint32(sum[o:o+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1000000), true
}

// checkTOTP prüft einen Code (±30 s Uhrabweichung).
func checkTOTP(secret, code string, now time.Time) bool {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return false
	}
	ok := false
	for _, d := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		if c, good := totpCode(secret, now.Add(d)); good && subtle.ConstantTimeCompare([]byte(c), []byte(code)) == 1 {
			ok = true
		}
	}
	return ok
}

// ---------- Sitzungen ----------

type session struct {
	user    string
	expires time.Time
}

type sessionStore struct {
	mu   sync.Mutex
	m    map[string]session
	fail map[string][]time.Time // fehlgeschlagene Anmeldungen je Adresse
}

const sessionTTL = 12 * time.Hour

func (s *Server) sessions() *sessionStore {
	s.sessOnce.Do(func() { s.sess = &sessionStore{m: map[string]session{}, fail: map[string][]time.Time{}} })
	return s.sess
}

func (s *Server) newSession(user string) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	st := s.sessions()
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	for k, v := range st.m {
		if now.After(v.expires) {
			delete(st.m, k)
		}
	}
	st.m[id] = session{user: user, expires: now.Add(sessionTTL)}
	return id
}

func (s *Server) sessionUser(id string) (string, bool) {
	st := s.sessions()
	st.mu.Lock()
	defer st.mu.Unlock()
	v, ok := st.m[id]
	if !ok || time.Now().After(v.expires) {
		delete(st.m, id)
		return "", false
	}
	return v.user, true
}

func (s *Server) endSession(id string) {
	st := s.sessions()
	st.mu.Lock()
	delete(st.m, id)
	st.mu.Unlock()
}

func (s *Server) dropSessions(user string) {
	st := s.sessions()
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, v := range st.m {
		if strings.EqualFold(v.user, user) {
			delete(st.m, k)
		}
	}
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// throttled meldet, ob von dieser Adresse zu viele Fehlversuche kamen (5 in 10 Minuten).
func (s *Server) throttled(ip string) bool {
	st := s.sessions()
	st.mu.Lock()
	defer st.mu.Unlock()
	var keep []time.Time
	for _, t := range st.fail[ip] {
		if time.Since(t) < 10*time.Minute {
			keep = append(keep, t)
		}
	}
	st.fail[ip] = keep
	return len(keep) >= 5
}

func (s *Server) failed(ip string) {
	st := s.sessions()
	st.mu.Lock()
	st.fail[ip] = append(st.fail[ip], time.Now())
	if len(st.fail) > 10000 { // Speicher begrenzen
		st.fail = map[string][]time.Time{ip: st.fail[ip]}
	}
	st.mu.Unlock()
}

// Login prüft Benutzer, Kennwort und (falls eingerichtet) den zweiten Faktor.
func (s *Server) Login(name, pw, code, ip string) (string, error) {
	if s.throttled(ip) {
		s.audit(name, "anmeldung.gesperrt", name, "zu viele Fehlversuche", ip)
		return "", errors.New("zu viele Fehlversuche – in 10 Minuten noch einmal versuchen")
	}
	u, ok := s.User(name)
	if !ok || u.Disabled || u.Password == "" || !checkPassword(u.Password, pw) {
		if !ok { // gleich lange rechnen, damit nicht erkennbar ist, ob es den Benutzer gibt
			checkPassword(dummyHash(), pw)
		}
		s.failed(ip)
		s.audit(name, "anmeldung.fehlgeschlagen", name, "", ip)
		return "", errors.New("Benutzername oder Kennwort falsch")
	}
	if u.TOTP != "" && !checkTOTP(u.TOTP, code, time.Now()) {
		s.failed(ip)
		s.audit(u.Name, "anmeldung.fehlgeschlagen", u.Name, "Code der Code-App falsch", ip)
		return "", errors.New("Code der Code-App fehlt oder ist falsch")
	}
	s.audit(u.Name, "anmeldung", u.Name, "", ip)
	return s.newSession(u.Name), nil
}

var dummy struct {
	once sync.Once
	hash string
}

// dummyHash wird erst bei Bedarf berechnet: Argon2 dauert absichtlich lange und würde sonst jeden Start von fpt
// bremsen, auch ohne Zentrale.
func dummyHash() string {
	dummy.once.Do(func() { dummy.hash = hashPassword("nicht-vorhanden-0000") })
	return dummy.hash
}

// principal ermittelt, wer eine Anfrage stellt: Sitzung, API-Schlüssel eines Benutzers,
// Hauptschlüssel der Zentrale, benannter Zugang oder Melde-Schlüssel.
func (s *Server) principal(r *http.Request) *Principal {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if name, ok := s.sessionUser(c.Value); ok {
			if u, ok := s.User(name); ok && !u.Disabled {
				return &Principal{Name: u.Name, Role: u.Role, Customers: u.Customers, Kind: "sitzung"}
			}
		}
	}
	t := r.Header.Get("X-FPT-Token")
	if a := r.Header.Get("Authorization"); t == "" && strings.HasPrefix(a, "Bearer ") {
		t = strings.TrimSpace(a[7:])
	}
	if t == "" {
		t = r.URL.Query().Get("t")
	}
	if t == "" {
		if c, err := r.Cookie("fpt_zentrale"); err == nil {
			t = c.Value
		}
	}
	if t == "" {
		return nil
	}
	if strings.HasPrefix(t, "fptk_") {
		h := sha256.Sum256([]byte(t))
		hx := hex.EncodeToString(h[:])
		for _, u := range s.Users() {
			if u.APIHash != "" && !u.Disabled && subtle.ConstantTimeCompare([]byte(hx), []byte(u.APIHash)) == 1 {
				return &Principal{Name: u.Name, Role: u.Role, Customers: u.Customers, Kind: "schluessel"}
			}
		}
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) == 1 {
		return &Principal{Name: "zentrale", Role: RoleAdmin, Kind: "zugang"}
	}
	for name, tok := range s.Accesses() {
		if subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1 {
			// Zugänge aus Version 2.x: melden und ansehen wie bisher (Rolle Techniker, alle Kunden)
			return &Principal{Name: name, Role: RoleTech, Kind: "zugang"}
		}
	}
	if s.ReportToken != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.ReportToken)) == 1 {
		return &Principal{Name: "zentrale", Role: RoleReport, Kind: "zugang"}
	}
	return nil
}

const sessionCookie = "fpt_sitzung"
