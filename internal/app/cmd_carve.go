package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/flexit01/festplatten/internal/carve"
	"github.com/flexit01/festplatten/internal/hashset"
	"github.com/flexit01/festplatten/internal/ui"
)

func cmdCarve(args []string) error {
	c := find("carve")
	fs := flags(c)
	types := fs.String("types", "", "Typen/Gruppen, z. B. jpg,png,pdf,office,video,audio,bilder")
	unaligned := fs.Bool("unaligned", false, "an jeder Byte-Position suchen (findet eingebettete Dateien, langsamer)")
	noSkip := fs.Bool("no-skip", false, "eingebettete Dateien (z. B. Vorschaubilder) zusätzlich extrahieren")
	list := fs.Bool("list-types", false, "unterstützte Typen anzeigen")
	dry := fs.Bool("dry-run", false, "nur zählen, nichts schreiben")
	minS := fs.String("min-size", "0", "Mindestgröße")
	sigFile := fs.String("signatures", "", "eigene Signaturen aus einer Datei laden (endung:name:hex[:offset[:maxMB[:endsignatur]]])")
	knownS := fs.String("known", "", "bekannte Dateien entfernen: Hashliste(n), z. B. NSRL (NSRLFile.txt), hashdeep, sha256sum – Komma-getrennt")
	bifrag := fs.Bool("bifragment", false, "zweiteilig (zerstückelt) gespeicherte JPEGs zusätzlich zusammensetzen – gründlicher, aber langsamer")
	noFrag := fs.Bool("no-fragments", false, "zerstückelte Videos (MP4/MOV), Musik, ZIP/Office-Dateien und JPEGs NICHT aus Bruchstücken zusammensetzen")
	resume := fs.Bool("resume", false, "abgebrochenen Lauf im selben Ausgabeordner fortsetzen (gleiche Quelle und Einstellungen)")
	restart := fs.Bool("restart", false, "abgebrochenen Lauf im Ausgabeordner verwerfen und neu beginnen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *list {
		for _, l := range carve.FormatList() {
			ui.Println("  " + l)
		}
		ui.Println("\n  Gruppen: bilder, video, audio, dokumente, office, raw, heic, mov")
		return nil
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	out := "fpt-carve"
	if len(pos) > 1 {
		out = pos[1]
	}
	minSize, err := ui.ParseSize(*minS)
	if err != nil {
		return err
	}
	src, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer src.Close()
	ssd := warnTrim(pos[0])
	fm, err := carveFormats(*types, *sigFile)
	if err != nil {
		return err
	}
	ui.Warn("Ausgabeordner darf NICHT auf dem Quelllaufwerk liegen (sonst werden gesuchte Daten überschrieben).")
	ui.Info("Gesuchte Dateitypen: %d, auf %s (%s) → %s", len(fm), src.Path(), ui.SI(src.Size()), out)
	align := int64(0)
	if *unaligned {
		align = 1
	}
	p := ui.NewProgress("Carving", src.Size())
	var known *hashset.Set
	if *knownS != "" {
		if known, err = hashset.Load(*knownS); err != nil {
			return err
		}
		ui.Info("Hashliste: bekannte Werte: %d – bekannte Dateien werden entfernt", known.Len())
	}
	if !*dry {
		ui.Info("Der Stand wird laufend im Zielordner gesichert – nach einem Abbruch geht es mit --resume dort weiter.")
	}
	if *resume {
		if next, size, ok := carve.Unfinished(out); ok {
			ui.Info("Setze fort bei %s von %s", ui.SI(next), ui.SI(size))
		}
	}
	st, err := carve.Run(src, carve.Options{OutDir: out, Formats: fm, Align: align, NoSkip: *noSkip, MinSize: minSize, DryRun: *dry, Bifragment: *bifrag, Fragments: !*noFrag, Progress: p, Stop: &Stop, Resume: *resume, Restart: *restart})
	if errors.Is(err, carve.ErrFinished) && known == nil { // mit Hashliste könnte das Aussortieren noch fehlen
		ui.OK("Die Suche in %s ist schon fertig, es gibt nichts fortzusetzen. Bericht: %s", out, filepath.Join(out, carve.ReportFile))
		return nil
	}
	if st != nil && known != nil && !*dry {
		dropKnown(st, known)
	}
	if st != nil {
		printCarveResult(st, out, ssd, *dry, err == nil)
		if _, _, open := carve.Unfinished(out); st.Unfinished || errors.Is(err, carve.ErrDeviceGone) || err != nil && !*dry && open {
			ui.Warn("Nicht fertig – der Stand ist gesichert. Weitermachen: derselbe Befehl mit --resume (in der Oberfläche: „Fortsetzen“).")
			if err == nil {
				err = errors.New("Carving angehalten")
			}
		}
	}
	return err
}

// carveFormats wählt die Dateitypen aus, dazu eigene Signaturen aus einer Datei.
func carveFormats(types, sigFile string) ([]carve.Format, error) {
	fm := carve.FormatByExt(listFlag(types))
	if sigFile != "" {
		sf, err := os.Open(sigFile)
		if err != nil {
			return nil, err
		}
		custom, err := carve.ParseCustom(sf)
		sf.Close()
		if err != nil {
			return nil, err
		}
		fm = append(fm, custom...)
		ui.Info("Eigene Signaturen geladen: %d", len(custom))
	}
	if len(fm) == 0 {
		return nil, fmt.Errorf("keine passenden Typen für %q", types)
	}
	return fm, nil
}

// dropKnown entfernt Funde, die in der Hashliste stehen.
func dropKnown(st *carve.Stats, known *hashset.Set) {
	kept := st.Files[:0]
	removed := 0
	for _, f := range st.Files {
		if _, serr := os.Stat(f.Path); os.IsNotExist(serr) { // schon im früheren Teil entfernt
			st.PerType[f.Ext]--
			st.Bytes -= f.Size
			continue
		}
		if ok, _ := known.MatchFile(f.Path); ok {
			if os.Remove(f.Path) == nil {
				removed++
				st.PerType[f.Ext]--
				st.Bytes -= f.Size
				continue
			}
		}
		kept = append(kept, f)
	}
	st.Files = kept
	ui.Info("Bekannte Dateien (Hashliste) entfernt: %d", removed)
}

func printCarveResult(st *carve.Stats, out string, ssd, dry, ok bool) {
	ui.Header("Gefundene Dateien")
	var keys []string
	for k := range st.PerType {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ui.Printf("  %-8s %d\n", k, st.PerType[k])
	}
	ui.Printf("  Gesamt: Dateien: %d, %s, Dauer %s (verworfene Fehlalarme: %d)\n", len(st.Files), ui.SI(st.Bytes), ui.Duration(st.Elapsed), st.Rejected)
	printClasses(st.Files)
	if ssd {
		zeroShareHint(st.ZeroBytes, st.Scanned)
	}
	if st.ReportError != "" {
		ui.Warn("Bericht nicht vollständig geschrieben: %s – die Funde sind gesichert. Ursache beheben (z. B. Platz schaffen) und denselben Befehl mit --resume starten.", st.ReportError)
	} else if !dry && (ok || st.Unfinished) {
		ui.OK("Bericht: %s", filepath.Join(out, carve.ReportFile))
	}
}

// printClasses zeigt, wie viele Funde unverändert gelesen, belegt rekonstruiert oder nur
// Hypothese sind – damit niemand eine zusammengesetzte Datei für das Original hält.
func printClasses(fs []carve.Found) {
	n := map[string]int{}
	for _, f := range fs {
		n[f.Class]++
	}
	if len(fs) == 0 {
		return
	}
	ui.Printf("  Herkunft: Originaldaten: %d · rekonstruiert (belegt): %d · Hypothese (unbelegt): %d\n",
		n[carve.ClassOriginal]+n[""], n[carve.ClassReconstructed], n[carve.ClassHypothesis])
	if n[carve.ClassHypothesis] > 0 {
		ui.Warn("Hypothesen sind plausibel zusammengesetzt, aber nicht bewiesen – Spalte „nachweis“ im Bericht nennt die unsicheren Stellen.")
	}
}
