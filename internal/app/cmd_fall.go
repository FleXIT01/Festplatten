package app

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/fall"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "fall", aliases: []string{"case", "akte", "fallakte"}, group: "Datenrettung",
		short: "Fallakte mit lückenlosem, fälschungssicherem Protokoll (Chain of Custody)",
		usage: `fall neu ORDNER --az AKTENZEICHEN [--titel T] [--bearbeiter B] [--org O] [--beschreibung X]
       fall beweis ORDNER --nr B-01 --beschreibung "USB-Stick, blau" [--seriennr S] [--zustand "versiegelt"]
       fall uebergabe ORDNER --nr B-01 --von NAME --an NAME [--grund G]
       fall notiz ORDNER TEXT …                 freier Vermerk
       fall datei ORDNER DATEI …                Dateien mit SHA-256 ins Protokoll aufnehmen
       fall zeigen ORDNER | fall pruefen ORDNER | fall bericht ORDNER [--html DATEI]
       fall abschliessen ORDNER                 letzter Eintrag + Signatur (danach unveränderlich)
       Aktive Fallakte: fpt --fall ORDNER BEFEHL …  (oder FPT_FALL=ORDNER) – jeder Befehl wird
       mit Beginn, Ende, Ergebnis und Hashwerten erzeugter Abbilder/Zertifikate protokolliert.`, run: cmdFall})
}

// activeCase ist die Fallakte, in die Befehle protokolliert werden ("" = keine).
var activeCase string

// caseLog protokolliert in die aktive Fallakte (Fehler werden gemeldet, brechen aber nichts ab).
func caseLog(typ, text string, data map[string]string) {
	if activeCase == "" {
		return
	}
	if err := fall.Append(activeCase, typ, text, data); err != nil {
		ui.Warn("Fallakte: %v", err)
	}
}

// caseFile protokolliert eine erzeugte Datei mit SHA-256.
func caseFile(text, path string, extra map[string]string) {
	if activeCase == "" {
		return
	}
	h, n, err := fall.FileHash(path)
	data := map[string]string{"datei": path}
	for k, v := range extra {
		data[k] = v
	}
	if err == nil {
		data["sha256"], data["groesse"] = h, fmt.Sprint(n)
	} else {
		data["fehler"] = err.Error()
	}
	caseLog("datei", text, data)
}

func cmdFall(args []string) error {
	c := find("fall")
	fs := flags(c)
	az := fs.String("az", "", "Aktenzeichen / Fallnummer")
	titel := fs.String("titel", "", "Titel")
	bearb := fs.String("bearbeiter", os.Getenv("FPT_OPERATOR"), "Bearbeiter")
	org := fs.String("org", os.Getenv("FPT_ORG"), "Organisation")
	beschr := fs.String("beschreibung", "", "Beschreibung")
	nr := fs.String("nr", "", "Beweismittelnummer")
	sn := fs.String("seriennr", "", "Seriennummer des Beweismittels")
	zustand := fs.String("zustand", "", "Zustand (z. B. versiegelt, beschädigt)")
	von := fs.String("von", "", "übergeben von")
	an := fs.String("an", "", "übergeben an")
	grund := fs.String("grund", "", "Anlass der Übergabe")
	htmlOut := fs.String("html", "", "Bericht als HTML-Datei (Standard: ORDNER/bericht.html)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 2 {
		printUsage(c)
		return fmt.Errorf("Unterbefehl und Ordner angeben")
	}
	dir := pos[1]
	switch pos[0] {
	case "neu", "new", "anlegen":
		if err := fall.Create(dir, fall.Case{ID: *az, Title: *titel, Examiner: *bearb, Org: *org, Description: *beschr}); err != nil {
			return err
		}
		ui.OK("Fallakte %s angelegt in %s", *az, dir)
		ui.Info("Befehle protokollieren: fpt --fall %s BEFEHL …  (oder FPT_FALL=%s)", dir, dir)
	case "beweis", "evidence":
		if *nr == "" {
			return fmt.Errorf("--nr fehlt")
		}
		if err := fall.Append(dir, "beweis", "Beweismittel "+*nr+" erfasst: "+*beschr,
			map[string]string{"nr": *nr, "beschreibung": *beschr, "seriennr": *sn, "zustand": *zustand}); err != nil {
			return err
		}
		ui.OK("Beweismittel %s erfasst", *nr)
	case "uebergabe", "übergabe", "transfer":
		if *nr == "" || *von == "" || *an == "" {
			return fmt.Errorf("--nr, --von und --an angeben")
		}
		if err := fall.Append(dir, "uebergabe", fmt.Sprintf("Beweismittel %s übergeben von %s an %s", *nr, *von, *an),
			map[string]string{"nr": *nr, "von": *von, "an": *an, "grund": *grund, "zustand": *zustand}); err != nil {
			return err
		}
		ui.OK("Übergabe protokolliert")
	case "notiz", "note":
		if len(pos) < 3 {
			return fmt.Errorf("Text fehlt")
		}
		if err := fall.Append(dir, "notiz", strings.Join(pos[2:], " "), nil); err != nil {
			return err
		}
		ui.OK("Vermerk protokolliert")
	case "datei", "file":
		if len(pos) < 3 {
			return fmt.Errorf("Datei(en) angeben")
		}
		for _, p := range pos[2:] {
			h, n, err := fall.FileHash(p)
			if err != nil {
				return err
			}
			abs, _ := filepath.Abs(p)
			if err := fall.Append(dir, "datei", "Datei aufgenommen: "+filepath.Base(p), map[string]string{"datei": abs, "sha256": h, "groesse": fmt.Sprint(n)}); err != nil {
				return err
			}
			ui.Printf("  %s  %s\n", h, p)
		}
	case "zeigen", "show":
		return fallShow(dir, true)
	case "pruefen", "prüfen", "verify":
		return fallShow(dir, false)
	case "bericht", "report":
		return fallReport(dir, *htmlOut)
	case "abschliessen", "abschließen", "close", "seal":
		return fallSeal(dir)
	default:
		return fmt.Errorf("unbekannter Unterbefehl %q", pos[0])
	}
	return nil
}

