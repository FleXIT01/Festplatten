# Mitmachen

🇬🇧 [English below](#english)

Danke, dass du helfen willst! Am meisten hilft im Moment das hier:

## 1. Hardware-Berichte
Ob fpt auf echter Hardware funktioniert, zeigen nur Tests an echten Laufwerken.

1. In fpt **Diagnose → Hardware-Prüfung (Protokoll)** öffnen und ein Laufwerk wählen.
2. Danach **„Auf GitHub einreichen“** anklicken und auf GitHub absenden (kostenloses Konto nötig).

Schritt für Schritt, auch ohne GitHub-Konto: **[docs/TESTEN.md](docs/TESTEN.md)**.

Ohne weiteren Haken wird nur gelesen. **„Auch schreibende Tests“ löscht das Laufwerk** – also nur für
Laufwerke, die leer sein dürfen. Gerade diese Berichte sind aber am wertvollsten. Die Seriennummer wird
gekürzt, Dateiinhalte sind nie dabei. Ergebnis: [docs/HARDWARE.md](docs/HARDWARE.md).

Dasselbe geht nach einer Systemreparatur (*System startet nicht*): *Auf GitHub einreichen*.

**Liste pflegen (mit Schreibrecht):** Eingereichte Berichte kommen von selbst hinein. Ein Ergebnis selbst eintragen:
[Actions → Getestete Liste](https://github.com/FleXIT01/Festplatten/actions/workflows/hardware.yml) → *Run workflow*, Felder
ausfüllen, fertig. Pflicht sind nur Name und Ergebnis; dazu passen Rechner, Prozessor, Startart, Schaden, Verschlüsselung, Laufwerk,
Löschverfahren und eine Notiz. Dasselbe Gerät noch einmal eintragen ersetzt die alte Zeile, *Aktion: löschen* entfernt sie. Bericht gesichtet: dem Issue das
Label `bestätigt` geben. Aussortieren: Label `ungültig`.

## 2. Fehler melden
Über [Issues → New issue → Fehler melden](https://github.com/FleXIT01/Festplatten/issues/new/choose). Am besten
mit der Diagnose aus fpt (*Info & Hilfe → Problem melden*).

**Sicherheitslücken bitte nicht öffentlich melden**, sondern wie in [SECURITY.md](SECURITY.md) beschrieben.

## 3. Übersetzungen verbessern
Französisch, Italienisch, Spanisch, Niederländisch und Polnisch hat noch niemand mit dieser Muttersprache
gegengelesen. Ein Issue mit „steht da“ und „sollte heißen“ reicht völlig. Die Texte stehen in
`internal/ui/lang_*.go` (Programm) und `internal/app/web/i18n-*.js` (Oberfläche).

## 4. Code beitragen
Bei größeren Änderungen bitte vorher ein Issue aufmachen, damit niemand umsonst arbeitet.

```bash
git clone --filter=blob:none https://github.com/FleXIT01/Festplatten && cd Festplatten
go build ./cmd/fpt        # Go genügt, keine weiteren Abhängigkeiten
go test ./...
scripts/check.sh          # alles, was auch GitHub prüft (rund 25 Minuten)
```

* **Wo liegt was?** Das steht in [docs/AUFBAU.md](docs/AUFBAU.md).
* **Wie geht was?** Schritt für Schritt in [docs/ARBEITSREGELN.md](docs/ARBEITSREGELN.md).
* **Keine fremden Go-Pakete:** fpt besteht nur aus der Standardbibliothek und eigenem Code.
* **Go 1.20 muss genügen** – damit entstehen die Fassungen für Windows 7/8 und alte Macs.
* **Zu jeder Änderung ein Test.** Laufwerke werden dafür simuliert (`FPT_SIM=1`), nie echte beschrieben.
* **Texte sind deutsch im Code**, die englische Fassung steht in `internal/ui/en.go` bzw.
  `internal/app/web/i18n.js`. Ein Test meldet jeden fehlenden Text, `scripts/texte.py` trägt ihn in alle Sprachen ein.
* **Sicherheit zuerst:** Schreibende Befehle brauchen Bestätigung und schützen das Systemlaufwerk. Fehler
  werden gemeldet, nie verschluckt.
* Parser für fremde Daten bekommen einen Fuzz-Test (`FuzzXxx`).

Beiträge stehen wie das ganze Projekt unter der [Apache-Lizenz 2.0](LICENSE).

---

## English

Thanks for helping! What helps most right now:

1. **Hardware reports.** In fpt open **Diagnostics → Hardware check**, pick a drive, then submit the result to
   GitHub (free account required). By default the test only reads. **Ticking the write tests erases the drive**,
   so use drives that may be empty – those reports are the most valuable ones. Serial numbers are shortened and
   file contents are never included. Step by step, also without a GitHub account: **[docs/TESTING.md](docs/TESTING.md)**.
   Results: [docs/HARDWARE.md](docs/HARDWARE.md).
2. **Bugs.** Use [New issue](https://github.com/FleXIT01/Festplatten/issues/new/choose), ideally with the
   diagnostics file from fpt (*Info & help*). Reports in English are welcome. **Please report security issues
   privately**, see [SECURITY.md](SECURITY.md).
3. **Translations.** French, Italian, Spanish, Dutch and Polish have not been proofread by native speakers yet.
   An issue saying “it says … / it should say …” is enough.
4. **Code.** Please open an issue first for larger changes. Run `go test ./...` and `scripts/check.sh`. No
   third-party Go packages, Go 1.20 must be enough to build, every change needs a test, and tests never write to
   real drives (`FPT_SIM=1` simulates them). Strings are German in the code with English in
   `internal/ui/en.go` and `internal/app/web/i18n.js`.

Contributions are licensed under the [Apache License 2.0](LICENSE).
