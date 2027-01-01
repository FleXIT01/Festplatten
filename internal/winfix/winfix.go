// Package winfix repariert ein Windows, das nicht mehr startet, vom Windows-Stick aus. Die Systemdateien ersetzen dabei
// Microsofts eigene Werkzeuge (dism, sfc, bcdboot), und zwar aus der Windows-ISO des Besitzers. fpt sucht das kaputte
// Windows, wählt die passende Ausgabe, ruft die Werkzeuge in der richtigen Reihenfolge auf und prüft das Ergebnis.
package winfix

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/sysrepair"
	"github.com/flexit01/festplatten/internal/wim"
	"github.com/flexit01/festplatten/internal/winreg"
)

// System ist ein installiertes Windows, das gerade nicht läuft.
type System struct {
	Dir     string // Wurzel, z. B. D:\
	Name    string
	Edition string
	Arch    string
	Build   int
	Patch   int  // Stand der Updates, 0 = unbekannt
	Pending bool // ein Update hängt auf halbem Weg
}

// Find sucht Windows in den genannten Ordnern (Laufwerksbuchstaben). Das Windows des Sticks selbst (X:) gehört nicht hinein.
func Find(dirs []string) (out []*System) {
	for _, d := range dirs {
		if st, err := os.Stat(filepath.Join(d, "Windows", "System32", "config")); err != nil || !st.IsDir() {
			continue
		}
		s := &System{Dir: d, Name: "Windows"}
		if st, err := os.Stat(filepath.Join(d, "Windows", "WinSxS", "pending.xml")); err == nil && !st.IsDir() {
			s.Pending = true
		}
		s.version()
		out = append(out, s)
	}
	return out
}

// version liest Ausgabe und Versionsnummer aus der Registry. Ist sie zerstört, bleiben die Felder leer.
func (s *System) version() {
	b, err := os.ReadFile(filepath.Join(s.Dir, "Windows", "System32", "config", "SOFTWARE"))
	if err != nil {
		return
	}
	h, err := winreg.Open(b)
	if err != nil {
		return
	}
	k := h.Key(`Microsoft\Windows NT\CurrentVersion`)
	if k == nil {
		return
	}
	s.Edition = k.String("EditionID")
	s.Build, _ = strconv.Atoi(k.String("CurrentBuild"))
	if u, ok := k.Uint("UBR"); ok {
		s.Patch = int(u)
	}
	lab := k.String("BuildLabEx") // z. B. 22621.1.amd64fre.ni_release.220506-1250
	for _, a := range [][2]string{{".amd64", "amd64"}, {".arm64", "arm64"}, {".x86", "386"}} {
		if strings.Contains(lab, a[0]) {
			s.Arch = a[1]
		}
	}
	if s.Build > 0 {
		v := "Windows 10"
		if s.Build >= 22000 {
			v = "Windows 11"
		}
		if strings.HasPrefix(s.Edition, "Server") {
			v = "Windows Server"
		}
		s.Name = strings.TrimSpace(fmt.Sprintf("%s %s", v, s.Edition))
	}
}

// Faults nennt beschädigte Teile, ohne die Windows nicht startet.
func (s *System) Faults(uefi bool) []string {
	return sysrepair.WinRoot{Dir: s.Dir}.KernelFaults(uefi)
}

// Runner startet ein Programm und liefert Ausgabe und Rückgabewert.
type Runner func(limit time.Duration, name string, args ...string) (out string, code int, err error)

// Repair ist ein Lauf. Source ist die Abbild-Datei auf dem Stick (install.wim, install.esd oder install.swm).
type Repair struct {
	*System
	Source string
	Images []wim.Image
	UEFI   bool
	Work   string // Ordner für Zwischendateien auf dem Laufwerk des kaputten Windows; im Setup-System ist zu wenig Platz
	// Boot gibt der Startpartition einen Laufwerksbuchstaben (S:). done nimmt ihn wieder weg.
	Boot func() (letter string, done func(), err error)
	Run  Runner
	Log  func(format string, a ...any)
}

// rebootNeeded: Erfolg, aber erst nach dem Neustart wirksam.
const rebootNeeded = 3010

var errImage = errors.New("auf dem Stick liegt kein passendes Windows")

// source liefert, woraus dism die Dateien nimmt, und die Nummer der Ausgabe darin.
func (r *Repair) source() (string, int, error) {
	m := wim.Match(r.Images, r.Edition, r.Build, r.Arch)
	if m == nil {
		return "", 0, fmt.Errorf("%w: gebraucht wird %s, Version %d", errImage, r.Name, r.Build)
	}
	kind := "WIM:"
	if strings.EqualFold(filepath.Ext(r.Source), ".esd") {
		kind = "ESD:"
	}
	return kind + r.Source + ":" + strconv.Itoa(m.Index), m.Index, nil
}

// Usable sagt, ob das Windows auf dem Stick zum kaputten passt.
func (r *Repair) Usable() error {
	_, _, err := r.source()
	return err
}

