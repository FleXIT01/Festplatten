package app

import (
	"math/rand"
	"strings"
	"testing"
	"unicode/utf16"
)

// Text im Slack: echte Texte (UTF-8, UTF-16) werden gefunden, Zufallsbytes (komprimierte Reste)
// liefern so gut wie keine Scheinfunde.
func TestSlackTexts(t *testing.T) {
	b := make([]byte, 3000)
	rand.New(rand.NewSource(1)).Read(b)
	copy(b[100:], "Überweisung an Müller GmbH, IBAN AT12 3456")
	u := utf16.Encode([]rune("Kennwort Sommer2024"))
	for i, c := range u {
		b[1001+2*i], b[1002+2*i] = byte(c), byte(c>>8)
	}
	got := slackTexts(b, 8)
	var all []string
	for _, x := range got {
		all = append(all, x.s)
	}
	j := strings.Join(all, " | ")
	for _, w := range []string{"Überweisung an Müller GmbH, IBAN AT12 3456", "Kennwort Sommer2024"} {
		if !strings.Contains(j, w) {
			t.Errorf("%q nicht gefunden: %s", w, j)
		}
	}
	// Scheinfunde in 64 MiB Zufall
	r := rand.New(rand.NewSource(2))
	buf := make([]byte, 1<<20)
	false := 0
	for i := 0; i < 64; i++ {
		r.Read(buf)
		false += len(slackTexts(buf, 8))
	}
	t.Logf("Scheinfunde in 64 MiB Zufall: %d", false)
	if false > 16 { // gemessen: 4

		t.Fatalf("%d Scheinfunde in 64 MiB Zufall", false)
	}
}
