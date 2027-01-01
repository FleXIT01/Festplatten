// Package app enthält die Befehle der Kommandozeile, das interaktive Menü
// und die Browser-Oberfläche.
package app

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/flexit01/festplatten/internal/fall"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/disk"
	_ "github.com/flexit01/festplatten/internal/fde" // crypt: LUKS, BitLocker
	"github.com/flexit01/festplatten/internal/fsx"
	_ "github.com/flexit01/festplatten/internal/lvm"    // lvm: (Linux LVM2, Synology SHR)
	_ "github.com/flexit01/festplatten/internal/raid"   // raid:
	_ "github.com/flexit01/festplatten/internal/spaces" // spaces: (Windows-Speicherplätze)
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/vdisk"
	_ "github.com/flexit01/festplatten/internal/vdisk" // VHD, VHDX, VMDK, QCOW2, VDI, E01
	_ "github.com/flexit01/festplatten/internal/vss"   // vss: Windows-Schattenkopien
)

func init() {
	// Kennwörter für verschlüsselte Dateisysteme (APFS/FileVault): FPT_KEY oder verdeckte Eingabe
	fsx.PasswordFunc = func(prompt string) string {
		if v := os.Getenv("FPT_KEY"); v != "" {
			return v
		}
		return ui.ReadPassword(prompt + ": ")
	}
}

// Stop wird bei Strg+C gesetzt; laufende Vorgänge beenden sich geordnet.
var Stop int32

type command struct {
	name    string
	aliases []string
	group   string
	short   string
	usage   string
	run     func(args []string) error
}

var commands []*command

func register(c *command) { commands = append(commands, c) }

func find(name string) *command {
	for _, c := range commands { // ein echter Befehlsname geht immer vor einem Alias
		if c.name == name {
			return c
		}
	}
	for _, c := range commands {
		for _, a := range c.aliases {
			if a == name {
				return c
			}
		}
	}
	return nil
}

var groupOrder = []string{"Laufwerke", "Sicher löschen", "Datenrettung", "Sichern", "Klonen & Images", "Partitionen", "Diagnose", "USB & Hersteller", "Werkzeuge"}

func usage() {
	ui.Printf("%s %s – %s\n\n", ui.Bold(fpt.AppName), fpt.Version, "Sicher löschen · Retten · Klonen · Partitionieren · Diagnose")
	ui.Printf("Aufruf: fpt <befehl> [optionen]   (ohne Befehl: interaktives Menü)\n")
	ui.Printf("Hilfe zu einem Befehl: fpt <befehl> --help\n")
	groups := map[string][]*command{}
	for _, c := range commands {
		groups[c.group] = append(groups[c.group], c)
	}
	for _, g := range groupOrder {
		cs := groups[g]
		if len(cs) == 0 {
			continue
		}
		ui.Printf("\n%s\n", ui.Blue(ui.T(g)))
		sort.SliceStable(cs, func(a, b int) bool { return false })
		for _, c := range cs {
			ui.Printf("  %-14s %s\n", c.name, c.short)
		}
	}
	ui.Printf("\nGlobale Optionen: --yes (Rückfragen bestätigen), --no-color, --json (wo unterstützt), --expect PFAD=SERIENNUMMER:GRÖSSE (nur dieses Laufwerk beschreiben), --basis DATEI (Basis einer Snapshot-Kette in einem anderen Ordner, mehrfach möglich)\n")
	ui.Printf("Strg+C bricht geordnet ab (Fortsetzung bei wipe/rescue möglich).\n")
}

