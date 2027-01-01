# Handbuch – Festplatten-Toolkit (`fpt`)

Dieses Handbuch beschreibt typische Aufgaben Schritt für Schritt. Eine Übersicht aller Funktionen
steht in der [README](../README.md); jeder Befehl erklärt seine Optionen mit `fpt <befehl> --help`.

> Zum ersten Kennenlernen – Herunterladen, Starten auf Windows/macOS/Linux und die wichtigsten
> Aufgaben mit Bildern – gibt es die kürzere **[Anleitung](ANLEITUNG.md)**. Komplette Abläufe für
> konkrete Aufträge (Live-Stick, fremden Laptop starten, infizierte Platte, Neuinstallation, BIOS-Schädling)
> stehen im **[Praxis-Leitfaden](PRAXIS.md)**, jede einzelne Funktion (Menü, Oberfläche, Befehle) in der
> **[Funktionsreferenz](FUNKTIONEN.md)**.

## Inhalt

1. [Erste Schritte](#1-erste-schritte)
2. [Quellen: Laufwerke, Images, RAID, verschlüsselt, Netzwerk](#2-quellen)
3. [Laufwerk sicher löschen (Weitergabe, Entsorgung)](#3-laufwerk-sicher-löschen)
4. [Gelöschte Dateien wiederherstellen](#4-gelöschte-dateien-wiederherstellen)
5. [Defektes Laufwerk retten](#5-defektes-laufwerk-retten)
6. [Verschlüsselte Laufwerke](#6-verschlüsselte-laufwerke)
7. [NAS und RAID](#7-nas-und-raid)
8. [Rettung über das Netzwerk](#8-rettung-über-das-netzwerk)
9. [USB-Sticks: Live-System, Linux (PC/ARM), Multiboot, Windows-Installation](#9-usb-sticks)
10. [Klonen, Images, Partitionen – und regelmäßig sichern](#10-klonen-images-partitionen)
11. [Diagnose](#11-diagnose)
12. [Automatisierung](#12-automatisierung)
13. [Fehlerbehebung](#13-fehlerbehebung)

Dazu: [**Durchgespielte Beispiele**](#durchgespielte-beispiele) – sechs komplette Abläufe vom ersten
bis zum letzten Schritt.

---

## Durchgespielte Beispiele

Sechs häufige Aufgaben, jeweils von Anfang bis Ende. Die Beispiele nutzen die Kommandozeile (gut zum
Mitlesen und Nachvollziehen); in der grafischen Oberfläche führt jeder Assistent durch dieselben
Schritte und zeigt am Ende denselben Befehl an. Gerätenamen wie `/dev/sdb` sind Beispiele – das richtige
Gerät zuerst mit `fpt list` ermitteln (Modell und Größe prüfen!). Unter Windows heißen Laufwerke
`\\.\PhysicalDrive1`, unter macOS `/dev/disk4`.

### Beispiel 1: Laufwerk vor dem Verkauf sicher löschen

Ziel: eine gebrauchte Platte oder SSD so löschen, dass nichts wiederherstellbar ist, mit Nachweis.

```bash
fpt list --smart                              # 1) Welches Gerät? Modell und Größe merken
fpt wipe /dev/sdb --method auto --plan        # 2) Was würde passieren? (ändert nichts)
fpt wipe /dev/sdb --method auto \             # 3) Löschen mit Zertifikat
    --operator "M. Huber" --customer "Auftrag 2025-042" --cert-dir zertifikate
fpt cert verify zertifikate/*.json            # 4) Zertifikat prüfen
```

Was passiert: `--method auto` wählt das zur Laufwerksart passende Verfahren – Festplatten werden
überschrieben, SSDs/NVMe per Firmware-Löschung (inkl. Reservebereiche) mit Markerkontrolle. fpt fragt
vor dem Schreiben nach und vergleicht Seriennummer, Größe und den Zeitpunkt des Ansteckens mit der Anzeige (Verwechslungsschutz).
Wird ein Laufwerk nach der Auswahl ab- und wieder angesteckt, wählst du es deshalb neu aus.
Danach liegt in `zertifikate/` ein signiertes Zertifikat (JSON + PDF) mit Einstufung nach NIST SP
800-88 Rev. 2. Oberfläche: **Sicher löschen → Laufwerk löschen**.

### Beispiel 2: Versehentlich gelöschte Fotos von einer Speicherkarte zurückholen

Ziel: eine geleerte oder „formatierte“ SD-Karte nach Bildern durchsuchen.

```bash
fpt undelete /dev/sdc --filter "*.jpg" --out gerettet     # 1) Mit Namen, falls Dateisystem intakt
fpt carve /dev/sdc gerettet --types bilder                # 2) Nichts gefunden? Nach Signatur suchen
fpt carve /dev/sdc gerettet --types bilder --bifragment   # 3) Zusätzlich zweiteilige Fotos ohne Struktur
```

Was passiert: `undelete` findet gelöschte Dateien samt Namen, solange das Dateisystem (FAT/exFAT) die
Einträge noch hat. Ist die Karte formatiert oder überschrieben, findet `carve` Bilder an ihrer Signatur –
ohne Namen, dafür unabhängig vom Dateisystem. Auf vollen Karten zerfallen Dateien oft in Bruchstücke;
`carve` setzt JPEGs, Videos und ZIP/Office-Dateien von selbst wieder zusammen (siehe Carving).
`--bifragment` probiert für übrige JPEGs zusätzlich jede Lücke durch (langsam).
**Immer auf ein anderes Laufwerk** retten (`--out`), nie auf die Karte selbst. Oberfläche:
**Datenrettung → Gelöschte Dateien suchen** bzw. **Dateien per Signatur suchen**.

### Beispiel 3: Daten von einem defekten Laptop-Datenträger retten

Ziel: eine klickende oder lesefehlerhafte Platte sichern und dann aus der Kopie Dateien holen.

```bash
fpt rescue /dev/sdb rettung.img --direct --fs-first --retries 3   # 1) Schonend sichern
# … Lauf abgebrochen? Einfach denselben Befehl erneut – er setzt an der Mapdatei fort.
fpt undelete rettung.img --all --out gerettet                     # 2) Aus der Kopie Dateien holen
fpt rescue-report --out bericht.pdf --map rettung.img.map --files gerettet   # 3) Kundenbericht
```

Was passiert: `rescue` liest zuerst die guten Bereiche und die Dateisystem-Metadaten (`--fs-first`),
schwierige Stellen zuletzt; `--direct` spricht das Laufwerk mit kurzem Timeout direkt an und schont so
eine sterbende Platte. Die Mapdatei (`rettung.img.map`) macht den Lauf **fortsetzbar** – jederzeit
abbrechen und später weiterlesen. Danach arbeitet man nur noch mit der Image-Datei, nie mehr mit dem
Original. Oberfläche: **Datenrettung → Defektes Laufwerk sichern**.

### Beispiel 4: VeraCrypt-Container anlegen – und ein vergessenes Kennwort suchen

Ziel: einen verschlüsselten Container erstellen und zeigen, wie man ein vergessenes Kennwort (nur beim
eigenen Container!) durchprobiert.

```bash
fpt encrypt tresor.hc --type veracrypt --cipher AES-Twofish --size 2G   # 1) Container anlegen
fpt crack tresor.hc --veracrypt --cipher AES-Twofish \             # 2) Kennwort suchen (eigener Container)
    --wordlist woerter.txt --rules
fpt unlock tresor.hc --out offen.img                               # 3) Mit Kennwort öffnen
```

Was passiert: `encrypt --type veracrypt` legt einen echten VeraCrypt-Container an (fertig mit exFAT formatiert),
den auch das Original-VeraCrypt öffnet; `--cipher` wählt Einzelchiffre oder Kaskade (AES, Serpent, Twofish, Camellia oder
z. B. AES-Twofish). `crack` probiert Kennwörter aus einer Wortliste mit Regeln durch – gibt man
`--cipher` an, muss fpt nicht alle Verfahren testen und ist viel schneller. Es gibt keine Hintertür:
starke Zufallskennwörter bleiben praktisch unknackbar. Oberfläche: **Verschlüsselung →
Verschlüsselten Container anlegen** bzw. **Vergessenes Kennwort suchen**.

### Beispiel 5: Auf eine neue, größere SSD umziehen

Ziel: eine alte Platte 1:1 auf eine neue SSD kopieren.

```bash
fpt list                                      # 1) Quelle (alt) und Ziel (neu) identifizieren
fpt clone /dev/sda /dev/sdb --used-only       # 2) Klonen (nur belegte Bereiche = schneller)
```

Was passiert: `clone` kopiert die Quelle Bit für Bit auf das Ziel und prüft es danach per SHA-256
(standardmäßig an). `--used-only` überspringt freien Platz der Dateisysteme (NTFS, ext, FAT, exFAT) und
ist dadurch deutlich schneller. **Alles auf dem Ziel wird überschrieben.** Den zusätzlichen Platz einer
größeren SSD schlägt man anschließend mit der Datenträgerverwaltung (Windows), dem Festplatten-
dienstprogramm (Mac) oder GParted (Linux) der letzten Partition zu. Oberfläche: **Klonen & Images →
Laufwerk klonen**.

### Beispiel 6: Verschlüsseltes Laufwerk eines defekten Rechners öffnen

Ziel: an die Daten einer BitLocker-/LUKS-/VeraCrypt-Platte, die als zweites Laufwerk angeschlossen ist.

```bash
fpt unlock /dev/sdb --info                                 # 1) Welche Verschlüsselung? Welche Partition?
FPT_KEY='Kennwort' fpt undelete "crypt:/dev/sdb#2" --all --out gerettet   # 2) Entschlüsselt lesen
FPT_KEY='Kennwort' fpt unlock /dev/sdb --part 2 --out offen.img           # 3) Oder ganzes Image
```

Was passiert: `unlock --info` zeigt das Verfahren (BitLocker, LUKS1/2, VeraCrypt, FileVault) und die
Partitionen, ohne etwas zu ändern. Mit dem Präfix `crypt:` liest jeder andere Befehl (`undelete`,
`carve`, `image`) direkt durch die Verschlüsselung hindurch; den Schlüssel gibt man verdeckt ein oder
über `FPT_KEY`. Bei BitLocker sind auch der 48-stellige Wiederherstellungsschlüssel oder eine
`.BEK`-Datei (`FPT_KEYFILE`) möglich. Oberfläche: **Verschlüsselung → Verschlüsseltes Laufwerk öffnen**.

> **Vorsicht mit `FPT_KEY`:** Eine Umgebungsvariable ist kein geheimer Ort. Mit `FPT_KEY='…' fpt …`
> landet das Kennwort in der Shell-Historie (`~/.bash_history`), und solange fpt läuft, können
> Administratoren es unter Linux in `/proc/<PID>/environ` lesen. Am sichersten ist die verdeckte
> Eingabe (einfach weglassen, fpt fragt nach). In Skripten: Kennwort aus einer Datei mit Rechten
> `0600` lesen (`FPT_KEY="$(cat ~/.fpt-kennwort)" fpt …`), danach `unset FPT_KEY`; in Bash verhindert
> ein vorangestelltes Leerzeichen den Eintrag in die Historie (mit `HISTCONTROL=ignorespace`).

---

## 1. Erste Schritte

1. Passende Datei aus den Releases laden (siehe README):
   * Windows: `fpt-gui-windows-amd64.exe` – **Doppelklick**, UAC-Abfrage bestätigen, das Programmfenster öffnet sich.
   * macOS: `fpt-macos-app.zip` – entpacken, „Festplatten-Toolkit.app“ in „Programme“ ziehen, **Doppelklick**,
     Administratorkennwort eingeben. Beim ersten Start: macOS 15+ *Systemeinstellungen → Datenschutz &
     Sicherheit → „Dennoch öffnen“*, macOS 11–14 Rechtsklick → *Öffnen*.
   * Linux: `fpt-linux-amd64` – ausführbar machen (`chmod +x fpt-linux-amd64` oder Dateimanager →
     Eigenschaften → „Als Programm ausführen“), dann Doppelklick bzw. `./fpt-linux-amd64 gui`;
     die Kennwortabfrage kommt von polkit.
   * Dauerhaft ins Startmenü/Anwendungsmenü (mit Symbol): GUI → *Info → Einrichten* oder `fpt install-desktop`.
   * Oder über einen Paketmanager (apt, dnf, zypper, AUR, Snap, Homebrew, winget, Scoop, Chocolatey –
     Befehle im README). Die Pakete bringen man-Seite (`man fpt`) und Tab-Vervollständigung mit; fpt
     erkennt die Paketinstallation und verweist bei `fpt update --install` auf den Paketmanager.
   * **Tab-Vervollständigung ohne Paket:** `fpt completion bash|zsh|fish|powershell` gibt das Skript aus,
     z. B. `fpt completion bash | sudo tee /etc/bash_completion.d/fpt` oder in PowerShell
     `fpt completion powershell | Out-String | Invoke-Expression` (für immer: in `$PROFILE` eintragen).
     Vervollständigt werden Befehle, Unterbefehle, Optionen und sonst Dateinamen. `fpt man` erzeugt die
     man-Seite.
2. Für die Kommandozeile mit Administrator-/Root-Rechten starten:
   * Windows: Rechtsklick → „Als Administrator ausführen“ (Eingabeaufforderung oder PowerShell als Administrator).
   * Linux: `sudo ./fpt-linux-amd64`
   * macOS: `sudo ./fpt-macos-arm64` – macOS erlaubt keine direkten Laufwerksbefehle (SMART, Sanitize …);
     für volle Funktion das [Live-System](#91-live-system) verwenden.
3. Ohne Parameter erscheint das **Menü**; `fpt gui` öffnet die **grafische Oberfläche** (siehe Abschnitt 1.1).
   Per Doppelklick (ohne Terminal) startet fpt immer gleich die grafische Oberfläche.
4. `fpt list --smart` zeigt alle Laufwerke mit Größe, Typ, Seriennummer und Gesundheitszustand.
   Das Systemlaufwerk ist mit `SYSTEM` markiert und gegen Schreiben gesperrt. **Echte Laufwerke stehen immer
   zuerst**; virtuelle (Loop-/Snap-Geräte, eingehängte Abbilder wie DMG/VHD) sind standardmäßig ausgeblendet –
   zuschaltbar mit `fpt list --all`, in der Oberfläche über das Kästchen „Virtuelle Laufwerke“, dauerhaft mit
   `fpt config set show-virtual ja` (oder `FPT_SHOW_VIRTUAL=1`).
5. **Berichte und Nachweise:** Nach jedem Auftrag schreibt fpt einen Bericht ohne Namen, Seriennummern, Dateinamen und Kennwörter
   (Ordner `fpt-Berichte` neben den Zertifikaten). `fpt report` zeigt die Liste, `fpt report send NR` öffnet das fertige Formular auf
   GitHub, `fpt report done NR` hakt ab; auch von einem angesteckten Live-Stick. Abschalten: `FPT_KEIN_BERICHT=1`.
   Aus der Oberfläche, dem Menü und im Live-System entsteht nach Aufträgen wie Klonen, Retten oder Prüfen dazu ein signierter
   **Arbeitsnachweis** als PDF (Ordner `fpt-Nachweise`, mit Seriennummer, prüfbar mit `fpt cert verify`). `fpt config set nachweis ja`
   schaltet ihn auch auf der Kommandozeile ein, `nein` überall aus, `auto` ist die Vorgabe.
6. **Wenig Arbeitsspeicher:** fpt misst, wie viel Speicher frei ist, und macht auf kleinen Rechnern weniger gleichzeitig. Mit
   `FPT_MEM=256` (in MB) lässt sich die Grenze selbst setzen.
7. **Sprache:** Standard ist Deutsch (österreichische Schreibweise). Dazu kommen Englisch (`en`),
   Französisch (`fr`), Italienisch (`it`), Spanisch (`es`), Niederländisch (`nl`) und Polnisch (`pl`) für
   Oberfläche *und* Befehlsausgaben: in der GUI die Sprachauswahl unten links, im Menü die Taste **s**,
   auf der Kommandozeile `fpt --lang fr BEFEHL …` oder dauerhaft `FPT_LANG=fr`; im Live-System die
   Startmenüeinträge „English, US keyboard“ bzw. unter „Weitere Sprachen / Other languages“
   (Kernelparameter `fpt.lang=xx`). Beim ersten Start übernimmt fpt die Sprache des Systems.
   Zertifikate, Sammelberichte und Etiketten erscheinen in der gewählten Sprache; die signierten Daten
   (JSON) bleiben deutsch, damit die Signatur unabhängig von der Anzeigesprache gilt. Fallakten bleiben
   deutsch. Fehlt einem Text die Übersetzung, erscheint er auf Englisch. Die Übersetzungen außer Englisch
   sind noch nicht muttersprachlich gegengelesen.
8. **Aktualisieren:** `fpt update` zeigt die Version, `fpt update --check` prüft online auf eine neuere
   Fassung – ohne Voreinstellung aus dem GitHub-Projekt, mit Anzeige der Neuerungen; eine eigene Quelle legt
   `fpt config set update-url URL` fest. `fpt update --install` aktualisiert fpt selbst: lädt die passende
   Datei (System, Prozessor, Oberflächen- oder Konsolenfassung, ältere Systeme), prüft sie gegen
   `SHA256SUMS.txt`, startet sie probeweise und ersetzt erst dann das Programm – schlägt ein Schritt fehl,
   bleibt die alte Fassung unverändert. Ab 2.8.0 ist `SHA256SUMS.txt` zusätzlich mit einem eigenen
   Schlüssel signiert (Ed25519, `SHA256SUMS.txt.sig`); fpt prüft die Signatur vor dem Update und vor dem
   Laden der Live-ISO und verweigert beides, wenn sie fehlt oder nicht passt. So kann auch ein gekaperter
   GitHub-Zugang kein gefälschtes Update unterschieben. In der Oberfläche unter *Info & Hilfe → Version & Aktualisierung →
   Jetzt aktualisieren*; danach startet fpt von selbst neu und das Fenster lädt die neue Fassung.
   Liegt fpt in einem Ordner ohne Schreibrecht, sagt fpt das und verweist auf die Download-Seite.

### 1.1 Grafische Oberfläche

`fpt gui` öffnet ein eigenes Programmfenster (Edge, Chrome, Chromium oder Brave im App-Modus – ohne
Adressleiste). Ist keiner dieser Browser installiert, öffnet sich der Standardbrowser. Das Fenster zu
schließen beendet fpt; laufen dann noch Aufträge, öffnet sich das Fenster erneut.

* **Übersicht**: Schnellaktionen, alle Laufwerke als Tabelle mit Art, Größe, Zustand und Belegung, dazu laufende
  Aufträge, Empfehlungen, Zertifikate und der SMART-Verlauf.
  Ein Klick öffnet die **Laufwerksansicht** mit Partitionstabelle, SMART-Werten und allen Aktionen.
* **Aufgaben** (linke Leiste): jede Funktion als Assistent. Rechts steht eine Zusammenfassung mit dem
  entsprechenden Kommandozeilenbefehl. Zerstörerische Aktionen verlangen das Eintippen von „LÖSCHEN“ (in anderen Sprachen das angezeigte Wort, z. B. „ERASE“);
  das Systemlaufwerk ist nicht auswählbar.
* **Dateien und Ordner** wählt der eingebaute Dialog aus (auch Laufwerksbuchstaben bzw. `/media`).
* **Aufträge**: beliebig viele parallel, jeweils mit Fortschritt, Geschwindigkeit, Restzeit und Ausgabe;
  „Abbrechen“ stoppt geordnet (Löschen und Rettung lassen sich später fortsetzen). Abschlüsse werden
  als Benachrichtigung angezeigt.
* **Gelöschte Dateien suchen**: Nach der Suche erscheint eine Liste mit Suche, Filter (nur gelöschte,
  gute Chance, alle) und Sortierung; ausgewählte Dateien werden in einen Ordner auf einem anderen
  Laufwerk wiederhergestellt.
* **Aufträge bleiben erhalten**: abgeschlossene Aufträge (Befehl, Zeiten, Ergebnis, letzte 200 Ausgabezeilen)
  stehen auch nach einem Neustart in der Liste, markiert mit dem Startzeitpunkt – die letzten 200, gespeichert
  im Benutzerprofil (`…/fpt/auftragsverlauf.jsonl`, Linux `~/.config`, Windows `%AppData%`, macOS
  `~/Library/Application Support`). „Aus Liste entfernen“ löscht auch dort. Kennwörter stehen nie darin.
* **Zertifikate**: Übersicht der Löschzertifikate mit Signaturprüfung, Anzeigen/Drucken als HTML.
* Ablageorte: Zertifikate in `Dokumente/fpt-Zertifikate`, gerettete Dateien in `Dokumente/fpt-Rettung`
  (änderbar in jedem Assistenten).

Rechte: Die GUI fragt beim Start selbst mit dem Dialog des Systems nach Administratorrechten –
Windows per Benutzerkontensteuerung, macOS per Administratordialog, Linux per polkit (`pkexec`).
Das Fenster läuft dabei weiter als angemeldeter Benutzer. Wird abgelehnt, läuft fpt eingeschränkt
(Images und Dateien gehen, Laufwerke nicht). Alternativ im Terminal `sudo fpt gui`; die automatische
Abfrage schaltet `FPT_NO_ELEVATE=1` ab. Optionen: `--browser` (Standardbrowser statt eigenem Fenster),
`--no-window` (nur Adresse ausgeben, z. B. für den Zugriff per SSH-Tunnel).

Gerätenamen:

| System | Beispiele |
|---|---|
| Linux | `/dev/sdb`, `/dev/nvme0n1`, `/dev/mmcblk0` |
| Windows | `\\.\PhysicalDrive1` oder kurz `1`, Laufwerksbuchstaben `D:` |
| macOS | `disk2` (bzw. `/dev/rdisk2`) |

**Tastatur im Live-System:** Deutsch ist voreingestellt; in der Shell `tastatur us` (oder `de`, `at`,
`ch`, `fr`, `uk`) wechselt die Belegung. Im Startmenü gibt es einen Eintrag „US keyboard“.

---

## 2. Quellen

Überall, wo fpt ein Laufwerk erwartet, darf auch Folgendes stehen – fpt liest es dann wie ein Laufwerk:

| Quelle | Beispiel | Bedeutung |
|---|---|---|
| Image-Datei | `sicherung.img`, `sicherung.img.gz` | Rohabbild |
| Container | `vm.vhdx`, `disk.vmdk`, `x.qcow2`, `y.vdi`, `fall.E01`, `fall.Ex01`, `mac.dmg` | virtuelle/forensische Formate, automatisch erkannt (mehrteilige: erstes Segment angeben) |
| RAID | `raid:md:a.img,b.img,missing` | Linux-md/Synology/QNAP anhand der Metadaten |
| RAID manuell | `raid:5,64K,ls:/dev/sdb,/dev/sdc,missing` | Ebene, Chunkgröße, Layout, Mitglieder |
| Entschlüsselt | `crypt:/dev/sdb#2`, `crypt:bild.img@1048576` | BitLocker/LUKS in Partition 2 bzw. ab Byte-Offset |
| Netzwerk | `fpt://192.168.1.20:7777/0?fp=…&token=…` | von `fpt serve` freigegebenes Laufwerk |

Quellen lassen sich verschachteln: `crypt:raid:md:a.img,b.img,c.img#1`.

**Snapshot-Ketten (differenzielle VHD/VHDX, VMDK, QCOW2, VDI):** Die Basis- bzw. Elterndatei muss im
selben Ordner wie der Snapshot liegen – fpt folgt aus Sicherheitsgründen keinen Pfaden aus dem
Image-Kopf in andere Ordner (ein manipuliertes Image könnte sonst fremde Dateien oder Laufwerke
mitlesen lassen). Liegt die Basis woanders, gibt man sie ausdrücklich an:

```
fpt --basis /mnt/vm/basis.qcow2 undelete /mnt/fall/snap.qcow2 --out /mnt/gerettet
fpt --basis D:\VMs\basis.vhdx --basis E:\Snap\mitte.avhdx info E:\Snap\aktuell.avhdx
```

Bei mehrstufigen Ketten jede Stufe mit eigenem `--basis` angeben; fpt ordnet sie über den Dateinamen
im Image-Kopf zu (ist nur eine angegeben, gilt sie auch bei abweichendem Namen). In der Oberfläche
erscheint dafür bei Snapshot-Dateien das Feld „Basisdatei der Snapshot-Kette“. Erlaubt sind nur
normale Dateien, keine Laufwerke.

---

## 3. Laufwerk sicher löschen

### Welches Verfahren? – fpt wählt selbst

`fpt wipe GERÄT` (bzw. in der Oberfläche „Automatisch – passend zur Laufwerksart“) erkennt die Art des
Laufwerks und löscht so, wie es für diese Art richtig ist. `fpt wipe GERÄT --plan` zeigt das Vorgehen
vorher an, ohne etwas zu ändern.

**Wie lange dauert das?** Vor dem Bestätigen nennt fpt für jedes Laufwerk die **geschätzte Dauer** (auch im
Bestätigungsdialog der Oberfläche und mit `--plan`). Dafür liest fpt kurz an Anfang, Mitte und Ende – bei
Festplatten ist der innere Rand nur halb so schnell wie der äußere – und rechnet Durchgänge und Prüfung
hoch. Weil Schreiben langsamer sein kann als Lesen, steht eine Spanne da (Festplatte bis 10 %, SSD bis 40 %,
USB-Stick bis 70 % langsamer). Firmware-Löschungen: die Angabe des Laufwerks selbst (ATA Secure Erase),
Krypto-Löschung Sekunden. Bei mehreren Laufwerken kommt die Gesamtdauer dazu (mit `--parallel` zählt das
langsamste).

| Laufwerksart | Was fpt macht | Erreicht (NIST 800-88) |
|---|---|---|
| **Festplatte (HDD)** | versteckten Bereich (HPA) freilegen, Zufall + Nullen, beides vollständig geprüft | Clear – für die Weitergabe ausreichend |
| **SSD (SATA), NVMe-SSD, SSD am USB-Adapter** | **Firmware-Löschung** (Sanitize Crypto/Block, Enhanced Secure Erase, NVMe Format) – erfasst auch Reserve- und Over-Provisioning-Bereiche; vorher geschriebene Zufallsmarker beweisen danach, dass wirklich gelöscht wurde | **Purge** (je nach Verfahren, siehe unten) |
| SSD ohne nutzbare Firmware-Löschung („frozen“, USB-Adapter blockiert, Firmware lügt) | Ersatzweg: einmal Zufall, vollständig geprüft, danach TRIM – mit Tipp, wie die Firmware-Löschung doch klappt | Clear – im Zertifikat steht „Reservebereiche: NEIN“ |
| **Hybridfestplatte (SSHD)** | Firmware-Löschung (leert auch den Flash-Cache), danach einmal überschreiben und prüfen | Purge |
| **USB-Stick, Speicherkarte, eMMC** | einmal Zufall, vollständig geprüft, TRIM (diese Medien haben keinen Löschbefehl) | Clear – bei hohem Schutzbedarf vernichten (DIN 66399 E) |
| USB-Laufwerk, dessen Art sich nicht feststellen lässt | wie USB-Stick (einmal Überschreiben genügt auch einer Festplatte) | Clear |
| Verschlüsselt mit LUKS oder BitLocker | zusätzlich möglich: **Krypto-Löschung** in Sekunden (siehe unten) | – |
| Selbstverschlüsselnd (Opal), Kennwort unbekannt | PSID-Werksreset (Etikett): `fpt opal GERÄT --psid-revert PSID` | Purge |
| **Logisches Laufwerk eines Hardware-RAID-Controllers** (Dell PERC, Broadcom/LSI MegaRAID, HPE Smart Array, Microchip/Adaptec, Areca, 3ware, Intel RST) | einmal Zufall über das ganze Volume, vollständig geprüft; Hinweis mit den Befehlen für den JBOD/HBA-Modus (`storcli`, `perccli`, `ssacli`, `arcconf` …) und für SMART der Einzelplatten | Clear – nur der Nutzbereich des Volumes; Parität, Hot Spares und Reservebereiche NICHT |

**Server mit RAID-Controller:** fpt erkennt logische Laufwerke am Hersteller/Modell, das der Controller
meldet (z. B. „DELL PERC H730P“, „HP LOGICAL VOLUME“), unter Linux zusätzlich am Treiber (`megaraid_sas`,
`hpsa`, `smartpqi`, `aacraid`, `arcmsr`, `3w-*`). `fpt info GERÄT` zeigt das an. Für ein Zertifikat je Platte:
Volume auflösen, Controller auf JBOD/HBA stellen (der Löschplan nennt den Befehl) und jede Platte einzeln
löschen – dann erreicht fpt die Platten direkt, mit Firmware-Löschung und SMART. Ehrliche Grenze: Mangels
Server-Hardware ist das nur mit simulierten Laufwerken und den bekannten Kennungen geprüft.

**Warum nicht 7 oder 35 Durchgänge?** Auf Flash-Speicher (SSD, Stick, Karte) landet jeder Schreibvorgang
über den Flash Translation Layer auf irgendwelchen freien Speicherzellen – die Reserve- und
Over-Provisioning-Bereiche erreicht **kein** Überschreiben, egal wie oft. Mehr Durchgänge verbrauchen nur
Lebensdauer (TBW) und Zeit. fpt verlangt deshalb für Mehrfachverfahren auf Flash-Speicher eine
ausdrückliche Bestätigung (`--flash-passes` bzw. Schalter in der Oberfläche) und zeigt die Schreibmenge an.
Bei Festplatten reicht seit Jahren ein Durchgang; wer eine Vorgabe erfüllen muss, wählt sie trotzdem:
`fpt wipe --list-methods` zeigt alle 25 Standards (`--method bsi-vsitr`, `--method dod-3` …).
Bei Löschstation und Flottenlöschung gilt ein ausdrücklich gewähltes Verfahren als bestätigt.

**Das Zertifikat sagt ehrlich, was erfasst wurde**: Laufwerksart, Vorgehen, erreichte NIST-Stufe,
„Erfasst: Nutzbereich · versteckte Bereiche · Reserve-/Over-Provisioning-Bereiche ja/NEIN“, umgeleitete
(defekte) Sektoren laut SMART, das Ergebnis der Markerkontrolle und eine Stichprobe des Inhalts danach.

Das einfache ATA Security Erase gilt bei SSDs nur als „Clear“, NVMe Format mit Datenlöschung als „herstellerabhängig“:
Beide sichern die Reservebereiche nicht zu. fpt nimmt sie nur, wenn das Laufwerk nichts Besseres anbietet.

**Unterbrochen?** Beim Überschreiben denselben Befehl noch einmal starten, fpt macht dort weiter, auch mitten in der Prüfung.
Fällt bei einem ATA Security Erase der Strom aus, ist das Laufwerk danach mit dem Kennwort `fpt` gesperrt; `fpt sanitize GERÄT`
hebt das auf und löscht neu. Hat jemand anderer ein Kennwort gesetzt, braucht es `--password`.

**Lügende Firmware**: Untersuchungen haben SSDs gefunden, die „gelöscht“ melden, ohne zu löschen. fpt
schreibt vor der Firmware-Löschung 64 Zufallsmarker und prüft danach zusätzlich 256 Stichproben – ist
auch nur einer davon unverändert, gilt die Firmware-Löschung als gescheitert und fpt nimmt den Ersatzweg.

### Nur eine Partition, Gegenprobe, Sammelbericht

```bash
sudo fpt wipe /dev/sdb --part 2          # nur Partition 2 löschen, Rest bleibt
sudo fpt wipe /dev/sdb --proof           # nach dem Löschen Carving-Gegenprobe (0 Treffer = bewiesen)
fpt cert report zertifikate --out loeschbericht.pdf   # viele Zertifikate → ein PDF-Nachweis (mit Logo)
fpt cert export zertifikate --out zertifikate.csv     # Liste für Excel/Inventarsystem (.json für Skripte)
```

**Teillöschung** (`--part`, `--range`): Gelöscht wird **nur** dieser Bereich, durch Überschreiben mit
Verifikation (NIST „Clear“). Firmware-Löschung, TRIM und HPA-Entfernung wirken immer auf das ganze Laufwerk
und sind deshalb ausgeschlossen; `--quick`, `--remove-hpa` und `--sanitize-first` werden abgelehnt. Das
Zertifikat nennt den Bereich („NUR Byte … · übriger Nutzbereich unverändert“). Die Vorschau vor dem Eintippen
von `LÖSCHEN` zeigt genau dieses Vorgehen.

Die Gegenprobe durchsucht den gelöschten Bereich anschließend wie ein Rettungswerkzeug und schreibt
„bestanden – keine Datei mehr auffindbar“ ins Zertifikat. Der Sammelbericht fasst alle Zertifikate eines
Ordners mit Firmenlogo (`fpt config logo`), Summen und Unterschriftenfeldern zusammen – praktisch für
Wiederverkauf/ITAD. Automatisch beim Anschließen löscht die **Löschstation** (`fpt station`);
zeitgesteuert über die Aufgabenplanung des Betriebssystems (cron, Aufgabenplanung, launchd).

**Inventarnummer und Strichcodes:** Mit `--asset NR` (Assistent: *Inventarnummer*) trägt das Zertifikat die
Inventarnummer des Kunden. PDF- und HTML-Zertifikat zeigen Inventar- und Seriennummer zusätzlich als
**Strichcode (Code 128)** – ein Handscanner überträgt sie direkt ins Inventar- oder Entsorgungssystem; das
Etikett bekommt den Strichcode der Inventarnummer unter dem QR-Code. Umlaute kann Code 128 nicht darstellen,
solche Nummern stehen nur als Text da. `fpt cert export` (Assistent *Zertifikatsliste*) schreibt alle
Zertifikate eines Ordners als CSV (Excel, Semikolon, UTF-8) oder JSON – mit Inventar- und Seriennummer,
Ergebnis, Stufe nach NIST 800-88 und Technik nach IEEE 2883. Jede Signatur wird dabei geprüft; ein
verändertes Zertifikat steht nur mit Dateiname und „ungültig“ in der Liste.

### Löschen oder vernichten?

| Situation | Ausreichend | Hinweis |
|---|---|---|
| Weiterverkauf, Rückgabe, Spende (normaler Schutzbedarf) | Löschen nach NIST 800-88 *Clear* (Überschreiben + Verifikation) | Standardfall, Zertifikat von fpt |
| SSD/NVMe, auch Reservebereiche erfassen | *Purge*: Hardware-Löschung (Sanitize / Krypto-Löschung) | Krypto-Löschung macht alle Daten in Sekunden unlesbar, sofern die Firmware korrekt arbeitet – fpt prüft das mit Fingerabdrücken |
| Laufwerk defekt (nicht mehr beschreibbar) | **Vernichtung** | Löschen ist nicht möglich |
| Hoher/sehr hoher Schutzbedarf (DSGVO Art. 9-Daten, Geschäftsgeheimnisse) | Löschen **und** Vernichtung nach DIN 66399 (Schutzklasse 2: Stufe 3–5, Schutzklasse 3: Stufe 4–7) | interne Richtlinie bzw. Datenschutzbeauftragte entscheiden |
| Eingestufte Verschlusssachen (VS-NfD und höher) | nur nach Verschlusssachenanweisung (VSA) und BSI-Vorgaben | fpt ist **kein** vom BSI zugelassenes Löschprodukt; dort gelten zugelassene Verfahren bzw. Vernichtung in vorgegebener Stufe |

DIN 66399 unterscheidet Materialklassen – **H** Festplatten, **E** elektronische Speicher (SSD, USB-Stick,
Karten), **T** magnetische Bänder/Disketten, **O** optische Medien – und Stufen 1–7 (z. B. H-5: Partikel
≤ 320 mm², E-5: ≤ 10 mm²). **Entmagnetisieren (Degaussen) wirkt nur bei magnetischen Medien**, nicht bei
SSDs oder USB-Sticks – fpt lehnt diese Kombination ab.

### Physische Vernichtung dokumentieren

fpt vernichtet nichts selbst, stellt aber ein signiertes Vernichtungszertifikat aus – auf Wunsch
verknüpft mit dem vorherigen Löschzertifikat und mit Fotos (SHA-256 im Zertifikat):

```bash
fpt destroy /dev/sdb --method shred --din H-5 --particle "≤ 320 mm²" --machine "Intimus 1000" \
    --witness "B. Zeuge" --photo vorher.jpg --photo nachher.jpg --wipe-cert zertifikate/fpt-zertifikat-….json
fpt destroy --model "Samsung 870 EVO" --serial S5Y1… --media ssd --method shred --din E-4 --provider "Akten-Vernichtung GmbH"
```

In der Oberfläche: *Sicher löschen → Physische Vernichtung dokumentieren*.

### Viele Rechner löschen (Flottenlöschung)

Für IT-Rückläufer, Leasing-Rückgaben oder Schulungsräume: eine **Zentrale** sammelt die Löschzertifikate
aller Rechner, prüft jede Signatur und zeigt eine Übersicht (mit CSV-Export). Die Rechner starten
das fpt-Live-System über das Netzwerk und löschen **automatisch alle eingebauten Laufwerke**.

```bash
fpt fleet server --dir ~/fpt-zentrale --iso fpt-live.iso --method nist-random --countdown 60 --poweroff
```

Die Ausgabe nennt:
* die **Übersicht** (`https://IP:8443/?t=…`, im Browser öffnen; Zertifikat ist selbstsigniert),
* die **Melde-Adresse** `fpts://IP:8443/TOKEN?fp=…` – für einzelne Löschungen:
  `fpt wipe /dev/sdb --report 'fpts://…'` (oder Feld „An Zentrale melden“ im Assistenten),
* den **Netzwerkstart** und eine fertige **dnsmasq**-Einstellung (Proxy-DHCP neben dem vorhandenen
  Router – dnsmasq vergibt keine Adressen, es nennt den Rechnern nur den Startserver).

**Netzwerkstart mit Secure Boot:** UEFI-Rechner starten über den von Microsoft signierten **shim** und den
signierten **Netz-GRUB** aus dem Live-ISO, die fpt selbst per **TFTP** (Port 69) ausliefert. Secure Boot
kann also **eingeschaltet bleiben**; im BIOS muss nur der Netzwerkstart (PXE) aktiviert sein. Die
dnsmasq-Einstellung dazu, wie `fpt fleet server` sie ausgibt:

```
port=0
dhcp-range=192.168.1.10,proxy          # IP des fpt-Rechners
dhcp-match=set:ipxe,175
pxe-service=tag:!ipxe,X86-64_EFI,"fpt",bootx64.efi,192.168.1.10
pxe-service=tag:!ipxe,BC_EFI,"fpt",bootx64.efi,192.168.1.10
pxe-service=tag:!ipxe,x86PC,"fpt",undionly.kpxe,192.168.1.10   # nur mit Paket „ipxe“
dhcp-boot=tag:ipxe,http://192.168.1.10:8080/boot.ipxe
```

Ältere Rechner mit klassischem BIOS starten über iPXE (`undionly.kpxe` aus dem Paket `ipxe`, ebenfalls
per fpt-TFTP). UEFI-HTTP-Boot ohne TFTP geht mit der Adresse `http://IP:8080/bootx64.efi`. Den
TFTP-Port ändert `--tftp-listen` (leer = aus); ohne die signierten Lader im ISO (ältere `fpt-live.iso`)
bleibt nur iPXE, das bei aktivem Secure Boot nicht startet.

**Mehrere Mitarbeiter oder Standorte:** Jeder bekommt einen eigenen Zugang, der sofort gilt und
einzeln widerrufen werden kann; die Übersicht zeigt, über welchen Zugang gemeldet wurde:

```bash
fpt fleet zugang --dir ~/fpt-zentrale "Lager Wien"            # anlegen, zeigt Melde-Adresse und Übersicht
fpt fleet zugang --dir ~/fpt-zentrale                         # alle Zugänge auflisten
fpt fleet zugang --dir ~/fpt-zentrale "Lager Wien" --entfernen # widerrufen
```

**Übersicht, Export, Sammelbericht:** Die Übersicht filtert nach **Kunde/Auftrag**, **Zeitraum** und
Suchtext (Seriennummer, Modell, Rechner …). Mit denselben Filtern gibt es den **CSV-Export** und den
**Sammelbericht** – einen druckbaren **Löschnachweis je Kunde** mit allen Laufwerken, Zertifikat-IDs
und Unterschriftsfeldern (im Browser *Drucken → Als PDF speichern*).

Ablauf auf jedem Rechner: Netzwerkstart → Live-System → Liste der Laufwerke (Startmedium und
eingehängte Laufwerke bleiben) → **Countdown** (Abbruch mit Eingabetaste) → paralleles Löschen →
Zertifikate an die Zentrale → Ausschalten. Ohne PXE geht es auch per USB-Stick: im Startmenü des
Live-Systems mit `e` (UEFI) bzw. `Tab` (BIOS) an die Kernel-Zeile anhängen:
`fpt.auto=wipe fpt.report=fpts://IP:8443/TOKEN?fp=… fpt.method=nist-random fpt.countdown=60 fpt.poweroff=1`.

> **Achtung:** Jeder Rechner, der so startet, löscht nach dem Countdown alle Laufwerke. Die Zentrale
> mit `--iso` nur in einem **abgetrennten Netz** betreiben. Außerhalb des Live-Systems verweigert
> `fpt fleet agent` den Start, solange nicht `--confirm-all` angegeben ist.

Die Verbindung zur Zentrale ist TLS-verschlüsselt und an den Fingerabdruck gebunden; Zertifikate
mit ungültiger Signatur werden abgewiesen. Geprüft in einer VM mit **erzwungenem Secure Boot**
(UEFI-Firmware mit Microsoft-Schlüsseln) in einem Testnetz mit eigenem Router-DHCP und dnsmasq als
Proxy-DHCP: Netzwerkstart über shim → GRUB → Kernel per fpt-TFTP, die virtuelle Platte wird vollständig
gelöscht, das Zertifikat bei der Zentrale gemeldet, der Rechner schaltet sich aus. Gegenprobe: ein
unsignierter GRUB wird von der Firmware abgewiesen.

### Löschstation (viele Einzellaufwerke)

Für Löschbetriebe mit Wechselrahmen, Docking-Stationen oder USB-Adaptern: `fpt station` wartet auf neu
angeschlossene Laufwerke und löscht jedes automatisch – mehrere gleichzeitig, mit Zertifikat, Etikett mit
QR-Code und optional Meldung an die Zentrale. Laufwerke, die beim Start schon da sind (z. B. das
Systemlaufwerk), bleiben unberührt, auch wenn sie nach einem Wackelkontakt anders heißen. Fehlt so ein Laufwerk gerade,
löscht die Station auch kein anderes mit gleichem Modell und gleicher Größe. Nach dem Anschließen bleiben `--settle` Sekunden (Standard 10), in
denen Herausziehen den Vorgang abbricht. Die Anzeige zeigt je Laufwerk Modell, Seriennummer, Fortschritt
und „fertig – entnehmen“.

```bash
sudo fpt station --confirm-station --method nist-random --operator "M. Muster" --customer "Leasing Huber"
```

In der Oberfläche: *Sicher löschen → Löschstation* (läuft, bis der Auftrag abgebrochen wird).

### Rechner-Inventar und Etiketten

Für Wiederverkauf und Rücknahme (ITAD) hält `--computer` die Daten des **Rechners**, in dem das Laufwerk
eingebaut ist, im signierten Zertifikat fest: Hersteller, Modell, Seriennummer, Typ (Notebook, Desktop …),
Prozessor, eingebauter Arbeitsspeicher (aus der SMBIOS-Tabelle) und Akku-Zustand (Kapazität in % der
Nennkapazität, Ladezyklen). Bei der Flottenlöschung geschieht das automatisch; die Zentrale zeigt die
Rechnerdaten in Übersicht, CSV und Sammelbericht. Nur anzeigen: `fpt inventory`.

**Etiketten mit QR-Code** zum Aufkleben auf Laufwerk oder Gerät: `--label` legt beim Löschen ein Etikett
neben das Zertifikat, `fpt cert label *.json` erzeugt einen Bogen aus beliebig vielen (geprüften)
Zertifikaten – A4 mit 3 × 8 Etiketten 70 × 37 mm (z. B. Zweckform 3475) oder `--format 62x29` für
Etikettendrucker (z. B. Brother DK-11209). In der Zentrale gibt es den Bogen für die aktuelle Auswahl.
Der QR-Code enthält Zertifikat-ID, Seriennummer, Ergebnis und Datum und ist mit jedem Handy lesbar.

```bash
sudo fpt wipe /dev/sda --method nist-random --computer --label --asset INV-4711
fpt cert label zertifikate/*.json --out etiketten.html
```

### Ablauf mit Zertifikat

```bash
sudo fpt info /dev/sdb                      # Modell, Seriennummer, HPA/DCO, Löschfähigkeiten prüfen
sudo fpt wipe /dev/sdb --method nist-random --remove-hpa \
     --operator "M. Muster" --customer "Auftrag 4711" --asset "INV-0815" --cert-dir zertifikate
```

* `--remove-hpa` entfernt vorher versteckte Bereiche (HPA), damit wirklich alle Sektoren gelöscht werden.
* `--verify last|all|sample:10|none` steuert die Kontrolle (Standard: letzter Durchgang).
* Bricht der Vorgang ab (Stromausfall, Strg+C), setzt `fpt wipe … --resume` an derselben Stelle fort.
* Mehrere Laufwerke gleichzeitig: `fpt wipe /dev/sdb /dev/sdc /dev/sdd --parallel`.

Das Zertifikat entsteht als JSON (maschinenlesbar, signiert), **PDF** (direkt, ohne Browser; mit QR-Code
der Zertifikatsnummer und einer Fußzeile mit Werkzeug, Version, Zertifikat-ID und Seitennummer auf jeder
Seite), HTML (druckbar) und TXT. Verbindlich ist die signierte JSON-Datei – PDF, HTML und TXT sind ihre
lesbaren Fassungen. In der **Oberfläche** legt der Knopf **„PDF ⭳“** in der Zertifikatsübersicht das PDF direkt
im **Download-Ordner** ab (Linux: der XDG-Download-Ordner, sonst `~/Downloads`); ein Hinweis zeigt den Pfad
mit „Öffnen“ und „Ordner öffnen“. Bei der Fernbedienung (Handy/Laptop) lädt der Browser des anderen Geräts
die Datei wie gewohnt herunter. Ein Zertifikat entsteht bei **jedem** Löschauftrag automatisch; ausdrücklich abschalten lässt es sich
mit **`--no-cert`** (oder einem leeren `--cert-dir`).
Prüfen: `fpt cert verify zertifikate/fpt-zertifikat-….json`. Den öffentlichen Schlüssel zeigt
`fpt cert key`; mit `--pubkey` lässt sich gegen einen bekannten Schlüssel prüfen.

**Was das Zertifikat zusätzlich belegt:**

* **Statistische Konfidenz** (bei Hardware-Löschung mit Stichprobenkontrolle): Aus der Zahl der zufälligen
  Stichproben ohne Restdaten berechnet fpt, welcher Anteil höchstens noch Daten tragen könnte – z. B.
  „99 % sicher, dass höchstens 0,9 % des Datenträgers nicht gelöscht wurden“. Die Zahl ist nachrechenbar:
  f = 1 − 0,01^(1/n) bei n Stichproben.
* **SMART vorher → nachher**: Zustand sowie neu zugewiesene und schwebende Sektoren vor und nach der
  Löschung. Belegt, dass es derselbe Datenträger ist und während des Vorgangs keine neuen Defekte
  entstanden sind.
* **HPA/DCO lückenlos**: versteckte Bereiche werden immer ausgewiesen – auch „nicht vorhanden“ bzw.
  „entfällt (kein ATA/SATA-Laufwerk)“ – samt nativer Kapazität, wenn sie von der sichtbaren abweicht.
  Hat fpt eine HPA gerade erst freigelegt, bricht es vor dem Löschen ab: Das Betriebssystem sieht den Bereich
  erst, wenn das Laufwerk neu angesteckt ist (eingebaut: Rechner aus- und wieder einschalten). Danach löscht
  derselbe Befehl alles.
* **Einstufung nach NIST SP 800-88 Rev. 2 und IEEE 2883-2022**: Rev. 2 (September 2025) legt die Stufen
  *Clear*, *Purge* und *Destroy* fest und verweist für die Verfahren je Datenträger auf IEEE 2883. Das
  Zertifikat nennt die erreichte Stufe und das Verfahren in den Begriffen von IEEE 2883 (z. B. „Purge –
  Block Erase (Firmware)“, „Clear – Overwrite“). Es behauptet nicht mehr, als belegt ist: Teillöschungen,
  TRIM, fehlgeschlagene oder nur eingeleitete Löschungen erhalten **keine** Stufe; Überschreiben von
  Flash-Speicher bleibt *Clear* (mit Hinweis auf nicht erfasste Reservebereiche); Krypto-Löschung von
  LUKS/BitLocker ist *Purge* nur, wenn keine Schlüsselkopie existiert. Bei Vernichtung (`fpt destroy`)
  vermerkt das Zertifikat, dass IEEE 2883 Schreddern allein für moderne HDD/SSD nicht als *Destruct*
  anerkennt – mit `--wipe-cert` eines Purge-Löschzertifikats ist die vorherige Löschung belegt.

### Zeitstempel nach RFC 3161

Die Signatur belegt, dass ein Zertifikat unverändert ist – aber nicht, **wann** es entstand (die Uhr des
Rechners lässt sich verstellen). Ein Zeitstempeldienst (TSA) bestätigt das unabhängig: fpt schickt nur den
SHA-256 der Zertifikatsdatei – nie ihren Inhalt – und legt die signierte Antwort als `.tsr` daneben. Das
Zertifikat selbst bleibt unverändert, die Prüfkette ebenso.

```bash
fpt config set tsa https://zeitstempel.example/tsr   # Dienst einmal festlegen (oder --tsa URL je Aufruf)
fpt wipe /dev/sdb --method auto                      # Zertifikat + Zeitstempel
fpt cert timestamp zertifikate/fpt-zertifikat-….json # nachträglich, z. B. für ältere Zertifikate
fpt cert verify zertifikate/fpt-zertifikat-….json --tsa-ca tsa-stamm.pem
```

`cert verify` prüft den Zeitstempel mit: Er muss zur Datei passen (Hash), vom Dienst signiert sein (Signatur,
Dienstzertifikat mit Verwendungszweck „Zeitstempel“) und – mit `--tsa-ca` oder dem Zertifikatsspeicher des
Systems – zu einer vertrauenswürdigen Stammstelle führen. Ist der Dienst nicht erreichbar, entsteht das
Zertifikat trotzdem; fpt warnt und der Zeitstempel lässt sich später holen. In der Oberfläche:
**Zeitstempel für Zertifikat (RFC 3161)**; die Zertifikatsübersicht zeigt Zeitpunkt und Dienst. Die `.tsr`
lässt sich auch mit OpenSSL prüfen: `openssl ts -verify -in DATEI.tsr -data DATEI.json -CAfile tsa-stamm.pem`.

### Prüfkette über mehrere Löschungen

Alle Zertifikate, die in denselben Ordner geschrieben werden, bilden eine fortlaufende **Prüfkette**:
Jedes trägt eine laufende Nummer und den SHA-256 seines Vorgängers. Wird später ein Zertifikat entfernt,
ausgetauscht oder verändert, bricht die Kette an genau dieser Stelle.

```bash
fpt cert chain zertifikate                  # ganze Kette prüfen
fpt cert chain zertifikate --pubkey HEX     # zusätzlich gegen den Schlüssel der Organisation
fpt cert save E:\                           # alle Zertifikate auf einen USB-Stick (Linux/Live: /dev/sdX)
```

Ausgabe je Glied mit Nummer und Zertifikats-ID; am Ende „Prüfkette lückenlos und unverändert“ oder die
Stelle, an der sie unterbrochen ist (Exit-Code ≠ 0 – geeignet für Skripte und Audits). Der Kettenstand
liegt in der Datei `.fpt-chain-state` im Zertifikatsordner; sie gehört zum Ordner und sollte mit ihm
gesichert werden.

### Infizierte oder fremde Platte sicher reinigen

Soll eine Platte mit Schadsoftware oder unbekanntem Inhalt gereinigt und wieder nutzbar gemacht werden,
ohne dass der Schädling aktiv wird:

```bash
sudo fpt clean /dev/sdb --fs fat32 --fs-label SAUBER --cert-dir zertifikate
```

* fpt **hängt den Datenträger nie ein und führt nichts von ihm aus** – es schreibt nur Rohblöcke. Schadcode
  kann dabei nicht starten. Das Überschreiben zerstört ihn samt Bootsektoren, Partitionstabellen und – bei
  ATA – dem versteckten Bereich HPA. Lässt sich der nicht entfernen, steht im Zertifikat „TEILWEISE“. Einen per
  DCO verkleinerten Datenträger setzt `fpt hpa GERÄT --dco-restore` vorher zurück.
* Danach legt fpt eine frische Partitionstabelle und ein leeres Dateisystem an (FAT32 ohne Zusatzwerkzeuge;
  `--fs ntfs|exfat|ext4` nutzt die Werkzeuge des Betriebssystems).
* `--random` überschreibt mit Zufall statt Nullen (gleich sicher gegen Schadcode), `--proof` sucht danach
  per Carving nach Dateiresten (muss nichts finden), `--keep-table` legt kein
  neues Dateisystem an. Ein Zertifikat belegt den Vorgang.
* **Noch sicherer anschließen:** Die infizierte Platte über einen **Schreibschutz-Adapter** anschließen oder
  vom **fpt-Live-System** aus arbeiten – dann kann das Betriebssystem des Technikers sie gar nicht erst
  einhängen und automatisch starten.

In der Oberfläche: *Sicher löschen → Infizierte Platte sicher reinigen*.

#### Wie die Platte sicher anschließen?

Eine **infizierte Platte niemals in das laufende Windows eines Arbeits-PCs stecken** – schon beim Einhängen
kann der Schädling aktiv werden. fpt selbst hängt nichts ein, aber das Betriebssystem tut es oft automatisch,
bevor fpt überhaupt läuft. Sichere Wege:

* **Laptop/PC vom fpt-Live-Stick booten (empfohlen, ohne Ausbau).** Den zu reinigenden Rechner vom
  fpt-Live-USB starten und die **interne** Platte reinigen. Auf dem Live-System ist der USB-Stick das
  Systemlaufwerk; fpt sperrt es automatisch, die interne Platte bleibt reinigbar. Das infizierte System
  läuft dabei nie. So muss die Platte nicht ausgebaut werden.
* **Platte ausbauen und per USB-SATA-/NVMe-Adapter anschließen.** Dann am Arbeits-PC `fpt clean` nutzen.
  Noch sicherer mit einem **Schreibschutz-Adapter** zum vorherigen Begutachten (zum Reinigen muss der
  Schreibschutz natürlich aus sein).
* **Mac im Target-Disk-Modus** (nur Macs, über Thunderbolt/USB-C): Die interne Platte erscheint am anderen
  Mac als Laufwerk.

> **Achtung:** Ein **einfaches USB-Kabel zwischen zwei PCs** macht die interne Platte **nicht** sichtbar –
> ein normaler PC-Laptop hat keinen „USB-Massenspeicher-Modus“. Für das Reinigen ohne Ausbau ist das
> Booten vom Live-Stick der richtige Weg.

#### Und wenn der Virus im BIOS/UEFI sitzt?

Ehrliche Einordnung – kein Datenträger-Werkzeug kann zaubern:

* **Auf dem Datenträger** liegende Bootteile (die EFI-Systempartition mit dem Bootloader, Bootsektoren)
  entfernt `fpt clean` bzw. `fpt wipe` restlos. Damit verschwinden auch dort eingenistete UEFI-Bootkits,
  deren sichtbarer Teil fast immer auf der Platte liegt.
* **Im Firmware-Flash** (SPI-Chip auf dem Mainboard) sitzende Schädlinge lassen sich mit keinem
  Datenträger-Werkzeug entfernen – auch nicht mit fpt. Das ist selten, aber möglich. Gegenmittel: ein
  **BIOS-/UEFI-Update des Herstellers** einspielen und **Secure Boot einschalten**. fpt flasht bewusst keine
  Firmware, weil ein falscher Flash das Mainboard unbrauchbar macht.
* Prüfen: `fpt bootsec` zeigt Secure-Boot-Status und Firmware-Version; `fpt bootsec GERÄT` durchsucht die
  EFI-Partition und markiert unbekannte Bootloader-Dateien (Heuristik über die Dateinamen, kein Virenscanner).

```bash
fpt bootsec              # Secure Boot, Firmware, wahrscheinliche Boot-Taste dieses Rechners
fpt bootsec /dev/sdb     # EFI-Partition der Platte auf auffällige Bootloader prüfen
fpt bootsec --keys       # Tabelle der Boot-Tasten je Hersteller
```

#### Vom Stick booten – welche Taste?

Welche Taste beim Einschalten ins Bootmenü führt, ist je Hersteller verschieden. `fpt bootsec --keys` zeigt
eine Tabelle (Acer F12, Dell F12, HP F9, Lenovo F12, MSI F11, Asus Esc/F8, Terra/Wortmann und Clevo F7 …). Steht die Taste nicht fest,
hilft oft **F12**. Bei Schnellstart aus einem noch laufenden Windows: *Umschalt+Neustart → „Ein Gerät
verwenden“ → USB*.

### Hardware-Löschung (SSD) einzeln

`fpt wipe` erledigt das automatisch; einzeln geht es so:

```bash
sudo fpt sanitize /dev/nvme0n1 --info       # verfügbare Verfahren
sudo fpt sanitize /dev/nvme0n1              # bestes Verfahren automatisch
sudo fpt sanitize /dev/sda --unfreeze       # SATA-SSD vom BIOS gesperrt („frozen“): kurzer Standby (Linux)
```

`--unfreeze` schickt den Rechner für 5 Sekunden in den Standby, der Bildschirm wird dabei schwarz. Das macht fpt nur,
wenn das Laufwerk wirklich gesperrt ist, und erst nach der Bestätigung. USB-Sticks kennen diese Sperre nicht.

Ist eine SATA-SSD dauerhaft „frozen“, hilft oft: Rechner in den Standby und wieder aufwecken,
oder das Laufwerk im laufenden Betrieb kurz abziehen (nur bei Hot-Plug-fähigen Anschlüssen).

### Krypto-Löschung (LUKS, BitLocker)

Ist ein Laufwerk oder eine Partition mit LUKS (Linux) oder BitLocker (Windows) verschlüsselt, reicht es,
das Schlüsselmaterial zu vernichten: bei LUKS Header und Schlüsselplätze (beide Kopien), bei BitLocker die
drei FVE-Metadatenblöcke. Der Rest bleibt verschlüsselt liegen und ist danach nur noch Zufall – auch mit
Kennwort oder Wiederherstellungsschlüssel. Das dauert Sekunden statt Stunden.

```bash
sudo fpt crypto-erase /dev/sdb#3           # Partition 3 (z. B. BitLocker-Laufwerk C:)
sudo fpt crypto-erase /dev/sdc             # ganzes LUKS-Laufwerk
```

fpt prüft danach, dass die Verschlüsselung nicht mehr erkennbar ist, und schreibt ein Zertifikat
(„Kryptografisches Löschen, NIST SP 800-88“). **Grenze auf Flash-Speicher:** Alte Kopien der
Schlüsselbereiche können in Reserveblöcken bleiben; dann schützt nur noch das Kennwort. Für NIST „Purge“
anschließend `fpt wipe` (automatisch: Firmware-Löschung). Geprüft mit cryptsetup (LUKS1, LUKS2) und echten
BitLocker-Abbildern (danach nicht mehr zu entsperren).

### Einzelne Dateien und freier Speicher

```bash
fpt shred geheim.docx Ordner/               # Inhalt, Namen und Cluster-Slack überschreiben
fpt wipe-free D:                            # Reste bereits gelöschter Dateien beseitigen
```

---

### Smartphones (Android, iPhone)

fpt kann angeschlossene Handys erkennen, sichern und löschen. **Android** über die Android Debug Bridge
(`adb`, Paket *android-tools-adb*/*platform-tools*; am Handy USB-Debugging einschalten). **iPhone/iPad**
über *libimobiledevice* (`idevice_id`, `ideviceinfo`, `idevicebackup2`; am iPhone „Vertrauen“ bestätigen).

```bash
fpt mobile list                       # angeschlossene Geräte
fpt mobile info                       # Modell, IMEI, Android-/iOS-Version, Verschlüsselung, Konten
fpt mobile backup --out handy-sicherung   # Fotos, Videos, Dokumente auf den Rechner
fpt mobile wipe --cert-dir zertifikate     # Werksreset mit Zertifikat
```

Ohne Root bzw. Jailbreak kommt kein Programm an den rohen Flash-Speicher – fpt sichert daher auf
Dateiebene und löscht über den **Werksreset** des Geräts. Weil Android (ab 6/10) und iOS den Speicher
immer verschlüsseln, ist der Werksreset eine **kryptografische Löschung** (NIST „Purge“): Der Schlüssel
wird verworfen, alle Daten sind sofort unlesbar. **Vor dem Löschen aus dem Google- bzw. Apple-Konto
abmelden**, sonst sperrt die Aktivierungssperre (FRP bei Android, „Wo ist?“ bei Apple) das Gerät.

Einschränkungen: Den iOS-Reset kann fpt nicht fernauslösen (nur Apple Configurator/MDV); fpt führt durch
den Ablauf am Gerät und prüft danach den Zustand. Bei Android gelingt das automatische Auslösen nur, wenn
das Gerät es erlaubt – sonst bestätigt man am Gerät (Einstellungen → Zurücksetzen). In der Oberfläche unter
*Sicher löschen*: „Smartphone: Infos / sichern / löschen“. Getestet mit einem nachgebildeten `adb`; an einem
echten Handy noch nicht erprobt.

## 4. Gelöschte Dateien wiederherstellen

**Wichtig:** Nach einem Datenverlust nichts mehr auf das betroffene Laufwerk schreiben. Gerettete
Dateien immer auf ein **anderes** Laufwerk speichern. Bei unsicherem Zustand zuerst ein Image
anlegen (Abschnitt 5) und mit dem Image arbeiten.

```bash
fpt undelete /dev/sdb                       # gelöschte Dateien auflisten (alle Partitionen)
fpt undelete /dev/sdb --part 2 --filter "*.jpg" --out /mnt/ziel/gerettet
fpt undelete bild.img --all --out ziel      # alle Dateien (auch nicht gelöschte) kopieren
fpt undelete bild.img --only-good --out ziel
```

Unterstützt: NTFS, FAT12/16/32, exFAT, ext2/3/4, XFS, btrfs, ZFS, F2FS, HFS+, APFS. Die Spalte „Chance“ zeigt,
ob die Daten noch vollständig vorhanden sind (gut / teilweise überschrieben / überschrieben).

**CDs, DVDs und ISO-Abbilder (ISO9660):** nur lesen, auch mit langen Namen (Rock Ridge, Joliet). Gelöschte Dateien
gibt es dort nicht – mit `--existing` (im Assistenten: *Auch vorhandene Dateien anzeigen*) holt fpt alle Dateien
heraus. Steht im UDF-Verzeichnis derselben Disc mehr (etwa bei Windows-ISOs), zeigt fpt dieses.
Unlesbare Ordner und Stellen werden gemeldet.

**SquashFS (Live-Sticks, Snaps, Router):** nur lesen, Version 4.0 mit gzip, xz, zstd, LZ4, LZO und LZMA, ebenfalls
mit `--existing`. Verknüpfungen werden nicht verfolgt (gerettet wird ihr Ziel als Text), Geräte-Dateien
übersprungen. Von den xz-Zusatzfiltern (BCJ), die manche Live-Systeme verwenden, kann fpt den für x86. Bei den
anderen (ARM, PowerPC …) wird das gemeldet, die betroffenen Teile bleiben leer und der Befehl endet mit einem
Fehler. In AppImage-Dateien beginnt das SquashFS erst hinter dem Programmteil – die
öffnet fpt nicht.

**F2FS (Android, SD-Karten):** fpt liest vorhandene und gelöschte Dateien samt Ordnern; komprimierte
Dateien (LZ4, Zstd, LZO, LZO-RLE) werden entpackt. Gelöschte Dateien findet es über ältere Fassungen der
Inode-Knoten, die F2FS liegen lässt, bis das Segment wiederverwendet wird – je länger nach dem Löschen
weitergearbeitet wurde, desto weniger bleibt. Ehrliche Grenze: Der Datenbereich aktueller Android-Handys
ist dateiweise verschlüsselt (fscrypt); solche Dateien erkennt fpt und benennt sie, entschlüsselt sie aber
nicht. Gut geeignet ist es für SD-Karten, ältere Handys, Images von `/data` ohne Verschlüsselung und
Linux-Rechner mit F2FS.

**SSD und NVMe:** Nach dem Löschen gibt das Betriebssystem die Blöcke per **TRIM** frei; die SSD liefert
dort danach meist nur noch Nullen – kein Programm kann diese Dateien zurückholen. fpt weist vor `undelete`
und `carve` darauf hin (auch im Assistenten der Oberfläche), nennt bei gelöschten Dateien mit genulltem
Anfang „Inhalt nur Nullen – typisch nach TRIM“ und meldet nach dem Carving, welcher Anteil der Fläche genullt
war. Bei SSDs zuerst Papierkorb, Schattenkopien bzw. Snapshots und Sicherungen prüfen. USB-Sticks und
Speicherkarten sind seltener betroffen (TRIM kommt über USB meist nicht an).

* **btrfs und APFS** speichern Änderungen als Kopie – fpt findet dort zusätzlich **frühere Versionen**
  geänderter Dateien („frühere Version (Generation …)“).
* **ZFS** ebenso: gelöschte Dateien und frühere Versionen kommen aus Snapshots und älteren
  Transaktionsständen; jeder Block wird per Prüfsumme bestätigt (siehe „ZFS“ weiter unten).
* **ext3/ext4** löscht die Blocklisten; fpt holt sie, wenn möglich, aus dem Journal zurück.
* Komprimierte Dateien (APFS: zlib/LZVN/LZFSE, btrfs: zlib/LZO/zstd, ZFS: lz4/lzjb/gzip/zle/zstd) werden
  automatisch entpackt.

Findet `undelete` nichts (Dateisystem zerstört oder überschrieben), bleiben:

```bash
sudo fpt part scan /dev/sdb --deep          # verlorene Partitionen suchen
sudo fpt part scan /dev/sdb --write gpt     # gefundene Partitionen als neue Tabelle schreiben
fpt carve /dev/sdb /mnt/ziel/carving --types bilder,office   # Dateien anhand ihres Inhalts
```

Carving findet Dateien ohne Namen und Ordner; `fpt carve --list-types` zeigt Formate und Gruppen.
Eigene Formate lassen sich in einer Textdatei beschreiben (`endung:name:hex[:offset[:maxMB[:endsignatur]]]`)
und mit `fpt carve … --signatures meine.txt` hinzufügen. Die Dateien heißen nach dem Sektor, in dem sie beginnen, etwa
`f000000002048.jpg`. Liegt der Anfang mitten im Sektor (`--unaligned`), folgt der Abstand in Byte: `f000000002048-100.jpg`.

**Zerstückelte Dateien zusammensetzen (Standard).** Auf vollen Datenträgern legt das Dateisystem eine
Datei in mehreren Bruchstücken ab; am Stück gelesen ist sie dann kaputt. `carve` setzt sie ohne
Dateisystem wieder zusammen – Bruchstückgrenzen liegen immer an Clustergrenzen (Vielfache von 4 KiB;
ist das Dateisystem im Abbild noch erkennbar – FAT, exFAT, NTFS, ext –, nimmt fpt dessen echte
Clustergröße). Geprüft wird mit dem, was das Format selbst mitbringt:

| Format | Prüfung | Ergebnis |
|---|---|---|
| MP4/MOV (H.264, H.265) | Lage und Größe jedes Videobilds laut Inhaltsverzeichnis (`stco`/`co64`, `stsz`), Kette der NAL-Köpfe | rekonstruiert; Hypothese, wenn Grenzen mitten in Bilddaten nicht eindeutig sind |
| MP3, AAC, AC-3, FLAC, Ogg/Opus | Kette der Rahmen bzw. Seiten, Prüfsummen (FLAC, Ogg), Verweise zwischen den Rahmen (MP3), Länge laut Vorspann | rekonstruiert; Hypothese, wenn die Datei ihre Länge nicht nennt |
| M4A/M4B (AAC) | Lage und Größe jedes Tonblocks laut Inhaltsverzeichnis, Anfang und Ende jedes Blocks | rekonstruiert, nur bei eindeutigen Grenzen; ALAC meist nicht möglich |
| ZIP, docx/xlsx/pptx, odt, jar, apk, epub | Zentrales Verzeichnis, CRC-32 und Größe jedes Eintrags | rekonstruiert (Prüfsumme belegt jedes Byte der Einträge) |
| JPEG (Baseline) | Huffman-Daten lückenlos, genaue Zahl der Bildblöcke, Neustartmarken in Folge, Dekoder | rekonstruiert mit Neustartmarken; ohne sie Hypothese |

Videos, deren Inhaltsverzeichnis woanders liegt, und ZIP-Dateien werden während der Suche vorgemerkt
und am Ende zusammengesetzt (auch das übersteht einen Abbruch mit `--resume`). Was nicht eindeutig
gelingt, wird wie bisher am Stück gespeichert. Jede Datei trägt im Bericht (`fpt-carve-bericht.csv`)
die Spalten `klasse` – **original**, **rekonstruiert** oder **hypothese** – und `nachweis` (womit sie
belegt ist bzw. welche Stellen unsicher sind); die Zusammenfassung zählt die drei Klassen, der
Kundenbericht (`fpt rescue-report`) ebenso. `--no-fragments` schaltet das Zusammensetzen ab.
Gemessen auf echten FAT32-Abbildern mit zerstückelt gespeicherten und gelöschten Dateien (Lücken mit
Text, Nullen und Zufallsdaten, Bruchstücke ab 4 KiB): 6 von 6 bzw. 5 von 6 Dateien bitgenau, die sechste
als Hypothese gekennzeichnet – ohne Zusammensetzen 1 von 6. Musik (70 gelöschte Lieder auf FAT32, davon 50 in 2 bis
52 Teilen): 66 bitgenau, ohne Zusammensetzen 29. Mit `--bifragment` probiert fpt bei übrigen
JPEGs zusätzlich jede Lücke zwischen zwei Bruchstücken durch (langsam, daher nicht voreingestellt).

Carving merkt sich laufend seinen Stand im Zielordner (`fpt-carve-stand.json`, Funde in
`fpt-carve-funde.csv`). Wird es abgebrochen – Strg+C, Stromausfall, Stick abgezogen –, geht es mit
`fpt carve QUELLE ZIEL --resume` dort weiter; `--restart` beginnt bewusst neu. fpt prüft vorher, ob
Quelle (Größe, erstes MiB) und Einstellungen noch dieselben sind. Antwortet das Laufwerk mitten drin
gar nicht mehr (vier ganze 16-MiB-Blöcke unlesbar), hält fpt an, statt die restliche Platte als
„Lesefehler“ durchzuarbeiten.

**Vorschaubilder (`fpt thumbs`):** Windows und Linux legen von jedem angesehenen Foto, Video und
Dokument ein Vorschaubild ab – Windows in `thumbcache_*.db` (Vista bis 11, bis 2560 Pixel), Linux
(GNOME, KDE, XFCE …) als PNG in `~/.cache/thumbnails`. Diese Ablagen liegen woanders als die
Originale und werden beim Löschen meist nicht mit gelöscht – sind die Fotos selbst längst
überschrieben, ist das Vorschaubild häufig noch da.

```bash
fpt thumbs /dev/sdb /mnt/ziel/vorschau            # ganzes Laufwerk, auch gelöschte Reste
fpt thumbs gerettet/Users/anna /mnt/ziel/vorschau # nur vorhandene Vorschaubild-Dateien in einem Ordner
```

fpt speichert jedes Bild einmal (Duplikate nach SHA-256 weg) und schreibt `fpt-vorschaubilder.csv`
mit Fundstelle, System, Kennung und Größe. Windows-Vorschaubilder zeigen den Inhalt, nicht den
Dateinamen; die Kennung im Namen verbindet die Größen desselben Originals. Linux-Vorschaubilder
nennen Pfad und Änderungszeit des Originals – die Datei heißt dann z. B. `Urlaub 1.jpg_256x192.png`.
Gemessen (ext4, 5 Fotos gelöscht, danach das Laufwerk zu 100 % vollgeschrieben): Carving fand noch 1
Foto heil und 1 Bruchstück, `fpt thumbs` alle 5 als Vorschaubild samt Namen.

**Was geht noch, wenn schon überschrieben wurde?** Ein überschriebener Sektor ist bei heutigen
Festplatten weg – auch Labore lesen den alten Inhalt nicht mehr aus (Versuche mit Rastermikroskop
trafen einzelne Bits kaum besser als Raten). Bei SSDs liegt der alte Inhalt zwar noch eine Weile in
Flash-Zellen, ist über die Schnittstelle aber nicht mehr erreichbar; nach TRIM liefert die SSD Nullen.
Was bleibt, sind **Kopien an anderer Stelle** – fpt sucht sie gezielt:

| Wo eine Kopie liegen kann | fpt |
|---|---|
| Vorschaubilder (Windows, Linux) | `fpt thumbs` |
| Schattenkopien (Windows), Snapshots (APFS/Time Machine lokal), frühere Versionen (btrfs, APFS) | `fpt vss list` → Quelle `vss:LAUFWERK#Nr`; `fpt undelete --snapshots` / `--snapshot NAME` |
| Nicht überschriebene Teile: Rest des Clusters, Dateien in Auslagerungsdatei und Caches | `fpt carve` (findet auch Teile, Status „teilweise“) |
| Ältere Fassungen derselben Datei im freien Bereich (Office speichert über eine neue Datei) | `fpt carve`, `fpt undelete` |
| Sicherungen, Cloud, Handy, Mail-Anhänge, Kamera-Karte | außerhalb des Laufwerks – zuerst dort suchen |

**Beschädigte Datenbanken:** `fpt dbrecover datei.sqlite --out tabelle.csv` liest Datensätze aus einer
defekten SQLite-Datenbank (Browserverlauf, Handy-Apps, Mediatheken) seitenweise aus – auch wenn ein
normales Programm sie ablehnt. Outlook-PST/OST und Exchange-EDB rettet man als ganze Datei (Carving bzw.
undelete) und öffnet sie im jeweiligen Programm.

**RAID/NAS automatisch:** `fpt raid auto /dev/sdb3 /dev/sdc3 /dev/sdd3` liest die Metadaten der Mitglieder,
bestimmt Reihenfolge und fehlende Platten und nennt die fertige `raid:md:…`-Angabe zum Retten – auch wenn
eine Platte fehlt (RAID 5: eine, RAID 6: zwei).

**Zeitachse:** `fpt undelete GERÄT --all --timeline-html zeitachse.html` erzeugt eine im Browser
durchsuch- und sortierbare Übersicht aller Datei-Ereignisse (erstellt/geändert/gelöscht).
fpt erkennt über 100 Ausgabetypen (Fotos inkl. HEIC und Kamera-RAW – CR2, CR3, NEF, ARW, DNG, PEF, SRW, ORF, RW2, RAF, IIQ u. a., jeweils mit der richtigen Endung –, Video, Audio, Office, PDF, RTF,
Archive wie RAR/7z/zip/tar/xz/zstd, Datenbanken, Outlook-PST, Schriften, Programme). Jede gefundene Datei
wird geprüft und als **heil**, **teilweise** oder **beschädigt** vermerkt (Spalte „zustand“ im CSV-Bericht).

Ist das Dateisystem ganz zerstört, findet `fpt undelete GERÄT --deep` verlorene oder überschriebene
Dateisysteme im ganzen Laufwerk (langsamer, aber gründlich) – in der Oberfläche der Schalter „Tiefensuche“.

### Datenkarte: Was liegt wo auf dem Datenträger?

Bevor man stundenlang sucht: `fpt datamap` zeigt in wenigen Minuten, **welche Art von Daten** wo liegt –
ohne Dateisystem, also auch nach Formatieren, Löschen oder bei unbekanntem Format. Jeder 64-KiB-Block
wird einer Art zugeordnet:

| Art | Woran erkannt | Bedeutung für die Rettung |
|---|---|---|
| Nullen / FF | nur 0x00 bzw. 0xFF | leer, gelöscht oder nach TRIM – hier ist nichts mehr |
| fast leer/Muster | Entropie unter 2 Bit/Byte | Füllmuster, spärliche Verwaltungsdaten |
| Text | ≥ 90 % druckbare Zeichen (ASCII, UTF-8, UTF-16) | Dokumente, Protokolle, Quelltext – Suche und Carving |
| Binärdaten | mittlere Entropie oder ungleich verteilte Bytes | Programme, Datenbanken, Dateisystem, unkomprimierte Bilder/Töne |
| komprimiert | Entropie ≥ 7, χ² über der Zufallsgrenze | Fotos, Videos, Musik, ZIP/Office, gzip/zstd – **Carving lohnt sich** |
| zufällig/verschlüsselt | Entropie ≥ 7, χ² wie reiner Zufall | BitLocker, VeraCrypt, LUKS, FileVault – oder xz/7z |
| nicht lesbar | Lesefehler | zuerst mit `fpt rescue` sichern |

```bash
fpt datamap /dev/sdb --quick --html karte.html      # Stichprobe: Minuten, auch bei mehreren TB
fpt datamap abbild.img --html karte.html --csv bereiche.csv   # lückenlos, alle Bereiche als CSV
fpt datamap /dev/sdb --start 1G --end 20G --png karte.png
```

Die HTML-Karte zeigt jeden Bereich als farbigen Bildpunkt (von links oben = Anfang bis rechts unten = Ende),
dazu Legende, Anteile und die größten zusammenhängenden Bereiche; zeigt man mit der Maus auf die Karte,
nennt sie Byte-Position und Art. In der Oberfläche: *Daten retten → Datenkarte* – die Karte erscheint
direkt im Auftrag.

Typische Fragen, die sie beantwortet: *Ist auf der formatierten Karte noch etwas?* (viel „komprimiert“ →
Carving starten) · *Ist das Laufwerk verschlüsselt?* (große violette Fläche ohne erkennbares Dateisystem →
`fpt unlock` bzw. `fpt findkey`) · *Hat die Löschung alles erfasst?* (nur Nullen/FF/Muster) · *Wo sind die
Lesefehler?*

**Wie sicher ist die Einordnung?** Gemessen an einem Abbild aus echten Daten (je 8 MiB): Nullen, FF, Text,
bzip2, JPEG, AES-verschlüsselt, WAV jeweils 100 % richtig; gzip 98 %, zstd 97 %, Programme 98 %. **xz/7z
ist von Verschlüsseltem nicht zu unterscheiden** (beides sieht wie reiner Zufall aus) – deshalb heißt die Art
„zufällig/verschlüsselt“. Von 2000 Zufallsblöcken wird höchstens einer falsch eingeordnet. Geschwindigkeit
rund 1 GB/s je Kern (das Laufwerk ist fast immer langsamer); `--quick` wertet 65 536 gleichmäßig verteilte
Blöcke aus – 1 TB in etwa 10 Sekunden.

### Datei-Slack: Reste überschriebener Dateien

Ein Dateisystem vergibt Platz nur in ganzen **Clustern** (meist 4 KiB, auf Speicherkarten 32–128 KiB).
Hinter dem Ende jeder Datei bleibt der Rest ihres letzten Clusters ungenutzt – und enthält oft noch, was
vorher dort stand. Diese Reste gehören zu Dateien, die längst gelöscht **und überschrieben** sind; weder
`undelete` noch Carving finden sie, denn ihr Anfang und ihr Verzeichniseintrag sind weg. Der Slack bleibt
erhalten, solange die neue Datei besteht.

```bash
fpt slack /dev/sdb --out slack/           # alle Partitionen
fpt slack karte.img --part 1 --out slack/ # eine Partition
```

fpt bestimmt für jede vorhandene Datei (NTFS, FAT12/16/32, exFAT, ext2/3/4) den letzten Cluster und liest
den Rest dahinter. Es meldet, wie viele Dateien Slack mit Inhalt haben, welcher Art er ist (Text,
komprimiert – z. B. Reste früherer Fotos –, Binärdaten), zeigt gefundenen **Text** (auch Windows-UTF-16)
und erkennt **Dateianfänge** an Sektorgrenzen (JPEG, PDF, ZIP …). Mit `--out`:

| Datei | Inhalt |
|---|---|
| `slack-bericht.csv` | je Datei: Lage, Größe, Art, erkannte Signatur, Textvorschau, Position in `slack.bin` |
| `slack-text.txt` | jeder Textfund mit Byte-Position und zugehöriger Datei |
| `slack.bin` | alle Slack-Inhalte am Stück (für `fpt search`, Hex-Ansicht oder eigene Werkzeuge) |
| `fragmente/` | Bruchstücke ab einem erkannten Dateianfang – meist unvollständig, also **Hypothese** |

In der Oberfläche: *Daten retten → Datei-Slack auswerten*.

**Wo lohnt es sich?** Wo der Rest des Clusters beim Schreiben nicht überschrieben wird: **Windows**
(NTFS, FAT, exFAT – es schreibt nur die Sektoren der Datei, der Rest des Clusters bleibt), **Kameras und
Handys auf Speicherkarten** (große Cluster). **Linux** schreibt bei 4-KiB-Clustern immer ganze Seiten und
nullt damit den Rest – dort ist der Slack meist leer (fpt meldet das). Gemessen: auf der Speicherkarte
einer Canon-Kamera (öffentlicher NPS-Testkorpus) haben 12 von 34 Fotos zusammen 112 KB Slack mit Resten
früherer Bilddaten; auf mit mtools beschriebenen FAT-Abbildern steht der alte Inhalt vollständig im Slack;
auf von Linux beschriebenen NTFS- und ext4-Abbildern ist er genullt.

**Genauigkeit der Textsuche:** Text muss gültiges UTF-8 bzw. UTF-16 sein, zu mindestens 80 % aus
Buchstaben, Ziffern und Leerzeichen bestehen und Wörter in üblicher Schreibung enthalten – in 64 MiB
Zufallsdaten (wie komprimierte Fotoreste) ergibt das 4 Scheinfunde. Übersprungen werden NTFS-komprimierte
und Dateien mit Lücken (sparse), weil ihr letzter Cluster nicht eindeutig ist.

### Abgeschnittene Fotos und Videos reparieren

Gerettete Aufnahmen sind oft am Ende abgeschnitten und lassen sich dann nicht öffnen. `fpt repair` ergänzt
die fehlende Abschlussmarke (JPEG, PNG), entfernt Müll vor dem Bildanfang und korrigiert bei MP4 die
Atom-Länge – danach zeigen die üblichen Betrachter wenigstens den heilen Teil.

```bash
fpt repair /mnt/rettung/fotos            # ganzen Ordner, reparierte Dateien daneben (…-repariert.jpg)
fpt repair bild.jpg --out repariert/     # einzeln, in einen Zielordner
```

In der Oberfläche: *Daten retten → Bilder/Videos reparieren*.

#### Teilrettung: beschädigte Fotos, PNG und ZIP/Office-Dateien

Ist mitten in der Datei etwas kaputt (fehlerhafter Sektor, überschriebener Bereich), rettet `fpt repair`
so viel wie nachweisbar heil ist – und verändert dabei nichts, was nicht kaputt ist:

| Format | Was fpt tut | Nachweis |
|---|---|---|
| JPEG **mit** Neustartmarken (viele Kameras, Handys) | Jeder Abschnitt zwischen zwei Marken wird einzeln geprüft: Er muss genau die vorgesehene Zahl an Bildblöcken ergeben und genau an der nächsten Marke enden. Kaputte Abschnitte werden grau ersetzt, alle anderen Bytes bleiben unverändert. | Dekoder (Bild öffnet, Maße stimmen) |
| JPEG **ohne** Neustartmarken | Alles bis zum ersten nicht mehr dekodierbaren Bildblock bleibt bitgenau, der Rest wird grau aufgefüllt. | Dekoder |
| PNG | Einzelne gekippte Bits werden über die CRC-32 jedes Blocks gefunden und zurückgekippt (auch ein Bit im Prüfsummenfeld selbst). | CRC-32 stimmt danach |
| ZIP, docx, xlsx, pptx, odt, jar, apk, epub | Alle Einträge mit stimmender CRC-32 kommen in ein neues, gültiges Archiv – auch wenn das zentrale Verzeichnis zerstört oder abgeschnitten ist (dann über die lokalen Köpfe). Bei ungepackten Einträgen wird ein gekipptes Bit korrigiert. Kaputte Einträge werden mit Namen gemeldet und weggelassen. | CRC-32 je Eintrag |

```bash
fpt repair urlaub.jpg              # → urlaub-repariert.jpg, Meldung: „2 von 30 Bildabschnitten … grau ersetzt“
fpt repair bericht.docx            # → bericht-repariert.docx mit allen heilen Teilen
```

Grenzen: Ein Bitfehler lässt sich nur bei **einem** gekippten Bit je Prüfsummenbereich eindeutig
zurückrechnen; bei gepackten (Deflate-)Einträgen gibt es keine Bitreparatur, der Eintrag fällt weg. Ein
JPEG-Abschnitt, dessen Schaden zufällig wieder gültige Daten ergibt, lässt sich nicht erkennen – er bleibt
als Störstreifen in seiner Bildzeile sichtbar (gemessen an einem echten Bild mit 30 Abschnitten und 5
Schadstellen: 2 erkannt und grau, 3 als Störstreifen; der Rest bitgenau). Geprüft mit `unzip -t`,
ImageMagick und Pillow.

#### Videos ohne Index (Kamera oder Handy beim Filmen ausgegangen)

Geht ein Gerät während der Aufnahme aus (Akku leer, Speicherkarte gezogen), fehlt der Index (`moov`): Die
Bilder sind in der Datei, aber kein Programm findet sie. Mit einer **heilen Aufnahme desselben Geräts mit
denselben Einstellungen** (Auflösung, Bildrate, Codec) baut `fpt repair --ref` den Index neu auf:

```bash
fpt repair IMG_0815.MOV --ref IMG_0814.MOV --out repariert/
fpt repair /mnt/rettung/videos --ref referenz.mp4    # alle Videos ohne Index im Ordner
```

Aus der Referenz übernimmt fpt die Codec-Einstellungen (SPS/PPS), Zeitbasis und Bildrate. Bildgrenzen und
Schlüsselbilder liest es aus dem H.264- bzw. HEVC-Datenstrom selbst; bei B-Frames berechnet es die richtige
Darstellungsreihenfolge aus den Bildnummern. Das letzte, beim Abbruch unvollständige Bild wird verworfen.
Ton wird übernommen, wenn er unkomprimiert (PCM, z. B. bei vielen Videokameras im MOV-Format) vorliegt;
komprimierter Ton (AAC, bei Handys üblich) lässt sich ohne Decoder nicht in Einzelstücke zerlegen – das
Video ist dann stumm. Passt die Referenz nicht (anderes Gerät, andere Auflösung, anderer Codec), lehnt fpt
ab, statt eine unbrauchbare Datei zu erzeugen. Dateien mit vorhandenem Index bleiben unverändert.

---

### Frühere Versionen aus Windows-Schattenkopien

Windows legt auf NTFS-Laufwerken regelmäßig **Schattenkopien** an (Systemwiederherstellung,
„Vorherige Versionen“). Sie enthalten den Stand von Dateien zu einem früheren Zeitpunkt – auch von
Dateien, die inzwischen überschrieben, verschlüsselt (Erpressungssoftware) oder gelöscht wurden.

```bash
fpt vss list /dev/sdb2                                   # Schattenkopien mit Datum auflisten
fpt undelete "vss:/dev/sdb2#1" --all --out frueherer-stand   # 1 = älteste
fpt image create "vss:laptop.img#2" stand-2.img            # einen Stand als Image sichern
```

`QUELLE` darf eine NTFS-Partition, ein Image davon oder ein ganzes Laufwerk sein (dann wird die
Partition mit Schattenkopien gesucht). In der Oberfläche: *Datenrettung → Frühere Versionen*.

> **Prüfstand:** umgesetzt nach der Lese-Logik der Referenzbibliothek libvshadow (Katalog, Stores,
> Blocklisten mit Weiterleitungen und Sektor-Überlagerungen) und geprüft mit nachgebildeten
> Schattenkopien auf einem echten NTFS-Volume – **noch nicht mit Schattenkopien eines echten
> Windows**. Wer helfen will: unter Windows eine kleine VHD anlegen (Datenträgerverwaltung → Aktion →
> Virtuelle Festplatte erstellen, 200 MB, NTFS), eine Textdatei speichern, als Administrator
> `wmic shadowcopy call create Volume=X:\` ausführen, die Datei ändern, VHD trennen und mit dem
> Ergebnis von `fpt vss list` zur Verfügung stellen.

### Frühere Stände aus APFS-Snapshots (Mac)

macOS legt auf APFS-Volumes **Snapshots** an: lokale Time-Machine-Sicherungen (stündlich, solange
die Sicherungsplatte nicht angeschlossen ist), vor jedem macOS-Update und durch Sicherungsprogramme.
Ein Snapshot hält den damaligen Stand des ganzen Volumes fest – Dateien, die seither gelöscht oder
überschrieben wurden, sind darin unverändert lesbar, ganz ohne Carving.

```bash
fpt undelete mac.img --snapshots                     # Volumes und Snapshots mit Datum auflisten
fpt undelete mac.img --snapshot com.apple.TimeMachine.2026-11-30-101500.local --out stand-30-11
fpt undelete mac.img --snapshot 812345 --all --out alles   # per Transaktionsnummer, ganzer Stand
fpt undelete mac.img --apfs-volume 0 --snapshots     # anderes Volume (Standard: das Datenvolume)
```

Ohne `--all` zeigt fpt nur, was der Snapshot **mehr** hat als der aktuelle Stand: Dateien, die
seitdem gelöscht wurden (*gut (seit dem Snapshot gelöscht)*), und ältere Fassungen heute geänderter
Dateien (*gut (ältere Fassung im Snapshot)*). Mit `--all` kommt der vollständige Stand des Snapshots.
Bei FileVault fragt fpt nach dem Kennwort bzw. Wiederherstellungsschlüssel. In der Oberfläche:
*Gelöschte Dateien suchen* → Feld *APFS-Snapshot*.

> **Prüfstand:** geprüft mit einem echten APFS-Image mit 512 Snapshots (Testdaten von dissect.apfs):
> jeder Snapshot liefert den damaligen Inhalt, die im aktuellen Stand gelöschte Datei wird erkannt
> und gerettet.

## 5. Defektes Laufwerk retten

Ein Laufwerk mit Lesefehlern, Klickgeräuschen oder sehr langsamen Bereichen sollte **nur einmal**
und so schonend wie möglich gelesen werden: zuerst ein Image, danach alle Rettung auf dem Image.

```bash
sudo fpt rescue /dev/sdc /mnt/gross/defekt.img
```

### Wie gehe ich vor? – Rettungsberater

Wer unsicher ist, ob ein Laufwerk noch normal gelesen werden darf, fragt zuerst den Rettungsberater.
Er liest nur (SMART und eine vorhandene Mapdatei) und verändert nichts:

```bash
sudo fpt advise /dev/sdc                                  # SMART und Laufwerksart auswerten
sudo fpt advise /dev/sdc --map /mnt/gross/defekt.img.map  # zusätzlich einen Rettungsvorgang
fpt advise /dev/sdc --noise klicken                       # Geräusch angeben (keins, klicken, schleifen, piepen, summen)
```

Die Empfehlungen sind nach Dringlichkeit geordnet (STOPP, DRINGEND, WICHTIG, Hinweis, OK) und nennen,
wo möglich, den passenden Befehl:

- **Klicken, Schleifen, Piepen, Summen:** Strom trennen, Datenrettungslabor – bei einem Kopf- oder
  Motorschaden zerstört jeder weitere Betrieb Daten. Bei solchen Geräuschen spricht der Berater das
  Laufwerk gar nicht erst an.
- **Defekte Sektoren (schwebend, nicht korrigierbar, neu zugewiesen):** sofort ein Image mit
  `--fs-first`; bei vielen Fehlern direkt lesen (`--direct --timeout-ms 2000 --retries 1`) und hängende
  Platten automatisch aus- und einschalten (`--power-cycle auto`).
- **UDMA-CRC-Fehler:** Kabel oder Adapter tauschen, bevor gerettet wird.
- **SMART nicht lesbar** (oft am USB-Adapter): wie ein gefährdetes Laufwerk behandeln.
- **Mapdatei:** Fortschritt, offene Bereiche, Hinweis auf einen schwachen Lesekopf (viele verteilte
  Fehlerbereiche bei wenig Fortschritt) und der Befehl für weitere Durchgänge.
- **SSD/NVMe:** Hinweis auf TRIM bei gelöschten Dateien; bei kritischem Zustand sofort kopieren.

Mit `--json` kommen die Empfehlungen maschinenlesbar. Endet `fpt rescue` mit Fehlerbereichen, nennt es
den passenden `fpt advise`-Aufruf. In der Oberfläche: **Datenrettung → Rettungsberater**.

Mit `--plan` zeigt derselbe Befehl Quelle, Ziel und benötigte Kapazität an und gleicht eine vorhandene
Mapdatei lesend mit Quelle und Ziel ab. Der Rettungsassistent zeigt diese Vorschau vor der Startbestätigung.

Im Auftragsverlauf zeigt das Rettungsergebnis auch nach einem Neustart, wie viele Bytes laut dem
zuletzt gespeicherten Stand gerettet, unlesbar oder offen sind. Bei unlesbaren oder offenen Bereichen
öffnet **Rettung fortsetzen** die Vorschau mit derselben Quelle, demselben Ziel und derselben Mapdatei.
Die Rettung startet erst nach Bestätigung. Für die Kommandozeile verlangt `--resume-only` ebenfalls
ein vorhandenes Ziel und eine passende Mapdatei.

Die **Rettungskarte** zeigt die geretteten, unlesbaren und offenen Bereiche des ausgewählten Laufs.
Ein Klick auf einen Abschnitt zeigt Startbyte und Länge der gespeicherten Bereiche. **Karte als CSV
exportieren** lädt diesen Stand herunter. Er bleibt auch nach einer Fortsetzung im früheren Auftrag
verfügbar.

Mit **Dateien im geretteten Image suchen** wählst du im Rettungsergebnis eine Partition aus und öffnest
die Dateisuche auf dem Abbild. Bei Teilrettungen kann fpt für NTFS die gespeicherten Bereiche mit dem
unbenannten Datenstrom vorhandener Dateien abgleichen. Die Treffer sind möglicherweise beschädigt.
Fehlen Metadaten oder sind sie unvollständig, meldet fpt eine unklare Zuordnung.

Die Oberfläche reserviert Laufwerke, Images und Mapdateien, solange ein Auftrag darauf schreibt.
Versucht ein weiterer Auftrag, dasselbe Ziel zu beschreiben, nennt fpt den laufenden Auftrag.

* Die Mapdatei (`defekt.img.map`, GNU-ddrescue-kompatibel) merkt sich, was gelesen ist. Abbrechen
  und später fortsetzen ist jederzeit möglich – einfach denselben Befehl erneut starten.
* Die Mapdatei ist an **genau diese Quelle und dieses Ziel** gebunden. Wurde das Abbild verschoben oder
  gelöscht, bricht fpt mit einer Erklärung ab, statt ein leeres Abbild als „gerettet“ zu melden. Eine Map
  von GNU ddrescue (oder einer älteren fpt-Version) übernimmt fpt nur mit `--accept-map`. Gespeichert wird
  der Stand erst, wenn die Daten wirklich auf dem Ziel liegen (nach dem Synchronisieren).
* Beim Fortsetzen prüft fpt, ob das Ziel noch enthält, was die Map als gerettet führt: Es muss groß genug
  sein (geprüft vor dem automatischen Vergrößern), und an bis zu 32 **Zeugenstellen** – Sektoren mit echtem
  Inhalt, deren Prüfsumme fpt beim Retten in der Map vermerkt (Kommentarzeile, ddrescue ignoriert sie) –
  muss genau das stehen, was fpt dort geschrieben hat. Dafür wird nur das Ziel gelesen, die Quelle wird
  nicht zusätzlich belastet. Ein gekürztes, genulltes oder ausgetauschtes Abbild wird so auch dann erkannt,
  wenn die Daten überwiegend aus Nullen bestehen. Bei Maps ohne Zeugen (ddrescue) vergleicht fpt
  stattdessen 16 Stichproben mit der Quelle.
* Quelle und Ziel dürfen nicht dasselbe sein – auch nicht über Verknüpfungen oder `/dev/disk/by-id/…`.
* Phasen: schnelles Kopieren mit Sprüngen über Fehler → rückwärts → Ränder trimmen → einzelne
  Sektoren (Scrapen) → Wiederholungen (`--retries`).
* `--slow-ms 500` überspringt Bereiche, die langsamer als 500 ms antworten (zuerst die guten Daten).
* **`--direct`**: liest über ATA/NVMe/SCSI-Befehle mit eigenen kurzen Timeouts (`--timeout-ms`) und
  setzt das Gerät bei Hängern zurück – vermeidet die minutenlangen Wiederholungen des Betriebssystems.
  Ideal im Live-System.
* `--fill-bad` füllt unlesbare Sektoren im Image mit einer Markierung, damit beschädigte Dateien
  erkennbar sind.
* **`--fs-first`** (Profi-Vorgehen, in der Oberfläche voreingestellt): liest **zuerst die
  Dateisystem-Metadaten** (Bootsektor, MFT, Inode-Tabellen, FAT), **dann alle belegten Daten** und den
  freien Platz zuletzt. Fällt die Platte unterwegs aus, sind Verzeichnisse und Dateien schon gesichert,
  statt zufälliger Bereiche. Für NTFS, ext2/3/4, FAT und exFAT; andere Partitionen in normaler Reihenfolge.

Danach: `fpt undelete /mnt/gross/defekt.img --all --out …` bzw. `fpt carve …`.

### Hängende Laufwerke automatisch wiederbeleben

Sterbende Platten hängen sich oft auf (keine Antwort mehr) oder verschwinden vom Bus. Mit
`--power-cycle` erkennt fpt das, sichert den Stand, schaltet das Laufwerk aus und wieder ein,
erkennt es an der Seriennummer wieder (auch unter neuem Namen) und rettet weiter:

```bash
sudo fpt rescue /dev/sdb /mnt/gross/defekt.img --direct --power-cycle auto          # USB: Port am Hub schalten
sudo fpt rescue /dev/sdb defekt.img --power-cycle scsi-reattach                    # SATA/USB: abmelden + neu erkennen
sudo fpt rescue /dev/sdb defekt.img --power-cycle 'cmd:curl -s "http://192.168.1.50/cm?cmnd=Power%20{state}"'
```

* `auto` / `usb-port:HUB:PORT` (Linux) braucht einen USB-Hub mit **schaltbaren Ports** (z. B. viele
  Industrie-Hubs, Raspberry Pi 4/5 Onboard-Ports); fpt findet den Port des Laufwerks selbst.
* `cmd:` funktioniert auf allen Systemen mit jedem Relais oder jeder smarten Steckdose: `{state}` wird
  durch `off` bzw. `on` ersetzt. Die Platte hängt dafür an einem eigenen Netzteil (USB-SATA-Adapter
  mit Netzteil oder Dockingstation).
* Als Hänger gilt ein Lesevorgang, der länger als `--hang-secs` (30) dauert, oder ein „Gerät weg“.
  Nach `--max-cycles` (20) Wiederbelebungen hört fpt auf; der Stand bleibt in der Mapdatei.
* Mehrere Platten gleichzeitig: je Platte einen eigenen `fpt rescue` (bzw. Auftrag in der Oberfläche)
  mit eigener Mapdatei und eigenem Port starten.

---

### Kundenbericht nach der Rettung

Für Kunden fasst `fpt rescue-report` das Ergebnis verständlich als PDF zusammen – ohne Fachbegriffe:

```bash
fpt rescue-report --map /mnt/gross/defekt.img.map --files /mnt/gross/gerettet \
    --customer "Familie Muster" --order A-2026-117 --device /dev/sdc --list --out bericht.pdf
```

Der Bericht enthält Auftrag, Datenträger (Modell, Seriennummer, Kapazität, SMART-Zustand – mit `--device`
gelesen oder mit `--model`/`--serial` angegeben), den gelesenen Anteil mit einer farbigen Übersicht über die
ganze Fläche (gerettet, unlesbar, nicht gelesen), die geretteten Dateien nach Art (Fotos, Videos, Musik,
Dokumente, E-Mails, Archive, Datenbanken) samt Größe und die Zahl der **vermutlich beschädigten** Dateien:
Bei bekannten Typen prüft fpt, ob der Dateianfang zum Typ passt; nur Nullen, fremder Inhalt oder leere
Dateien zählen als beschädigt. `--list` hängt eine Liste aller Dateien an, `--note` eine Anmerkung.
Firmenname und Logo kommen aus den Einstellungen (`fpt config set organization …`, `fpt config logo …`).
Mit `--json` kommt der Inhalt maschinenlesbar. In der Oberfläche: **Datenrettung → Kundenbericht (PDF)**.

## 6. Verschlüsselte Laufwerke

### BitLocker, LUKS und VeraCrypt

```bash
sudo fpt unlock /dev/sdb --info             # Verschlüsselung erkennen, Schutzarten anzeigen
sudo fpt unlock /dev/sdb                    # Kennwort/Wiederherstellungsschlüssel prüfen, Inhalt nennen
sudo fpt unlock /dev/sdb --files ~/gerettet # alle Dateien entschlüsselt herauskopieren (Laufwerk wird nur gelesen)
sudo fpt unlock /dev/sdb --mount            # im Dateimanager öffnen (mit --read-only nur lesend)
sudo fpt unlock /dev/sdb --lock             # wieder schließen
sudo fpt unlock /dev/sdb --part 3 --out entschluesselt.img   # entschlüsseltes Image
fpt undelete "crypt:/dev/sdb#3" --all --out gerettet         # direkt Dateien retten
```

Die verschlüsselte Partition findet fpt selbst; gibt es mehrere, hilft `--part N`. In der Oberfläche:
**Verschlüsselung → Verschlüsseltes Laufwerk öffnen**.

* **Im Dateimanager öffnen** (`--mount`) geht unter Linux mit allen Arten (braucht `cryptsetup`), unter Windows mit
  BitLocker und unter macOS mit FileVault. Alles andere öffnet fpt auf jedem System zum Ansehen und Kopieren.
* **Verschlüsselung entfernen, Daten behalten:** `--remove` (BitLocker unter Windows, FileVault unter macOS).
* BitLocker: Kennwort, 48-stelliger Wiederherstellungsschlüssel oder `.BEK`-Datei
  (`FPT_KEYFILE=…/datei.BEK`). Unterstützt Vista bis Windows 11, auch „angehaltene“ Verschlüsselung.
* LUKS1/LUKS2: Passphrase (PBKDF2, Argon2i/id).
* VeraCrypt/TrueCrypt: Passwort. Unterstützt werden **alle Verfahren des aktuellen VeraCrypt** im
  XTS-Modus – die Einzelchiffren AES, Serpent, Twofish, Camellia und Kuznyechik sowie sämtliche
  Kaskaden (z. B. AES-Twofish-Serpent) – mit Schlüsselableitung über PBKDF2-HMAC-SHA-512, -SHA-256,
  -BLAKE2s-256, -Whirlpool oder -Streebog bzw. über **Argon2id**. Ein VeraCrypt-Container hat keinen
  erkennbaren Kopf – fpt erkennt ihn daran, dass sich der Kopf mit dem Passwort entschlüsseln lässt.
  Da Verfahren und Hash nicht im Kopf stehen, probiert fpt (wie VeraCrypt) alle Kombinationen durch
  (die Hashfunktionen parallel). Es wird zuerst das normale, dann das **versteckte Volume** versucht;
  welches sich öffnet, hängt nur vom Passwort ab. Mit **PIM** zusätzlich `FPT_PIM=N` setzen (bei
  `fpt crack` die Option `--pim N`). Mit `fpt crack` lässt sich das Durchprobieren mit `--vc-hash`
  (sha512, sha256, blake2s, whirlpool, streebog, argon2) und `--cipher` (z. B. `AES-Twofish`) auf ein
  Verfahren eingrenzen – das ist deutlich schneller. Ist der Hauptkopf beschädigt, wird automatisch der
  Sicherungskopf am Ende des Volumes versucht. Belegt mit echten VeraCrypt-Containern und mit VeraCrypts
  eigenen Selbsttest-Prüfsummen für alle Verfahren.
* **VeraCrypt-Systemverschlüsselung** (ganzes Windows-Bootlaufwerk, Kennwort schon vor dem Start):
  fpt erkennt sie am Kopf in Sektor 62 und entschlüsselt das Laufwerk mit dem Vorstart-Kennwort. Dafür
  das **ganze Laufwerk** angeben (nicht eine Partition) – `fpt unlock /dev/sdX` bzw. `crypt:/dev/sdX`
  probiert sie automatisch, wenn ein MBR/Schutz-MBR vorliegt. Die Schlüsselableitung nutzt die
  Boot-Rundenzahlen (SHA-256/BLAKE2s/Streebog: 200 000; SHA-512/Whirlpool: 500 000; mit PIM
  entsprechend angepasst); Argon2 gibt es hier nicht. Nur der tatsächlich verschlüsselte Bereich wird
  entschlüsselt, ein noch nicht fertig verschlüsseltes Laufwerk bleibt im Klartextteil lesbar. Geprüft
  gegen die echten VeraCrypt-System-Abbilder der cryptsetup-Testsammlung (MBR- und EFI-Start).
  Nicht unterstützt: verstecktes Betriebssystem und die alte TrueCrypt-Systemverschlüsselung.
* Ohne `FPT_KEY` fragt fpt verdeckt nach dem Schlüssel. Ohne Terminal (Skripte) muss für VeraCrypt
  `FPT_KEY` gesetzt sein.

```bash
FPT_KEY='Passwort' fpt unlock container.hc --out offen.img     # VeraCrypt-Datei entschlüsseln
FPT_KEY='Passwort' fpt undelete "crypt:/dev/sdc#1" --all --out gerettet
```

### APFS / FileVault (Mac)

```bash
fpt unlock MacBook.img                      # prüft Kennwort oder Wiederherstellungsschlüssel
FPT_KEY='Kennwort' fpt undelete MacBook.img --all --out gerettet
```

FileVault verschlüsselt je Datei-Extent; fpt entschlüsselt daher beim Retten der Dateien (ein
entschlüsseltes Gesamt-Image ist technisch nicht sinnvoll). Bei Macs mit T2-Chip oder Apple Silicon
ist der interne Speicher hardwareverschlüsselt und nur auf dem Gerät selbst lesbar.

### Kennwort ändern und Kopf sichern

```bash
sudo fpt password change /dev/sdb#2                      # Kennwort ändern (LUKS, VeraCrypt)
sudo fpt password add /dev/sdb#2                         # zweites Kennwort, z. B. für den Notfall (LUKS)
sudo fpt password remove /dev/sdb#2                      # ein Kennwort entfernen, das letzte bleibt immer (LUKS)
sudo fpt password backup /dev/sdb#2 kopf.fpt             # Kopf sichern (LUKS, VeraCrypt, BitLocker)
sudo fpt password restore /dev/sdb#2 kopf.fpt            # beschädigten Kopf ersetzen
```

Die Dateien werden dabei nicht neu verschlüsselt: Geändert wird nur, womit der Hauptschlüssel verpackt ist. Das neue
Kennwort wird zuerst eingerichtet und geprüft, erst dann verschwindet das alte. Bei einem Stromausfall gilt deshalb immer
mindestens eines der beiden.

Die Kopfsicherung öffnet das Laufwerk mit den Kennwörtern, die beim Sichern galten. Sie gehört an einen sicheren Ort,
getrennt vom Laufwerk, und nach einem Kennwortwechsel neu angelegt; die alte löschen. War das alte Kennwort jemandem
bekannt, der auch eine Kopie des Kopfes oder ein Image haben könnte, hilft nur neu verschlüsseln.

Beim Zurückspielen sichert fpt den jetzigen Kopf vorher in `kopf.fpt.vorher-…` und lehnt die Sicherung eines anderen
LUKS-Laufwerks ab. BitLocker-Kennwörter ändert man in Windows. Bei einem mit VeraCrypt verschlüsselten Windows geht es
nur in VeraCrypt selbst, weil dabei auch die Rettungsdisk neu entstehen muss.

### Selbstverschlüsselnde Laufwerke (TCG Opal)

```bash
sudo fpt opal /dev/nvme0n1                  # Profil, gesperrt?, Shadow-MBR
sudo fpt opal /dev/nvme0n1 --unlock         # mit Kennwort entsperren (bis zum nächsten Ausschalten)
sudo fpt opal /dev/nvme0n1 --unlock --user User1 --range 1
sudo fpt opal /dev/nvme0n1 --psid-revert ABCD…   # Werksreset, ALLE Daten weg
```

* Das Kennwort wird wie bei `sedutil-cli` gehasht oder als Klartext gesendet (`--hash auto` probiert
  beides, `--hash sedutil|raw` erzwingt eine Variante). **Jeder Fehlversuch zählt** gegen die
  Sperrgrenze des Laufwerks; danach ist ein Aus- und Einschalten nötig.
* Der PSID-Reset ist der einzige Weg, ein gesperrtes Laufwerk ohne Kennwort wieder nutzbar zu machen –
  die Daten sind danach kryptografisch gelöscht.

---

### Selbst verschlüsseln (Laufwerk, Container, Dateien, Tresor)

Welches Verfahren? Danach, **wo** es später aufgehen soll:

| Verfahren | Öffnen unter | Zusatzprogramm | Bisherige Daten |
|---|---|---|---|
| `veracrypt` | Windows, macOS, Linux | VeraCrypt (kostenlos) | gehen verloren |
| `luks` (Standard) | Linux | keines | gehen verloren |
| `bitlocker` unter Windows Pro, Enterprise, Education | jedes Windows | keines | **bleiben erhalten** |
| `bitlocker` unter Linux und macOS, `bitlocker-neu` unter Windows Home | jedes Windows; Linux mit `cryptsetup` | keines | gehen verloren |
| `apfs` | macOS | keines | gehen verloren |
| `--zip` (einzelne Dateien, Ordner) | überall | 7-Zip, WinRAR, Keka oder fpt | Originale bleiben liegen |

```bash
sudo fpt encrypt /dev/sdb --keep --type veracrypt # USB-Stick für alle Systeme, die Dateien bleiben erhalten
sudo fpt encrypt /dev/sdb --resume                # nach einer Unterbrechung weitermachen
sudo fpt encrypt /dev/sdb --type veracrypt        # dasselbe ohne --keep: leert den Stick!
sudo fpt encrypt /dev/sdb --label GEHEIM          # LUKS2 für Linux, Name des Laufwerks
sudo fpt encrypt /dev/sdb2 --full                 # nur eine Partition, alles Alte überschreiben
fpt encrypt E: --type bitlocker                   # Windows: Daten bleiben erhalten
sudo fpt encrypt /dev/sdb --type bitlocker        # BitLocker-Stick unter Linux/macOS anlegen (leert ihn!)
sudo fpt encrypt /dev/sdb --cipher serpent --fs ext4   # LUKS2 mit Serpent, Dateisystem ext4
fpt encrypt geheim.vhd --type bitlocker-neu --size 2G  # BitLocker-Container, in Windows per Doppelklick
fpt encrypt geheim.hc --type veracrypt --size 2G  # Containerdatei
fpt encrypt ~/Belege --zip belege.zip             # Ordner zum Verschicken
fpt decrypt belege.zip ~/wieder-da                # ZIP entpacken (auch von 7-Zip/WinRAR)
fpt vault create tresor.luks ~/Belege             # Ordner einpacken, auch die Namen sind geheim
fpt vault open tresor.luks ~/wieder-da            # entpacken
```

**Verschlüsselung wählen** (`--cipher`, in der Oberfläche „Verschlüsselung“):

| Verfahren | Möglich |
|---|---|
| `luks` | `aes` (Standard), `serpent`, `twofish`, `camellia` |
| `veracrypt` | dieselben vier und Kaskaden wie `AES-Twofish` oder `Serpent-Twofish-AES` |
| `bitlocker`, von fpt angelegt | `xts-aes256` (Standard), `xts-aes128` (ab Windows 10), `aes256`, `aes128` (auch ältere Windows) |

Alle gelten als sicher. AES ist am schnellsten, weil der Prozessor es beschleunigt; Kaskaden sind deutlich langsamer.

Laufwerke und Container sind danach fertig formatiert (`--fs exfat`, `fat32` oder `keins`, unter Linux außer bei BitLocker
auch `ntfs` und `ext4`), und fpt öffnet sie zur
Gegenprobe noch einmal mit dem Kennwort. Das Kennwort braucht mindestens 8 Zeichen; `FPT_KEY` ersetzt die Eingabe.
Oberfläche: **Verschlüsselung → Laufwerk oder USB-Stick verschlüsseln**, **Dateien oder Ordner verschlüsseln (ZIP)**,
**Verschlüsselten Container anlegen**.

**Dateien behalten** (`--keep`, in der Oberfläche voreingestellt): fpt verschlüsselt das vorhandene Dateisystem an Ort und
Stelle, liest danach alles zurück und vergleicht es mit dem Original.

| Dateisystem | LUKS2, VeraCrypt | BitLocker |
|---|---|---|
| FAT32, exFAT | auf jedem System | auf jedem System |
| NTFS | unter Linux und im Live-System | nur über Windows Pro, Enterprise, Education |
| ext2/3/4 | unter Linux und im Live-System | nein |
| APFS, HFS+, btrfs, XFS … | nein, Dateien vorher kopieren | nein |

* **Platz:** Für den Schlüsselbereich braucht das Dateisystem etwas freien Platz (LUKS2 rund 17 MB, sonst unter 1 MB).
* **Dauer:** Jeder Block wird gelesen, geschrieben und noch einmal gelesen. Bis zum Ende lässt sich das Laufwerk nicht
  benutzen.
* **Unterbrechung und Stromausfall:** `fpt encrypt GERÄT --resume` macht am selben Rechner weiter (Oberfläche:
  **Unterbrochene Verschlüsselung fortsetzen**). Den Stand merkt sich fpt im Einstellungsordner des Benutzers, nie auf dem
  Laufwerk selbst; mit `--journal ORDNER` woanders. Ohne dieses Journal sind die Dateien verloren, also bis zum Ende nicht
  löschen und das Laufwerk **nicht formatieren**. Im Live-System gehört es auf einen zweiten USB-Stick
  (`--journal /dev/sdX`).
* **Nicht abgesichert** ist bei NTFS und ext2/3/4 der kurze Schritt davor, in dem das Dateisystem mit `ntfsresize` bzw.
  `resize2fs` etwas kleiner wird. Eine Sicherung wichtiger Dateien ist deshalb immer ratsam.
* **Mehrere Partitionen:** eine mit `--part NR` auswählen oder gleich `/dev/sdb2` angeben. Das Laufwerk mit dem laufenden
  System verschlüsselt fpt nicht.
* **Defekte Sektoren:** fpt hält an. `--skip-bad` ersetzt sie durch Nullen.

Gut zu wissen:

* **Alte Daten:** Mit `--keep` wird das ganze Laufwerk überschrieben, auch der freie Platz. Sonst gilt: Ohne `--full` („Alles überschreiben“) bleibt Früheres mit Rettungsprogrammen lesbar, bis es
  überschrieben ist.
* **VeraCrypt-Container aus fpt 2.11.2 oder älter:** Das Programm VeraCrypt nimmt das Kennwort an, zeigt aber kein
  lesbares Laufwerk. Nicht formatieren: fpt liest den Container weiterhin (`crypt:DATEI`). Die Dateien herausholen und in
  einen neuen Container kopieren.
* **VeraCrypt-Stick unter Windows:** Windows hält ihn für unformatiert und bietet das Formatieren an – immer „Abbrechen“.
* **BitLocker:** Den Wiederherstellungsschlüssel speichert fpt **vor** dem Verschlüsseln als Textdatei (`--key-dir`,
  nie auf dem Laufwerk selbst). Das Windows-Laufwerk (C:) verschlüsselt fpt nicht.
* **ZIP:** Dateinamen und Größen sind ohne Kennwort sichtbar. Sollen sie geheim sein: Tresor oder Container nehmen.
  Der Windows-Explorer öffnet AES-ZIP nicht.

Ohne `--cipher` nutzt LUKS2 AES-256-XTS mit Argon2id, VeraCrypt AES-256-XTS mit SHA-512, BitLocker AES-256-XTS. In fpt öffnet man alles mit `crypt:…`.
Ein **verborgener Tresor** (zweites Kennwort, eigener Ordner) entsteht mit
`fpt vault create … --hidden ~/Streng-geheim`; beim Öffnen entscheidet das Kennwort, welcher Inhalt
erscheint. Das ist eine einfache Abstreitbarkeit – für Fachleute sind zwei LUKS-Köpfe erkennbar, also kein
vollwertiges verstecktes Volume wie bei VeraCrypt.

**Schlüssel sicher aufbewahren:** `fpt keyshare split -n 5 -k 3 --qr` teilt ein Kennwort in fünf Teile
(z. B. als QR-Code zum Ausdrucken); drei beliebige davon stellen es wieder her, weniger verraten nichts.
`fpt keyshare combine` fügt sie wieder zusammen.

### Vergessenes Kennwort / dauerhaft entschlüsseln (nur eigene Laufwerke)

fpt umgeht keine Verschlüsselung – ohne Kennwort oder Schlüssel gibt es keine Hintertür. Für **eigene**
Laufwerke mit vergessenem oder schwachem Kennwort hilft gezieltes Durchprobieren:

```bash
fpt crack /dev/sdb --wordlist woerter.txt --rules     # Wörterbuch + Regeln (Jahr anhängen, l33t …)
fpt crack beweis.img --mask '?d?d?d?d?d?d'            # alle 6-stelligen PINs
fpt crack /dev/sdb --hash > hash.txt                 # BitLocker-Hash für Hashcat/John (GPU)
```

Starke Zufallskennwörter bleiben praktisch unknackbar – das ist beabsichtigt. Den
Wiederherstellungsschlüssel (BitLocker) bzw. eine Schlüsseldatei nutzt `fpt unlock` direkt
(`FPT_KEYFILE=…`, 48-stelliger Schlüssel als Kennwort). Aus einem RAM-Abbild oder einer
Ruhezustandsdatei eines **laufenden** Systems lassen sich die Schlüssel finden:

```bash
fpt findkey ram.dump --256      # AES-Schlüssel (BitLocker/dm-crypt) im Speicherabbild
```

Ein verschlüsseltes Laufwerk dauerhaft in ein offenes umwandeln:

```bash
FPT_KEY=… fpt decrypt /dev/sdb entschluesselt.img    # oder direkt auf ein Ziel-Laufwerk
```

Oder die Verschlüsselung direkt auf dem Laufwerk entfernen, **die Dateien bleiben** (Oberfläche: **Dauerhaft
entschlüsseln** → „Verschlüsselung entfernen, Daten bleiben“):

```bash
sudo fpt unlock /dev/sdb --remove                      # nach einer Unterbrechung: derselbe Befehl macht weiter
sudo fpt unlock /dev/sdb --remove --journal /dev/sdc   # im Live-System: Stand auf einem zweiten USB-Stick merken
```

* **Welche Art wo:** LUKS und VeraCrypt auf jedem System, BitLocker nur unter Windows, FileVault nur unter macOS.
* **Unterbrechung und Stromausfall** (LUKS, VeraCrypt): Bis zum Ende ist das Laufwerk nicht lesbar. **Nicht formatieren**,
  sondern am selben Rechner denselben Befehl noch einmal aufrufen (Oberfläche: **Unterbrochene Entschlüsselung
  fortsetzen**). Den Stand merkt sich fpt im Einstellungsordner des Benutzers oder dort, wohin `--journal` zeigt. Dieses
  Journal bis zum Ende nicht löschen.
* **Defekte Sektoren:** fpt hält an. `--skip-bad` ersetzt sie durch Nullen.
* Wichtige Dateien vorher sichern. Danach kann jeder das Laufwerk ohne Kennwort lesen.

Alle diese Funktionen sind nur für eigene Datenträger bzw. mit Erlaubnis des Besitzers gedacht.

## 7. NAS und RAID

Platten aus dem NAS (Synology, QNAP, Netgear, Linux-Server) einzeln anschließen oder zuerst je ein
Image erstellen (`fpt rescue` bei Fehlern). Dann:

```bash
fpt raid detect platte1.img platte2.img platte3.img       # Parameter automatisch ermitteln
fpt raid detect /dev/sdb /dev/sdc missing /dev/sde        # eine Platte fehlt
fpt raid show "raid:md:platte1.img,platte2.img,platte3.img"
fpt undelete "raid:md:platte1.img,platte2.img,platte3.img" --all --out nas-daten
fpt image create "raid:5,64K,ls:a.img,b.img,c.img" raid.img  # zusammengesetztes Image
```

* Mit vorhandenen md-Metadaten (`raid:md:…`) ist die Reihenfolge egal.
* Ohne Metadaten (Hardware-RAID-Controller) probiert `raid detect` Ebene, Chunkgröße, Layout,
  Reihenfolge und Datenoffset durch und bewertet die Kandidaten anhand der Dateisystemstrukturen.
* RAID 5 verkraftet eine fehlende Platte, RAID 6 zwei.
* Synology/Netgear nutzen oft **btrfs** auf dem RAID – fpt liest es direkt (inklusive früherer Versionen).
* **btrfs-eigenes RAID** (mehrere Laufwerke in einem btrfs, z. B. `mkfs.btrfs -d raid1 /dev/sdb /dev/sdc`):
  fpt findet die übrigen Mitglieder automatisch unter allen angeschlossenen Laufwerken. Bei Images:
  `fpt undelete platte1.img --member platte2.img,platte3.img --all --out gerettet`.
  RAID1 und RAID5 verkraften eine, RAID6 zwei fehlende Platten. Wie viele Geräte gefunden wurden,
  steht im Dateisystemnamen (z. B. „btrfs – 2 von 4 Geräten“).

### ZFS (TrueNAS, Proxmox, FreeBSD, Ubuntu)

fpt liest ZFS-Pools selbst – ohne ZFS-Treiber, ohne Import, auch unter Windows und macOS, und nur
lesend (der Pool wird nicht verändert, auch nicht als „importiert“ markiert):

```bash
fpt undelete /dev/sdb --all --out gerettet                 # alle Dateien aller Datasets
fpt undelete /dev/sdb --out gerettet                       # nur Gelöschtes und frühere Versionen
fpt undelete platte1.img --member platte2.img --all --out gerettet   # Spiegel/Stripe aus Images
fpt undelete p1.img --member p2.img --member p4.img --all --out gerettet   # RAID-Z1, Platte 3 fehlt
```

* **Aufbau:** Einzelplatten, **Spiegel** (mirror) und Stripes daraus. Fehlt bei einem Spiegel eine Platte,
  genügt die andere; ist eine Kopie beschädigt, nimmt fpt die Kopie mit passender Prüfsumme. Weitere
  Mitglieder sucht fpt unter allen angeschlossenen Laufwerken, bei Images mit `--member`.
* **RAID-Z1, RAID-Z2, RAID-Z3:** Es dürfen so viele Platten fehlen, wie der Pool Parität hat (Z1: eine,
  Z2: zwei, Z3: drei); fpt meldet z. B. „RAID-Z2 (Vdev 0): 1 von 4 Platten fehlen – Daten werden aus der
  Parität wiederhergestellt“. Liefert eine Platte **still falsche Daten** (Prüfsumme passt nicht), probiert
  fpt die Kombinationen aus Paritäten durch, bis die ZFS-Prüfsumme stimmt – so wie ZFS selbst beim Scrub.
  Fehlen mehr Platten als erlaubt, sagt fpt, wie viele noch mit `--member` angegeben werden müssen.
  **dRAID** und Pools nach einer **RAID-Z-Erweiterung** (OpenZFS 2.3, `zpool attach` an RAID-Z) werden
  nicht gelesen – fpt meldet das klar.
* **Alle Datasets** erscheinen unter ihrem Namen (`/daten/…`, `/home/…`), **ZFS-Volumes** (zvol, z. B.
  VM-Platten) als eine Datei `NAME.zvol`, die sich wieder als Quelle öffnen lässt.
* **Gelöscht und frühere Versionen:** ZFS überschreibt nie an Ort und Stelle. fpt durchsucht alle
  **Snapshots** und die älteren **Transaktionsstände** (je nach Sektorgröße 32 bis 128 Uberblocks) und meldet
  „gelöscht – noch in Snapshot @… enthalten“ bzw. „… in Transaktion N …“. Die Chance „gut (Prüfsumme
  stimmt)“ ist ein **Nachweis**: jeder Block wurde per ZFS-Prüfsumme bestätigt, nicht nur vermutet.
* **Prüfsummen:** fletcher2/4, SHA-256 und SHA-512/256 werden nachgerechnet; eine Datei mit falscher
  Prüfsumme wird trotzdem gerettet, aber mit Fehlermeldung („Block mit falscher Prüfsumme …“).
* **Kompression:** lz4, lzjb, gzip-1…9, zle, zstd. Unterstützt auch eingebettete Kleinstdateien,
  1-MiB-Records, große Dnodes und System-Attribute (`xattr=sa`) sowie alte Pools (zfs-fuse, Version 23).
* **Nicht lesbar:** natively **verschlüsselte Datasets** (werden benannt, z. B. „verschlüsselt (nicht
  lesbar): tank/privat“), Pools mit entfernten Geräten (device_removal) nur eingeschränkt, Big-Endian-Pools
  (SPARC).

Geprüft mit echten Pools: zfs-fuse 0.7 (Pool-Version 23, lzjb/gzip/zle, Spiegel, Snapshot) und OpenZFS
2.2.2 im Linux-Kernel (lz4, zstd, gzip, 1M-Records, SA, Verschlüsselung, gelöschte Dateien) – alle
Dateien bitgenau per SHA-256 gegen die Originale; ein Spiegel mit zerstörter Platte 1 liefert über
Platte 2 alles richtig. RAID-Z geprüft mit echten OpenZFS-Pools: RAID-Z1 (3 Platten), RAID-Z2 (4 Platten,
4K-Sektoren) und RAID-Z3 (5 Platten) – vollständig, mit jeder erlaubten Kombination fehlender Platten,
mit bis zu drei still beschädigten Platten und mit einer fehlenden plus einer beschädigten Platte.
Die Erzeuger der Testpools liegen unter `scripts/zfstest/`.

### LVM (Synology SHR, QNAP, Linux-Server)

Viele NAS legen über dem RAID noch **LVM2** an (Synology **SHR** besteht aus md-RAID + LVM, QNAP
ebenso). fpt setzt die logischen Volumes selbst zusammen – ohne Linux-Kernel, auch unter Windows/macOS:

```bash
fpt lvm show /dev/sdb5 /dev/sdc5                                   # Volumegruppe und Volumes anzeigen
fpt undelete "lvm:/dev/sdb5+/dev/sdc5#volume_1" --all --out nas-daten
fpt undelete "lvm:raid:md:a.img,b.img,c.img#volume_1" --all --out nas-daten   # SHR: LVM auf md-RAID
fpt image create "lvm:pv1.img+pv2.img#daten" daten.img             # Volume als Image sichern
```

Mehrere PVs werden mit `+` verbunden, das Volume mit `#NAME` gewählt (ohne Namen das einzige).
Unterstützt: lineare Volumes (auch in mehreren Stücken über mehrere PVs), gestreifte Volumes und
Spiegel (raid1/mirror, gelesen über die erste Kopie). Nicht unterstützt: Thin-Volumes und RAID 5/6
innerhalb von LVM. Fehlt ein PV, sagt `fpt lvm show`, welche Volumes betroffen sind.
Geprüft mit Metadaten aus echtem lvm2 (`scripts/mklvmtest.sh`): lineares Volume in zwei Segmenten über
zwei PVs und gestreiftes Volume werden bitgenau gelesen, auch auf einem RAID-1.

---

## 8. Rettung über das Netzwerk

Typisch: Notebook lässt sich nicht öffnen, startet aber vom Live-Stick.

1. Auf dem defekten Rechner das Live-System starten und `fpt serve --all` ausführen
   (Menü: „Laufwerke im Netzwerk freigeben“). fpt zeigt Adressen inklusive Fingerabdruck und Token.
2. Auf dem Rettungsrechner:

```bash
fpt rescue "fpt://192.168.1.20:7777/0?fp=…&token=…" notebook.img
fpt undelete "fpt://192.168.1.20:7777/0?fp=…" --all --out gerettet   # Token über FPT_TOKEN
```

Die Freigabe ist **nur lesend**, TLS-verschlüsselt und an den Zertifikats-Fingerabdruck gebunden.

Der Netzwerkassistent zeigt vor dem Start eine Vorschau. **Rettung fortsetzen** übernimmt bei einem
Netzwerkauftrag die Freigabeadresse, das Ziel und die Mapdatei. Nach einem Neustart der Oberfläche
gibst du den Zugangsschlüssel der Freigabe erneut ein.

---

## 9. USB-Sticks

### 9.1 Live-System

`fpt-live.iso` startet auf PCs per BIOS und UEFI, auch mit **aktivem Secure Boot**:

* CD/DVD: ISO brennen.
* USB, Oberfläche (am einfachsten): Kategorie **„USB & Start“ → „fpt-Live-Stick erstellen“**, den Stick
  wählen und bei **„Für welchen Rechner?“** Intel/AMD (Vorgabe) oder ARM-PC und Raspberry Pi. Für Intel/AMD
  sucht der Assistent eine vorhandene `fpt-live.iso` selbst (neben dem Programm, im Download-Ordner, im
  Live-System unter `/fpt-assets`). Liegt keine bereit, **lädt fpt die passende Datei beim Start selbst** aus der
  Veröffentlichung der eigenen Version (`fpt-live.iso` ca. 130 MB, `fpt-live-arm64.iso` ca. 245 MB; ist die
  Version nicht veröffentlicht, aus der neuesten), prüft sie
  gegen `SHA256SUMS.txt` derselben Veröffentlichung und legt sie im Zwischenspeicher ab (Windows
  `%LocalAppData%\fpt`, Linux `~/.cache/fpt`, macOS `~/Library/Caches/fpt`) – beim nächsten Mal wird nur die
  Prüfsumme verglichen. Ohne Internet wird eine früher geladene ISO verwendet; sonst eine ISO auswählen.
* **ARM:** `fpt-live-arm64.iso` startet auf ARM-PCs mit UEFI und auf Raspberry Pi 3, 4, 5 und Zero 2. Erstellen
  mit `fpt usb live /dev/sdd --arch arm64`.
* USB, Befehlszeile: `fpt usb live /dev/sdd` (ISO automatisch, wie oben) bzw. `fpt usb live /dev/sdd --iso
  fpt-live.iso` oder `fpt usb write fpt-live.iso /dev/sdd` (oder mit jedem anderen ISO-Schreiber).
  `fpt usb fetch` lädt ISO und Bootbausteine vorab (z. B. bevor es ohne Internet weitergeht).
* **Stick aktualisieren statt neu erstellen:** Oberfläche **„USB & Start“ → „fpt-Live-Stick aktualisieren“**,
  Menüpunkt **13 → 7** oder `fpt usb update [GERÄT] [--iso fpt-live.iso]`. fpt erkennt einen angesteckten
  fpt-Live-Stick samt Version (ohne Angabe sucht es ihn selbst), holt die neueste `fpt-live.iso` (Prüfsumme
  wird geprüft), schreibt **nur die Bereiche, die sich geändert haben**, und liest zur Kontrolle alles zurück
  (SHA-256). Der Startbereich kommt zuletzt; bricht der Vorgang ab, einfach erneut starten. Alles hinter dem
  ISO-Bereich des Sticks bleibt unberührt. Ein Stick, der kein fpt-Live-Stick ist, wird nicht angetastet
  (dafür „fpt-Live-Stick erstellen“). **Im Live-System selbst** geht das auch für den eigenen Startstick
  (sonst gesperrt): Das System läuft im Arbeitsspeicher, die neue Version gilt ab dem nächsten Start. Sticks
  von vor 2.7.2 tragen noch keine Version ein und werden als „älter“ angezeigt.
* Nach dem Start erscheint direkt das fpt-Menü. Laufwerke werden **nicht eingehängt**.
* **Neustart und Ausschalten:** im Menü `n` bzw. `a`, in der Oberfläche (auch am Handy) die Knöpfe
  „Neustart“/„Ausschalten“, auf der Kommandozeile `fpt neustart` / `fpt ausschalten`.
* `0` beendet das Menü und öffnet eine Shell; `exit` führt zurück, `reboot` startet neu, `poweroff` schaltet aus.
* Das Live-System läuft **im Arbeitsspeicher** und vergisst beim Ausschalten alles. Zertifikate, Arbeitsnachweise und Berichte
  sichert fpt deshalb nach jedem Auftrag von selbst auf den Live-Stick, in den Bereich **FPT-DATEN** (FAT32, ab 1 GiB, lesbar unter
  Windows, macOS und Linux). fpt hängt ihn nur für die Kopie ein und liest jede Datei zurück. Der Stick darf während der Arbeit
  abgezogen sein, dann holt fpt es beim nächsten Auftrag nach. Den Bereich legt `fpt usb live` ab 2 GB Stickgröße an; beim
  Aktualisieren bleibt er erhalten. Ältere Sticks musst du dafür einmal neu erstellen.
* **Zusätzlich oder ohne diesen Bereich:** mit **Menüpunkt 24** bzw. `fpt cert save /dev/sdX` auf einen zweiten USB-Stick sichern
  ([Praxis-Leitfaden 11.1](PRAXIS.md#111-im-live-system-zertifikate-auf-einen-stick-kopieren)) oder über die
  Handy-Fernbedienung herunterladen.
* Alle Menüpunkte und Starteinträge mit Erklärung: [Funktionsreferenz](FUNKTIONEN.md#1-live-system).
* Startet der Rechner nicht vom Stick: [Praxis-Leitfaden, Abschnitt 4](PRAXIS.md#4-einen-rechner-vom-stick-starten).
* **Netzwerk:** Kabel, USB-Netzwerkadapter und Handy per USB-Tethering bekommen die Adresse per DHCP von
  selbst. Dabei sind Treiber für die üblichen Netzwerkchips (Intel, Realtek samt PHY-Treiber und Firmware,
  Broadcom, Qualcomm/Atheros, Aquantia, Marvell, VIA, …) und USB-Adapter (Realtek, ASIX, AX88179 …).
* **WLAN:** Menüpunkt **25** bzw. `fpt netz wlan [NAME]` sucht Netze, fragt das Passwort (WPA2, WPA3 oder
  offen) und holt eine Adresse. Treiber und Firmware für Intel-, Realtek-, MediaTek-, Qualcomm/Atheros- und
  Broadcom-WLAN werden nach dem Menü im Hintergrund geladen. Firmen-WLAN mit Benutzername (WPA-Enterprise)
  geht nicht – dann Handy-Hotspot per USB oder Kabel.
* **Kein Netz?** `fpt netz` zeigt jede Karte mit Treiber, Kabel-Zustand („kein Kabel“, „wartet auf DHCP“)
  und Adresse – und Karten, für die kein Treiber da ist, mit ihrer Kennung (bitte melden). Die
  Fernbedienung zeigt diese Diagnose von selbst, wenn noch keine Adresse da ist.
* **Problem melden:** Menüpunkt **26** (`fpt support /dev/sdX`) legt eine Diagnose als ZIP auf einen zweiten
  USB-Stick – Netzwerkkarten mit Treiber und Zustand, Geräte ohne Treiber samt Kennung, Kernel-Meldungen,
  Laufwerke und Boot-Modus, ohne Kennwörter und Schlüssel. Am anderen Rechner einfach mitschicken; daraus
  lässt sich ein fehlender Treiber gezielt nachrüsten. Was am echten Gerät zu prüfen ist:
  [Prüfliste](PRUEFLISTE.md).

Selbst bauen: `sudo ./scripts/build-live.sh` (Debian/Ubuntu; benötigte Pakete im Kopf des Skripts). Das
braucht Root, rund ein Dutzend Pakete und einen Linux-Kernel und geht unter Windows und macOS nicht – deshalb
lädt fpt die fertige, reproduzierbar gebaute ISO aus der Veröffentlichung.

### Live-System per Handy oder Laptop bedienen

Das Live-System hat nur ein Textmenü. Bequemer: im Startmenü **„Fernbedienung per Handy/Laptop“** wählen
(BIOS-Startprompt: `remote`, Kernelparameter `fpt.remote=1`) oder im Menü den Punkt **Oberfläche am Handy
oder Laptop bedienen**. Dann erscheint ein **QR-Code**: mit dem Handy scannen – die vollständige
grafische Oberfläche öffnet sich im Browser des Handys bzw. Laptops im selben Netz.

Handy und Rechner müssen sich erreichen können: Netzwerkkabel am selben Router wie das Handy (WLAN des Handys
im selben Netz) oder das Handy per USB-Kabel anschließen und dort **USB-Tethering** einschalten (Android: Hotspot & Tethering → USB-Tethering; iPhone: **Persönlicher
Hotspot** einschalten und beim Anstecken „Vertrauen“ tippen). Hat der Rechner
beim Start noch keine Adresse, zeigt fpt statt des QR-Codes diesen Hinweis samt Diagnose jeder Netzwerkkarte
und blendet den QR-Code ein, sobald eine Adresse da ist – auch für später angesteckte Kabel oder Adapter. Hat
der Rechner WLAN, bietet Menüpunkt 20 vorher an, sich mit einem WLAN zu verbinden (Handy und Rechner dann im
selben WLAN).

* Verbindung über **HTTPS** mit eigenem Zertifikat (der Browser warnt einmal – „Trotzdem fortfahren“),
  geschützt durch einen zufälligen Zugangsschlüssel im Link; fremde Adressen werden abgewiesen.
* **Am Handy eigene Ansicht:** Leiste oben, Tabs unten (Übersicht, Löschen, Retten, Aufträge, Mehr), das
  ganze Menü als Schublade hinter ☰. **Web-App:** im Browser „Zum Startbildschirm hinzufügen“ (iPhone:
  Teilen → „Zum Home-Bildschirm“) – fpt öffnet dann im Vollbild. Nach einem Neustart von fpt gilt ein neuer
  Zugangsschlüssel; die Seite sagt dann „Verbindung abgelaufen – QR-Code neu scannen“.
* **Android-App „fpt Fernbedienung“** (`fpt-fernbedienung.apk` auf der Release-Seite, einmal installieren
  und „Installieren aus dieser Quelle“ erlauben): In der App **„QR-Code scannen“** – oder den QR-Code mit der
  Kamera-App öffnen bzw. den Link an die App teilen. Der QR-Code enthält zusätzlich eine Prüfsumme des
  Schlüssels (`k=`); die App verbindet nur, wenn der Rechner genau diesen Schlüssel hat – **keine
  Zertifikatswarnung**, und ein fremder Rechner im Netz kann sich nicht dazwischenschalten. Zuletzt
  verbundene Rechner stehen auf der Startseite (lange drücken = vergessen); Zertifikate und CSV landen in
  *Downloads/fpt*. **Aktualisieren:** Die App sieht selbst nach neuen Versionen (alle 6 Stunden und über
  „Nach Aktualisierung suchen“), lädt sie, prüft sie gegen `SHA256SUMS.txt` und übergibt sie dem
  Android-Installer – ein Tipp auf „Jetzt aktualisieren“, dann „Aktualisieren“. Ab Android 8.
  Am iPhone gibt es keine App, dort die Web-App verwenden.
* Wer den Link kennt, kann die Laufwerke bedienen – im Umfang der **Rechtestufe**: `--rights lesen` (nur ansehen
  und Diagnose), `retten` (zusätzlich Daten retten; geschrieben werden nur neue Dateien – ein Laufwerk als Ziel,
  etwa `rescue QUELLE /dev/sdb`, braucht `alles`) oder `alles` (auch löschen; Standard). Menüpunkt 20 fragt
  danach. Durchgesetzt wird die Stufe zweifach: Der Server lehnt erkennbar zu hohe Aufträge gleich ab, und
  jeder Auftrag öffnet mit `lesen`/`retten` kein Laufwerk zum Schreiben – gleich, wie der Pfad geschrieben
  ist (Kurzform wie `sdb`, Verknüpfung, Geräteknoten). Trotzdem nur in vertrauenswürdigen Netzen verwenden.
* Auch auf jedem anderen Rechner möglich: `sudo fpt gui --remote [--listen :8444]`.
* Geprüft: Live-System in einer VM mit `fpt.remote=1` gestartet, Oberfläche von außen über HTTPS geöffnet,
  Laufwerke der VM angezeigt, Beenden über die Oberfläche.

### 9.2 Linux-Sticks (PC und ARM/Raspberry Pi)

fpt macht aus einem leeren oder alten Stick (bzw. einer SD-Karte) einen fertigen Installations- oder
Live-Stick – ohne vorher selbst etwas herunterzuladen:

* **Oberfläche:** **„USB & Start“ → „Linux-Stick erstellen“**, System wählen (z. B. *PC · Ubuntu Desktop
  (LTS)* oder *ARM 64 · Raspberry Pi OS Lite (64 Bit)*), Stick wählen, **Ausführen**.
* **Befehlszeile:** `fpt usb linux liste` zeigt alle Systeme, `sudo fpt usb linux ubuntu /dev/sdd` bzw.
  `fpt usb linux raspios-lite E:` schreibt. Für ARM: `--arch arm64` oder `NAME:arm64`
  (z. B. `fpt usb linux debian:arm64 /dev/sdd`). **Menüpunkt 13 → 5** im Textmenü.

| Zielrechner | Systeme |
|---|---|
| PC/Laptop (x86-64) | Ubuntu Desktop/Server (LTS), Kubuntu, Xubuntu, Linux Mint (Cinnamon, Xfce), Debian (Netzinstallation, Live GNOME/KDE), Fedora Workstation, openSUSE Tumbleweed, Arch Linux, Alpine, Kali (Installer) |
| ARM 64 Bit | Raspberry Pi OS (Desktop, Lite), Ubuntu für Raspberry Pi (Desktop, Server), Ubuntu/Debian/openSUSE/Alpine/Kali für ARM-Rechner mit UEFI, Fedora Workstation (ARM), Alpine für Raspberry Pi |
| ARM 32 Bit | Raspberry Pi OS (Desktop, Lite) für ältere Raspberry Pi |

Was dabei passiert:

1. **Aktuelle Version ermitteln** – direkt auf der offiziellen Seite des Projekts (Prüfsummenliste,
   Verzeichnis bzw. Versionsliste wie die des Raspberry Pi Imager). Es stehen keine Versionsnummern fest im
   Programm; eine neue Ubuntu-Punktversion (z. B. 26.04.1) wird ohne fpt-Update genommen. Bei Ubuntu gilt die
   neueste **LTS**-Version.
2. **Laden und prüfen** – gegen die **offizielle SHA-256** des Projekts. Ein abgebrochener Download wird beim
   nächsten Versuch **fortgesetzt**; steht er zwei Minuten still, bricht fpt mit Hinweis ab. Zwischendatei im
   Zwischenspeicher (Windows `%LocalAppData%\fpt\linux`, Linux `~/.cache/fpt/linux`); nach dem Schreiben wird
   sie gelöscht, mit `--behalten` bleibt sie für weitere Sticks. `fpt usb linux laden NAME` lädt nur.
   Ohne Platz für eine Zwischendatei (und immer im fpt-Live-System, das im Arbeitsspeicher läuft) lädt
   `--direkt` gleich auf den Stick – die Prüfsumme wird trotzdem verglichen; passt sie nicht, meldet fpt den
   Stick ausdrücklich als unbrauchbar.
3. **Entpacken beim Schreiben** – `.img.xz` (Raspberry Pi, Ubuntu für Pi, Fedora ARM), `.gz`, `.zst`,
   `.bz2` werden im Strom entpackt, auch wenn das Abbild größer als der Arbeitsspeicher ist. Nennt die Quelle
   die Prüfsumme des entpackten Abbilds (Raspberry Pi), wird auch diese geprüft. Passt das Abbild nicht auf
   den Stick, sagt fpt das vor dem Download.
4. **Richtig formatiert** – Hybrid-ISOs und Abbilder werden **1:1** geschrieben (so bringen sie ihre eigene
   Partitionierung für BIOS, UEFI und Secure Boot mit). Zusätzlich löscht fpt das **letzte MiB des Sticks** –
   dort liegt die GPT-Sicherung einer früheren Nutzung, die Firmware und Windows sonst als beschädigte
   Partitionstabelle melden – und **1 MiB hinter dem Abbild** (keine alten Dateisystemkennungen, wenn der
   Raspberry Pi beim ersten Start die Partition auf den ganzen Stick vergrößert). Systeme, die als
   Dateisammlung kommen (Alpine für Raspberry Pi, `.tar.gz`), bekommen eine **MBR-Partition mit FAT32**
   (Typ 0x0C, so verlangt es der Raspberry Pi) mit allen Dateien.
5. **Verifizieren** – Cache leeren, alles zurücklesen, mit der beim Schreiben berechneten SHA-256 vergleichen
   (findet auch defekte oder gefälschte Sticks), dann liest das Betriebssystem die neue Partitionstabelle ein.

**Eigene Datei oder Adresse:** `fpt usb linux manjaro.iso /dev/sdd` oder
`fpt usb linux https://…/image.img.xz /dev/sdd --sha256 PRÜFSUMME` – ohne offizielle Prüfsumme wird nichts
von einer fremden Adresse geschrieben.

**Danach wieder als normaler Stick:** Nach einem Linux-Stick zeigt Windows oft nur eine winzige Partition
oder verweigert das Formatieren. **„USB & Start“ → „Stick wieder normal nutzbar machen“** bzw.
`fpt usb reset /dev/sdd [--label NAME]` löscht alle alten Reste am Anfang (Partitionstabelle, ISO-Kennung)
und am Ende (GPT-Sicherung) und legt **eine FAT32-Partition über den ganzen Stick** an – lesbar unter
Windows, macOS, Linux, am Fernseher und im Auto (Einzeldateien höchstens 4 GiB). Mit `--fs exfat` gehen auch größere
Dateien, `--fs ext4` ist nur für Linux. Über 2 TB braucht es `--scheme gpt`.

**Linux zum Mitnehmen (Datenspeicher):** Ein Live-System vergisst beim Ausschalten normalerweise alles. Mit
`--persistence 8G` (oder `max` für den ganzen freien Platz) legt fpt hinter dem System eine eigene Partition an, und Dateien,
Programme und Einstellungen bleiben erhalten. Das geht bei Ubuntu, Linux Mint, Debian Live, Kali Live und ihren Verwandten,
nicht bei Fedora, openSUSE und Arch. fpt ändert dafür nur das Startmenü auf dem Stick und die Prüfsummenliste dazu.

**Raspberry Pi vorab einrichten** (Raspberry Pi OS und Ubuntu Server für Raspberry Pi):

```bash
sudo fpt usb linux raspios-lite:arm64 /dev/sdd --computer-name pi --local-user max --ssh --wifi "Mein WLAN" --region de-AT
```

fpt fragt nach den Kennwörtern (oder liest sie aus `FPT_KEY` und `FPT_WIFI_KEY`). Auf der Karte stehen sie nicht im
Klartext. Beim WLAN reicht der gespeicherte Schlüssel aber zum Verbinden, gib die Karte also nicht aus der Hand. Mit `--ssh-key DATEI.pub`
geht die Anmeldung aus der Ferne nur mit diesem Schlüssel.

Grenzen: Arch Linux ARM und Armbian (je Board eigene Abbilder)
sind nicht in der Liste; deren `.img.xz` lassen sich als eigene Datei schreiben.

Geprüft: Auflösen aller Ubuntu-Einträge (PC und ARM, LTS 26.04.1) gegen die echten Server; die übrigen Quellen
mit nachgebildeten Listen im jeweiligen Originalformat und per `FPT_ONLINE=1 go test ./internal/distro` gegen
die echten Server. Schreiben, Entpacken (xz/zstd/gzip), Fortsetzen, Manipulation (falsche Prüfsumme im
Direkt- und Zwischendatei-Modus), FAT32-Dateisammlung und Zurücksetzen mit Stick-Abbildern, die vorher eine
alte GPT-Sicherung am Ende hatten.

### 9.3 Multiboot-Stick

```bash
sudo fpt usb multiboot /dev/sdd --system ubuntu,debian,fedora --iso Win11_German_x64.iso,fpt-live.iso
```

* **`--system`** lädt Systeme aus der Liste (`fpt usb linux liste`) und prüft sie, **bevor** der Stick gelöscht wird.
  Im Live-System lädt fpt direkt auf den Stick, weil dort der Arbeitsspeicher nicht reicht.
* **`--iso`** nimmt eigene Dateien: Linux-ISOs und **ein** Windows (jedes Windows benutzt dieselben Dateinamen).
* **Aufbau:** MBR. Partition 1 ist FAT32 mit dem Startmenü, den Windows-Dateien und dem Ordner `iso`. Jedes Linux-System
  bekommt eine eigene Partition mit dem unveränderten ISO. Deshalb gibt es dort keine 4-GB-Grenze. Nach dem Schreiben
  liest fpt alles zurück.
* **Nicht möglich:** ISOs ohne GRUB-Startmenü und Systeme für ARM. Auch zwei Debian-Installer (z. B. Debian und Kali) oder zwei
  Debian-Live-Systeme gehen nicht zusammen, weil eines beim Start die Dateien des anderen nähme. fpt lehnt das vorher ab.

Weitere ISOs kannst du in den Ordner `iso` auf dem Stick kopieren – sie erscheinen beim nächsten Start
automatisch im Menü. Dort gehen nur Dateien bis 4 GB, und nicht jedes System startet von dort. Der Stick startet per BIOS
und UEFI, mit Secure Boot nur Systeme, deren Kernel der GRUB am Stick akzeptiert.
Die Bootbausteine (`boot-assets`) sucht fpt neben dem Programm bzw. im Live-System unter
`/fpt-assets`; fehlen sie, lädt fpt `boot-assets.tar.gz` aus der Veröffentlichung (ca. 6 MB, Prüfsumme wird
geprüft) und entpackt es in den Zwischenspeicher. Eigene Bausteine: `--assets ORDNER`.

### 9.4 Windows-Installationsstick

```bash
sudo fpt usb windows Win11_German_x64.iso /dev/sdd
```

* Der Stick wird FAT32 formatiert – startet per **UEFI** direkt mit dem Windows-Bootloader
  (Secure Boot bleibt eingeschaltet möglich) und per **BIOS** über GRUB.
* Eine `install.wim` über 4 GiB wird automatisch **verlustfrei** in `install.swm`, `install2.swm` …
  geteilt; Windows Setup liest diese Teile direkt.
* **Voreinstellungen** (in der Oberfläche zum Ankreuzen), ähnlich wie bei Rufus:

  | Schalter | Wirkung |
  |---|---|
  | `--skip-requirements` | Windows 11 auch ohne TPM 2.0, Secure Boot, 4 GB RAM und passenden Prozessor. Microsoft unterstützt solche PCs nicht offiziell, große Updates können ausbleiben |
  | `--local-user NAME` | lokales Konto statt Microsoft-Konto, mit Administratorrechten. Das Kennwort verlangt Windows beim ersten Anmelden, auf dem Stick steht keines |
  | `--skip-privacy` | keine Datenschutzfragen, möglichst wenig Daten an Microsoft |
  | `--no-bitlocker` | Laufwerk nicht von selbst verschlüsseln |
  | `--region de-AT` | Sprache, Tastatur und Zeitzone |
  | `--computer-name NAME` | Name des Rechners |
  | `--scheme gpt` | GPT statt MBR, startet dann nur per UEFI |

  fpt schreibt dafür die Datei `autounattend.xml` auf den Stick, wie Microsoft sie vorsieht. Auf welches Laufwerk Windows
  kommt, steht dort bewusst nicht: Das fragt das Setup weiterhin. Geprüft sind Aufbau und Inhalt der Datei, nicht der Ablauf
  in einem echten Windows-Setup.
* `fpt usb write` erkennt Windows-ISOs und schlägt diesen Weg automatisch ein (`--raw` erzwingt
  stattdessen eine 1:1-Kopie).

**macOS:** `fpt usb macos /dev/disk4` erstellt einen macOS-Installationsstick (mindestens 16 GB). Das geht nur auf einem Mac,
weil das nötige Programm von Apple (`createinstallmedia`) nur dort läuft. Das macOS-Installationsprogramm muss vorher im
Ordner *Programme* liegen. Noch nicht an einem echten Mac getestet.

### 9.5 Werkzeugstick

`fpt usb kit /dev/sdd` formatiert den Stick; danach `fpt usb kit E:` (bzw. Einhängepunkt) kopiert fpt
für Windows, Linux und macOS darauf.

---

## 10. Klonen, Images, Partitionen

### Regelmäßig sichern (Stände)

`fpt backup` sichert ein Laufwerk in einen **Sicherungsordner** – am besten auf einer externen Platte
oder einem NAS. Jeder Lauf erzeugt einen vollständigen **Stand**; gespeichert werden aber nur Blöcke
(4 MiB), die es im Ordner noch nicht gibt. Die erste Sicherung braucht so viel Platz wie die belegten
Daten (komprimiert), jede weitere meist nur wenige Prozent.

```bash
sudo fpt backup run /dev/sda /mnt/extern/fpt-Sicherung --note "vor Update"   # sichern
sudo fpt backup run /dev/sda /mnt/extern/fpt-Sicherung --encrypt             # beim ersten Mal: verschlüsselt
fpt backup list /mnt/extern/fpt-Sicherung                                     # Stände anzeigen
fpt backup files /mnt/extern/fpt-Sicherung@-1 --out ~/zurück --filter "*.docx"  # Dateien holen
sudo fpt backup restore /mnt/extern/fpt-Sicherung@3 /dev/sdb                  # Stand 3 zurückspielen
fpt backup export /mnt/extern/fpt-Sicherung alt.vhdx                          # als VM-Platte
fpt backup check /mnt/extern/fpt-Sicherung --full                             # jeden Block prüfen
fpt backup prune /mnt/extern/fpt-Sicherung --keep-daily 7 --keep-weekly 4 --keep-monthly 12
sudo fpt backup schedule add nacht /dev/sda /mnt/extern/fpt-Sicherung --every täglich --at 02:30 \
     --keep-daily 7 --keep-weekly 4 --keep-monthly 12 --mail-to it@firma.at --smtp smtp.firma.at:587
```

- **Stand wählen:** `ORDNER@3` (Nummer, 1 = ältester), `@-1` (neuester), Name oder Anfang des Namens.
  Ohne `@` gilt der neueste. Jeder Stand ist auch eine normale Quelle: `sicherung:ORDNER@STAND` für
  `undelete`, `os`, `image create`, `hex` usw.
- **Nur belegte Bereiche:** Bei NTFS, ext2/3/4, FAT und exFAT wird freier Platz übersprungen (beim
  Zurückspielen nicht geschrieben). `--all` sichert alles, z. B. wenn danach im freien Platz nach
  Gelöschtem gesucht werden soll.
- **Verschlüsselung:** `--encrypt` geht nur beim ersten Lauf in einen neuen Ordner. AES-256-GCM, der
  Schlüssel entsteht mit Argon2id aus dem Kennwort; Blocknamen sind mit HMAC verschleiert. Das Kennwort
  kommt aus `FPT_KEY`, `FPT_KEYFILE` oder einer Abfrage. **Ohne Kennwort gibt es keine Wiederherstellung.**
- **Windows im laufenden Betrieb:** Eingehängte Partitionen werden über eine Schattenkopie gelesen und
  sind damit in sich stimmig. `--no-vss` schaltet das ab.
- **Abbruch:** Blöcke werden atomar geschrieben, der Stand selbst erst am Ende. Ein abgebrochener Lauf
  hinterlässt also keinen halben Stand, und der nächste Lauf muss schon Gespeichertes nicht noch
  einmal schreiben. Lesefehler am Quelllaufwerk brechen ab – dann zuerst `fpt rescue`.
- **Zeitplan:** `schedule add` richtet einen Systemdienst ein (Windows-Aufgabenplanung als SYSTEM,
  systemd-Timer mit `Persistent=true` – verpasste Läufe werden nachgeholt –, sonst cron, macOS
  launchd). Kennwort und SMTP-Zugang werden dafür in einer nur für Administratoren lesbaren Datei
  abgelegt (`/etc/fpt/sicherung`, `%ProgramData%\fpt\sicherung`, `/Library/Application Support/fpt/sicherung`).
  `schedule list` zeigt alle Pläne, `schedule remove NAME` entfernt einen (der Ordner bleibt).
- **Aufbewahrung:** `--keep-last/-daily/-weekly/-monthly/-yearly N` behält je Regel die jüngsten Stände;
  der neueste Stand bleibt immer. Nicht mehr benötigte Blöcke werden danach gelöscht.


```bash
sudo fpt clone /dev/sda /dev/sdb --verify             # 1:1, mit Prüfsumme
sudo fpt clone /dev/sda /dev/sdb --skip-errors        # trotz Lesefehlern (besser: rescue)
sudo fpt part fix /dev/sdb                            # nach Klon auf größere Platte: GPT-Sicherung ans Ende
sudo fpt part grow /dev/sdb 3                         # Partition in freien Platz erweitern

sudo fpt image create /dev/sda sicherung.img.gz       # komprimiert (alle CPU-Kerne)
sudo fpt image create /dev/sda sicherung.luks         # verschlüsselt (LUKS2, fragt nach dem Kennwort)
fpt image create vm.vmdk vm.vhd                       # Konvertierung, z. B. für Hyper-V/Windows
fpt image verify sicherung.img.gz
sudo fpt image restore sicherung.img.gz /dev/sdb      # auch .luks, .vhd, .vhdx, .vmdk, .vdi, .qcow2, .E01, .dmg

sudo fpt part show /dev/sdb
sudo fpt part create-table /dev/sdb gpt
sudo fpt part add /dev/sdb --size 100G --format ntfs --name Daten
sudo fpt part backup /dev/sdb tabelle.json            # vor Experimenten sichern
```

### Nur belegte Bereiche klonen oder sichern

`--used-only` bei `fpt clone` und `fpt image create` liest nur, was die Dateisysteme tatsächlich belegen
(NTFS, ext2/3/4, FAT, exFAT) – bei einer halb leeren 1-TB-Platte ein Bruchteil der Zeit. Partitionstabelle,
Lücken zwischen Partitionen und Partitionen mit anderen Dateisystemen werden vollständig kopiert.
Im Ziel bleibt freier Platz unverändert (Image: Nullen); Prüfsumme und Verifikation werten ihn als Nullen.
Für Datenrettung und Forensik ist die vollständige Kopie richtig (gelöschte Dateien liegen im freien Platz).

```bash
sudo fpt clone /dev/sda /dev/sdb --used-only
sudo fpt image create /dev/sda sicherung.img.gz --used-only
```

Geprüft: Die freien Bereiche wurden auf ext4, FAT32, NTFS und exFAT überschrieben – fsck meldet keine
Fehler, jede Datei ist unverändert, die freien Blöcke stimmen mit e2fsprogs überein.

### Verschlüsselte Images

Mit `--encrypt` (oder der Endung `.luks`) entsteht das Image als **LUKS2-Container** – derselbe Standard,
den Linux für verschlüsselte Laufwerke verwendet: AES-256-XTS, Schlüsselableitung Argon2id (256 MiB),
Kennwort mindestens 8 Zeichen. Das Kennwort wird zweimal abgefragt oder aus `FPT_KEY` genommen.

```bash
sudo fpt image create /dev/sda /mnt/usb/sicherung.luks           # bzw. … sicherung.img --encrypt
fpt image verify /mnt/usb/sicherung.luks                          # entschlüsselt prüfen
sudo fpt image restore /mnt/usb/sicherung.luks /dev/sdb           # zurückspielen
fpt undelete crypt:/mnt/usb/sicherung.luks                        # wie jedes andere Laufwerk verwenden
sudo cryptsetup open /mnt/usb/sicherung.luks sicherung            # Linux, ohne fpt: /dev/mapper/sicherung
```

* Verschlüsselte Images werden nicht komprimiert (verschlüsselte Daten lassen sich nicht packen);
  `--used-only` funktioniert und spart Zeit, aber keinen Platz.
* Die Prüfsumme in `DATEI.json` gilt für den entschlüsselten Inhalt; die `.json` selbst enthält keine
  Geheimnisse.
* **Ohne Kennwort gibt es keine Wiederherstellung** – auch nicht durch uns.
* Geprüft: `cryptsetup` erkennt Container und Kennwort und liefert denselben Volume-Schlüssel; eine
  unabhängige AES-XTS-Implementierung (Python `cryptography`) entschlüsselt die Daten identisch.

### MBR ↔ GPT ohne Datenverlust

`fpt part convert GERÄT gpt|mbr` wechselt die Art der Partitionstabelle, ohne Partitionen oder Daten
anzufassen – z. B. für Windows 11 (braucht GPT/UEFI) oder Laufwerke über 2 TB. Lage und Größe jeder
Partition bleiben gleich, die Typen werden übersetzt (FAT/NTFS → „Basisdaten“, Linux, Swap, LVM, RAID,
EFI …). Vorher wird die alte Tabelle automatisch gesichert (`fpt-tabelle-vorher-….json`, Rückgängig mit
`fpt part restore … --force`). Mit `--dry-run` wird nur geprüft.

```bash
sudo fpt part convert /dev/sdb gpt --dry-run     # geht das? welche Folgen?
sudo fpt part convert /dev/sdb gpt
```

Grenzen: Die GPT braucht am Anfang und am Ende je 33 Sektoren – reicht eine Partition bis an den
letzten Sektor, muss sie vorher verkleinert werden. Nach GPT startet ein **Systemlaufwerk** nur noch
per UEFI (EFI-Systempartition und Bootloader nötig, Windows: `bcdboot C:\Windows /f UEFI`); bei
reinen Datenlaufwerken ist nichts weiter zu tun. MBR erlaubt höchstens 2 TiB und vier primäre
Partitionen (weitere werden zu logischen, wenn davor ein Sektor frei ist).
Geprüft mit sfdisk, sgdisk, fsck.vfat und e2fsck: MBR → GPT → MBR ergibt wieder exakt die Ausgangstabelle,
die Dateisysteme bleiben fehlerfrei.

### Partitionen umbauen: verschieben, verkleinern, vergrößern

`fpt part umbau` ändert Lage und Größe mehrerer Partitionen in einem Durchgang, samt Dateisystem. fpt
errechnet die Reihenfolge selbst (erst verkleinern, dann verschieben, dann vergrößern, zuletzt prüfen),
sodass keine Partition eine andere überschreibt.

```bash
sudo fpt part layout /dev/sda                              # was geht wo? (JSON, auch für die Oberfläche)
sudo fpt part umbau /dev/sda 3:size=200G --dry-run         # nur den Plan zeigen
sudo fpt part umbau /dev/sda 3:size=200G 4:start=-200G,size=max --journal /dev/sdc
sudo fpt part move /dev/sda 4 ende                         # einzelne Partition ans Ende
sudo fpt part resize /dev/sda 3 max                        # einzelne Partition bis zum Nachbarn
```

Angaben je Partition: `NR:start=…,size=…` – Größen mit K/M/G/T (Basis 1024), `size=max` füllt bis zum
Nachbarn bzw. Ende, `start=+500M`/`-500M` verschiebt relativ. Alles wird auf 1 MiB ausgerichtet.

| Dateisystem | verkleinern | vergrößern | verschieben | geht unter |
|---|---|---|---|---|
| FAT16, FAT32, exFAT | ✔ (fpt selbst) | ✔ (fpt selbst) | ✔ | Linux, Live-System, Windows, macOS |
| NTFS | ✔ | ✔ | ✔ | Linux/Live-System (ntfsresize), Windows (Windows selbst) |
| ext2/3/4 | ✔ (resize2fs) | ✔ | ✔ | Linux, Live-System |
| btrfs | ✔ | ✔ | ✔ | Linux, Live-System |
| XFS | – (geht technisch nicht) | ✔ (xfs_growfs) | ✔ | Linux, Live-System |
| Swap | ✔ (neu angelegt, gleiche UUID) | ✔ | ✔ | Linux, Live-System |
| HFS+, APFS | ✔ (diskutil) | ✔ (diskutil) | ✔ | macOS |
| FAT12, ohne/unbekanntes Dateisystem, verschlüsselt (BitLocker, LUKS) | – | – | ✔ nur als Ganzes | überall |

**FAT16/FAT32/exFAT** ändert fpt mit eigenem Code (keine fremden Werkzeuge): Es setzt belegte Cluster um, die
FAT bzw. Belegungsbitmap wächst mit, Verzeichniseinträge und Prüfsummen werden angepasst. Ein schon
beschädigtes Dateisystem (Querverweise, Ketten ins Leere) wird vor dem ersten Schreiben abgelehnt. Grenzen
setzt das Format selbst: FAT32 braucht mindestens 65 525 Cluster (bei 4-KB-Clustern also gut 270 MB),
FAT16 wächst nur so weit, wie seine FAT reicht.

**Unter Windows** verschiebt fpt Partitionen und ändert FAT/exFAT selbst; NTFS verkleinert und vergrößert
Windows (Resize-Partition), geprüft wird mit Repair-Volume. Dafür sperrt fpt die Volumes des Laufwerks und
gibt sie nur für die Windows-Schritte kurz frei. Ändert der Plan nur NTFS an Ort und Stelle (z. B. „C:
vergrößern“), macht Windows das im laufenden Betrieb – auch auf dem Systemlaufwerk. **Unter macOS** übernimmt
diskutil HFS+ und APFS (resizeVolume, apfs resizeContainer, verifyVolume), Verschieben und FAT/exFAT macht fpt.
Den Probelauf auf einer Zwischenschicht gibt es nur unter Linux und im Live-System; unter Windows und macOS
sagt fpt das und prüft die Dateisysteme vorher und nachher.

Nicht möglich: eingehängte Partitionen unter Linux (vorher aushängen), ReFS, dynamische Datenträger und
Storage Spaces. Ext4, XFS und btrfs unter Windows/macOS sowie NTFS unter macOS gehen nur im
**fpt-Live-System** – dort auch das Laufwerk, von dem das laufende System startet.

**Sicherheitsnetz – drei Stufen:**

1. **Vorab:** Jedes betroffene Dateisystem wird geprüft (`e2fsck -fn`, `ntfsresize --check`, `xfs_repair -n`,
   `btrfs check`, `fsck.fat -n`, `fsck.exfat -n`). Ist eines nicht sauber, beginnt fpt gar nicht erst. Die
   Partitionstabelle wird gesichert (`~/.config/fpt/tabellen/…-vor-umbau.json`).
2. **Probelauf auf einer Zwischenschicht:** Unter Linux spielt fpt den ganzen Plan zuerst auf einem
   device-mapper-Snapshot durch – geschrieben wird dabei nur in eine Änderungsdatei, das Original bleibt
   unberührt. Danach werden alle Dateisysteme der Probe geprüft. Erst wenn alles sauber ist, läuft der Umbau
   echt. Fehlt `dm_snapshot` (oder ist kein Platz für die Änderungsdatei), sagt fpt das deutlich und arbeitet
   ohne Probe weiter (`--probe ja` erzwingt sie, `--probe nein` schaltet sie ab, `--probe-dir ORDNER` legt
   die Änderungsdatei woanders ab).
3. **Journal gegen Stromausfall:** Verschoben wird in Stücken bis 64 MiB, nie über die eigene Quelle hinweg;
   nach jedem Stück stehen Position und Prüfsumme im Journal. Fällt der Strom aus, setzt
   `fpt part umbau GERÄT --resume --journal …` genau dort fort, wo es aufgehört hat – auch mitten im
   Verschieben. In der Oberfläche heißt das **Partitionen → Unterbrochenen Umbau fortsetzen**; auch **Anhalten**
   geht dort jederzeit, fpt schließt nur das angefangene Stück bzw. den laufenden Schritt ab. Am PC liegt das Journal im Einstellungsordner, **im Live-System muss es auf einen zweiten
   USB-Stick** (`--journal /dev/sdX`; der Stick wird selbst eingehängt), weil der Arbeitsspeicher einen
   Stromausfall nicht übersteht. Nach jedem Verschieben werden die Daten am Ziel noch einmal gelesen und mit
   den Prüfsummen verglichen.

**Assistenten für die typischen Fälle** (auch in der Oberfläche):

```bash
sudo fpt part ausdehnen /dev/sda          # „C: vergrößern“: Partitionen dahinter (z. B. Wiederherstellung)
                                          #  ans Ende schieben, C: um den freien Platz vergrößern
sudo fpt part platz /dev/sda 100G         # „Platz schaffen“ (z. B. für Linux): größte Partition um 100 GB verkleinern
sudo fpt clone /dev/sda /dev/sdb --extend # auf größere Platte klonen, danach C: auf den neuen Platz ausdehnen
```

In der Oberfläche: Kategorie **Partitionen** → *Partitionen bearbeiten* (grafischer Editor: Balken ziehen
verschiebt, der Griff am rechten Rand ändert die Größe, Felder in MiB, „Max“ füllt bis zum Nachbarn; darunter
die Liste aller Schritte, bevor etwas geschieht), *C: vergrößern*, *Platz schaffen* und *Partition
verkleinern*. Bestätigt wird mit dem Wort **UMBAUEN**.

Geprüft: Abbruch nach *jedem* einzelnen Stück und Fortsetzen (nach links, nach rechts, überlappend) ergibt
bitgleiche Daten; echte Dateisysteme (ext4, NTFS, XFS, btrfs, FAT32, exFAT, Swap) bestehen danach ihre
eigene Prüfung; im fpt-Live-System (VM) läuft der Umbau mit Probelauf und Journal auf dem Stick; ein
Windows-Prüflauf auf GitHub legt NTFS-, FAT32- und exFAT-Partitionen **mit Windows** an, fpt baut sie um
(unter Linux und direkt unter Windows), und Windows' eigenes `chkdsk` meldet danach keine Fehler, jede Datei
ist bitgleich; ein macOS-Prüflauf macht dasselbe mit HFS+, FAT32 und APFS und `diskutil verifyVolume`.
FAT32 und exFAT werden zusätzlich gegen `fsck.fat`, `fsck.exfat` und den exFAT-Treiber geprüft.

### Wie das Klonen arbeitet (Tempo, Abbrüche, Fortsetzen)

- **Tempo:** fpt liest und schreibt mit mehreren gleichzeitigen Aufträgen (SSD/NVMe: 4, Festplatten: 2) in
  8-MiB-Blöcken und prüft jeden Block auf mehreren Prozessorkernen gleichzeitig. Die SHA-256-Prüfsumme des
  ganzen Laufwerks gibt es mit `--sha256` dazu; sie bremst nur sehr schnelle SSDs. Am meisten Zeit spart **„Nur belegte Bereiche“**
  (`--used-only`, in der Oberfläche vorausgewählt): Freier Platz von NTFS, ext, FAT und exFAT wird weder
  gelesen noch geschrieben. Die Verifikation (`--verify`, Standard) liest das Ziel danach noch einmal –
  das kostet etwa so lange wie das Lesen der Quelle; mit `--verify=false` entfällt sie.
- **Aussetzer:** Einzelne Lese- oder Schreibfehler (z. B. kurzer USB-Aussetzer) werden automatisch
  wiederholt; erst wenn ein Bereich dauerhaft unlesbar ist, bricht fpt ab – mit einem Hinweis, ob die
  Quelle abgesteckt wurde oder defekt ist (dann besser `fpt rescue`).
- **Kein Ruhezustand:** Solange geklont wird, verhindert fpt Energiesparmodus und Ruhezustand (Linux über
  systemd-inhibit, Windows und macOS über das System). Sonst setzt der Rechner nach einiger Zeit ohne
  Eingabe die USB-Laufwerke zurück und der Auftrag bricht ab.
- **Defekte Stellen:** Mit `--skip-errors` („Lesefehler überspringen“) kreist fpt eine unlesbare Stelle mit wenigen
  Zugriffen ein und füllt nur die kaputten Sektoren mit Nullen. Danach steht da, **welche Dateien** beschädigt sind
  (NTFS, ext2/3/4, FAT, exFAT). Für ein sterbendes Laufwerk bleibt `fpt rescue` besser.
- **Verschiedene Sektorgrößen:** Von 512 auf 4096 Byte je Sektor (oder umgekehrt) lehnt fpt einen 1:1-Klon mit
  Partitionen ab, weil er nicht lesbar wäre. Das Ziel bleibt dabei unverändert.
- **Quelle in Verwendung:** Ist sie eingehängt, warnt fpt vor dem Start. Sicherer ist es vom Live-Stick aus.
- **Fortsetzen:** Spätestens alle 20 Sekunden und bei jedem Abbruch wird gesichert, wie weit die Kopie ist. Bricht der Auftrag ab (Stecker,
  Strom, Abbrechen-Knopf), macht **derselbe Auftrag** beim nächsten Start dort weiter, und
  geprüft wird trotzdem das ganze Laufwerk. Neu von vorn: `--resume=false`.
- **Partitionstabelle zuletzt:** Beim Klonen auf ein Laufwerk wird die alte Partitionstabelle des Ziels
  sofort entfernt und die neue erst ganz am Ende geschrieben. So bindet das Betriebssystem während des
  Kopierens keine halbfertigen Partitionen ein (unter Windows führte das zu „Zugriff verweigert“).
- **Etwas kleineres Ziel:** Ist das Ziel kleiner als die Quelle (z. B. 500 GB statt 512 GB), passen aber
  alle Partitionen darauf, klont fpt bis zum Ende des Ziels und legt die GPT-Sicherungskopie ans neue
  Ende. Passt die letzte Partition nicht, sagt fpt, um wie viel sie vorher verkleinert werden muss.

### Auf eine kleinere SSD klonen

Ist die Ziel-SSD kleiner als die Quelle und passt die letzte Partition nicht darauf, verkleinert man zuerst
das letzte Dateisystem so weit, dass der belegte Teil passt, und klont dann nur die belegten Bereiche
(Linux; passen alle Partitionen bereits, ist nichts zu tun – siehe oben):

```bash
sudo fpt part shrink /dev/sda 3 180G       # Partition 3 (ext4/NTFS) auf 180 GB verkleinern
sudo fpt clone /dev/sda /dev/sdb --used-only   # auf die kleinere SSD klonen
sudo fpt bootrepair /dev/sdb               # bei Windows: EFI-Start wiederherstellen
```

`part shrink` nutzt die Systemwerkzeuge resize2fs (ext2/3/4) bzw. ntfsresize (NTFS) über ein Loop-Gerät,
mit Vorab-Prüfung, Probelauf und Journal wie oben – **trotzdem vorher sichern**. In der Oberfläche:
*Partitionen → Partition verkleinern*.

### Windows-Startreparatur

Nach dem Klonen oder nach MBR→GPT startet Windows manchmal nicht mehr. `fpt bootrepair GERÄT` findet die
EFI-Systempartition und die Windows-Partition und prüft, ob Windows davon starten kann (UEFI und BIOS). Mit `--apply`
legt fpt fehlende oder beschädigte Startdateien und das Startmenü (BCD) neu an, auch wenn die EFI-Partition zerstört
ist. Die Dateien kommen aus dem Windows-Ordner auf dem Laufwerk, Internet braucht es keines. Zurücknehmen:
`fpt sysrepair GERÄT --undo`. Reparieren geht nur unter Linux mit root, am einfachsten vom fpt-Live-Stick. Noch nicht
geprüft ist, ob ein echtes Windows nach dem Neuaufbau startet.

### System startet nicht (`fpt sysrepair`)

**Vom fpt-Live-Stick, im Menü:** Punkt **29 „System startet nicht mehr“** → **1) Untersuchen und reparieren** →
Laufwerk wählen. Zuerst wird nur gelesen; danach fragt fpt „Jetzt reparieren?“ und vor dem Schreiben nach dem Wort „JA“.
Zurücknehmen: Punkt 29 → **2)**. Fehlt das Internet, zuerst Punkt **25 „Netzwerk & WLAN“**.

**Am Handy:** Menüpunkt **20**, QR-Code scannen, dann *USB & Start → System startet nicht*.

**Als Befehl:**

```bash
sudo fpt sysrepair                        # sucht auf allen Laufwerken, liest nur
sudo fpt sysrepair /dev/sda               # ein Laufwerk untersuchen
sudo fpt sysrepair /dev/sda --apply       # reparieren (mit Rückfrage)
sudo fpt sysrepair /dev/sda --part 3      # bei mehreren Systemen: welches
sudo fpt sysrepair /dev/sda --undo        # die letzte Reparatur zurücknehmen
fpt sysrepair --submit                    # den letzten Bericht auf GitHub melden
```

**Ergebnis melden:** Nach jedem Lauf liegt ein Bericht im Ordner `fpt-Reparaturberichte`. In der Oberfläche steht unter dem
Ergebnis *Auf GitHub einreichen* (später: *Diagnose → Reparaturbericht einreichen*), im Textmenü Punkt 29 → **3)**. Der
Windows-Reparatur-Stick legt den Bericht auf den Stick; melden geht dann an einem anderen PC mit `fpt sysrepair --submit DATEI`.
Ob der Rechner danach startet, kreuzt du auf GitHub im Bericht an.

Am besten vom fpt-Live-Stick; das laufende System kann sich nicht selbst reparieren.

**Linux** (apt, rpm, pacman, apk, xbps; Intel, AMD und ARM): fpt prüft Kernel, Treiber, Startarchiv, GRUB bzw.
systemd-boot, `fstab`, eine volle `/boot` und die Dateien der Pakete, auch auf LUKS, LVM und btrfs. Repariert wird mit
dem sanftesten Mittel, das reicht: älteren heilen Kernel eintragen, Kernel mit den Werkzeugen des Systems neu
installieren, sonst die Originalpakete selbst laden, ihre Signatur prüfen und auspacken. Ohne gültige Signatur wird
nichts eingebaut. Dafür braucht es Internet. Ist die Liste der installierten Pakete zerstört, baut fpt sie wieder auf.

**ARM:** Den Live-Stick dafür mit *Für welchen Rechner?* → *ARM-PC oder Raspberry Pi* erstellen
(`fpt usb live GERÄT --arch arm64`).

* **Raspberry Pi 3, 4, 5, Zero 2** (Raspberry Pi OS ab Version 12, Ubuntu): Live-Stick oder SD-Karte in den Pi, die
  kaputte SD-Karte in einem **USB-Kartenleser** anschließen (nicht in den SD-Steckplatz), einschalten, Menüpunkt 29.
  fpt legt auch eine zerstörte Startpartition samt Firmware, `config.txt` und `cmdline.txt` neu an.
* **ARM-PC mit UEFI:** im Startmenü den USB-Stick wählen, dann wie bei Intel und AMD. Nachgewiesen mit Ubuntu, Debian
  und Fedora gehen denselben Weg, sind auf ARM aber nicht einzeln geprüft.

**Windows:** vom Live-Stick wie bei der Startreparatur oben (Startdateien und Startmenü).

**Windows-Reparatur-Stick** (zerstörte Systemdateien oder Registry, hängendes Update):

1. Windows-ISO mit **derselben Ausgabe und Jahresversion** wie das kaputte Windows laden, für einen Rechner mit
   ARM-Prozessor die ISO für ARM.
2. *USB & Start → Windows-Reparatur-Stick* oder `fpt usb windows ISO GERÄT --repair` (braucht Internet, der Stick wird
   gelöscht).
3. Den kaputten Rechner vom Stick starten, im Setup-Fenster auf *Weiter* klicken, falls es kommt. fpt startet von
   selbst, sucht das Windows und fragt vor jeder Änderung.
4. Microsofts Werkzeuge reparieren (`dism`, `sfc`, `bcdboot`); das kann über eine Stunde dauern. **Nicht
   zurücknehmbar**; die alte Registry liegt danach im Ordner `fpt-reparatur` auf dem Laufwerk.

Fehlt die Startpartition oder ist sie zerstört, zuerst mit dem fpt-Live-Stick reparieren. Steckt die kaputte Platte
an einem anderen Windows-PC, geht auch dort `fpt sysrepair D: --apply` (als Administrator, mit eingelegter oder
eingebundener passender Windows-ISO).

Eigene Dateien, Programme und Einstellungen bleiben, geänderte Dateien unter `/etc` werden nicht überschrieben. Alles
Ersetzte liegt danach unter `/var/lib/fpt-reparatur` im System (bei Windows auf der Startpartition). Zeigt das Laufwerk
Zeichen eines Defekts, repariert fpt nicht und rät zuerst zur Datenrettung (`fpt rescue`); danach geht es mit `--force`.

**Grenzen:** Überschriebene eigene Dateien kommen nicht zurück. Nach einem Virus ist das System nicht sauber. Kein
macOS. **32-Bit-Systeme**, **Raspberry Pi OS vor Version 12** und **Arch Linux ARM** gehen nicht. Systeme mit
schreibgeschütztem Kern (Silverblue, Bazzite, SteamOS, MicroOS) bleiben unverändert, Gentoo, Slackware und NixOS kennt
die Reparatur nicht.

**Erprobt** ist die Reparatur **nur in virtuellen Rechnern** ([Liste](HARDWARE.md#reparierte-systeme--repaired-systems);
Raspberry Pi und ARM-PC nachgebildet). **Ob ein zerstörtes Windows danach wieder startet, ist noch nicht gezeigt**, und
der Reparatur-Stick ist noch nicht mit einer echten Windows-ISO ausprobiert.

### Fotos sortieren und Duplikate finden

```bash
fpt photos sort /mnt/rettung/fotos ~/Bilder-sortiert   # nach Aufnahmedatum in Jahr/Monat, Duplikate weg
fpt photos dups ~/Downloads --delete                   # doppelte Dateien finden und bereinigen
```

Das Aufnahmedatum liest fpt aus der Datei selbst: JPEG, TIFF und viele RAW-Formate, HEIC/HEIF, CR3, RAF,
PNG, WebP, MP4 und MOV. Fehlt es oder ist es unsinnig (vor 1990 oder in der Zukunft), zählt das
Dateidatum. Am Ende steht, wie viele Dateien ein Aufnahmedatum hatten.

### Forensische Sicherung (E01)

Für Gerichtsverfahren, Versicherungen oder die Polizei sichert man Beweismittel im **E01-Format**
(EnCase): das Abbild enthält Fallangaben, MD5 und SHA-1 und lässt sich in EnCase, X-Ways, FTK, Autopsy
und mit libewf öffnen und prüfen. In der Oberfläche: *Klonen & Images → Forensische Sicherung (E01)*.

```bash
sudo fpt image create /dev/sdb /mnt/sicherung/beweis.E01 --case "AZ 4711/26" --evidence B-01 \
     --examiner "A. Muster" --description "USB-Stick, blau" --skip-errors
fpt image verify /mnt/sicherung/beweis.E01            # Hashwerte im Abbild gegen den Inhalt prüfen
```

* Große Abbilder werden in Segmente geteilt (`.E01`, `.E02` …, Standard 1,4 GiB, `--segment-size`).
* `--skip-errors`: unlesbare Sektoren werden mit Nullen gefüllt und im Abbild vermerkt (in EnCase/ewfinfo
  als „Read errors during acquiry“ sichtbar). Bei schwer beschädigten Laufwerken zuerst
  `fpt rescue` und danach aus dem geretteten Abbild ein E01 erzeugen.
* Die Quelle wird nur gelesen; `--write-block` setzt vorher zusätzlich den Software-Schreibschutz (siehe
  unten). Am sichersten bleibt ein Hardware-Schreibblocker (Write-Blocker).
* Geprüft gegen libewf: `ewfverify` bestätigt fpt-E01-Abbilder, `ewfinfo` zeigt alle Fallangaben.

### Software-Schreibschutz

`fpt writeblock GERÄT` setzt das Laufwerk samt aller Partitionen im Betriebssystem auf „nur lesen“ –
danach kann weder fpt noch ein anderes Programm (auch kein automatisches Einbinden) darauf schreiben.
Linux: Kernel-Schreibschutz (wie `blockdev --setro`); Windows: Datenträgerattribut „Schreibgeschützt“
(wie `diskpart attributes disk set readonly`). Der Schutz gilt bis `--off` bzw. bis das Laufwerk neu
angeschlossen wird und wird in der Fallakte vermerkt. Bei `fpt image create` und `fpt rescue` erledigt
`--write-block` das gleich mit; in der Oberfläche: *Klonen & Images → Schreibschutz* bzw. Schalter in
den Assistenten „Forensische Sicherung“ und „Defektes Laufwerk sichern“.

```bash
sudo fpt writeblock /dev/sdb             # setzen
sudo fpt writeblock /dev/sdb --status    # anzeigen
sudo fpt image create /dev/sdb beweis.E01 --write-block --case "AZ 4711/26"
sudo fpt writeblock /dev/sdb --off       # aufheben (prüft und schreibt das Protokoll)
```

**Gerichtsfestes Protokoll:** Beim Setzen nimmt fpt einen Fingerabdruck des Laufwerks (SHA-256 über 16
verteilte Bereiche, mit `--full` über das ganze Laufwerk) und prüft mit einem harmlosen Schreibversuch
(derselbe Inhalt auf Sektor 0), dass das Betriebssystem wirklich ablehnt. Beim Aufheben vergleicht fpt den
Fingerabdruck erneut und schreibt ein **signiertes Schreibschutz-Protokoll** (JSON, HTML, TXT, PDF wie
die Löschzertifikate) mit Zeiten, Verfahren, Schreibversuch und Ergebnis „UNVERÄNDERT“ oder „VERÄNDERT“.
Prüfen lässt es sich wie jedes Zertifikat mit `fpt cert verify DATEI`. Hat sich etwas verändert, endet
`--off` mit einem Fehler. Der Stichproben-Fingerabdruck erkennt nicht jede Einzeländerung – für den
vollständigen Nachweis `--full` verwenden (dauert so lange wie einmal Lesen).

Unter macOS gibt es keinen Software-Schreibschutz – dort das fpt-Live-System oder einen
Hardware-Schreibblocker verwenden. Geprüft unter Linux an einem Loop-Gerät (Schreiben scheitert,
`blockdev --getro` bestätigt); die Windows-Fassung ist nach Microsoft-Dokumentation umgesetzt, aber
noch nicht an einem echten Windows geprüft.

### Fallakte und lückenloses Protokoll (Chain of Custody)

Eine Fallakte ist ein Ordner mit den Fallangaben und einem Protokoll, in dem jeder Eintrag den SHA-256
des vorherigen enthält (Hash-Kette). Nachträgliches Ändern, Löschen, Umsortieren oder Einfügen fällt
beim Prüfen auf; beim Abschluss wird der Endstand mit dem fpt-Schlüssel (Ed25519) signiert.
In der Oberfläche: Rubrik **Fallakte** – ist eine Akte aktiv, wird jeder Auftrag automatisch vermerkt.
Die aktive Fallakte bleibt auch nach einem Neustart von fpt aktiv. Ist keine aktiv, fragen *Beweismittel
erfassen*, *Übergabe protokollieren*, *Vermerk*, *Prüfen und Bericht* und *Fallakte abschließen* nach dem
Ordner der Fallakte (er enthält `fall.json`) – sie wird damit aktiv.

```bash
fpt fall neu ~/Fälle/AZ-4711 --az "AZ 4711/26" --titel "Laptop Firma X" --bearbeiter "A. Muster"
fpt fall beweis ~/Fälle/AZ-4711 --nr B-01 --beschreibung "SSD 512 GB" --seriennr S3Z9… --zustand versiegelt
fpt fall uebergabe ~/Fälle/AZ-4711 --nr B-01 --von "Kunde" --an "Labor" --grund "Datensicherung"
sudo fpt --fall ~/Fälle/AZ-4711 image create /dev/sdb /mnt/sicherung/B-01.E01 --case "AZ 4711/26"
sudo fpt --fall ~/Fälle/AZ-4711 undelete /mnt/sicherung/B-01.E01 --out /mnt/gerettet
fpt fall notiz ~/Fälle/AZ-4711 "Kunde telefonisch informiert"
fpt fall pruefen ~/Fälle/AZ-4711          # Hash-Kette und ggf. Signatur prüfen
fpt fall bericht ~/Fälle/AZ-4711          # bericht.html zum Drucken
fpt fall abschliessen ~/Fälle/AZ-4711     # signieren – danach keine Einträge mehr
```

Mit aktiver Akte (`--fall ORDNER` oder `FPT_FALL=ORDNER`) werden Beginn, Ende und Ergebnis jedes
Befehls vermerkt, dazu MD5/SHA-1/SHA-256 erzeugter Abbilder, die Prüfsummen von Löschzertifikaten
und Prüfprotokollen sowie eine Hashliste aller geretteten Dateien (`fpt-hashliste-….txt` im Zielordner).
Kennwörter erscheinen nie im Protokoll.

### Zeitachse (Timeline)

Alle Zeitstempel eines Dateisystems – geändert (m), letzter Zugriff (a), Metadaten geändert (c),
erstellt (b) – auch von gelöschten Dateien, für NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, ZFS, F2FS, HFS+ und APFS:

```bash
fpt undelete beweis.E01 --all --timeline zeitachse.csv     # chronologisch, für Excel/LibreOffice
fpt undelete beweis.E01 --all --bodyfile bodyfile.txt      # Sleuth-Kit-Format für mactime, Autopsy, Plaso
mactime -b bodyfile.txt -d > zeitachse-tsk.csv             # (optional, mit The Sleuth Kit)
```

GUI: *Fallakte → Zeitachse erstellen*. Die Zeitstempel sind gegen The Sleuth Kit (`fls -m`) geprüft.

**NTFS-Änderungsjournal:** Bei NTFS kommt das Journal `$UsnJrnl` automatisch mit in die CSV- und
HTML-Zeitachse. Windows vermerkt dort jede Erstellung, Änderung, Umbenennung (alter und neuer Name) und
Löschung mit Zeitstempel, auch von Dateien, deren MFT-Eintrag längst überschrieben ist. Die Spalte
„Ereignis“ nennt den Grund.

### Bekannte Dateien ausblenden (NSRL, Hashlisten)

Mit `--known` blenden `undelete` und `carve` alle Dateien aus, deren MD5, SHA-1 oder SHA-256 in einer
Hashliste steht, zum Beispiel Windows- und Programmdateien aus der **NSRL** der NIST:

```bash
fpt undelete beweis.E01 --all --known NSRLFile.txt --out ZIEL        # NSRL RDS (CSV)
sqlite3 RDS_modern.db "SELECT sha1 FROM FILE" > nsrl.txt             # NSRL RDS v3 (SQLite) vorher exportieren
fpt carve beweis.E01 ZIEL --known nsrl.txt,eigene.sha256             # mehrere Listen
```

Gelesen werden alle Hexwerte der Länge 32, 40 oder 64 je Zeile. Damit funktionieren NSRL, hashdeep/md5deep,
sha256sum-Dateien und einfache Listen. In der Oberfläche gibt es dafür ein Feld in *Gelöschte Dateien suchen*
und *Dateien per Signatur suchen*.

---

## 11. Diagnose

```bash
sudo fpt smart /dev/sda --log                         # Zustand, Attribute, Selbsttest-Protokoll
sudo fpt smart /dev/sda --test long                   # Selbsttest starten
sudo fpt surface /dev/sda                             # Lese-Oberflächentest mit Latenz-Histogramm
sudo fpt surface /dev/sda --mode refresh              # schwache Sektoren auffrischen
sudo fpt bench /dev/nvme0n1
sudo fpt check /dev/sdb                               # Gesundheit, Lesestichprobe, Tempo, Urteil (liest nur)
sudo fpt smart /dev/sdb --test short --wait           # Selbsttest mit Fortschritt und Ergebnis
sudo fpt fakecheck /dev/sdd                           # gefälschter Stick? (Sekunden, schreibt kurz; PDF-Bericht bei Fund)
fpt fakecheck /media/stick                            # voller Schreib-/Lesetest über das Dateisystem
sudo fpt vendor /dev/nvme0n1                          # Hersteller, Firmware, passende Hersteller-Tools
```

Bewertung: **GUT** – keine Auffälligkeiten; **VORSICHT** – z. B. umgelagerte Sektoren, Daten sichern;
**SCHLECHT** – Laufwerk ersetzen, sofort sichern (bei Lesefehlern mit `fpt rescue`).

**Modellfamilie und Firmware:** fpt erkennt bekannte Laufwerksfamilien (Samsung, Crucial/Micron, Intel,
Kingston, SanDisk/WD, Seagate, WD, HGST, Toshiba, Transcend/ADATA) und deutet ihre Werte richtig, z. B.
„geschrieben“ in der Einheit, die der Hersteller verwendet. Läuft eine Firmware mit bekanntem Fehler
(Samsung 980/990 PRO, 840 EVO, Crucial m4, Intel 320), steht das mit der behebenden Version da.
Bei NVMe zeigt `fpt smart` zusätzlich das **Fehlerprotokoll** der SSD.

**NVMe-SSD im USB-Gehäuse:** Steckt die SSD in einem Gehäuse mit JMicron-, ASMedia- oder Realtek-Chip,
liest fpt SMART und Fehlerprotokoll durch den Chip hindurch (Linux und Live-System). Die Zeile
„USB-Gehäuse“ nennt den Chip. Selbsttests, Löschen per Firmware und Firmware-Updates gehen über diese
Chips nicht – dafür die SSD direkt einbauen.

### Welches Betriebssystem ist drauf? (`fpt os`)

Für unbekannte Platten aus der Schublade, vor dem Löschen („war da wirklich das alte Buchhaltungs-Windows
drauf?“) oder zum Inventarisieren: fpt liest je Partition die Systemdateien und zeigt, was installiert
ist. Nichts wird eingehängt oder verändert.

```bash
sudo fpt os /dev/sdb                    # alle Partitionen
fpt os laptop.E01                       # geht auch mit Images (E01, VHDX, VMDK, QCOW2, DMG …)
sudo FPT_KEY='Kennwort' fpt os /dev/sdb # verschlüsselte Partitionen mitlesen
sudo fpt os /dev/sdb --part 3 --json    # nur Partition 3, maschinenlesbar
```

```
Partition 1 (FAT32, „EFI“, 100 MB)
✔ EFI-Startpartition
      Starteinträge: Standard-Bootloader, Ubuntu, Windows Boot Manager
Partition 3 (NTFS, 475 GB)
✔ Windows 11 Pro 23H2 (Build 22631.4610)
      Edition: Professional
      Installiert am: 12.01.2024
      Computername: BUERO-PC-07
      Architektur: 64-Bit (x64)
Partition 5 (ext4, 60 GB)
✔ Ubuntu 24.04.1 LTS
      Rechnername: buero-laptop
      Kernel: 6.8.0-45-generic, 6.8.0-49-generic

✔ Auf dem Laufwerk: Windows 11 Pro 23H2 (Build 22631.4610) · Ubuntu 24.04.1 LTS
```

| Erkannt | Woraus | Angaben |
|---|---|---|
| Windows (XP bis 11, Server) | Registry (`SOFTWARE`, `SYSTEM`) | Version, Edition, Build, Rechnername, Installationsdatum, Architektur |
| Linux, ChromeOS | `/etc/os-release` (auch in btrfs-Subvolumes) | Distribution, Rechnername, Kernel |
| macOS | `SystemVersion.plist` (HFS+, APFS-System- und Preboot-Volume) | Version mit Namen, Build, Volume |
| Android | `build.prop` | Version, Build, Gerät |
| Startpartitionen | `EFI/*/*.efi`, `/boot` | Starteinträge bzw. Kernel |
| Windows-Wiederherstellung | `Recovery/WindowsRE/Winre.wim` | – |

Verschlüsselte Partitionen werden benannt – BitLocker heißt fast immer Windows, LUKS Linux, FileVault macOS.
Mit Kennwort (bei BitLocker: Wiederherstellungsschlüssel) in `FPT_KEY` liest fpt auch darin. Bei LVM zeigt
fpt, wie man die logischen Volumes prüft (`fpt os lvm:GERÄT#VOLUME`), bei RAID-Mitgliedern die passende
RAID-Quelle. Steht „Kein Betriebssystem gefunden“, ist das Laufwerk ein reines Datenlaufwerk, leer oder
mit einem Dateisystem, das fpt nicht kennt.

### Dauerüberwachung (`fpt monitor`)

```bash
fpt monitor                              # alle Laufwerke, alle 60 s, Verlauf im Zertifikatsordner
fpt monitor /dev/sda --interval 300 --max-temp 50
fpt monitor /dev/sda --once              # einmal messen (z. B. aus einem Cron-Job/Zeitplan)
```

Schreibt je Messung eine Zeile (JSONL: Zeit, Temperatur, Zustand, neu zugewiesene/schwebende Sektoren,
NVMe-Abnutzung und -Medienfehler) und warnt bei Überschreiten der Schwellen und bei **jeder Verschlechterung**
gegenüber der letzten Messung – auch bei Einzelmessungen per Zeitplan (`--once` vergleicht mit dem Verlauf).

| Schwelle | Standard | Bedeutung |
|---|---|---|
| `--max-temp` | 55 | Temperatur in °C |
| `--max-realloc` | 0 | neu zugewiesene Sektoren (jeder Anstieg warnt ohnehin) |
| `--max-pending` | 0 | schwebende Sektoren |
| `--max-wear` | 90 | NVMe-Abnutzung in % |
| `--min-health` | 0 (aus) | Gesamtzustand in % |

**E-Mail bei neuen Warnungen** (nur bei Neuem, nicht bei jeder Messung):

```bash
export FPT_SMTP_USER=technik@example.org FPT_SMTP_PASSWORD='…'   # nie auf der Befehlszeile
fpt monitor --mail-to technik@example.org --smtp smtp.example.org:587 --mail-test   # Probe
fpt monitor --mail-to technik@example.org --smtp smtp.example.org:587 --once        # z. B. stündlich per Zeitplan
```

Port 465 nutzt TLS von Anfang an, andere Ports STARTTLS. In der Oberfläche: *Diagnose → Dauerüberwachung*
(läuft als Auftrag, bis man ihn abbricht).

### Stichwortsuche und Einstellungen

`fpt search` durchsucht ein Laufwerk oder Image nach Text, einer Hex-Folge (`--hex`) oder Windows-Text
(`--utf16`) – auch im freien Speicher:

```bash
fpt search /dev/sdb "Rechnung 2026"          # Text
fpt search beweis.img 504b0304 --hex         # Bytefolge (hier: ZIP-Signatur)
```

`fpt config` speichert Vorgaben (Bearbeiter, Organisation, **Firmenlogo**, Zertifikatsordner, Zentrale), die
für alle Befehle gelten; `fpt support [ZIEL]` (Menü 26, Oberfläche: *Info & Hilfe → Problem melden*)
speichert eine Diagnose für Fehlermeldungen – Version, Boot-Modus, Netzwerkkarten mit Treiber und Zustand,
PCI-/USB-Geräte mit Kennung und Treiber, Kernel-Meldungen, Laufwerke und Einstellungen als ZIP mit
Textdateien. Kennwörter, Schlüssel und Melde-Adressen (auch in den Startparametern) erscheinen nur mit ihrer
Länge; Dateiinhalte und MAC-Adressen gar nicht. ZIEL ist eine Datei, ein Ordner (Name mit Rechner und Zeit)
oder unter Linux ein USB-Stick, der dafür kurz eingehängt wird. `fpt update --check` prüft auf neue
Versionen, `fpt update --install` aktualisiert selbst. Für Sektor-Ansicht und Bearbeitung auf Byte-Ebene gibt es `fpt hex`.

### Hardware-Prüfung mit Protokoll (`fpt hwtest`)

Prüft, ob ein Laufwerk alle Hardware-Funktionen von fpt beherrscht, und schreibt ein Prüfprotokoll
(JSON und Text). In der Oberfläche: *Diagnose → Hardware-Prüfung (Protokoll)*.

```bash
sudo fpt hwtest /dev/sdb                                # nur lesend: Identifikation, SMART, Löschverfahren,
                                                        # HPA/DCO, Opal, Direktlesen
sudo fpt hwtest /dev/sdb --destructive                  # zusätzlich (LÖSCHT ALLES): Schreib-/Lesetest,
                                                        # HPA setzen/entfernen, Hardware-Löschung mit Kontrolle
sudo fpt hwtest /dev/sdb --destructive --all-methods    # jedes verfügbare Löschverfahren einzeln
```

Bei der Hardware-Löschung schreibt fpt vorher zufällige Testdaten, nimmt Fingerabdrücke und prüft danach,
dass sich wirklich alles verändert hat – eine Firmware, die nur „erledigt“ meldet, fällt so auf.
Zusätzlich gibt es eine **Gegenprobe**: Vor der Hardware-Löschung legt fpt 16 echte Test-Fotos (JPEG)
auf das Laufwerk und prüft, dass die Dateisuche sie findet; danach darf sie keines mehr finden.
Erkennt fpt einen Hardware-RAID-Controller (PERC, MegaRAID, Smart Array …), steht im Protokoll ein Hinweis:
Hinter dem Controller erreichen Löschbefehle die echten Platten nicht – Platten auf JBOD/HBA umstellen.

**Bericht einreichen – ohne GitHub-Kenntnisse:** Nach der Prüfung zeigt fpt den Bericht an
(Seriennummer gekürzt, keine Dateiinhalte) und öffnet das fertig ausgefüllte Formular auf GitHub –
nur noch anmelden (kostenloses Konto) und *Submit new issue* drücken. In der Oberfläche: Knopf
*Auf GitHub einreichen* unter dem Ergebnis, oder später *Diagnose → Hardware-Bericht einreichen*.
Im Live-System ohne Browser zeigt fpt einen QR-Code fürs Handy (oder über die Fernbedienung, Menüpunkt 20).

```bash
fpt hwtest submit                        # neuesten Bericht aus hwtest-protokolle/ einreichen
fpt hwtest submit fpt-hwtest-….json      # bestimmten Bericht
```

Aus allen Berichten entsteht automatisch die Liste [Geprüfte Hardware](HARDWARE.md).

Trockenlauf ohne echtes Laufwerk (simuliert): `FPT_SIM=1 fpt hwtest sim:ata --destructive --all-methods`
(auch `sim:nvme`, Zusätze `:lie` für eine lügende Firmware, `:hpa`, `:frozen`).

---

## 12. Automatisierung

* `--yes` beantwortet Rückfragen (auch Bestätigungswörter) – nur in geprüften Skripten verwenden.
* `--json` liefert maschinenlesbare Ausgaben (`list`, `info`, `smart`, `surface`, `part show` …).
* `--no-color` für Protokolldateien.
* `--expect PFAD=SERIENNUMMER:GRÖSSE` bindet einen schreibenden Befehl an genau dieses Laufwerk: Steckt
  unter dem Pfad beim Start ein anderes (anderer Wechselrahmen, neu vergebener Gerätename), bricht fpt vor
  dem ersten Schreibzugriff ab. Ohne `--expect` vergleicht fpt mit dem Laufwerk, das es vor der Bestätigung
  angezeigt hat; die Oberfläche gibt das im Bestätigungsdialog gezeigte Laufwerk automatisch mit.
* Geheimnisse über Umgebungsvariablen, nie in der Befehlszeile:
  `FPT_KEY`, `FPT_KEYFILE`, `FPT_TOKEN`, `FPT_OPAL_PASSWORD`.
* Rückgabewert: 0 = Erfolg, sonst Fehler.
* Zertifikatsschlüssel: Standard im Benutzer-Konfigurationsordner; `FPT_KEY_DIR` wählt einen anderen
  Ordner (z. B. zentral für mehrere Arbeitsplätze).

Beispiel Löschstraße:

```bash
for d in /dev/sdb /dev/sdc /dev/sdd; do
  fpt --yes --no-color wipe "$d" --method nist-random --remove-hpa --operator "$USER" --cert-dir /srv/zertifikate
done
```

Mit fester Zuordnung (Seriennummer und Größe aus `fpt list --json`):

```bash
fpt --yes --expect /dev/sdb=WD-WCC4E1234567:1000204886016 wipe /dev/sdb --method auto --cert-dir /srv/zertifikate
```

---

## 13. Fehlerbehebung

| Meldung / Problem | Lösung |
|---|---|
| „ohne Administrator-/Root-Rechte“ | als Administrator bzw. mit `sudo` starten |
| „Systemlaufwerk – gesperrt“ | gewollt; vom Live-System aus arbeiten oder `--force-system` (Vorsicht!) |
| Laufwerk „frozen“ bei Sanitize | `--unfreeze` (Linux) oder Standby/Aufwachen, siehe Abschnitt 3 |
| macOS: Befehl nicht möglich | macOS sperrt Laufwerksbefehle – Live-System verwenden |
| Lesen hängt minutenlang | `fpt rescue --direct`, `--slow-ms` |
| `undelete` findet nichts | Partition prüfen (`--part`), `part scan --deep`, sonst `carve` |
| „falsches Kennwort“ bei FileVault | auch den Wiederherstellungsschlüssel probieren; Hinweis wird angezeigt |
| Opal: „Authentifizierung gesperrt“ | zu viele Fehlversuche – Laufwerk aus- und wieder einschalten |
| Stick startet nicht im BIOS-Modus | Bootbausteine fehlten und konnten nicht geladen werden (kein Internet): `fpt usb fetch` mit Internet, dann Stick neu erstellen; oder `--assets`; sonst UEFI-Start nutzen |
| Unerwarteter Fehler | fpt schreibt einen Absturzbericht; bitte mit der Ausgabe melden |
