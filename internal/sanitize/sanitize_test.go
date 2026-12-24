package sanitize

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
)

func init() {
	ata.SanitizeInitialWait, ata.SanitizePollInterval = time.Millisecond, time.Millisecond
}

const simSize = 4 << 20 // 4 MiB

// newSim legt ein simuliertes Laufwerk an, dessen Inhalt komplett mit Zufallsdaten
// („Altdaten“) gefüllt ist – auch der versteckte HPA-Bereich.
func newSim(t *testing.T, kind string, setup func(*ata.SimDrive)) *ata.SimDrive {
	t.Helper()
	s := ata.NewSimDrive(kind, simSize)
	if setup != nil {
		setup(s)
	}
	s.Start()
	t.Cleanup(func() { s.Close() })
	old := make([]byte, simSize)
	_, _ = rand.Read(old)
	s.SetRaw(old) // auch der versteckte Bereich (HPA/DCO) enthält Altdaten
	return s
}

func optionIDs(c *Caps) map[string]Option {
	m := map[string]Option{}
	for _, o := range c.Options {
		m[o.ID] = o
	}
	return m
}

func allBytes(b []byte, v byte) bool {
	for _, c := range b {
		if c != v {
			return false
		}
	}
	return true
}

func TestDetectATA(t *testing.T) {
	s := newSim(t, "ata", func(s *ata.SimDrive) { s.HPASectors = 16 })
	c, err := Detect(s)
	if err != nil {
		t.Fatal(err)
	}
	if c.Protocol != "ATA" {
		t.Fatalf("Protokoll %q", c.Protocol)
	}
	o := optionIDs(c)
	for _, id := range []string{"ata-sanitize-crypto", "ata-sanitize-block", "ata-sanitize-overwrite", "ata-enhanced-erase", "ata-secure-erase"} {
		if !o[id].Available || o[id].Blocked != "" {
			t.Errorf("%s nicht verfügbar: %+v", id, o[id])
		}
	}
	if c.Recommend != "ata-sanitize-crypto" {
		t.Errorf("Empfehlung %q", c.Recommend)
	}
	if c.HPA == nil || !c.HPA.HPAActive || c.HPA.NativeSectors-c.HPA.UserSectors != 16 {
		t.Fatalf("HPA nicht erkannt: %+v", c.HPA)
	}
	if h, _ := c.HPA.Describe(); !strings.Contains(h, "AKTIV") {
		t.Errorf("HPA-Beschreibung %q", h)
	}
}

func TestDetectFrozenBlocksSecurityErase(t *testing.T) {
	s := newSim(t, "ata", func(s *ata.SimDrive) { s.Frozen = true; s.SanCrypto, s.SanBlock, s.SanOverwrite = false, false, false })
	c, err := Detect(s)
	if err != nil {
		t.Fatal(err)
	}
	o := optionIDs(c)
	if !strings.Contains(o["ata-secure-erase"].Blocked, "frozen") {
		t.Fatalf("frozen nicht gemeldet: %+v", o["ata-secure-erase"])
	}
	if c.Recommend != "" {
		t.Fatalf("bei frozen darf nichts empfohlen werden, nicht %q", c.Recommend)
	}
	r := Run(s, c, "ata-secure-erase", "", 1)
	if r.Success || !strings.Contains(r.Error, "frozen") {
		t.Fatalf("Run trotz frozen: %+v", r)
	}
}

func TestATASecurityErase(t *testing.T) {
	for _, enhanced := range []bool{false, true} {
		s := newSim(t, "ata", nil)
		c, _ := Detect(s)
		m := "ata-secure-erase"
		if enhanced {
			m = "ata-enhanced-erase"
		}
		r := RunVerified(s, c, m, "", 1)
		if !r.Success {
			t.Fatalf("%s: %s", m, r.Error)
		}
		buf := make([]byte, s.Size())
		s.ReadAt(buf, 0)
		if !enhanced && !allBytes(buf, 0) {
			t.Fatalf("%s: Nutzerbereich nicht genullt", m)
		}
		if r.Unchanged != 0 || r.Checked == 0 {
			t.Fatalf("%s: Kontrolle %d/%d", m, r.Unchanged, r.Checked)
		}
		// Passwort muss danach wieder entfernt sein (Laufwerk nicht gesperrt)
		id, err := ata.IdentifyATA(s)
		if err != nil || id.Security.Enabled {
			t.Fatalf("%s: Security bleibt aktiv: %v", m, err)
		}
	}
}