// Run führt das Programm mit den Argumenten aus und liefert den Exit-Code.
func Run(args []string) int {
	if len(args) > 0 && args[0] == "__complete" { // Tab-Vervollständigung der Shell-Skripte
		return runComplete(args[1:])
	}
	activeCase = os.Getenv("FPT_FALL")
	ui.SetLang(ui.StartLang())                                  // FPT_LANG, sonst Systemsprache; Standard Deutsch (Österreich)
	disk.WriteGuard = rightsWriteGuard(os.Getenv("FPT_RIGHTS")) // Aufträge der Oberfläche mit eingeschränkten Rechten
	startMem()
	rest, err := parseGlobal(args)
	if err != nil {
		ui.Err("%v", err)
		return 2
	}
	installSignal()
	if len(rest) == 0 && (strings.Contains(strings.ToLower(filepath.Base(os.Args[0])), "gui") || startedByDoubleClick()) {
		rest = []string{"gui"} // fpt-gui bzw. Doppelklick im Explorer: grafische Oberfläche
	}
	if len(rest) == 0 {
		if err := runMenu(); err != nil {
			ui.Err("%v", err)
			return 1
		}
		return 0
	}
	if printHelpOrVersion(rest) {
		return 0
	}
	c := find(rest[0])
	if c == nil {
		ui.Err("unbekannter Befehl %q – 'fpt help' zeigt alle Befehle", rest[0])
		return 2
	}
	run := safeRun
	if activeCase != "" && c.name != "fall" && c.name != "gui" && c.name != "menu" {
		run = runInCase
	}
	if err := run(c, rest[1:]); err != nil && err != flag.ErrHelp {
		ui.Err("%v", err)
		if disk.SaysFull(err) {
			ui.Info("Das Ziellaufwerk ist voll – dort Platz schaffen oder ein größeres Laufwerk nehmen.")
		}
		if runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission) && disk.Trouble() == "" && strings.Contains(strings.ToLower(strings.Join(rest, " ")), "physicaldrive") {
			ui.Info("Windows oder ein anderes Programm hält das Laufwerk fest. Explorer-Fenster und Programme mit Dateien darauf schließen, das Laufwerk ab- und wieder anstecken und noch einmal versuchen.")
		}
		if h := fakeHint(c.name, disk.Trouble(), disk.FindInfo); h != "" && !errors.Is(err, errSuspectFake) {
			ui.Info("%s", h)
		}
		return 1
	}
	return 0
}

// fakeHint: Scheitert etwas an Lese- oder Schreibfehlern eines Sticks oder einer Karte, ist oft die Kapazität
// gefälscht. Dann brechen alle Befehle ab, und nur der Fälschungstest sagt, warum.
func fakeHint(cmd, path string, find func(string) *disk.Info) string {
	if path == "" || cmd == "fakecheck" {
		return ""
	}
	inf := find(path)
	if inf == nil || inf.System || !inf.Removable && inf.Transport != "usb" && inf.Transport != "mmc" {
		return ""
	}
	return ui.Tf("Ist das ein billiger USB-Stick oder eine Speicherkarte? Gefälschte Kapazität führt genau zu solchen Fehlern. Prüfen mit: fpt fakecheck %s", path)
}

// runInCase führt den Befehl aus und hält ihn in der aktiven Fallakte fest.
func runInCase(c *command, args []string) error {
	if _, err := fall.Load(activeCase); err != nil {
		return fmt.Errorf("Fallakte %s: %v", activeCase, err)
	}
	t0 := caseCommandStart(c.name, args)
	err := safeRun(c, args)
	if err != flag.ErrHelp {
		caseCommandEnd(c.name, t0, err)
	}
	return err
}

