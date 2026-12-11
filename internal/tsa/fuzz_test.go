package tsa_test

import (
	"testing"

	"github.com/flexit01/festplatten/internal/tsa"
	"github.com/flexit01/festplatten/internal/tsa/tsatest"
)

// FuzzVerify: Zeitstempel-Antworten kommen von einem Dienst im Netz bzw. aus einer Zertifikatsdatei.
// Beliebige oder veränderte Antworten dürfen nicht abstürzen und nie als gültig für fremde Daten gelten.
func FuzzVerify(f *testing.F) {
	a := tsatest.New()
	defer a.Close()
	data := []byte(`{"payload":"Löschzertifikat"}`)
	resp, _, err := tsa.Stamp(a.URL(), data, nil)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(resp, false)
	f.Add(resp[:len(resp)/2], false)
	f.Add([]byte{0x30, 0x84, 0xff, 0xff, 0xff, 0xff}, true)
	f.Add([]byte{}, false)
	roots := a.Roots()
	f.Fuzz(func(t *testing.T, r []byte, other bool) {
		d := data
		if other {
			d = []byte("andere Daten")
		}
		inf, err := tsa.Verify(r, d, roots)
		if err != nil {
			return
		}
		if inf == nil {
			t.Fatal("gültig ohne Angaben")
		}
		if other {
			t.Fatal("Zeitstempel für andere Daten als gültig akzeptiert")
		}
	})
}
