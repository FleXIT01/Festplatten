# Aufbau von fpt

Für alle, die am Code arbeiten.

## Wo liegt was?

| Ordner | Inhalt |
|---|---|
| `cmd/fpt` | Startpunkt |
| `internal/app` | Befehle (`cmd_*.go`), Menü, Server der Oberfläche |
| `internal/app/web` | Oberfläche (HTML, CSS, JavaScript) samt Texten je Sprache (`i18n*.js`) |
| `internal/ui` | Ausgabe im Terminal und Texte je Sprache (`en.go`, `lang_*.go`) |
| `internal/disk` | Laufwerke öffnen, sperren, lesen, schreiben – je System eine Datei |
| `internal/fsx`, `internal/resize` | Dateisysteme lesen bzw. in der Größe ändern |
| `internal/carve`, `internal/repair` | Dateien ohne Dateisystem finden bzw. beschädigte reparieren |
| `internal/imaging`, `internal/vdisk` | Abbilder erstellen bzw. virtuelle Laufwerke lesen |
| `internal/wipe`, `internal/sanitize`, `internal/cert` | Überschreiben, Löschen über die Firmware, Zertifikate |
| `internal/fde`, `internal/crypt` | Verschlüsselte Laufwerke bzw. die Verfahren dafür |
| `scripts`, `.github/workflows` | Bauen, Prüfen, Veröffentlichen |

### Die Oberfläche

Einfache Skripte ohne Baukasten. Sie teilen sich einen Namensraum, deshalb zählt die Reihenfolge in `index.html`: Was
beim Laden schon gebraucht wird, muss vorher kommen.

| Datei | Aufgabe |
|---|---|
| `core.js` | Anfragen an den Server, kleine Helfer |
| `tasks.js` | Liste aller Assistenten: Felder und der Befehl, der daraus entsteht |
| `wizard.js`, `jobs.js`, `results.js` | Assistent zeichnen, laufender Auftrag, Ergebnisse |
| `sysrepair.js` | „System startet nicht“: untersuchen, reparieren, zurücknehmen |
| `nav.js`, `dash.js`, `disks.js`, `next.js` | Menü, Übersicht, Laufwerke, „Wie geht's weiter?“ |
| `partedit.js`, `certs.js`, `report.js`, `reports.js`, `a11y.js` | Partitionseditor, Zertifikate, Melden, gespeicherte Berichte, Tastatur und Screenreader |
| `app.js` | Start und Wechsel zwischen den Seiten, immer zuletzt |

### Das Carving

| Datei in `internal/carve` | Aufgabe |
|---|---|
| `run.go`, `ahead.go` | Ablauf der Suche; Vorauslesen und Durchsuchen auf allen Kernen |
| `formats*.go`, `raw.go`, `flac.go`, `zip.go` | Dateitypen: Signatur und genaue Länge |
| `save.go`, `health.go` | Funde speichern; prüfen, ob die Datei heil ist |
| `validrun.go` | Fotos schnell prüfen, je Kern zwei zugleich; `validrun_test.go` vergleicht mit einer einfachen Fassung |
| `fragrun.go`, `jpegfrag.go`, `zipfrag.go`, `mp4frag.go` | Zerteilte Dateien zusammensetzen |
| `inflate.go` | Entpacker, der sich seinen Stand merkt und ab dort mit anderen Daten weitermacht |

Übernommen wird immer in der Reihenfolge auf dem Laufwerk, egal welcher Kern zuerst fertig ist. Sonst stimmen Bericht und
Fortsetzen nicht.

## Fertige Bausteine

Bitte verwenden, statt es neu zu schreiben. Hinter jedem steckt ein Fehler, der schon einmal passiert ist.

| Wofür | Baustein |
|---|---|
| Auf allen Kernen rechnen, der Reihe nach schreiben | `ordered.Run` |
| gzip oder zlib schreiben | `internal/pack` |
| Länge oder Anzahl aus einem Laufwerk oder einer Datei lesen | `num.Len` statt `int(…)` |
| Datei ganz oder gar nicht speichern | `internal/atomicfile` |
| Eine Datei gegen andere fpt-Vorgänge sperren | `internal/flock` |
| Vor einer Gegenprobe: wirklich vom Laufwerk lesen | `disk.DropFileCache`, `disk.FlushCache`, `disk.OpenUncached` |
| „Laufwerk voll“ erkennen | `disk.IsFull` |
| Anhalten | `stopped()` in `internal/app`; Pakete bekommen `stop *int32` oder `func() bool` |
| Fortschritt mit Anzahl statt Bytes | `ui.NewCount`, `Progress.SetOf` |
| Große Datei laden: anhalten, fortsetzen, prüfen | `distro.Client` (`Fetch`, `Download`) |
| Adresse aus dem Netz nur mit Verschlüsselung | `config.SecureURL` |
| Laufwerk mit defekten Sektoren im Test | `testutil.NewMemDisk` |
| Test braucht ein fremdes Programm | `testutil.Need`, `testutil.Has` |

Zähler mit 64 Bit, auf die mehrere Kerne zugreifen, sind immer `atomic.Int64` – sonst stürzt fpt auf 32-Bit-Systemen ab.

