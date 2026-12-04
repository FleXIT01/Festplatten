package tsa_test

import (
	"os"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/tsa"
)

// Gegen öffentliche Zeitstempeldienste (nur mit FPT_TSA_ONLINE=1; es wird nur ein Hash gesendet).
func TestPublicTSA(t *testing.T) {
	if os.Getenv("FPT_TSA_ONLINE") == "" {
		t.Skip("FPT_TSA_ONLINE=1 setzen")
	}
	for _, url := range strings.Fields("http://timestamp.digicert.com https://freetsa.org/tsr http://timestamp.sectigo.com") {
		_, inf, err := tsa.Stamp(url, []byte("fpt Zeitstempel-Probe"), nil)
		if err != nil {
			t.Errorf("%s: %v", url, err)
			continue
		}
		t.Logf("%s: %s, %s, vertrauenswürdig=%v %s", url, inf.Time, inf.Signer, inf.Trusted, inf.TrustErr)
	}
}
