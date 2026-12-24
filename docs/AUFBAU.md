# Aufbau von fpt

Für alle, die am Code arbeiten. Dieses Dokument wächst mit dem Umbau für 2.14 ([PLAN-2.14.md](PLAN-2.14.md)).

## Wo liegt was?

| Ordner | Inhalt |
|---|---|
| `cmd/fpt` | Startpunkt |
| `internal/app` | Befehle (`cmd_*.go`), Menü, Server der Oberfläche |
| `internal/app/web` | Oberfläche (HTML, CSS, JavaScript) samt Texten je Sprache (`i18n*.js`) |
| `internal/ui` | Ausgabe im Terminal und Texte je Sprache (`en.go`, `lang_*.go`) |
| `internal/disk` | Laufwerke öffnen, sperren, lesen, schreiben – je System eine Datei |
| `internal/fsx`, `internal/resize` | Dateisysteme lesen bzw. in der Größe ändern |
| `internal/fde`, `internal/crypt` | Verschlüsselte Laufwerke bzw. die Verfahren dafür |
| `scripts`, `.github/workflows` | Bauen, Prüfen, Veröffentlichen |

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
