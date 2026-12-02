package app

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/smart"
)

// monThresholds sind die Warnschwellen der Laufwerksüberwachung.
type monThresholds struct {
	MaxTemp    int   // °C, ab hier warnen (0 = aus)
	MaxRealloc int64 // neu zugewiesene Sektoren: warnen, wenn mehr als das (jeder Anstieg warnt immer)
	MaxPending int64 // schwebende Sektoren: warnen, wenn mehr als das
	MaxWear    int   // NVMe „Percentage Used“ in %, ab hier warnen (0 = aus)
	MinHealth  int   // Gesamtbewertung in %, darunter warnen (0 = aus)
}

// monWarnings bewertet eine Messung gegen Schwellen und die vorige Messung desselben Laufwerks.
func monWarnings(s *monSample, r *smart.Report, prev *monSample, th monThresholds) []string {
	var w []string
	if th.MaxTemp > 0 && r.TemperatureC >= th.MaxTemp {
		w = append(w, fmt.Sprintf("Temperatur %d °C ≥ %d °C", r.TemperatureC, th.MaxTemp))
	}
	if r.Pending > th.MaxPending {
		w = append(w, fmt.Sprintf("%d schwebende Sektoren", r.Pending))
	}
	switch {
	case prev != nil && r.Reallocated > prev.Reallocated:
		w = append(w, fmt.Sprintf("neu zugewiesene Sektoren gestiegen: %d → %d", prev.Reallocated, r.Reallocated))
	case r.Reallocated > th.MaxRealloc:
		w = append(w, fmt.Sprintf("%d neu zugewiesene (defekte) Sektoren", r.Reallocated))
	}
	if prev != nil && r.Uncorrect > prev.Uncorrect {
		w = append(w, fmt.Sprintf("nicht korrigierbare Fehler gestiegen: %d → %d", prev.Uncorrect, r.Uncorrect))
	}
	if prev != nil && r.CRCErrors > prev.CRCErrors {
		w = append(w, fmt.Sprintf("Übertragungsfehler (CRC) gestiegen: %d → %d – Kabel/Anschluss prüfen", prev.CRCErrors, r.CRCErrors))
	}
	if n := r.NVMe; n != nil {
		if th.MaxWear > 0 && n.PercentageUsed >= th.MaxWear {
			w = append(w, fmt.Sprintf("SSD-Abnutzung %d %% ≥ %d %%", n.PercentageUsed, th.MaxWear))
		}
		if n.SpareThreshold > 0 && n.AvailableSpare < n.SpareThreshold {
			w = append(w, fmt.Sprintf("Reserve-Speicher %d %% unter der Herstellergrenze %d %%", n.AvailableSpare, n.SpareThreshold))
		}
		if prev != nil && s.MediaErrors > prev.MediaErrors {
			w = append(w, fmt.Sprintf("Medienfehler gestiegen: %d → %d", prev.MediaErrors, s.MediaErrors))
		}
		if n.CriticalWarning != 0 {
			w = append(w, fmt.Sprintf("kritische Warnung der SSD (Code %#x)", n.CriticalWarning))
		}
	}
	if th.MinHealth > 0 && r.HealthPct >= 0 && r.HealthPct < th.MinHealth {
		w = append(w, fmt.Sprintf("Gesamtzustand %d %% < %d %%", r.HealthPct, th.MinHealth))
	}
	if r.Health != "" && r.Health != "GUT" && r.Health != "UNBEKANNT" {
		w = append(w, "Zustand: "+r.Health)
	}
	return w
}

// newWarnings liefert die Warnungen, die bei der vorigen Messung noch nicht bestanden – nur dafür wird
// eine E-Mail geschickt (sonst käme bei jeder Messung dieselbe Nachricht).
func newWarnings(cur, prev []string) []string {
	old := map[string]bool{}
	for _, p := range prev {
		old[warnKey(p)] = true
	}
	var out []string
	for _, c := range cur {
		if !old[warnKey(c)] {
			out = append(out, c)
		}
	}
	return out
}