func TestATASanitizeErasesHiddenArea(t *testing.T) {
	for _, m := range []string{"ata-sanitize-block", "ata-sanitize-crypto", "ata-sanitize-overwrite"} {
		s := newSim(t, "ata", func(s *ata.SimDrive) { s.HPASectors = 64 })
		before := s.Raw()
		c, _ := Detect(s)
		r := RunVerified(s, c, m, "", 1)
		if !r.Success {
			t.Fatalf("%s: %s", m, r.Error)
		}
		after := s.Raw()
		hidden := len(after) - 64*512
		// auch die HPA (letzte 64 Sektoren) muss verändert sein
		if bytes.Equal(after[hidden:], before[hidden:]) {
			t.Fatalf("%s: versteckter Bereich unverändert", m)
		}
		if m == "ata-sanitize-block" && !allBytes(after, 0) {
			t.Fatalf("%s: nicht vollständig gelöscht", m)
		}
	}
}

func TestNVMe(t *testing.T) {
	methods := []string{"nvme-sanitize-crypto", "nvme-sanitize-block", "nvme-sanitize-overwrite", "nvme-format-crypto", "nvme-format-erase"}
	for _, m := range methods {
		s := newSim(t, "nvme", nil)
		c, err := Detect(s)
		if err != nil || c.Protocol != "NVMe" {
			t.Fatalf("Detect: %v %+v", err, c)
		}
		if o := optionIDs(c)[m]; !o.Available {
			t.Skipf("%s auf dieser Plattform nicht verfügbar (%s)", m, o.Description)
		}
		r := RunVerified(s, c, m, "", 1)
		if !r.Success {
			t.Fatalf("%s: %s", m, r.Error)
		}
		if r.Checked == 0 || r.Unchanged != 0 {
			t.Fatalf("%s: Kontrolle %d/%d", m, r.Unchanged, r.Checked)
		}
	}
}

func TestNVMeUnsupportedMethod(t *testing.T) {
	s := newSim(t, "nvme", func(s *ata.SimDrive) { s.SanCrypto, s.FormatCrypto = false, false })
	c, _ := Detect(s)
	if c.Recommend == "nvme-sanitize-crypto" {
		t.Fatal("nicht unterstütztes Verfahren empfohlen")
	}
	r := Run(s, c, "nvme-sanitize-crypto", "", 1)
	if r.Success || !strings.Contains(r.Error, "nicht unterstützt") {
		t.Fatalf("erwartet Ablehnung: %+v", r)
	}
	if r := Run(s, c, "gibt-es-nicht", "", 1); r.Success {
		t.Fatal("unbekanntes Verfahren angenommen")
	}
}

// Eine Firmware, die Erfolg meldet, aber nichts löscht, muss auffliegen.
func TestLyingFirmwareDetected(t *testing.T) {
	for _, kind := range []string{"ata", "nvme"} {
		s := newSim(t, kind, func(s *ata.SimDrive) { s.Lie = true })
		c, _ := Detect(s)
		if plain := Run(s, c, "auto", "", 1); !plain.Success {
			t.Fatalf("%s: Firmware sollte Erfolg melden: %s", kind, plain.Error)
		}
		r := RunVerified(s, c, "auto", "", 1)
		if r.Success || r.Unchanged == 0 || !strings.Contains(r.Error, "NICHT gelöscht") {
			t.Fatalf("%s: lügende Firmware nicht erkannt: %+v", kind, r)
		}
	}
}

func TestRemoveHPA(t *testing.T) {
	s := newSim(t, "ata", func(s *ata.SimDrive) { s.HPASectors = 32 })
	id, _ := ata.IdentifyATA(s)
	h := CheckHPA(s, id)
	before := s.Size()
	if err := RemoveHPA(s, id, h, false); err != nil {
		t.Fatal(err)
	}
	s.Replug() // das System sieht die neue Größe erst nach dem Neuanstecken
	if s.Size() != before+32*512 {
		t.Fatalf("Größe nach HPA-Entfernung %d, erwartet %d", s.Size(), before+32*512)
	}
	id2, _ := ata.IdentifyATA(s)
	if h2 := CheckHPA(s, id2); h2.HPAActive {
		t.Fatal("HPA weiterhin aktiv")
	}
}

func TestDetectRejectsImageFiles(t *testing.T) {
	if _, err := Detect(&fileDev{}); err == nil {
		t.Fatal("Image-Datei als Laufwerk akzeptiert")
	}
}

type fileDev struct{ *ata.SimDrive }

func (*fileDev) IsFile() bool { return true }
