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
| Abbild erstellen | dd bs=1M | 1.5 s | 1403 MiB/s |
| Abbild erstellen | fpt image create | 3.8 s | 536 MiB/s |
| Abbild erstellen (mit Prüfsumme) | fpt image create --verify | 3.8 s | 539 MiB/s |
| Rettungsabbild (fehlerfrei) | GNU ddrescue -d + fsync | 3.2 s | 637 MiB/s |
| Rettungsabbild (fehlerfrei) | fpt rescue | 1.1 s | 1822 MiB/s |
| Löschen 1× Nullen | dd if=/dev/zero | 1.1 s | 1881 MiB/s |
| Löschen 1× Nullen | fpt wipe (ohne Verifikation) | 1.1 s | 1873 MiB/s |
| Löschen 1× Nullen + Verifikation | fpt wipe --verify last | 2.1 s | 958 MiB/s |
| Löschen 1× Zufall | shred -n1 | 3.0 s | 672 MiB/s |
| Löschen 1× Zufall + Verifikation | fpt wipe random --verify last | 2.1 s | 958 MiB/s |
| Carving: 400 kleine Fotos und Dokumente | PhotoRec 7 – 400 Funde | 0.6 s | 3545 MiB/s |
| Carving: 400 kleine Fotos und Dokumente | fpt carve – 400 Funde | 0.4 s | 4659 MiB/s |
| Carving: 351 große Fotos | PhotoRec 7 – 351 Funde | 2.3 s | 892 MiB/s |
| Carving: 351 große Fotos | fpt carve – 351 Funde | 2.8 s | 736 MiB/s |

Werkzeugversionen: dd (coreutils) 9.4; GNU ddrescue 1.27; PhotoRec 7.1, Data Recovery Utility, July 2019; fpt Festplatten-Toolkit (fpt) 2.14, Entwicklungsstand (linux/amd64, go1.27.5)

## Einordnung

| Bereich | Ergebnis |
|---|---|
| **Rettungsabbild** | gut doppelt so schnell wie GNU ddrescue; fpt liest und schreibt gleichzeitig |
| **Löschen** | mit Nullen so schnell wie dd, mit Zufallsdaten schneller als shred – die Kontrolle danach schon eingerechnet |
| **Carving** | bei kleinen Dateien schneller als PhotoRec, bei großen Fotos rund ein Fünftel langsamer; beide finden alle Dateien |
| **Abbild erstellen** | gut halb so schnell wie dd, weil fpt immer eine SHA-256-Prüfsumme bildet; dd prüft nichts |

**Warum ist PhotoRec bei großen Fotos etwas schneller?** fpt prüft jedes gefundene Foto von Anfang bis Ende. So erkennt es
beschädigte Fotos und kann zerteilte zusammensetzen. PhotoRec macht das nicht. Schaltet man die Prüfung zum Vergleich ab,
braucht fpt für dieselben Fotos rund eine Sekunde. Die Daten lagen dabei im Arbeitsspeicher. Festplatten, SATA-SSDs und die
meisten USB-Sticks liefern höchstens rund 550 MB pro Sekunde; dort bremst das Laufwerk und nicht fpt.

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

## Was 2.16 gegenüber 2.15 bringt

Gemessen auf 4 Kernen (Xeon 2,8 GHz, ohne SHA-Befehle im Prozessor), alt und neu abwechselnd, je 5 Läufe, mittlerer
Wert. Testdaten: 20 000 Dateien mit 1–48 KiB (zusammen 515 MiB, ein Fünftel doppelt), einmal als Ordner, einmal in einem
ext4-Abbild und einmal in einem FAT32-Abbild mit 10 000 gelöschten Dateien.

Zuerst alle vier Aufgaben mit 2.15:

| Aufgabe | Dauer |
|---|---|
| Sicherung (`backup run`, ext4-Abbild) | 2,49 s |
| Fotos sortieren (`photos sort`) | 2,10 s |
| Doppelte Dateien finden (`photos dups`) | 1,41 s |
| Gelöschte Dateien retten (`undelete`, FAT32) | 0,92 s |

Verbessert wurde die langsamste, die Sicherung: **2,48 s → 2,10 s** (15 % schneller). Der Arbeitsspeicher zum Packen wird
wiederverwendet, und die Prüfung auf leere Blöcke vergleicht viele Bytes auf einmal. Die gespeicherten Blöcke sind Byte
für Byte gleich. Den größten Teil der Zeit braucht weiter die Prüfsumme (SHA-256) und das Packen.

### Sicher speichern kostet Zeit

Seit 2.16 gelten gerettete Dateien und sortierte Fotos erst als fertig, wenn ihr Inhalt auf dem Datenträger liegt. Vorher
lag er beim Ende des Befehls zum Teil nur im Arbeitsspeicher – nach einem Stromausfall konnten halbe Dateien übrig
bleiben. Gleiche Testdaten und Messweise wie oben:

| Aufgabe | ohne | mit |
|---|---|---|
| Fotos sortieren (`photos sort`) | 1,64 s | 1,88 s |
| Gelöschte Dateien retten (`undelete`, FAT32) | 1,34 s | 2,21 s |

Der Unterschied ist vor allem das Schreiben auf die Platte selbst. fpt sichert dafür immer viele Dateien auf einmal.
Jede einzeln gesichert wäre viel langsamer gewesen (Retten: 11,7 s, Fotos sortieren: 4,5 s). Gemessen unter Linux.

### Abbild erstellen: geprüft, nichts geändert

Vermutet war, dass Lesen, Prüfsumme und Schreiben aufeinander warten. Das stimmt nicht: Sie laufen schon gleichzeitig.
Gemessen mit 2048 MiB Zufallsdaten, Datei → Datei:

| Abschnitt | Dauer |
|---|---|
| Kopieren (`--verify=false`, ohne den letzten Punkt) | 6,3–8,4 s |
| davon reine Prüfsumme (SHA-256) | 6,3–8,3 s |
| Kopieren mit einer fast kostenlosen Prüfsumme (nur zum Messen) | 1,3–1,4 s |
| am Ende: Daten auf die Platte schreiben (`fsync`) | 0,8–1,0 s |
| Nachprüfen (Ziel zurücklesen, noch einmal SHA-256) | 6,4–9,2 s |

Die Grenze ist hier die Prüfsumme: SHA-256 schafft auf diesem Prozessor nur 250–330 MB/s, weil ihm die SHA-Befehle
fehlen. `dd` rechnet keine Prüfsumme und prüft nicht nach. Ausprobiert wurde, schon während des Kopierens laufend auf
die Platte zu schreiben: 16,65 s → 15,68 s (6 %, je 7 Läufe). Das liegt unter 10 % und wurde nicht eingebaut. Auf
Rechnern mit SHA-Befehlen kann das Bild anders aussehen; dort wurde nicht gemessen.

### Übersicht der Oberfläche mit einem trägen Laufwerk

Zehn simulierte Laufwerke, eines antwortet erst nach 8 s. Gemessen im Browser (Chromium), alt und neu abwechselnd, je
5 Läufe, mittlerer Wert. An echten Laufwerken wurde nicht gemessen.

| Bis … | 2.15 | 2.16 |
|---|---|---|
| alle zehn in der Tabelle stehen | 16,4 s | 0,2 s |
| Zustand und Belegung der neun anderen da sind | 32,5 s | 2,6 s |
| auch das träge Laufwerk fertig ist | 32,5 s | 16,4 s |

Vorher wurde die Liste dreimal hintereinander gelesen, jedes Mal mit Warten auf das langsamste Laufwerk. Die 2,6 s
stammen vom Anlegen der simulierten Laufwerke.