// parseGlobal wertet die Schalter aus, die für alle Befehle gelten, und liefert den Rest.
func parseGlobal(args []string) (rest []string, err error) {
	var bases []string
	if env := os.Getenv("FPT_BASIS"); env != "" {
		bases = filepath.SplitList(env)
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--lang" && i+1 < len(args) {
			ui.SetLang(args[i+1])
			os.Setenv("FPT_LANG", args[i+1]) // gilt auch für Unterprozesse (Rechteanforderung, GUI-Aufträge)
			i++
			continue
		}
		if strings.HasPrefix(a, "--lang=") {
			ui.SetLang(a[7:])
			os.Setenv("FPT_LANG", a[7:])
			continue
		}
		if a == "--expect" && i+1 < len(args) { // bestätigte Identität des Ziels: PFAD=SERIENNUMMER:GRÖSSE
			if _, _, err := parseExpect(args[i+1]); err != nil {
				return nil, err
			}
			os.Setenv(expectEnv, args[i+1])
			i++
			continue
		}
		if a == "--basis" && i+1 < len(args) { // Basisdatei einer Snapshot-Kette in einem anderen Ordner (mehrfach möglich)
			bases = append(bases, args[i+1])
			i++
			continue
		}
		if strings.HasPrefix(a, "--basis=") {
			bases = append(bases, a[8:])
			continue
		}
		if a == "--fall" && i+1 < len(args) { // aktive Fallakte für diesen Aufruf
			activeCase = args[i+1]
			i++
			continue
		}
		switch a {
		case "--yes", "-y", "--ja":
			ui.AssumeYes = true
		case "--no-color":
			ui.SetColor(false)
		case "--quiet":
			ui.Quiet = true
		default:
			if strings.HasPrefix(a, "-psn_") { // ältere macOS-Fassungen beim Start aus dem Finder
				continue
			}
			if a == "--json" || a == "-json" {
				ui.MessagesToStderr = true
			}
			rest = append(rest, a)
		}
	}
	if len(bases) > 0 {
		if err := vdisk.SetBases(bases); err != nil {
			return nil, err
		}
		os.Setenv("FPT_BASIS", strings.Join(bases, string(os.PathListSeparator))) // gilt auch für Unterprozesse
	}
	return rest, nil
}

// printHelpOrVersion beantwortet help und version.
func printHelpOrVersion(rest []string) bool {
	switch rest[0] {
	case "-h", "--help", "help", "hilfe":
		if len(rest) > 1 {
			if c := find(rest[1]); c != nil {
				printUsage(c)
				return true
			}
		}
		usage()
		return true
	case "-v", "--version", "version":
		ui.Printf("%s %s (%s/%s, %s)\n", fpt.AppName, fpt.Version, runtime.GOOS, runtime.GOARCH, runtime.Version())
		if src := sourceRevision(); src != "" {
			ui.Println(ui.Tf("Quellcode-Stand: %s", src))
		}
		ui.Println("Lizenz: Apache-2.0 – https://github.com/FleXIT01/Festplatten")
		return true
	}
	return false
}

// safeRun fängt unerwartete Programmfehler ab, schreibt einen Fehlerbericht
// und beendet geordnet, statt mit einem Absturz abzubrechen.
func safeRun(c *command, args []string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			stack := debug.Stack()
			name := filepath.Join(os.TempDir(), fmt.Sprintf("fpt-fehlerbericht-%d.txt", time.Now().Unix()))
			_ = os.WriteFile(name, []byte(fmt.Sprintf("fpt %s %s\nBefehl: %s %v\nFehler: %v\n\n%s", fpt.Version, runtime.GOOS, c.name, args, r, stack)), 0o644)
			err = fmt.Errorf("interner Fehler (%v) – Bericht: %s. Laufwerke wurden nicht weiter verändert.", r, name)
		}
	}()
	if longRunning[c.name] {
		// lange Aufträge: kein Ruhezustand, sonst werden USB-Laufwerke zurückgesetzt und der Auftrag bricht ab
		defer stayAwake("Festplatten-Toolkit: " + c.name)()
	}
	ui.Keep(args...)
	done := watchLost(c.name)
	finish := startRecord(c.name, args)
	err = done(c.run(args))
	finish(err)
	flushToStick(false)
	return err
}

