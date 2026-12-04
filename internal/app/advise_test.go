package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/smart"
)

func adviceFor(t *testing.T, args ...string) []advice {
	t.Helper()
	code, out := runFpt(t, append([]string{"advise"}, append(args, "--json")...)...)
	if code != 0 {
		t.Fatalf("advise %v: Exit %d\n%s", args, code, out)
	}
	var a []advice
	if err := json.Unmarshal([]byte(out[strings.Index(out, "["):]), &a); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return a
}

func adviceHas(a []advice, level, text string) bool {
	for _, x := range a {
		if x.Level == level && strings.Contains(x.Text+" "+x.Cmd, text) {
			return true
		}
	}
	return false
}

// Aus dem simulierten SMART die passende Vorgehensweise: sterbende Platte → sofort Abbild, direkt lesen,
// Verbotsliste; Kabelfehler → Kabel tauschen; verschlissene NVMe → jetzt kopieren; gesund → direkt suchen.
func TestRescueAdvisor(t *testing.T) {
	a := adviceFor(t, "sim:ata:hdd:pending:adv1")
	if a[0].Level != "DRINGEND" || !adviceHas(a, "DRINGEND", "--fs-first") || !adviceHas(a, "WICHTIG", "--direct") || !adviceHas(a, "HINWEIS", "kein chkdsk") {
		t.Fatalf("sterbende Platte: %+v", a)
	}
	if adviceHas(a, "OK", "") {
		t.Fatalf("sterbende Platte als unauffällig: %+v", a)
	}
	if a := adviceFor(t, "sim:ata:hdd:crc:adv2"); !adviceHas(a, "WICHTIG", "Kabel") || adviceHas(a, "DRINGEND", "") {
		t.Fatalf("CRC-Fehler: %+v", a)
	}
	if a := adviceFor(t, "sim:nvme:worn:adv3"); a[0].Level != "DRINGEND" || !adviceHas(a, "DRINGEND", "Nur-Lese-Modus") || !adviceHas(a, "HINWEIS", "TRIM") {
		t.Fatalf("verschlissene NVMe: %+v", a)
	}
	if a := adviceFor(t, "sim:ata:hdd:hot:adv4"); !adviceHas(a, "WICHTIG", "61 °C") {
		t.Fatalf("Temperatur: %+v", a)
	}
	if a := adviceFor(t, "sim:ata:hdd:adv5"); len(a) != 1 || a[0].Level != "OK" {
		t.Fatalf("gesunde Platte: %+v", a)
	}
	// Klicken: Laufwerk nicht weiter ansprechen, Labor.
	if a := adviceFor(t, "sim:ata:hdd:adv6", "--noise", "klicken"); a[0].Level != "STOPP" || !adviceHas(a, "STOPP", "Reinraum") {
		t.Fatalf("Klicken: %+v", a)
	}
}

// Mit Rettungskarte: offen → fortsetzen; vollständig → mit dem Abbild weiterarbeiten;
// viele verstreute Fehler bei wenig Fortschritt → schwacher Kopf, Labor.
func TestRescueAdvisorMap(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, m *rescue.Map) string {
		p := filepath.Join(dir, name)
		if err := m.Save(p, "test"); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const size = 64 << 20
	half := rescue.NewMap(size)
	half.Set(0, size/2, rescue.Finished)
	half.Set(size/2, 1<<20, rescue.BadSector)
	if a := adviceFor(t, "sim:ata:hdd:adv7", "--map", write("half.map", half)); !adviceHas(a, "HINWEIS", "fortsetzen") || !adviceHas(a, "HINWEIS", "--reverse") {
		t.Fatalf("halbe Rettung: %+v", a)
	}
	full := rescue.NewMap(size)
	full.Set(0, size, rescue.Finished)
	if a := adviceFor(t, "sim:ata:hdd:adv8", "--map", write("full.map", full)); !adviceHas(a, "OK", "vollständig gerettet") {
		t.Fatalf("volle Rettung: %+v", a)
	}
	head := rescue.NewMap(size)
	for i := int64(0); i < 2000; i++ {
		pos := i * (size / 2000)
		head.Set(pos, 4096, rescue.BadSector)
		if i%5 == 0 {
			head.Set(pos+4096, 4096, rescue.Finished)
		}
	}
	if a := adviceFor(t, "sim:ata:hdd:adv9", "--map", write("kopf.map", head)); !adviceHas(a, "DRINGEND", "Lesekopf") {
		t.Fatalf("schwacher Kopf: %+v", a)
	}
}

// Unlesbares SMART über USB: Adapter als Ursache nennen und vorsichtig vorgehen.
func TestRescueAdvisorNoSmart(t *testing.T) {
	a := adviseRescue(adviceInput{Path: "/dev/sdz", Info: &disk.Info{Transport: "usb", RotationalKnown: true, Rotational: true}, SmartErr: fmt.Errorf("nicht unterstützt")})
	if !adviceHas(a, "WICHTIG", "USB-Adapter") || !adviceHas(a, "WICHTIG", "fpt rescue /dev/sdz") {
		t.Fatalf("%+v", a)
	}
	a = adviseRescue(adviceInput{Path: "/dev/sdz", Info: &disk.Info{Transport: "sata", RotationalKnown: true, Rotational: true}, Smart: &smart.Report{Health: "GUT"}})
	if len(a) != 1 || a[0].Level != "OK" {
		t.Fatalf("%+v", a)
	}
}
