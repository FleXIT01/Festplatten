package app

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Die Funktionsreferenz docs/FUNKTIONEN.md wird aus dem Programm selbst erzeugt: Menüpunkte (auch im
// Live-System), Starteinträge des Live-Sticks, alle Assistenten der Oberfläche und alle Befehle.
// Kommt etwas Neues dazu, schlägt dieser Test fehl, bis es beschrieben ist. Neu erzeugen:
//
//	go test ./internal/app -run TestFunktionsreferenz -update-docs
var updateDocs = flag.Bool("update-docs", false, "docs/FUNKTIONEN.md neu schreiben")

// menuDoc beschreibt jeden Menüpunkt: was passiert, und der gleichwertige Befehl.
var menuDoc = [][2]string{
	{"Alle Laufwerke mit Größe, Art, Modell, Seriennummer und SMART-Zustand.", "`fpt list --smart`"},
	{"Partitionen, Laufwerksdaten (Identify), versteckte Bereiche (HPA/DCO) und welche Löschverfahren das Laufwerk beherrscht.", "`fpt info GERÄT`"},
	{"Fragt Laufwerk(e), Verfahren (`auto` passt es der Laufwerksart an), Verifikation und Bearbeiter; mehrere Laufwerke auf Wunsch parallel. Entfernt versteckte Bereiche (HPA) und schreibt ein signiertes Zertifikat.", "`fpt wipe GERÄT … --method auto --remove-hpa`"},
	{"Zeigt die Löschbefehle der Laufwerks-Firmware (ATA Secure Erase, Sanitize, Crypto Erase, NVMe Format) und führt das gewählte Verfahren aus.", "`fpt sanitize GERÄT --info`, dann `--method …`"},
	{"1) Dateien/Ordner samt Namen sicher löschen, 2) freien Speicher eines Laufwerks überschreiben (Reste früher gelöschter Dateien).", "`fpt shred …`, `fpt wipe-free …`"},
	{"Sucht gelöschte Dateien mit Namen und Ordnern. Mit Filter (z. B. `*.jpg`) und Zielordner werden sie gerettet, ohne Zielordner nur angezeigt.", "`fpt undelete QUELLE [--filter …] [--out ZIEL]`"},
	{"Findet Dateien an ihrer Signatur, auch ohne Dateisystem; Typen wählbar (bilder, office, video …).", "`fpt carve QUELLE ZIEL [--types …]`"},
	{"Erstellt ein Abbild eines defekten Laufwerks mit Fehlerumgehung (Mapdatei, fortsetzbar). Ziel auf einem anderen Laufwerk.", "`fpt rescue QUELLE ZIEL --retries 3`"},
	{"1) Laufwerk klonen, 2) Image erstellen, 3) Image zurückspielen, 4) Image prüfen.", "`fpt clone`, `fpt image create|restore|verify`"},
	{"Zeigt die Partitionstabelle, dann: neue Tabelle, Partition anlegen, löschen, formatieren, vergrößern, verlorene suchen (auf Wunsch als neue Tabelle schreiben), GPT reparieren, Bootsektor reparieren, Tabelle sichern.", "`fpt part …`"},
	{"SMART-Werte mit Bewertung GUT/VORSICHT/SCHLECHT und Fehlerprotokoll; auf Wunsch Selbsttest (short/long).", "`fpt smart GERÄT --log [--test short]`"},
	{"1) Oberflächentest (Modus read verändert nichts), 2) Geschwindigkeit messen, 3) Fälschungstest für USB-Sticks und SD-Karten, 4) Laufwerks-Check: Gesundheit, Lesestichprobe und Tempo mit einem klaren Urteil (liest nur).", "`fpt surface`, `fpt bench`, `fpt fakecheck`, `fpt check`"},
	{"1) ISO/IMG auf Stick schreiben (geprüft), 2) Windows-Installationsstick, 3) Multiboot-Stick, 4) fpt-Werkzeugstick, 5) Linux-Stick: System aus der Liste (PC oder ARM/Raspberry Pi) – fpt lädt die aktuelle Version, prüft die Prüfsumme, schreibt und verifiziert, 6) Stick wieder als normalen Datenstick (FAT32) nutzbar machen, 7) fpt-Live-Stick auf die neueste Version bringen (nur Änderungen, ohne Neuerstellen – im Live-System auch den eigenen Startstick).", "`fpt usb write|windows|multiboot|kit|linux|reset|update`"},
	{"Hersteller, Firmware-Slots und passende Herstellerwerkzeuge des Laufwerks.", "`fpt vendor GERÄT`"},
	{"Prüft Signatur und Inhalt eines Zertifikats (.json).", "`fpt cert verify DATEI.json`"},
	{"Startet die grafische Oberfläche auf diesem Rechner. Im Live-System gibt es keinen Browser – dort Punkt 20 verwenden.", "`fpt gui`"},
	{"1) BitLocker/LUKS/VeraCrypt/FileVault prüfen, 2) entschlüsseltes Image erstellen, 3) Opal-Status, 4) Opal-SSD entsperren, 5) Opal-Werksreset per PSID (löscht alles).", "`fpt unlock …`, `fpt opal …`"},
	{"Mitglieder (Geräte oder Images, fehlende als `missing`) angeben – fpt ermittelt Level, Reihenfolge und Blockgröße.", "`fpt raid detect …`"},
	{"Gibt alle oder ein Laufwerk nur lesend und TLS-verschlüsselt im Netzwerk frei; von einem anderen Rechner mit der Quelle `fpt://…` retten.", "`fpt serve [--all]`"},
	{"Zeigt einen QR-Code. Mit dem Handy (oder Laptop) scannen – die volle Oberfläche öffnet sich dort im Browser. Gleiches Netz nötig.", "`fpt gui --remote`"},
	{"Jedes ab jetzt angeschlossene Laufwerk wird automatisch gelöscht, mit Zertifikat und Etikett. Fragt vorher nach.", "`fpt station --confirm-station`"},
	{"Laufwerk wählen, Dateisystem (Enter = fat32), `REINIGEN` eintippen: ganzes Laufwerk überschreiben samt Bootsektoren, EFI-Partition und HPA, Gegenprobe, neue GPT und Dateisystem, Zertifikat. Nichts wird eingehängt oder ausgeführt.", "`fpt clean GERÄT --fs fat32 --proof`"},
	{"Zeigt Boot-Modus (UEFI/BIOS), Secure Boot (EIN/AUS), BIOS-Version und Rechner samt wahrscheinlicher Boot-Taste. Auf Wunsch die EFI-Partition eines Laufwerks auf unbekannte Bootloader prüfen (nur vor dem Reinigen sinnvoll) und die Boot-Tasten-Tabelle. Ändert nichts.", "`fpt bootsec [GERÄT] [--keys]`"},
	{"Zweiten USB-Stick wählen: fpt hängt ihn kurz ein, kopiert alle Zertifikate in einen eigenen Ordner, prüft jede Datei und die Prüfkette und hängt ihn wieder aus.", "`fpt cert save GERÄT`"},
	{"Zeigt jede Netzwerkkarte (Kabel, WLAN, Handy per USB) mit Treiber, Kabel-Zustand und Adresse, dazu Karten, für die kein Treiber da ist. Im Live-System danach auf Wunsch WLAN suchen und verbinden (WPA2/WPA3 mit Passwort oder offen).", "`fpt netz` · `fpt netz wlan`"},
	{"Sammelt für Fehlermeldungen eine ZIP-Datei: Netzwerkkarten mit Treiber und Zustand, Geräte ohne Treiber (mit Kennung), Kernel-Meldungen, Laufwerke, Boot-Modus und Einstellungen – ohne Kennwörter, Schlüssel oder Dateiinhalte. Im Live-System landet sie auf einem zweiten USB-Stick, sonst im Download-Ordner oder einem frei gewählten Ordner.", "`fpt support [ZIEL]`"},
	{"Zeigt je Partition, welches Betriebssystem installiert ist: Windows mit Version, Edition, Build, Rechnername und Installationsdatum (aus der Registry), Linux-Distribution mit Rechnername und Kernel, macOS-Version, Android-Version, dazu EFI-Startpartition mit ihren Starteinträgen und Windows-Wiederherstellung. Verschlüsselte Partitionen werden benannt (BitLocker → Windows, LUKS → Linux, FileVault → macOS), mit Kennwort auch gelesen. Ändert nichts.", "`fpt os GERÄT`"},
	{"Untermenü: Laufwerk jetzt sichern (nur Änderungen werden gespeichert), Stände eines Sicherungsordners anzeigen, einzelne Dateien aus einem Stand holen, einen Stand auf ein Laufwerk zurückspielen oder die Sicherung gründlich prüfen. Zeitpläne und Aufräumen gibt es in der Oberfläche und mit `fpt backup schedule` / `fpt backup prune`.", "`fpt backup run QUELLE ORDNER` · `fpt backup list ORDNER` · `fpt backup files ORDNER[@STAND] --out ZIEL` · `fpt backup restore ORDNER[@STAND] ZIEL` · `fpt backup check ORDNER --full`"},
	{"Nach Auswahl: untersuchen und reparieren, oder die letzte Reparatur zurücknehmen. Untersucht wird zuerst nur lesend; repariert wird erst nach einem Ja und der Rückfrage des Befehls.", "`fpt sysrepair GERÄT [--apply|--undo]`"},
	{"Zeigt die Berichte über erledigte Aufträge, auch die von einem angesteckten fpt-Stick. Nach Auswahl siehst du den Text und öffnest das fertig ausgefüllte Formular auf GitHub; im Live-System erscheint ein QR-Code fürs Handy. Von selbst wird nichts abgeschickt.", "`fpt report`, dann `fpt report send NR`"},
}

// liveEntryDoc beschreibt die Starteinträge des Live-Sticks (UEFI: GRUB-Menü; BIOS: Eingabe am Startprompt).
var liveEntryDoc = map[string][2]string{
	"Festplatten-Toolkit (fpt) Live":                                            {"Standard: Menü auf Deutsch, deutsche Tastatur. Startet nach 3 Sekunden von selbst.", "`fpt`"},
	"Festplatten-Toolkit (fpt) Live - English, US keyboard":                     {"Menü und Ausgaben auf Englisch, US-Tastatur.", "`us`"},
	"Festplatten-Toolkit (fpt) Live - Fernbedienung per Handy/Laptop (QR-Code)": {"Startet gleich die Fernbedienung: QR-Code mit dem Handy scannen, die Oberfläche öffnet sich dort.", "`remote`"},
	"Festplatten-Toolkit (fpt) Live - Français, clavier français":               {"Unter „Weitere Sprachen“: Menü und Ausgaben auf Französisch, französische Tastatur.", "`fr`"},
	"Festplatten-Toolkit (fpt) Live - Italiano, tastiera italiana":              {"Unter „Weitere Sprachen“: Menü und Ausgaben auf Italienisch, italienische Tastatur.", "`it`"},
	"Festplatten-Toolkit (fpt) Live - Español, teclado español":                 {"Unter „Weitere Sprachen“: Menü und Ausgaben auf Spanisch, spanische Tastatur.", "`es`"},
	"Festplatten-Toolkit (fpt) Live - Nederlands, US-toetsenbord":               {"Unter „Weitere Sprachen“: Menü und Ausgaben auf Niederländisch, US-Tastatur.", "`nl`"},
	"Festplatten-Toolkit (fpt) Live - Polski, klawiatura polska":                {"Unter „Weitere Sprachen“: Menü und Ausgaben auf Polnisch, polnische Tastatur.", "`pl`"},
}

type guiTask struct{ id, cat, title, desc, cmd string }

func readGUITasks(t *testing.T) (cats [][2]string, tasks []guiTask) {
	b, err := webFiles.ReadFile("web/tasks.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	q := `'((?:[^'\\]|\\.)*)'`
	for _, m := range regexp.MustCompile(`\['([a-z]+)', `+q+`, '[a-z]+'\]`).FindAllStringSubmatch(js[strings.Index(js, "const CATS"):strings.Index(js, "const TASKS")], -1) {
		cats = append(cats, [2]string{m[1], unq(m[2])})
	}
	body := js[strings.Index(js, "const TASKS = ["):]
	body = body[:strings.Index(body, "\n];")]
	starts := regexp.MustCompile(`\{ id: '`).FindAllStringIndex(body, -1)
	head := regexp.MustCompile(`(?s)^\{ id: '([^']+)', cat: '([^']+)',.*?title: ` + q + `,\s*desc: ` + q)
	argsRe := regexp.MustCompile(`args: (?:v|\(\)) => [^\[]*\[\s*'([^']+)'(?:,\s*'([a-z-]+)')?`)
	for i, s := range starts {
		end := len(body)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		chunk := body[s[0]:end]
		m := head.FindStringSubmatch(chunk)
		if m == nil {
			t.Fatalf("Assistent nicht lesbar: %.80s", chunk)
		}
		cmd := ""
		if a := argsRe.FindStringSubmatch(chunk); a != nil {
			cmd = "fpt " + a[1]
			if a[2] != "" {
				cmd += " " + a[2]
			}
		}
		tasks = append(tasks, guiTask{m[1], m[2], unq(m[3]), unq(m[4]), cmd})
	}
	return
}

func unq(s string) string { return strings.NewReplacer(`\'`, "'", `\\`, `\`).Replace(s) }

func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func liveEntries(t *testing.T) []string {
	b, err := os.ReadFile(filepath.Join("..", "..", "scripts", "build-live.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	s = s[strings.Index(s, "grub_entries() {"):]
	s = s[:strings.Index(s, "\nEOF")]
	var out []string
	for _, m := range regexp.MustCompile(`menuentry "([^"]+)"`).FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

func funktionsreferenz(t *testing.T) string {
	var w strings.Builder
	p := func(f string, a ...interface{}) { fmt.Fprintf(&w, f, a...) }
	p("# Funktionsreferenz – alle Funktionen auf einen Blick\n\n")
	p("Diese Seite listet **jede** Funktion des Festplatten-Toolkits: die Menüpunkte (auch im Live-System), die\n")
	p("Starteinträge des Live-Sticks, die Fernbedienung per Handy, alle Assistenten der grafischen Oberfläche und\n")
	p("alle Befehle der Kommandozeile. Schritt-für-Schritt-Abläufe stehen im [Praxis-Leitfaden](PRAXIS.md),\n")
	p("Einzelheiten und Optionen im [Handbuch](HANDBUCH.md) bzw. mit `fpt BEFEHL --help`.\n\n")
	p("> Diese Seite wird aus dem Programm erzeugt – ein Test schlägt fehl, sobald eine Funktion hier fehlt.\n")
	p("> Neu erzeugen: `go test ./internal/app -run TestFunktionsreferenz -update-docs`\n\n")
	p("## Inhalt\n\n1. [Live-System](#1-live-system)\n2. [Fernbedienung per Handy oder Laptop](#2-fernbedienung-per-handy-oder-laptop)\n")
	p("3. [Grafische Oberfläche](#3-grafische-oberfläche)\n4. [Kommandozeile](#4-kommandozeile)\n\n---\n\n")

	// 1 Live-System
	p("## 1. Live-System\n\n")
	p("Startet vom USB-Stick ohne das Betriebssystem des Rechners; dessen Laufwerke werden **nicht eingehängt**.\n")
	p("Alles läuft im Arbeitsspeicher – Zertifikate vor dem Ausschalten mit Punkt **24** sichern. Den Live-Stick\n")
	p("selbst beschreibt fpt nicht. Wie man vom Stick startet: [Praxis-Leitfaden, Abschnitt 4](PRAXIS.md#4-einen-rechner-vom-stick-starten).\n\n")
	p("### 1.1 Starteinträge\n\n| Eintrag im Startmenü (UEFI) | Wirkung | Eingabe am BIOS-Startprompt |\n|---|---|---|\n")
	entries := liveEntries(t)
	if len(entries) == 0 {
		t.Fatal("keine Starteinträge in scripts/build-live.sh gefunden")
	}
	for _, e := range entries {
		d, ok := liveEntryDoc[e]
		if !ok {
			t.Fatalf("Starteintrag %q ist in liveEntryDoc nicht beschrieben", e)
		}
		p("| %s | %s | %s |\n", cell(e), d[0], d[1])
	}
	p("\nZusätzliche Kernelparameter für Fachleute: `kbd=at|ch|fr|it|es|nl|pl|uk|us` (Tastatur), `fpt.lang=en|fr|it|es|nl|pl`, `fpt.remote=1`,\n")
	p("`fpt.auto=wipe` (Flottenlöschung, siehe Handbuch).\n\n")

	p("### 1.2 Menü\n\nDas Menü erscheint auch am eigenen Rechner mit `fpt` ohne Befehl. Zahl eintippen, Enter. Im Live-System\n")
	p("stehen darunter zusätzlich **n) Neustart** und **a) Ausschalten** (`fpt neustart`, `fpt ausschalten`).\n\n")
	p("| Nr. | Menüpunkt | Was passiert | Befehl |\n|---|---|---|---|\n")
	if len(menuDoc) != len(menuItems) {
		t.Fatalf("menuDoc beschreibt %d Menüpunkte, das Menü hat %d – Beschreibung ergänzen", len(menuDoc), len(menuItems))
	}
	for i, it := range menuItems {
		p("| %d | %s | %s | %s |\n", i+1, cell(it), cell(menuDoc[i][0]), cell(menuDoc[i][1]))
	}
	p("| 0 | Beenden | Beendet das Menü. Im Live-System öffnet sich eine Shell. | — |\n\n")
	p("Jeder Punkt zeigt nach dem Ende „[Eingabe] weiter …“ – mit Enter zurück ins Menü. Löschende Punkte verlangen\n")
	p("ein Bestätigungswort (`LÖSCHEN`, `REINIGEN` …). Strg+C bricht geordnet ab.\n\n")

	p("### 1.3 Shell im Live-System\n\n| Eingabe | Wirkung |\n|---|---|\n")
	p("| `exit` | zurück ins Menü |\n| `poweroff` | ausschalten (auch Menü `a`) |\n| `reboot` | neu starten (auch Menü `n`) |\n| `fpt netz`, `fpt netz wlan` | Netzwerk-Diagnose, WLAN verbinden |\n")
	p("| `tastatur de\\|at\\|ch\\|fr\\|uk\\|us` | Tastaturbelegung wechseln (deutsch: `/` = Umschalt+7) |\n")
	p("| `fpt BEFEHL …` | jeder Befehl aus [Abschnitt 4](#4-kommandozeile), z. B. `fpt list` |\n")
	p("| `fpt cert save /dev/sdX` | Zertifikate auf einen USB-Stick sichern (wie Punkt 24) |\n\n---\n\n")

	// 2 Fernbedienung
	p("## 2. Fernbedienung per Handy oder Laptop\n\n")
	p("* **Starten:** im Live-System Menüpunkt **20** oder der Starteintrag „Fernbedienung per Handy/Laptop“; auf jedem\n")
	p("  Rechner `sudo fpt gui --remote [--listen :8444]`.\n")
	p("* **Verbinden:** Der QR-Code enthält Adresse und Zugangsschlüssel. Mit der Handykamera scannen; Handy und Rechner\n")
	p("  müssen im selben Netz sein (Netzwerkkabel am Rechner, Handy im WLAN desselben Routers). Laptop ohne\n")
	p("  Netzwerkbuchse: Handy per USB anstecken und USB-Tethering einschalten (oder USB-Netzwerkadapter) – das\n")
	p("  Live-System holt sich dann selbst eine Adresse; danach Punkt 20 starten.\n")
	p("* **Sicherheit:** HTTPS mit eigenem Zertifikat (der Browser warnt einmal – „Trotzdem fortfahren“), zufälliger\n")
	p("  Zugangsschlüssel im Link, fremde Adressen werden abgewiesen. Wer den Link kennt, kann alle Laufwerke bedienen –\n")
	p("  nur in vertrauenswürdigen Netzen verwenden.\n")
	p("* **Umfang:** dieselbe Oberfläche wie in [Abschnitt 3](#3-grafische-oberfläche) – alle Assistenten, Aufträge mit\n")
	p("  Fortschritt, Zertifikate ansehen und herunterladen (PDF am Handy speichern oder teilen).\n\n---\n\n")

	// 3 GUI
	cats, tasks := readGUITasks(t)
	p("## 3. Grafische Oberfläche\n\n")
	p("Gleiche Oberfläche überall: als **Programmfenster** (Windows `Festplatten-Toolkit.exe`, Mac „Festplatten-Toolkit.app“,\n")
	p("Linux `fpt gui`), im **Browser** und per **Handy** (Abschnitt 2). Sprache unten links umschaltbar (DE/EN).\n")
	p("Jeder Assistent zeigt den entsprechenden Befehl der Kommandozeile an.\n\n")
	p("### 3.1 Ansichten\n\n| Ansicht | Inhalt |\n|---|---|\n")
	p("| Übersicht | Schnellaktionen (Löschen, Retten, Klonen, Sichern, Prüfen, Stick), alle Laufwerke mit Größe, Art, Zustand und Belegung (Filter SSD/HDD/extern; Klick öffnet die Laufwerksansicht), laufende Aufträge, Empfehlungen, SMART-Verlauf, letzte Aktionen und Zertifikate |\n")
	p("| Suche (Strg+K) | findet jeden Assistenten, jede Seite und jedes Laufwerk; komplett mit der Tastatur bedienbar |\n")
	p("| Laufwerksansicht | Partitionen, SMART-Details, passende Aufgaben für dieses Laufwerk |\n")
	p("| Aufgaben (Kategorien links) | die Assistenten aus 3.2 |\n")
	p("| Aufträge | laufende und fertige Aufträge mit Fortschritt, Restzeit und Ausgabe; mehrere gleichzeitig; Benachrichtigung am Ende |\n")
	p("| Zertifikate | alle Zertifikate des Ordners mit Ergebnis, Konfidenz, SMART vorher/nachher, HPA/DCO; Prüfkette prüfen; PDF öffnen |\n")
	p("| Info & Hilfe | Sitzung, Sicherheit, Tipps, Kommandozeile, Einrichten (Startmenü/Verknüpfung), Hell/Dunkel |\n\n")
	p("### 3.2 Assistenten\n\n")
	n := 0
	for i, c := range cats {
		p("#### 3.2.%d %s\n\n| Assistent | Wozu | Befehl |\n|---|---|---|\n", i+1, c[1])
		for _, tk := range tasks {
			if tk.cat != c[0] {
				continue
			}
			n++
			cmd := "—"
			if tk.cmd != "" {
				cmd = "`" + tk.cmd + "`"
			}
			p("| %s | %s | %s |\n", cell(tk.title), cell(tk.desc), cmd)
		}
		p("\n")
	}
	for _, tk := range tasks {
		found := false
		for _, c := range cats {
			found = found || c[0] == tk.cat
		}
		if !found {
			t.Fatalf("Assistent %s hat unbekannte Kategorie %s", tk.id, tk.cat)
		}
	}
	p("Insgesamt %d Assistenten.\n\n---\n\n", n)

	// 4 CLI
	p("## 4. Kommandozeile\n\n")
	p("`fpt BEFEHL --help` erklärt jeden Befehl mit allen Optionen. Deutsche Namen funktionieren auch (Spalte „auch“).\n")
	p("Globale Optionen: `--yes` (Rückfragen bestätigen), `--json`, `--no-color`, `--lang en`, `--expect PFAD=SERIENNUMMER:GRÖSSE` (schreibt nur, wenn unter dem Pfad noch genau dieses Laufwerk steckt), `--basis DATEI` (Basis einer Snapshot-Kette in einem anderen Ordner, mehrfach möglich).\n\n")
	groups := map[string][]*command{}
	for _, c := range commands {
		groups[c.group] = append(groups[c.group], c)
	}
	order := append([]string{}, groupOrder...)
	var extra []string
	for g := range groups {
		known := false
		for _, o := range order {
			known = known || o == g
		}
		if !known {
			extra = append(extra, g)
		}
	}
	sort.Strings(extra)
	for _, g := range append(order, extra...) {
		cs := groups[g]
		if len(cs) == 0 {
			continue
		}
		p("### %s\n\n| Befehl | auch | Beschreibung |\n|---|---|---|\n", g)
		for _, c := range cs {
			p("| `fpt %s` | %s | %s |\n", c.name, cell(strings.Join(c.aliases, ", ")), cell(c.short))
		}
		p("\n")
	}
	return w.String()
}

func TestFunktionsreferenz(t *testing.T) {
	got := funktionsreferenz(t)
	path := filepath.Join("..", "..", "docs", "FUNKTIONEN.md")
	if *updateDocs {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	have, err := os.ReadFile(path)
	if err != nil || string(have) != got {
		t.Fatalf("docs/FUNKTIONEN.md ist nicht aktuell (neue Funktion?) – neu erzeugen mit:\n  go test ./internal/app -run TestFunktionsreferenz -update-docs")
	}
}
