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

## Messung 2026-12-25 – 4 Kerne, x86_64, 2048 MiB, Datei → Datei

| Aufgabe | Werkzeug | Zeit | Durchsatz |
|---|---|---|---|
| Abbild erstellen | dd bs=1M | 2.0 s | 1020 MiB/s |
| Abbild erstellen | fpt image create | 3.4 s | 595 MiB/s |
| Abbild erstellen (mit Prüfsumme) | fpt image create --verify | 3.3 s | 622 MiB/s |
| Rettungsabbild (fehlerfrei) | GNU ddrescue -d + fsync | 2.7 s | 746 MiB/s |
| Rettungsabbild (fehlerfrei) | fpt rescue | 1.1 s | 1831 MiB/s |
| Löschen 1× Nullen | dd if=/dev/zero | 0.8 s | 2434 MiB/s |
| Löschen 1× Nullen | fpt wipe (ohne Verifikation) | 0.8 s | 2592 MiB/s |
| Löschen 1× Nullen + Verifikation | fpt wipe --verify last | 1.4 s | 1454 MiB/s |
| Löschen 1× Zufall | shred -n1 | 2.7 s | 749 MiB/s |
| Löschen 1× Zufall + Verifikation | fpt wipe random --verify last | 1.6 s | 1318 MiB/s |
| Carving JPEG/PDF/PNG (400 eingestreut) | PhotoRec 7 – 400 Funde | 0.4 s | 5187 MiB/s |
| Carving JPEG/PDF/PNG (400 eingestreut) | fpt carve – 400 Funde | 2.5 s | 825 MiB/s |

Werkzeugversionen: dd (coreutils) 9.4; GNU ddrescue 1.27; PhotoRec 7.1, Data Recovery Utility, July 2019; fpt Festplatten-Toolkit (fpt) 2.13.1 (linux/amd64, go1.27.5)

## Einordnung

| Bereich | Ergebnis |
|---|---|
| **Rettungsabbild** | gut doppelt so schnell wie GNU ddrescue; fpt liest und schreibt gleichzeitig |
| **Löschen** | mit Nullen so schnell wie dd, mit Zufallsdaten schneller als shred – die Kontrolle danach schon eingerechnet |
| **Carving** | langsamer als PhotoRec bei gleicher Trefferzahl (400 von 400) |
| **Abbild erstellen** | gut halb so schnell wie dd, weil fpt immer eine SHA-256-Prüfsumme bildet; dd prüft nichts |

**Warum ist PhotoRec beim Carving schneller?** Die Daten lagen hier schon im Arbeitsspeicher, es zählt also nur die
Rechenzeit. fpt dekodiert jedes gefundene Foto vollständig, meldet beschädigte und setzt zerteilte zusammen – das
Durchsuchen selbst macht weniger als die Hälfte der Zeit aus. Auf Festplatten, SATA-SSDs und USB-Sticks bremst bei beiden
das Laufwerk.

Noch nicht gemessen: echte Laufwerke (HDD, SATA-SSD, NVMe) und das Retten von einer Platte auf eine andere.
Messungen auf echter Hardware sind willkommen (Ausgabe von `scripts/benchmark.sh` als Issue).

## Was 2.14 gegenüber 2.13 bringt

Gleicher Rechner, Daten im Arbeitsspeicher. Auf echten Laufwerken ist oft das Laufwerk die Grenze, nicht fpt.

| Aufgabe | 2.13 | 2.14 |
|---|---|---|
| Komprimiertes Abbild (`.img.gz`) erstellen | 201 MiB/s | 280 MiB/s |
| … prüfen | 349 MiB/s | 770 MiB/s |
| … zurückspielen | 234 MiB/s | 430 MiB/s |
| E01-Abbild erstellen | 44 MiB/s | 187 MiB/s |
| LUKS-Abbild anlegen | 8,4 s | 3,7 s |
| Schlüssel im RAM-Abbild suchen (`findkey`) | 3,7 MB/s | 1075 MB/s |
| RAID-Aufbau erkennen, 4 Platten | 7,8 s | 0,3 s |
| Carving über 512 MiB mit einem zerteilten Foto | 5,5 s | 1,2 s |
| Start eines Befehls | 80 ms | 11 ms |
