# Messungen: fpt im Vergleich mit dd, GNU ddrescue, shred und PhotoRec

Gemessen mit `scripts/benchmark.sh` – jeder kann das auf dem eigenen Rechner wiederholen:

```bash
sudo apt install gddrescue testdisk      # ddrescue und PhotoRec
scripts/benchmark.sh 2048                # Größe in MiB
```

Alle Werkzeuge bekommen dieselben Daten, nacheinander, Datei → Datei. Die absoluten Zahlen hängen stark vom
Rechner ab (diese Messung: virtuelle Maschine, Schwankungen von ±30 % zwischen Läufen). Aussagekräftig ist der
Vergleich der Werkzeuge untereinander. Damit der Vergleich fair ist:

* dd schreibt mit `conv=fsync`, ddrescue mit anschließendem `sync` – fpt schreibt Abbilder und Löschungen am
  Ende per fsync wirklich auf das Laufwerk, das müssen die anderen auch.
* ddrescue läuft mit `-d` (am Cache vorbei), weil `fpt rescue` die Quelle immer so liest: Bei sterbenden Platten
  würden Vorauslesen und Wiederholungen des Betriebssystems das Laufwerk zusätzlich belasten.
* Beim Carving zählt neben der Zeit die Zahl der Funde: 400 echte Dateien (JPEG, PDF, PNG aus den
  Echtdaten-Images) sind an zufälligen Stellen in Zufallsdaten eingestreut.

## Messung 2026-12-02 – 4 Kerne, x86_64, 2048 MiB, Datei → Datei

| Aufgabe | Werkzeug | Zeit | Durchsatz |
|---|---|---|---|
| Abbild erstellen | dd bs=1M | 3.5 s | 578 MiB/s |
| Abbild erstellen | fpt image create | 5.3 s | 388 MiB/s |
| Abbild erstellen (mit Prüfsumme) | fpt image create --verify | 5.4 s | 377 MiB/s |
| Rettungsabbild (fehlerfrei) | GNU ddrescue -d + fsync | 5.8 s | 353 MiB/s |
| Rettungsabbild (fehlerfrei) | fpt rescue | 5.2 s | 396 MiB/s |
| Löschen 1× Nullen | dd if=/dev/zero | 3.0 s | 687 MiB/s |
| Löschen 1× Nullen | fpt wipe (ohne Verifikation) | 2.2 s | 915 MiB/s |
| Löschen 1× Nullen + Verifikation | fpt wipe --verify last | 2.8 s | 730 MiB/s |
| Löschen 1× Zufall | shred -n1 | 3.7 s | 555 MiB/s |
| Löschen 1× Zufall + Verifikation | fpt wipe random --verify last | 3.4 s | 595 MiB/s |
| Carving JPEG/PDF/PNG (400 eingestreut) | PhotoRec 7 – 400 Funde | 2.9 s | 708 MiB/s |
| Carving JPEG/PDF/PNG (400 eingestreut) | fpt carve – 400 Funde | 2.0 s | 1022 MiB/s |

Werkzeugversionen: dd (coreutils) 9.4; GNU ddrescue 1.27; PhotoRec 7.1, Data Recovery Utility, July 2019; fpt Festplatten-Toolkit (fpt) 2.4.0 (linux/amd64, go1.24.7)

## Einordnung

| Bereich | Ergebnis |
|---|---|
| **Rettungsabbild** | gleichauf mit GNU ddrescue (beide am Cache vorbei, beide mit fsync) |
| **Löschen** | so schnell wie dd/shred – mit Verifikation, die dd und shred gar nicht haben |
| **Carving** | rund 45 % schneller als PhotoRec bei gleicher Trefferzahl (400 von 400) |
| **Abbild erstellen** | langsamer als dd, weil fpt immer eine SHA-256-Prüfsumme bildet (auf dieser CPU ≈ 350 MB/s); dd prüft nichts |

Noch nicht gemessen: echte Laufwerke (HDD, SATA-SSD, NVMe) und das Retten von einer Platte auf eine andere – dort
liest und schreibt `fpt rescue` seit Version 2.4.0 parallel, was auf zwei getrennten Geräten mehr bringen sollte
als hier auf einer einzigen virtuellen Platte. Messungen auf echter Hardware sind willkommen (Ausgabe von
`scripts/benchmark.sh` als Issue).