// warnKey fasst gleichartige Warnungen zusammen (Zahlen weglassen: „Temperatur 56 °C“ = „Temperatur 57 °C“),
// außer bei „gestiegen“ – jeder weitere Anstieg ist neu.
func warnKey(s string) string {
	if strings.Contains(s, "gestiegen") {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < '0' || r > '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// lastSamples liest die jeweils letzte Messung je Laufwerk aus der Verlaufsdatei – damit Vergleiche
// auch bei Einzelmessungen per Zeitplan (--once) funktionieren.
func lastSamples(path string) map[string]monSample {
	out := map[string]monSample{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var s monSample
		if json.Unmarshal(sc.Bytes(), &s) == nil && s.Device != "" {
			out[s.Device] = s
		}
	}
	return out
}

// mailConfig: Versand von Warnungen per E-Mail. Benutzer und Kennwort nur aus der Umgebung
// (FPT_SMTP_USER, FPT_SMTP_PASSWORD) – nie auf der Befehlszeile, wo andere sie sehen könnten.
type mailConfig struct {
	To         []string
	From       string
	Server     string // host:port; 465 = TLS von Anfang an, sonst STARTTLS wenn angeboten
	User, Pass string
}

func (m mailConfig) enabled() bool { return len(m.To) > 0 && m.Server != "" }

func sendMail(m mailConfig, subject, body string) error {
	host, port, err := net.SplitHostPort(m.Server)
	if err != nil {
		return fmt.Errorf("SMTP-Server %q: %v (Form HOST:PORT)", m.Server, err)
	}
	from := m.From
	if from == "" {
		from = "fpt@" + hostnameOr("localhost")
	}
	var hdr strings.Builder
	fmt.Fprintf(&hdr, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n",
		from, strings.Join(m.To, ", "), mimeWord(subject), time.Now().Format(time.RFC1123Z))
	msg := []byte(hdr.String() + strings.ReplaceAll(body, "\n", "\r\n"))

	var c *smtp.Client
	if port == "465" {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 20 * time.Second}, "tcp", m.Server, &tls.Config{ServerName: host})
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, host); err != nil {
			return err
		}
	} else {
		conn, err := net.DialTimeout("tcp", m.Server, 20*time.Second)
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, host); err != nil {
			return err
		}
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
				c.Close()
				return err
			}
		}
	}
	defer c.Close()
	if m.User != "" {
		// PlainAuth verweigert unverschlüsselte Verbindungen außer zu localhost – gewollt.
		if err := c.Auth(smtp.PlainAuth("", m.User, m.Pass, host)); err != nil {
			return fmt.Errorf("Anmeldung am SMTP-Server: %v", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, to := range m.To {
		if err := c.Rcpt(to); err != nil {
			return fmt.Errorf("Empfänger %s: %v", to, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// mimeWord kodiert einen Betreff mit Umlauten (RFC 2047).
func mimeWord(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?utf-8?b?" + b64(s) + "?="
		}
	}
	return s
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func hostnameOr(def string) string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return def
}

// alertBody baut den Text einer Warn-E-Mail.
func alertBody(host string, items map[string][]string, samples map[string]monSample) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Festplatten-Toolkit – Laufwerksüberwachung auf %s\n\n", host)
	var devs []string
	for d := range items {
		devs = append(devs, d)
	}
	sort.Strings(devs)
	for _, d := range devs {
		s := samples[d]
		fmt.Fprintf(&b, "%s  %s\n", d, s.Model)
		for _, w := range items[d] {
			fmt.Fprintf(&b, "  ⚠ %s\n", w)
		}
		fmt.Fprintf(&b, "  Zustand %s, %d °C, Betriebsstunden %d\n\n", s.Health, s.Temperature, s.PowerOnH)
	}
	b.WriteString("Empfehlung: wichtige Daten jetzt sichern. Verlauf: fpt monitor --log …\n")
	return b.String()
}