// readsDrive: Befehle, deren Auftrag es ist, ein Laufwerk zu lesen. Oberfläche, Löschstation, Überwachung und
// Listen sehen Laufwerke dagegen auch kommen und gehen.
var readsDrive = map[string]bool{"backup": true, "bench": true, "carve": true, "check": true, "clone": true,
	"datamap": true, "dbrecover": true, "entropy": true, "findkey": true, "hex": true, "image": true, "info": true,
	"lvm": true, "photos": true, "raid": true, "rescue": true, "search": true, "slack": true, "spaces": true,
	"surface": true, "thumbs": true, "undelete": true, "unlock": true, "vss": true}

// watchLost: Wird das Laufwerk beim Lesen abgesteckt, hält der Auftrag an und endet mit einer klaren Meldung – nie
// mit einem Ergebnis, das so tut, als wäre alles gelesen worden.
func watchLost(cmd string) (done func(error) error) {
	if !readsDrive[cmd] {
		return func(err error) error { return err }
	}
	stopBefore := atomic.LoadInt32(&Stop)
	lost := disk.WatchLost(func() { atomic.StoreInt32(&Stop, 1) })
	return func(err error) error {
		p := lost()
		if p == "" {
			return err
		}
		atomic.StoreInt32(&Stop, stopBefore)
		if err != nil && (strings.Contains(err.Error(), "abgesteckt") || strings.Contains(err.Error(), "abgezogen")) {
			return err // sagt es schon, samt wie es weitergeht
		}
		return fmt.Errorf("%s ist nicht mehr erreichbar – abgesteckt oder Wackelkontakt? Der Auftrag wurde nicht fertig. Neu anstecken und noch einmal starten.", p)
	}
}

// longRunning: Befehle, während derer der Rechner nicht einschlafen darf.
var longRunning = map[string]bool{"clone": true, "image": true, "rescue": true, "wipe": true, "carve": true, "recover": true}

func printUsage(c *command) {
	ui.Printf("%s – %s\n\nAufruf: fpt %s\n", ui.Bold(c.name), c.short, ui.T(c.usage))
}

// ---------- Argument-Parsing ----------

// flags erstellt ein FlagSet mit deutscher Hilfe.
func flags(c *command) *flag.FlagSet {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.Usage = func() {
		if ui.English {
			fs.VisitAll(func(f *flag.Flag) { f.Usage = ui.T(f.Usage) })
		}
		printUsage(c)
		ui.Println("\nOptionen:")
		fs.PrintDefaults()
	}
	return fs
}

type boolFlag interface{ IsBoolFlag() bool }

// parse erlaubt Optionen und Positionsargumente in beliebiger Reihenfolge.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 && !isNumber(a) {
			name := strings.TrimLeft(a, "-")
			if j := strings.Index(name, "="); j >= 0 {
				flagArgs = append(flagArgs, a)
				continue
			}
			f := fs.Lookup(name)
			flagArgs = append(flagArgs, a)
			if f != nil {
				if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
					continue
				}
				if i+1 < len(args) {
					flagArgs = append(flagArgs, args[i+1])
					i++
				}
			}
			continue
		}
		pos = append(pos, a)
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	return pos, nil
}

func isNumber(s string) bool {
	_, err := fmt.Sscanf(s, "%d", new(int))
	return err == nil
}

func need(pos []string, n int, c *command) error {
	if len(pos) < n {
		return fmt.Errorf("zu wenige Argumente.\nAufruf: fpt %s", c.usage)
	}
	return nil
}

func printJSON(v interface{}) {
	b, _ := json.MarshalIndent(v, "", "  ")
	ui.Println(string(b))
}

func adminHint() {
	if !isAdmin() {
		switch runtime.GOOS {
		case "windows":
			ui.Warn("Keine Administratorrechte – Laufwerkszugriff wird scheitern. Eingabeaufforderung 'Als Administrator ausführen'.")
		default:
			ui.Warn("Keine Root-Rechte – Laufwerkszugriff wird scheitern. Mit sudo starten.")
		}
	}
}

