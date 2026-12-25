# Messungen: fpt im Vergleich mit dd, GNU ddrescue, shred und PhotoRec

Gemessen mit `scripts/benchmark.sh` – jeder kann das auf dem eigenen Rechner wiederholen:

```bash
sudo apt install gddrescue testdisk ffmpeg   # ddrescue, PhotoRec, große Testfotos
scripts/benchmark.sh 2048                    # Größe in MiB
```

Alle Werkzeuge bekommen dieselben Daten, nacheinander, Datei → Datei. Die absoluten Zahlen hängen stark vom
Rechner ab (diese Messung: virtuelle Maschine, Schwankungen von ±30 % zwischen Läufen). Aussagekräftig ist der
Vergleich der Werkzeuge untereinander. Damit der Vergleich fair ist:

* dd schreibt mit `conv=fsync`, ddrescue mit anschließendem `sync` – fpt schreibt Abbilder und Löschungen am
  Ende per fsync wirklich auf das Laufwerk, das müssen die anderen auch.
* ddrescue läuft mit `-d` (am Cache vorbei), weil `fpt rescue` die Quelle immer so liest: Bei sterbenden Platten
  würden Vorauslesen und Wiederholungen des Betriebssystems das Laufwerk zusätzlich belasten.
* Beim Carving zählt neben der Zeit die Zahl der Funde. Die Dateien liegen an zufälligen Stellen in Zufallsdaten: einmal
  400 kleine Fotos und PDFs, einmal Fotos mit 2 bis 5 MB, wie sie aus einer Kamera kommen. Beide Programme suchen nach
  allen Dateitypen, die sie kennen.

## Messung 2026-12-25 – 4 Kerne, x86_64, 2048 MiB, Datei → Datei

| Aufgabe | Werkzeug | Zeit | Durchsatz |
|---|---|---|---|
| Abbild erstellen | dd bs=1M | 1.3 s | 1543 MiB/s |
| Abbild erstellen | fpt image create | 3.6 s | 569 MiB/s |
| Abbild erstellen (mit Prüfsumme) | fpt image create --verify | 3.5 s | 577 MiB/s |
| Rettungsabbild (fehlerfrei) | GNU ddrescue -d + fsync | 3.1 s | 667 MiB/s |
| Rettungsabbild (fehlerfrei) | fpt rescue | 1.1 s | 1801 MiB/s |
| Löschen 1× Nullen | dd if=/dev/zero | 1.3 s | 1551 MiB/s |
| Löschen 1× Nullen | fpt wipe (ohne Verifikation) | 0.7 s | 2864 MiB/s |
| Löschen 1× Nullen + Verifikation | fpt wipe --verify last | 1.9 s | 1060 MiB/s |
| Löschen 1× Zufall | shred -n1 | 2.7 s | 755 MiB/s |
| Löschen 1× Zufall + Verifikation | fpt wipe random --verify last | 2.0 s | 1014 MiB/s |
| Carving: 400 kleine Fotos und Dokumente | PhotoRec 7 – 400 Funde | 0.5 s | 3755 MiB/s |
| Carving: 400 kleine Fotos und Dokumente | fpt carve – 400 Funde | 0.4 s | 4904 MiB/s |
| Carving: 351 große Fotos | PhotoRec 7 – 351 Funde | 2.2 s | 910 MiB/s |
| Carving: 351 große Fotos | fpt carve – 351 Funde | 3.5 s | 588 MiB/s |

Werkzeugversionen: dd (coreutils) 9.4; GNU ddrescue 1.27; PhotoRec 7.1, Data Recovery Utility, July 2019; fpt Festplatten-Toolkit (fpt) 2.14, Entwicklungsstand (linux/amd64, go1.27.5)

## Einordnung

| Bereich | Ergebnis |
|---|---|
| **Rettungsabbild** | gut doppelt so schnell wie GNU ddrescue; fpt liest und schreibt gleichzeitig |
| **Löschen** | mit Nullen so schnell wie dd, mit Zufallsdaten schneller als shred – die Kontrolle danach schon eingerechnet |
| **Carving** | bei kleinen Dateien schneller als PhotoRec, bei großen Fotos langsamer; beide finden alle Dateien |
| **Abbild erstellen** | gut halb so schnell wie dd, weil fpt immer eine SHA-256-Prüfsumme bildet; dd prüft nichts |

**Warum ist PhotoRec bei großen Fotos schneller?** fpt prüft jedes gefundene Foto von Anfang bis Ende. So erkennt es
beschädigte Fotos und kann zerteilte zusammensetzen. PhotoRec macht das nicht. Schaltet man die Prüfung zum Vergleich ab,
braucht fpt für dieselben Fotos 0,9 bis 1,0 statt 3,4 bis 3,5 Sekunden, PhotoRec 2,2. Die Daten lagen dabei im
Arbeitsspeicher. Festplatten, SATA-SSDs und die meisten USB-Sticks liefern höchstens rund 550 MB pro Sekunde; dort bremst
das Laufwerk und nicht fpt.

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
| Carving über 2 GiB mit 979 kleinen Fotos | 2,5 s | 0,5 s |
| Carving über 2 GiB mit 360 großen Dateien (Fotos, PNG, Video, ZIP) | 10,8 s | 2,9 s |
| Carving über 16 MiB mit beschädigten Office-Dateien | 25 s | 2,3 s |
| Start eines Befehls | 80 ms | 11 ms |