// Older: Das Windows auf dem Stick hat ältere Updates als das kaputte. Dateien, die erst ein späteres Update gebracht
// hat, fehlen dann darin, und dism kann sie nicht ersetzen.
func (r *Repair) Older() bool {
	m := wim.Match(r.Images, r.Edition, r.Build, r.Arch)
	return m != nil && m.Patch > 0 && m.Patch < r.Patch
}

// split: Auf einem Stick mit FAT32 liegt die Abbild-Datei in Teilen.
func (r *Repair) split() bool { return strings.EqualFold(filepath.Ext(r.Source), ".swm") }

// join fügt die passende Ausgabe zu einer Datei zusammen, denn mit Teilen kann dism nicht reparieren.
func (r *Repair) join(index int) (string, error) {
	whole := filepath.Join(r.Work, "windows.wim")
	r.Log("Das Windows liegt auf dem Stick in Teilen. Ich füge es auf dem Laufwerk vorübergehend zusammen.")
	err := r.tool(3*time.Hour, "dism", "/Export-Image", "/SourceImageFile:"+r.Source, "/SWMFile:"+strings.TrimSuffix(r.Source, filepath.Ext(r.Source))+"*.swm",
		"/SourceIndex:"+strconv.Itoa(index), "/DestinationImageFile:"+whole)
	return "WIM:" + whole + ":1", err
}

// startMenu legt Startdateien und Startmenü neu an.
func (r *Repair) startMenu() error {
	letter, done, err := r.Boot()
	if err != nil {
		return err
	}
	defer done()
	kind := "BIOS"
	if r.UEFI {
		kind = "UEFI"
	}
	return r.tool(10*time.Minute, "bcdboot", filepath.Join(r.Dir, "Windows"), "/s", letter, "/f", kind)
}

func (r *Repair) tool(limit time.Duration, name string, args ...string) error {
	out, code, err := r.Run(limit, name, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if code != 0 && code != rebootNeeded {
		return fmt.Errorf("%s: Fehler %d\n%s", name, code, last(out))
	}
	return nil
}

// last kürzt die Ausgabe auf die letzten Zeilen.
func last(out string) string {
	l := strings.Split(strings.TrimSpace(strings.ReplaceAll(out, "\r", "\n")), "\n")
	if len(l) > 8 {
		l = l[len(l)-8:]
	}
	return strings.Join(l, "\n")
}

// Do repariert. Die Reihenfolge ist wichtig: Erst muss das hängende Update weg, sonst verweigert dism alles Weitere; dann
// braucht sfc einen heilen Vorrat an Dateien, aus dem es ersetzt; das Startmenü kommt zuletzt.
func (r *Repair) Do() (err error) {
	src, index, err := r.source()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.Work, 0o700); err != nil {
		return err
	}
	defer func() {
		if rerr := os.RemoveAll(r.Work); err == nil {
			err = rerr
		}
	}()
	if r.split() {
		if src, err = r.join(index); err != nil {
			return err
		}
	}
	image, scratch := "/Image:"+r.Dir, "/ScratchDir:"+r.Work
	var problems []error
	if r.Pending {
		r.Log("Ein Update hängt auf halbem Weg. Windows nimmt es jetzt zurück.")
		if err := r.tool(2*time.Hour, "dism", image, "/Cleanup-Image", "/RevertPendingActions", scratch); err != nil {
			problems = append(problems, err)
		}
	}
	r.Log("Windows prüft seinen Vorrat an Systemdateien und holt Kaputtes vom Stick. Das kann über eine Stunde dauern.")
	if err := r.tool(6*time.Hour, "dism", image, "/Cleanup-Image", "/RestoreHealth", "/Source:"+src, "/LimitAccess", scratch); err != nil {
		problems = append(problems, err)
	}
	r.Log("Windows ersetzt beschädigte Systemdateien.")
	if err := r.tool(6*time.Hour, "sfc", "/scannow", "/offbootdir="+r.Dir, "/offwindir="+filepath.Join(r.Dir, "Windows")); err != nil {
		problems = append(problems, err)
	}
	r.Log("Windows legt Startdateien und Startmenü neu an.")
	if err := r.startMenu(); err != nil {
		problems = append(problems, err)
	}
	// Was zählt, ist das Ergebnis, nicht die Meldung eines Werkzeugs.
	bad := r.Faults(r.UEFI)
	if len(bad) == 0 && len(problems) == 0 {
		return nil
	}
	for _, b := range bad {
		problems = append(problems, errors.New(b))
	}
	if r.Older() {
		problems = append(problems, errors.New("das Windows auf dem Stick ist älter als das kaputte. Bitte die neueste ISO von Microsoft laden, den Stick damit neu erstellen und die Reparatur wiederholen"))
	}
	var s []string
	for _, p := range problems {
		s = append(s, p.Error())
	}
	return errors.New(strings.Join(s, "\n"))
}