func stopped() bool { return atomic.LoadInt32(&Stop) != 0 }

// openForWrite prüft Schutzregeln und öffnet ein Ziel zum Schreiben.
func openForWrite(path string, allowSystem bool, direct bool) (disk.Device, *disk.Info, error) {
	return openForWriteOpt(path, allowSystem, disk.OpenOptions{Direct: direct})
}

// openForWriteOpt: wie openForWrite, mit weiteren Öffnungsoptionen (Write/Exclusive/PrepareWrite immer gesetzt).
func openForWriteOpt(path string, allowSystem bool, o disk.OpenOptions) (disk.Device, *disk.Info, error) {
	if simEnabled(path) {
		if disk.WriteGuard != nil {
			return nil, nil, disk.WriteGuard(path)
		}
		d, inf := openSim(path)
		if err := ensureSameDrive(path, d, inf); err != nil {
			return nil, inf, err
		}
		return d, inf, nil
	}
	inf, err := checkWritable(path, allowSystem)
	if err != nil {
		return nil, inf, err
	}
	o.Write, o.Exclusive, o.PrepareWrite = true, true, true
	d, err := disk.Open(path, o)
	if err != nil {
		return nil, inf, err
	}
	if err := ensureSameDrive(path, d, inf); err != nil {
		d.Close()
		return nil, inf, err
	}
	return d, inf, nil
}

// checkWritable ergänzt die Schutzregeln von disk.CheckWritable um das Startmedium des Live-Systems:
// Der Live-Stick ist nicht eingehängt und gilt deshalb für das Betriebssystem nicht als Systemlaufwerk.
// Läuft fpt im Live-System, wird ein fpt-Live-Medium ohne --force-system nicht beschrieben.
func checkWritable(path string, allowSystem bool) (*disk.Info, error) {
	inf, err := disk.CheckWritable(path, allowSystem)
	if err != nil {
		return inf, err
	}
	if !allowSystem && runningLive() && isLiveMedium(path) {
		return inf, fmt.Errorf("%s ist ein fpt-Live-Medium – vermutlich der Stick, von dem dieses System läuft; es wird nicht beschrieben (bewusst trotzdem: --force-system)", path)
	}
	return inf, nil
}

// runningLive meldet, ob fpt im eigenen Live-System läuft (setzt das Startskript; ältere Sticks am Rechnernamen).
func runningLive() bool {
	if os.Getenv("FPT_LIVE") == "1" {
		return true
	}
	h, _ := os.Hostname()
	return h == "fpt-live"
}

func openRead(path string, direct bool) (disk.Device, error) {
	if simEnabled(path) {
		d, _ := openSim(path)
		return d, nil
	}
	return disk.Open(path, disk.OpenOptions{Direct: direct})
}

func describe(inf *disk.Info) string {
	if inf == nil {
		return "?"
	}
	return describeAs(inf, ui.T(inf.MediaType()))
}

// describeAs: wie describe, mit der Laufwerksart als Text.
func describeAs(inf *disk.Info, media string) string {
	s := inf.Path
	if inf.Size > 0 || inf.Transport != "virtual" { // bei „sicherung:…“, „raid:…“ steht die Größe erst nach dem Öffnen fest
		s += "  " + ui.SI(inf.Size)
	}
	s += "  " + media
	if inf.Model != "" && inf.Model != inf.MediaType() {
		s += "  " + inf.Model
	}
	if inf.Serial != "" {
		s += "  SN " + inf.Serial
	}
	return s
}

func listFlag(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(strings.ToLower(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// sourceRevision liefert den Git-Commit, aus dem das Programm gebaut wurde (für
// reproduzierbare Builds: dieselbe Version lässt sich bitgleich nachbauen).
func sourceRevision() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var rev, mod string
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				mod = " (mit lokalen Änderungen)"
			}
		}
	}
	if rev == "" {
		return ""
	}
	return rev + mod
}
