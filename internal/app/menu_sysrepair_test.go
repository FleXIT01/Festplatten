package app

import (
	"errors"
	"io"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// menuTyped tippt die Zeilen ins Menü und liefert, was auf dem Bildschirm stand.
func menuTyped(t *testing.T, input string, f func()) string {
	t.Helper()
	in, inw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, outw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldIn, oldOut, oldErr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = in, outw, outw
	ui.ResetInput()
	defer func() {
		os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr
		ui.ResetInput()
		ui.InputClosed = false
	}()
	got := make(chan string)
	go func() {
		b, _ := io.ReadAll(out)
		got <- string(b)
	}()
	_, _ = inw.WriteString(input)
	inw.Close()
	f()
	outw.Close()
	return <-got
}

// „System startet nicht mehr“ im Textmenü: erst untersuchen, dann fragen. Geschrieben wird nur über den Befehl selbst,
// ohne --yes und ohne --force, damit seine Rückfrage bleibt.
func TestMenuSysRepair(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("außerhalb von Linux nennt der Menüpunkt nur den Live-Stick")
	}
	if menuItems[len(menuItems)-1] != "System startet nicht mehr (Linux oder Windows untersuchen und reparieren, vom Live-Stick)" {
		t.Fatal("der neue Punkt steht nicht am Ende: keine vorhandene Nummer darf sich verschieben")
	}
	found := func(state string, sick bool) sysRepairReport {
		return sysRepairReport{Kind: "linux", Name: "Testlinux", State: state, Sick: sick}
	}
	type result struct {
		reports []sysRepairReport
		err     error
	}
	offline := result{[]sysRepairReport{{Error: "offline"}}, pkgrepo.ErrOffline}
	several := result{[]sysRepairReport{{Kind: "choice", Name: "Alpha", Part: 2}, {Kind: "choice", Name: "Beta", Part: 5}, {Error: "several"}}, errors.New("mehrere")}
	faults := result{reports: []sysRepairReport{found("faults", false)}}
	for _, c := range []struct {
		name, typed string
		results     []result // der Reihe nach je Aufruf
		want        []string // Aufrufe
		says        string
	}{
		{"Fehler, ja", "1\nx.img\nj\n\n", []result{faults, {}}, []string{"x.img", "x.img --apply"}, ""},
		{"repariert, melden", "1\nx.img\nj\nj\n\n", []result{faults, {reports: []sysRepairReport{found("repaired", false)}}, {}}, []string{"x.img", "x.img --apply", "--submit"}, ""},
		{"repariert, nicht melden", "1\nx.img\nj\n\n\n", []result{faults, {reports: []sysRepairReport{found("repaired", false)}}}, []string{"x.img", "x.img --apply"}, ""},
		{"Fehler, nein", "1\nx.img\n\n\n", []result{faults}, []string{"x.img"}, ""},
		{"alles in Ordnung", "1\nx.img\n\n", []result{{reports: []sysRepairReport{found("fine", false)}}}, []string{"x.img"}, ""},
		{"Laufwerk krank", "1\nx.img\nj\n\n", []result{{reports: []sysRepairReport{found("faults", true)}}}, []string{"x.img"}, "8"},
		{"abgelehnt", "1\nx.img\nj\n\n", []result{{[]sysRepairReport{{Error: "sealed"}}, errors.New("nein")}}, []string{"x.img"}, ""},
		{"mehrere Systeme", "1\nx.img\n5\nj\n\n", []result{several, faults, {}}, []string{"x.img", "x.img --part 5", "x.img --part 5 --apply"}, ""},
		{"ohne Internet", "1\nx.img\nj\n\n", []result{faults, offline}, []string{"x.img", "x.img --apply"}, "Netzwerk & WLAN"},
		{"zurücknehmen", "2\nx.img\n\n", []result{{}}, []string{"x.img --undo"}, ""},
		{"melden", "3\n\n", []result{{}}, []string{"--submit"}, ""},
		{"zurück", "\n", nil, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var calls []string
			old := sysRepairCommand
			defer func() { sysRepairCommand = old }()
			sysRepairCommand = func(args []string) error {
				calls = append(calls, strings.Join(args, " "))
				if len(calls) > len(c.results) {
					t.Fatalf("zu viele Aufrufe: %q", calls)
				}
				r := c.results[len(calls)-1]
				for _, rep := range r.reports {
					reportSysRepair(rep)
				}
				return r.err
			}
			shown := menuTyped(t, c.typed, menuSysRepair)
			if !reflect.DeepEqual(calls, c.want) {
				t.Errorf("Aufrufe %q, erwartet %q", calls, c.want)
			}
			if c.says != "" && !strings.Contains(shown, c.says) {
				t.Errorf("Hinweis %q fehlt:\n%s", c.says, shown)
			}
		})
	}
}