## Einen Befehl dazugeben

1. `internal/app/cmd_NAME.go` anlegen, `cmd_datamap.go` ist ein kurzes Vorbild: `register` mit Name, Gruppe,
   Kurztext und Aufruf, dann die Funktion.
2. Schreibt er auf ein Laufwerk? Dann braucht er die Bestätigung und den Schutz des Systemlaufwerks wie die anderen
   Befehle, und jeder Schreibfehler muss beim Benutzer ankommen.
3. In Schleifen `stopped()` fragen. Nach dem Anhalten bleibt nichts Halbes liegen.
4. Test schreiben, mit `FPT_SIM=1` und `testutil.NewMemDisk`, nie mit echten Laufwerken.
5. Texte übersetzen (unten) und die Befehlsliste erneuern:
   `go test ./internal/app -run TestFunktionsreferenz -update-docs`

## Einen Assistenten dazugeben

1. In `web/tasks.js` einen Eintrag ergänzen: `id`, `cat` (Kategorie), Titel, Beschreibung, `fields` und `args`. `args`
   macht aus den Eingaben den Befehl. Löscht er etwas, gehört `danger: 1` dazu.
2. Texte übersetzen, dann `go test ./internal/app` und den Browsertest in `scripts/guitest` laufen lassen. Der öffnet
   jeden Assistenten.

## Ein Dateisystem dazugeben

`internal/fsx/f2fs.go` ist das Vorbild:

1. Erkennen in `detect.go`.
2. Öffnen und auflisten: den Typ mit den Methoden von `Lister` schreiben und in `extraOpeners` eintragen. Danach kennen
   ihn `undelete` und die Dateiansicht.
3. Größen und Zähler vom Laufwerk immer begrenzen, bevor Speicher angefordert wird. Dazu ein Fuzz-Test (`FuzzXxx`).
4. Nicht lesbare Stellen melden, nie als Nullen ausgeben.
5. Mit einem Abbild prüfen, das die echten Werkzeuge erzeugt haben.

## Texte und Sprachen

Im Code steht der deutsche Text. Fehlt eine Übersetzung, schlagen die Tests fehl und nennen den Text. Alle Sprachen auf
einmal trägt ein Skript ein:

```bash
scripts/texte.py DATEI.json          # Texte des Programms
scripts/texte.py --web DATEI.json    # Texte der Oberfläche
```

In der Datei steht je Text ein Eintrag: `[{"de": "…", "en": "…", "es": "…", "fr": "…", "it": "…", "nl": "…", "pl": "…"}]`

## Lange Funktionen

Neue Funktionen haben höchstens 100 Zeilen, schon zu lange dürfen nicht wachsen. Das prüft `internal/codecheck`. Nach dem
Kürzen: `go test ./internal/codecheck -update`.

## Verschlüsseln und Dateien behalten (`fpt encrypt --keep`)

| Datei | Aufgabe |
|---|---|
| `internal/app/cmd_encrypt_keep.go` | Laufwerk und Partition wählen, ablehnen, was nicht geht, Dateisystem verkleinern, Meldungen |
| `internal/fde/inplace.go` | Einstieg: `StartInPlace`, `ResumeInPlace` |
| `internal/fde/inplace_ablauf.go` | die vier Phasen |
| `internal/fde/inplace_journal.go` | Stand auf dem anderen Laufwerk |
| `internal/fde/inplace_overlay.go` | Schreibzugriffe sammeln, Stücke verschlüsseln |
| `internal/resize/fatresize.go` (`FATHoles`) | bei BitLocker Platz im Dateisystem freihalten |

Die Phase steht im Journal, `--resume` steigt dort wieder ein:

1. **Umwandeln:** Kennung in den ersten Sektor, dann alle Stücke von hinten nach vorn.
2. **Vergleichen:** alles zurücklesen und mit den Prüfsummen der Originaldaten vergleichen.
3. **Abschließen:** Schlüsselbereiche schreiben, den Laufwerksanfang zuletzt, dann zur Probe öffnen.
4. **Fertig:** Journal löschen.

**Was sich nie ändern darf** – sonst kostet ein Stromausfall Daten:

* Überschreibt ein Stück seine eigene Quelle, liegt es vorher vollständig und mit `Sync` im Journal.
* Der Stand im Journal rückt erst weiter, wenn das Stück mit `Sync` auf dem Laufwerk ist.
* Das Journal liegt nie auf dem Laufwerk, das gerade verschlüsselt wird.
* Der Laufwerksanfang kommt als Letztes. Bis dahin steht dort die Kennung, damit kein System das halb fertige Dateisystem
  einbindet.
* Das Journal verschwindet erst, wenn sich das Ergebnis mit dem Kennwort öffnen lässt.
* Fehlt die Kennung oder passt sie nicht zum Journal, schreibt fpt nichts.

`TestInPlaceStromausfall` bricht dafür an vielen Stellen ab und verwirft nicht gesicherte Schreibzugriffe. Der Workflow
`verschluesselung.yml` prüft das Ergebnis mit dem Linux-Kernel, VeraCrypt und Windows. **Neues Verfahren oder Dateisystem?**
Dann gehören ein Fall in diesen Test und einer in den Workflow dazu.
