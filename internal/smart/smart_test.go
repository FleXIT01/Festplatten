package smart

import (
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
)

func TestParseAndEvaluateATA(t *testing.T) {
	data := make([]byte, 512)
	th := make([]byte, 512)
	set := func(i, id, cur int, raw uint64, thr int) {
		e := data[2+12*i:]
		e[0], e[3], e[4] = byte(id), byte(cur), byte(cur)
		for k := 0; k < 6; k++ {
			e[5+k] = byte(raw >> (8 * k))
		}
		th[2+12*i], th[2+12*i+1] = byte(id), byte(thr)
	}
	set(0, 5, 100, 8, 10)    // 8 neu zugewiesene Sektoren → VORSICHT
	set(1, 9, 90, 20000, 0)  // Betriebsstunden
	set(2, 194, 60, 35, 0)   // 35 °C
	set(3, 241, 100, 1e9, 0) // LBAs geschrieben
	set(4, 197, 100, 0, 0)
	attrs := ParseATA(data, th)
	r := &Report{Attrs: attrs, HealthPct: -1, TemperatureC: -1}
	evalATA(r, &ata.Identify{LogicalSector: 512, RotationRate: 7200})
	if r.Health != "VORSICHT" || r.Reallocated != 8 || r.PowerOnHours != 20000 || r.TemperatureC != 35 || r.BytesWritten != 512e9 {
		t.Fatalf("%+v", r)
	}
	// Schwellwert unterschritten → SCHLECHT
	set(0, 5, 5, 3000, 10)
	r = &Report{Attrs: ParseATA(data, th), HealthPct: -1, TemperatureC: -1}
	evalATA(r, &ata.Identify{LogicalSector: 512})
	if r.Health != "SCHLECHT" {
		t.Fatalf("erwartet SCHLECHT, %s", r.Health)
	}
}
