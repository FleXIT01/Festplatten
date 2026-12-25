package app

import (
	"bufio"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/smart"
)

func TestMonitorWarnings(t *testing.T) {
	th := monThresholds{MaxTemp: 55, MaxWear: 90}
	r := &smart.Report{TemperatureC: 40, Reallocated: 0, Health: "GUT", HealthPct: 100}
	s := &monSample{}
	if w := monWarnings(s, r, nil, th); len(w) != 0 {
		t.Fatalf("gesundes Laufwerk meldet %v", w)
	}
	prev := &monSample{Reallocated: 3, Uncorrect: 1, MediaErrors: 0}
	r = &smart.Report{TemperatureC: 61, Reallocated: 5, Uncorrect: 2, CRCErrors: 0, Health: "VORSICHT", HealthPct: 70,
		NVMe: &ata.NVMeSMART{PercentageUsed: 95, AvailableSpare: 5, SpareThreshold: 10, MediaErrors: big.NewInt(4)}}
	s = &monSample{MediaErrors: 4}
	w := strings.Join(monWarnings(s, r, prev, th), " | ")
	for _, want := range []string{"Temperatur 61", "gestiegen: 3 → 5", "nicht korrigierbare Fehler gestiegen", "Abnutzung 95", "Reserve-Speicher 5", "Medienfehler gestiegen: 0 → 4", "Zustand: VORSICHT"} {
		if !strings.Contains(w, want) {
			t.Errorf("fehlt %q in: %s", want, w)
		}
	}
	// gleiche Warnung mit anderer Zahl ist nicht neu, ein weiterer Anstieg schon
	nw := newWarnings([]string{"Temperatur 58 °C ≥ 55 °C", "neu zugewiesene Sektoren gestiegen: 5 → 6"},
		[]string{"Temperatur 57 °C ≥ 55 °C", "neu zugewiesene Sektoren gestiegen: 3 → 5"})
	if len(nw) != 1 || !strings.Contains(nw[0], "5 → 6") {
		t.Fatalf("neue Warnungen: %v", nw)
	}
}

func TestMonitorLastSamples(t *testing.T) {
	p := filepath.Join(t.TempDir(), "verlauf.jsonl")
	writeFile(t, p, `{"device":"/dev/sda","reallocated":1}`+"\n"+`{"device":"/dev/sdb","reallocated":7}`+"\n"+`kaputt`+"\n"+`{"device":"/dev/sda","reallocated":2}`+"\n")
	m := lastSamples(p)
	if m["/dev/sda"].Reallocated != 2 || m["/dev/sdb"].Reallocated != 7 {
		t.Fatalf("letzte Messungen falsch: %+v", m)
	}
}

// Versand gegen einen minimalen SMTP-Server (ohne TLS, ohne Anmeldung, nur lokal).
func TestMonitorSendMail(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { c.Write([]byte(s + "\r\n")) }
		say("220 test")
		var data strings.Builder
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				got <- data.String()
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					say("250 ok")
					continue
				}
				data.WriteString(line)
				continue
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				say("250 test")
			case strings.HasPrefix(cmd, "DATA"):
				inData = true
				say("354 go")
			case strings.HasPrefix(cmd, "QUIT"):
				say("221 bye")
				got <- data.String()
				return
			default:
				say("250 ok")
			}
		}
	}()
	mc := mailConfig{To: []string{"technik@example.org"}, From: "fpt@example.org", Server: ln.Addr().String()}
	body := alertBody("werkstatt-pc", map[string][]string{"/dev/sda": {"5 schwebende Sektoren"}}, map[string]monSample{"/dev/sda": {Model: "Testplatte", Health: "VORSICHT"}})
	if err := sendMail(mc, "fpt: Laufwerkswarnung", body); err != nil {
		t.Fatal(err)
	}
	msg := <-got
	for _, want := range []string{"Subject: fpt: Laufwerkswarnung", "To: technik@example.org", "5 schwebende Sektoren", "Testplatte"} {
		if !strings.Contains(msg, want) {
			t.Errorf("E-Mail ohne %q:\n%s", want, msg)
		}
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Kommt die E-Mail nicht durch, darf die Warnung nicht verloren gehen.
func TestMonitorKeepsUnsentAlerts(t *testing.T) {
	m := &monitor{logPath: filepath.Join(t.TempDir(), "v.jsonl"), th: monThresholds{MaxTemp: 40},
		prev: map[string]monSample{}, samples: map[string]monSample{}, alerts: map[string][]string{},
		mail: mailConfig{To: []string{"a@example.com"}, Server: "127.0.0.1:1"}}
	hot := &smart.Report{TemperatureC: 70, Health: "GUT", HealthPct: 100}
	m.record("/dev/x", hot)
	m.notify()
	m.record("/dev/x", hot) // unverändert, also keine neue Warnung
	if len(m.alerts["/dev/x"]) != 1 {
		t.Fatalf("offene Warnungen: %v", m.alerts)
	}
}