// fallShow prüft die Hash-Kette und zeigt auf Wunsch alle Einträge.
func fallShow(dir string, list bool) error {
	r, err := fall.Verify(dir)
	if err != nil {
		return err
	}
	ui.Printf("Fallakte %s – %s (Einträge: %d)\n\n", r.Case.ID, r.Case.Title, len(r.Entries))
	if list {
		for _, e := range r.Entries {
			ui.Printf("%3d  %s  %-9s %s\n", e.Seq, e.Time.Local().Format("02.01.2006 15:04:05"), e.Type, e.Text)
		}
		ui.Println()
	}
	if !r.OK() {
		for _, p := range r.Problems {
			ui.Err("%s", p)
		}
		return fmt.Errorf("Fallakte ist VERÄNDERT oder BESCHÄDIGT")
	}
	if r.Sealed {
		ui.OK("Fallakte unversehrt, abgeschlossen am %s, Signatur gültig", r.Seal.Time.Local().Format("02.01.2006 15:04"))
	} else {
		ui.OK("Fallakte unversehrt – Hash-Kette lückenlos (noch nicht abgeschlossen)")
	}
	return nil
}

func fallReport(dir, out string) error {
	r, err := fall.Verify(dir)
	if err != nil {
		return err
	}
	if out == "" {
		out = filepath.Join(dir, "bericht.html")
	}
	if err := writeOutput(out, []byte(fall.RenderHTML(r)), 0o644); err != nil {
		return err
	}
	ui.OK("Bericht: %s (im Browser öffnen und drucken)", out)
	if !r.OK() {
		return fmt.Errorf("Fallakte ist VERÄNDERT oder BESCHÄDIGT – siehe Bericht")
	}
	return nil
}

func fallSeal(dir string) error {
	key, err := cert.LoadOrCreateKey()
	if err != nil {
		return err
	}
	s, err := fall.Close(dir, key)
	if err != nil {
		return err
	}
	ui.OK("Fallakte abgeschlossen und signiert (Einträge: %d, Endstand %s…)", s.Entries, s.LastHash[:16])
	ui.Info("Schlüssel-Fingerabdruck: %s", cert.Fingerprint(key.Public().(ed25519.PublicKey)))
	return nil
}

// caseCommandStart/End protokollieren jeden Befehl bei aktiver Fallakte.
func caseCommandStart(name string, args []string) time.Time {
	caseLog("befehl", "Befehl gestartet: fpt "+name+" "+strings.Join(args, " "), map[string]string{"befehl": name})
	return time.Now()
}

func caseCommandEnd(name string, t0 time.Time, err error) {
	d := map[string]string{"dauer": ui.Duration(time.Since(t0)), "befehl": name}
	text := "Befehl beendet: fpt " + name + " – erfolgreich"
	if err != nil {
		d["fehler"] = err.Error()
		text = "Befehl beendet: fpt " + name + " – FEHLER"
	}
	caseLog("ergebnis", text, d)
}
