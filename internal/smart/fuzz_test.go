package smart

import (
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
)

func FuzzParse(f *testing.F) {
	f.Add(make([]byte, 512), make([]byte, 512))
	f.Fuzz(func(t *testing.T, a, b []byte) {
		if len(a) < 512 || len(b) < 512 {
			return
		}
		r := &Report{Attrs: ParseATA(a, b), HealthPct: -1}
		id := ata.ParseIdentify(a)
		evalATA(r, id)
		ata.ParseNVMeSMART(b)
	})
}
