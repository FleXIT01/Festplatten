# Funktionsreferenz – alle Funktionen auf einen Blick

Diese Seite listet **jede** Funktion des Festplatten-Toolkits: die Menüpunkte (auch im Live-System), die
Starteinträge des Live-Sticks, die Fernbedienung per Handy, alle Assistenten der grafischen Oberfläche und
alle Befehle der Kommandozeile. Schritt-für-Schritt-Abläufe stehen im [Praxis-Leitfaden](PRAXIS.md),
Einzelheiten und Optionen im [Handbuch](HANDBUCH.md) bzw. mit `fpt BEFEHL --help`.

> Diese Seite wird aus dem Programm erzeugt – ein Test schlägt fehl, sobald eine Funktion hier fehlt.
> Neu erzeugen: `go test ./internal/app -run TestFunktionsreferenz -update-docs`

## Inhalt

1. [Live-System](#1-live-system)
2. [Fernbedienung per Handy oder Laptop](#2-fernbedienung-per-handy-oder-laptop)
3. [Grafische Oberfläche](#3-grafische-oberfläche)
4. [Kommandozeile](#4-kommandozeile)

---

## 1. Live-System

Startet vom USB-Stick ohne das Betriebssystem des Rechners; dessen Laufwerke werden **nicht eingehängt**.
Alles läuft im Arbeitsspeicher – Zertifikate vor dem Ausschalten mit Punkt **24** sichern. Den Live-Stick
selbst beschreibt fpt nicht. Wie man vom Stick startet: [Praxis-Leitfaden, Abschnitt 4](PRAXIS.md#4-einen-rechner-vom-stick-starten).

### 1.1 Starteinträge

| Eintrag im Startmenü (UEFI) | Wirkung | Eingabe am BIOS-Startprompt |
|---|---|---|
| Festplatten-Toolkit (fpt) Live | Standard: Menü auf Deutsch, deutsche Tastatur. Startet nach 3 Sekunden von selbst. | `fpt` |
| Festplatten-Toolkit (fpt) Live - English, US keyboard | Menü und Ausgaben auf Englisch, US-Tastatur. | `us` |
| Festplatten-Toolkit (fpt) Live - Fernbedienung per Handy/Laptop (QR-Code) | Startet gleich die Fernbedienung: QR-Code mit dem Handy scannen, die Oberfläche öffnet sich dort. | `remote` |
| Festplatten-Toolkit (fpt) Live - Français, clavier français | Unter „Weitere Sprachen“: Menü und Ausgaben auf Französisch, französische Tastatur. | `fr` |
| Festplatten-Toolkit (fpt) Live - Italiano, tastiera italiana | Unter „Weitere Sprachen“: Menü und Ausgaben auf Italienisch, italienische Tastatur. | `it` |
| Festplatten-Toolkit (fpt) Live - Español, teclado español | Unter „Weitere Sprachen“: Menü und Ausgaben auf Spanisch, spanische Tastatur. | `es` |
| Festplatten-Toolkit (fpt) Live - Nederlands, US-toetsenbord | Unter „Weitere Sprachen“: Menü und Ausgaben auf Niederländisch, US-Tastatur. | `nl` |
| Festplatten-Toolkit (fpt) Live - Polski, klawiatura polska | Unter „Weitere Sprachen“: Menü und Ausgaben auf Polnisch, polnische Tastatur. | `pl` |

Zusätzliche Kernelparameter für Fachleute: `kbd=at|ch|fr|it|es|nl|pl|uk|us` (Tastatur), `fpt.lang=en|fr|it|es|nl|pl`, `fpt.remote=1`,
`fpt.auto=wipe` (Flottenlöschung, siehe Handbuch).

### 1.2 Menü

Das Menü erscheint auch am eigenen Rechner mit `fpt` ohne Befehl. Zahl eintippen, Enter. Im Live-System
stehen darunter zusätzlich **n) Neustart** und **a) Ausschalten** (`fpt neustart`, `fpt ausschalten`).

| Nr. | Menüpunkt | Was passiert | Befehl |
|---|---|---|---|
| 1 | Laufwerke anzeigen | Alle Laufwerke mit Größe, Art, Modell, Seriennummer und SMART-Zustand. | `fpt list --smart` |
| 2 | Laufwerk-Details (Partitionen, HPA/DCO, Löschfähigkeiten) | Partitionen, Laufwerksdaten (Identify), versteckte Bereiche (HPA/DCO) und welche Löschverfahren das Laufwerk beherrscht. | `fpt info GERÄT` |
| 3 | Sicher löschen – Überschreiben nach Standard + Zertifikat | Fragt Laufwerk(e), Verfahren (`auto` passt es der Laufwerksart an), Verifikation und Bearbeiter; mehrere Laufwerke auf Wunsch parallel. Entfernt versteckte Bereiche (HPA) und schreibt ein signiertes Zertifikat. | `fpt wipe GERÄT … --method auto --remove-hpa` |
| 4 | Hardware-Löschung – SSD/NVMe Sanitize, Secure Erase, Crypto Erase | Zeigt die Löschbefehle der Laufwerks-Firmware (ATA Secure Erase, Sanitize, Crypto Erase, NVMe Format) und führt das gewählte Verfahren aus. | `fpt sanitize GERÄT --info`, dann `--method …` |
| 5 | Dateien/Ordner sicher löschen · freien Speicher überschreiben | 1) Dateien/Ordner samt Namen sicher löschen, 2) freien Speicher eines Laufwerks überschreiben (Reste früher gelöschter Dateien). | `fpt shred …`, `fpt wipe-free …` |
| 6 | Gelöschte Dateien wiederherstellen (mit Namen & Ordnern) | Sucht gelöschte Dateien mit Namen und Ordnern. Mit Filter (z. B. `*.jpg`) und Zielordner werden sie gerettet, ohne Zielordner nur angezeigt. | `fpt undelete QUELLE [--filter …] [--out ZIEL]` |
| 7 | Dateien per Signatur suchen (Carving, ohne Dateisystem) | Findet Dateien an ihrer Signatur, auch ohne Dateisystem; Typen wählbar (bilder, office, video …). | `fpt carve QUELLE ZIEL [--types …]` |
| 8 | Defektes Laufwerk retten (Image mit Fehlerumgehung) | Erstellt ein Abbild eines defekten Laufwerks mit Fehlerumgehung (Mapdatei, fortsetzbar). Ziel auf einem anderen Laufwerk. | `fpt rescue QUELLE ZIEL --retries 3` |
| 9 | Klonen · Image erstellen · Image zurückspielen | 1) Laufwerk klonen, 2) Image erstellen, 3) Image zurückspielen, 4) Image prüfen. | `fpt clone`, `fpt image create\|restore\|verify` |
| 10 | Partitionen: anzeigen, anlegen, löschen, formatieren, suchen, reparieren | Zeigt die Partitionstabelle, dann: neue Tabelle, Partition anlegen, löschen, formatieren, vergrößern, verlorene suchen (auf Wunsch als neue Tabelle schreiben), GPT reparieren, Bootsektor reparieren, Tabelle sichern. | `fpt part …` |
| 11 | SMART / Gesundheit / Selbsttest | SMART-Werte mit Bewertung GUT/VORSICHT/SCHLECHT und Fehlerprotokoll; auf Wunsch Selbsttest (short/long). | `fpt smart GERÄT --log [--test short]` |
| 12 | Oberflächentest · Benchmark · Fälschungstest (USB/SD) | 1) Oberflächentest (Modus read verändert nichts), 2) Geschwindigkeit messen, 3) Fälschungstest für USB-Sticks und SD-Karten, 4) Laufwerks-Check: Gesundheit, Lesestichprobe und Tempo mit einem klaren Urteil (liest nur). | `fpt surface`, `fpt bench`, `fpt fakecheck`, `fpt check` |
| 13 | USB-Stick: Linux (PC/ARM) · ISO schreiben · Windows-Installationsstick · Multiboot · Werkzeugstick · zurücksetzen · fpt-Live-Stick aktualisieren | 1) ISO/IMG auf Stick schreiben (geprüft), 2) Windows-Installationsstick, 3) Multiboot-Stick, 4) fpt-Werkzeugstick, 5) Linux-Stick: System aus der Liste (PC oder ARM/Raspberry Pi) – fpt lädt die aktuelle Version, prüft die Prüfsumme, schreibt und verifiziert, 6) Stick wieder als normalen Datenstick (FAT32) nutzbar machen, 7) fpt-Live-Stick auf die neueste Version bringen (nur Änderungen, ohne Neuerstellen – im Live-System auch den eigenen Startstick). | `fpt usb write\|windows\|multiboot\|kit\|linux\|reset\|update` |
| 14 | Hersteller & Firmware | Hersteller, Firmware-Slots und passende Herstellerwerkzeuge des Laufwerks. | `fpt vendor GERÄT` |
| 15 | Zertifikat prüfen | Prüft Signatur und Inhalt eines Zertifikats (.json). | `fpt cert verify DATEI.json` |
| 16 | Browser-Oberfläche starten | Startet die grafische Oberfläche auf diesem Rechner. Im Live-System gibt es keinen Browser – dort Punkt 20 verwenden. | `fpt gui` |
| 17 | Verschlüsselung: BitLocker / LUKS / VeraCrypt / FileVault entschlüsseln · Opal-Laufwerke | 1) BitLocker/LUKS/VeraCrypt/FileVault prüfen, 2) entschlüsseltes Image erstellen, 3) Opal-Status, 4) Opal-SSD entsperren, 5) Opal-Werksreset per PSID (löscht alles). | `fpt unlock …`, `fpt opal …` |
| 18 | RAID rekonstruieren (auch ohne Metadaten, mit fehlenden Platten) | Mitglieder (Geräte oder Images, fehlende als `missing`) angeben – fpt ermittelt Level, Reihenfolge und Blockgröße. | `fpt raid detect …` |
| 19 | Laufwerke im Netzwerk freigeben (Rettung von einem anderen Rechner) | Gibt alle oder ein Laufwerk nur lesend und TLS-verschlüsselt im Netzwerk frei; von einem anderen Rechner mit der Quelle `fpt://…` retten. | `fpt serve [--all]` |
| 20 | Oberfläche am Handy oder Laptop bedienen (Fernbedienung, QR-Code) | Zeigt einen QR-Code. Mit dem Handy (oder Laptop) scannen – die volle Oberfläche öffnet sich dort im Browser. Gleiches Netz nötig. | `fpt gui --remote` |
| 21 | Löschstation (neu angeschlossene Laufwerke automatisch löschen) | Jedes ab jetzt angeschlossene Laufwerk wird automatisch gelöscht, mit Zertifikat und Etikett. Fragt vorher nach. | `fpt station --confirm-station` |
| 22 | Infizierte/fremde Platte sicher reinigen (überschreiben + neu anlegen, nichts wird eingehängt) | Laufwerk wählen, Dateisystem (Enter = fat32), `REINIGEN` eintippen: ganzes Laufwerk überschreiben samt Bootsektoren, EFI-Partition und HPA, Gegenprobe, neue GPT und Dateisystem, Zertifikat. Nichts wird eingehängt oder ausgeführt. | `fpt clean GERÄT --fs fat32 --proof` |
| 23 | Boot- & Firmware-Sicherheit (Secure Boot, EFI-Partition prüfen, Boot-Tasten) | Zeigt Boot-Modus (UEFI/BIOS), Secure Boot (EIN/AUS), BIOS-Version und Rechner samt wahrscheinlicher Boot-Taste. Auf Wunsch die EFI-Partition eines Laufwerks auf unbekannte Bootloader prüfen (nur vor dem Reinigen sinnvoll) und die Boot-Tasten-Tabelle. Ändert nichts. | `fpt bootsec [GERÄT] [--keys]` |
| 24 | Zertifikate auf USB-Stick sichern (wichtig im Live-System – es vergisst beim Ausschalten alles) | Zweiten USB-Stick wählen: fpt hängt ihn kurz ein, kopiert alle Zertifikate in einen eigenen Ordner, prüft jede Datei und die Prüfkette und hängt ihn wieder aus. | `fpt cert save GERÄT` |
| 25 | Netzwerk & WLAN (Kabel, Adresse, fehlende Treiber · im Live-System mit WLAN verbinden) | Zeigt jede Netzwerkkarte (Kabel, WLAN, Handy per USB) mit Treiber, Kabel-Zustand und Adresse, dazu Karten, für die kein Treiber da ist. Im Live-System danach auf Wunsch WLAN suchen und verbinden (WPA2/WPA3 mit Passwort oder offen). | `fpt netz` · `fpt netz wlan` |
| 26 | Diagnose speichern – für Fehlermeldungen (Netzwerk, Treiber, Hardware, Laufwerke; ohne Kennwörter) | Sammelt für Fehlermeldungen eine ZIP-Datei: Netzwerkkarten mit Treiber und Zustand, Geräte ohne Treiber (mit Kennung), Kernel-Meldungen, Laufwerke, Boot-Modus und Einstellungen – ohne Kennwörter, Schlüssel oder Dateiinhalte. Im Live-System landet sie auf einem zweiten USB-Stick, sonst im Download-Ordner oder einem frei gewählten Ordner. | `fpt support [ZIEL]` |
| 27 | Welches Betriebssystem ist auf einem Laufwerk? (Windows, Linux, macOS, Android – nur lesen) | Zeigt je Partition, welches Betriebssystem installiert ist: Windows mit Version, Edition, Build, Rechnername und Installationsdatum (aus der Registry), Linux-Distribution mit Rechnername und Kernel, macOS-Version, Android-Version, dazu EFI-Startpartition mit ihren Starteinträgen und Windows-Wiederherstellung. Verschlüsselte Partitionen werden benannt (BitLocker → Windows, LUKS → Linux, FileVault → macOS), mit Kennwort auch gelesen. Ändert nichts. | `fpt os GERÄT` |
| 28 | Sichern & Wiederherstellen (Laufwerk sichern, Stände, Dateien holen, zurückspielen) | Untermenü: Laufwerk jetzt sichern (nur Änderungen werden gespeichert), Stände eines Sicherungsordners anzeigen, einzelne Dateien aus einem Stand holen, einen Stand auf ein Laufwerk zurückspielen oder die Sicherung gründlich prüfen. Zeitpläne und Aufräumen gibt es in der Oberfläche und mit `fpt backup schedule` / `fpt backup prune`. | `fpt backup run QUELLE ORDNER` · `fpt backup list ORDNER` · `fpt backup files ORDNER[@STAND] --out ZIEL` · `fpt backup restore ORDNER[@STAND] ZIEL` · `fpt backup check ORDNER --full` |
| 29 | System startet nicht mehr (Linux oder Windows untersuchen und reparieren, vom Live-Stick) | Nach Auswahl: untersuchen und reparieren, oder die letzte Reparatur zurücknehmen. Untersucht wird zuerst nur lesend; repariert wird erst nach einem Ja und der Rückfrage des Befehls. | `fpt sysrepair GERÄT [--apply\|--undo]` |
| 30 | Berichte ansehen und auf GitHub melden (auch später, vom fpt-Stick) | Zeigt die Berichte über erledigte Aufträge, auch die von einem angesteckten fpt-Stick. Nach Auswahl siehst du den Text und öffnest das fertig ausgefüllte Formular auf GitHub; im Live-System erscheint ein QR-Code fürs Handy. Von selbst wird nichts abgeschickt. | `fpt report`, dann `fpt report send NR` |
| 0 | Beenden | Beendet das Menü. Im Live-System öffnet sich eine Shell. | — |

Jeder Punkt zeigt nach dem Ende „[Eingabe] weiter …“ – mit Enter zurück ins Menü. Löschende Punkte verlangen
ein Bestätigungswort (`LÖSCHEN`, `REINIGEN` …). Strg+C bricht geordnet ab.

### 1.3 Shell im Live-System

| Eingabe | Wirkung |
|---|---|
| `exit` | zurück ins Menü |
| `poweroff` | ausschalten (auch Menü `a`) |
| `reboot` | neu starten (auch Menü `n`) |
| `fpt netz`, `fpt netz wlan` | Netzwerk-Diagnose, WLAN verbinden |
| `tastatur de\|at\|ch\|fr\|uk\|us` | Tastaturbelegung wechseln (deutsch: `/` = Umschalt+7) |
| `fpt BEFEHL …` | jeder Befehl aus [Abschnitt 4](#4-kommandozeile), z. B. `fpt list` |
| `fpt cert save /dev/sdX` | Zertifikate auf einen USB-Stick sichern (wie Punkt 24) |

---

## 2. Fernbedienung per Handy oder Laptop

* **Starten:** im Live-System Menüpunkt **20** oder der Starteintrag „Fernbedienung per Handy/Laptop“; auf jedem
  Rechner `sudo fpt gui --remote [--listen :8444]`.
* **Verbinden:** Der QR-Code enthält Adresse und Zugangsschlüssel. Mit der Handykamera scannen; Handy und Rechner
  müssen im selben Netz sein (Netzwerkkabel am Rechner, Handy im WLAN desselben Routers). Laptop ohne
  Netzwerkbuchse: Handy per USB anstecken und USB-Tethering einschalten (oder USB-Netzwerkadapter) – das
  Live-System holt sich dann selbst eine Adresse; danach Punkt 20 starten.
* **Sicherheit:** HTTPS mit eigenem Zertifikat (der Browser warnt einmal – „Trotzdem fortfahren“), zufälliger
  Zugangsschlüssel im Link, fremde Adressen werden abgewiesen. Wer den Link kennt, kann alle Laufwerke bedienen –
  nur in vertrauenswürdigen Netzen verwenden.
* **Umfang:** dieselbe Oberfläche wie in [Abschnitt 3](#3-grafische-oberfläche) – alle Assistenten, Aufträge mit
  Fortschritt, Zertifikate ansehen und herunterladen (PDF am Handy speichern oder teilen).

---

## 3. Grafische Oberfläche

Gleiche Oberfläche überall: als **Programmfenster** (Windows `Festplatten-Toolkit.exe`, Mac „Festplatten-Toolkit.app“,
Linux `fpt gui`), im **Browser** und per **Handy** (Abschnitt 2). Sprache unten links umschaltbar (DE/EN).
Jeder Assistent zeigt den entsprechenden Befehl der Kommandozeile an.

### 3.1 Ansichten

| Ansicht | Inhalt |
|---|---|
| Übersicht | Schnellaktionen (Löschen, Retten, Klonen, Sichern, Prüfen, Stick), alle Laufwerke mit Größe, Art, Zustand und Belegung (Filter SSD/HDD/extern; Klick öffnet die Laufwerksansicht), laufende Aufträge, Empfehlungen, SMART-Verlauf, letzte Aktionen und Zertifikate |
| Suche (Strg+K) | findet jeden Assistenten, jede Seite und jedes Laufwerk; komplett mit der Tastatur bedienbar |
| Laufwerksansicht | Partitionen, SMART-Details, passende Aufgaben für dieses Laufwerk |
| Aufgaben (Kategorien links) | die Assistenten aus 3.2 |
| Aufträge | laufende und fertige Aufträge mit Fortschritt, Restzeit und Ausgabe; mehrere gleichzeitig; Benachrichtigung am Ende |
| Zertifikate | alle Zertifikate des Ordners mit Ergebnis, Konfidenz, SMART vorher/nachher, HPA/DCO; Prüfkette prüfen; PDF öffnen |
| Info & Hilfe | Sitzung, Sicherheit, Tipps, Kommandozeile, Einrichten (Startmenü/Verknüpfung), Hell/Dunkel |

### 3.2 Assistenten

#### 3.2.1 Sicher löschen

| Assistent | Wozu | Befehl |
|---|---|---|
| Smartphone: Infos | Angeschlossene Handys erkennen (Android per USB-Debugging, iPhone per „Vertrauen“) und Gerätedaten anzeigen. | `fpt mobile info` |
| Smartphone sichern | Fotos, Videos und Dokumente vom Handy auf den Rechner holen (Dateiebene). | `fpt mobile backup` |
| Smartphone löschen (Werksreset) | Android/iPhone zurücksetzen – bei verschlüsselten Geräten (heute die Regel) eine Krypto-Löschung – mit Zertifikat. Vorher aus Google-/Apple-Konto abmelden! | `fpt mobile wipe` |
| Laufwerk sicher löschen | Überschreiben nach Standard, Verifikation und signiertes Zertifikat. | `fpt wipe` |
| Hardware-Löschung (SSD/NVMe) | Sanitize, Secure Erase, Crypto Erase per Laufwerks-Firmware. | `fpt sanitize` |
| Physische Vernichtung dokumentieren | Signiertes Zertifikat nach DIN 66399 für Schreddern, Degaussen, Bohren – mit Fotos und Zeugen. | `fpt destroy` |
| Zentrale für Flottenlöschung | Sammelt Löschzertifikate vieler Rechner (geprüft, Übersicht mit Filtern, CSV, Sammelbericht je Kunde) und startet Rechner per Netzwerk zum automatischen Löschen – auch mit Secure Boot. | `fpt fleet server` |
| Infizierte Platte sicher reinigen | Für Datenträger mit Schadsoftware oder unbekanntem Inhalt: fpt hängt NICHTS ein und führt NICHTS aus, überschreibt das ganze Laufwerk (samt Bootsektoren und versteckten Bereichen) und legt danach eine frische Partition mit leerem Dateisystem an. Am sichersten über einen Schreibschutz-Adapter oder vom Live-System aus anschließen. | `fpt clean` |
| Krypto-Löschung (LUKS, BitLocker) | Verschlüsselte Laufwerke in Sekunden löschen: Die Schlüsselbereiche werden vernichtet, der Rest ist danach nur noch Zufall – auch mit Kennwort oder Wiederherstellungsschlüssel. | `fpt crypto-erase` |
| Sammel-Löschbericht (PDF) | Viele Zertifikate aus einem Ordner zu einem PDF-Nachweis zusammenfassen – mit Firmenlogo (fpt config logo). | `fpt cert report` |
| Zertifikatsliste (CSV/JSON) | Alle Zertifikate eines Ordners als Tabelle für Excel, Inventar- oder Ticketsystem: Inventarnr., Seriennr., Ergebnis, Stufe – Signaturen geprüft. | `fpt cert export` |
| Prüfkette prüfen | Alle Löschzertifikate eines Ordners als lückenlose Kette prüfen: Signaturen, laufende Nummern und Vorgänger-Hashes. Fehlt oder ändert sich ein Zertifikat, wird die Stelle gemeldet. | `fpt cert chain` |
| Einzelnes Zertifikat prüfen | Ein einzelnes Löschzertifikat (JSON) prüfen – etwa eines, das du per Mail bekommen hast. fpt prüft die Signatur und zeigt die Eckdaten. Mit dem öffentlichen Schlüssel der Organisation wird auch belegt, dass es von dieser Stelle stammt. | `fpt cert verify` |
| Zeitstempel für Zertifikat (RFC 3161) | Ein Zeitstempeldienst bestätigt mit seiner Signatur, wann das Zertifikat existierte. Gesendet wird nur die Prüfsumme (SHA-256) – nie der Inhalt. Der Zeitstempel liegt als .tsr neben dem Zertifikat. | `fpt cert timestamp` |
| Zertifikate auf USB-Stick sichern | Kopiert alle Zertifikate auf einen USB-Stick, prüft jede Datei und die Prüfkette. Im Live-System unbedingt vor dem Ausschalten – es vergisst beim Ausschalten alles. Dort den Stick als Laufwerk wählen, sonst den Ordner des Sticks. | `fpt cert save` |
| Löschstation | Jedes neu angeschlossene Laufwerk (Wechselrahmen, Dock, USB) wird automatisch gelöscht – mit Zertifikat und Etikett. Vorhandene Laufwerke bleiben unberührt; läuft, bis der Auftrag abgebrochen wird. | `fpt station --confirm-station` |
| Etiketten drucken | Etiketten mit QR-Code für gelöschte Laufwerke – aus den Löschzertifikaten (A4-Bogen oder Etikettendrucker). | `fpt cert label` |
| Zugänge der Zentrale | Eigener Zugangsschlüssel je Mitarbeiter oder Standort – gilt sofort, einzeln widerrufbar. Ohne Namen: alle Zugänge anzeigen. Sammelbericht je Kunde: in der Übersicht der Zentrale. | `fpt fleet zugang` |
| Benutzer der Zentrale | Benutzerkonten mit Rollen: Verwaltung (alles), Techniker (ansehen, melden, Aufträge), Lesen (ansehen, exportieren). Mit Kunden sieht der Benutzer nur deren Zertifikate. Anmeldung im Browser mit Kennwort, auf Wunsch zusätzlich mit Code-App. Ohne Namen: alle Benutzer anzeigen. | `fpt fleet benutzer` |
| Aufträge der Zentrale | Auftrag anlegen (z. B. „Kunde A, 40 Laptops“) – fpt zeigt die Melde-Adresse des Auftrags; alle Löschungen darüber gehören zum Auftrag, mit Sammel-PDF je Auftrag. Ohne Kunde: alle Aufträge anzeigen. | `fpt fleet auftrag` |
| Löschfähigkeiten anzeigen | Welche Hardware-Löschverfahren das Laufwerk kann. | `fpt sanitize` |
| Schnell-Löschen | Nur Partitionstabellen und Dateisystem-Signaturen entfernen. | `fpt wipe` |
| Versteckte Bereiche (HPA/DCO) | Prüfen und optional entfernen. | `fpt hpa` |
| Dateien/Ordner sicher löschen | Inhalt, Namen und Reste überschreiben. | `fpt shred` |
| Freien Speicher überschreiben | Reste bereits gelöschter Dateien beseitigen. | `fpt wipe-free` |

#### 3.2.2 Datenrettung

| Assistent | Wozu | Befehl |
|---|---|---|
| Gelöschte Dateien suchen | NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, ZFS, HFS+, APFS – Ergebnisse auswählen und retten. | `fpt undelete` |
| Bilder/Videos reparieren | Abgeschnittene oder beschädigte Aufnahmen und Archive wieder öffenbar machen (JPEG, PNG, MP4, ZIP/Office) – heile Teile bleiben unverändert. | `fpt repair` |
| Frühere Versionen (Schattenkopien) | Windows-Schattenkopien eines NTFS-Laufwerks auflisten. Danach als Quelle „vss:LAUFWERK#Nr“ in „Gelöschte Dateien suchen“ verwenden (Feld „Datei…“ bzw. eintippen). | `fpt vss list` |
| Fotos nach Datum sortieren | Gerettete Fotos und Videos nach Aufnahmedatum in Jahr/Monat-Ordner einsortieren, Duplikate überspringen. | `fpt photos sort` |
| Doppelte Dateien finden | Inhaltsgleiche Dateien in einem Ordner finden und auf Wunsch löschen (je Gruppe eine behalten). | `fpt photos dups` |
| Datenkarte | Zeigt, wo auf dem Datenträger Text, Fotos/Videos/Archive, Verschlüsseltes und Leeres liegt – ohne Dateisystem, auch nach Formatieren oder Löschen. Hilft zu entscheiden, ob sich Carving lohnt, und findet verschlüsselte Bereiche. Liest nur. | `fpt datamap` |
| Datei-Slack auswerten | Hinter dem Ende jeder Datei bleibt der Rest ihres letzten Clusters ungenutzt – dort stehen oft noch Reste gelöschter, längst überschriebener Dateien (Text, Fotoanfänge). Findet, was undelete und Carving nicht mehr finden. Liest nur. | `fpt slack` |
| Stichwortsuche im Laufwerk | Nach Text oder einer Bytefolge in den Rohdaten suchen (auch in freiem Speicher) – forensische Suche. | `fpt search` |
| Datenbank retten (SQLite) | Datensätze aus einer beschädigten SQLite-Datenbank auslesen, die ein normales Programm ablehnt (z. B. Chrome/Firefox-Verlauf, Handy-Apps). | `fpt dbrecover` |
| Rettungsberater | Wie gehe ich vor? fpt wertet SMART, Laufwerksart, eine vorhandene Rettungskarte und Geräusche aus und empfiehlt die nächsten Schritte – samt passendem Befehl. Liest nur. | `fpt advise` |
| Kundenbericht (PDF) | Nach einer Rettung: verständlicher Bericht für den Kunden – gelesener Anteil mit Übersicht, Datenträger, gerettete Dateien nach Art, vermutlich beschädigte Dateien. Mit Firmenlogo (fpt config logo). | `fpt rescue-report --out` |
| Vorschaubilder retten (Windows/Linux) | Windows und Linux merken sich von jedem angesehenen Foto, Video oder Dokument ein Vorschaubild. Es bleibt oft erhalten, wenn das Original längst gelöscht und überschrieben ist. Durchsucht das ganze Laufwerk – auch gelöschte Reste. Bei Linux steht sogar der Name des Originals dabei. | `fpt thumbs` |
| Dateien per Signatur suchen | Fotos, Videos, Dokumente ohne Dateisystem finden (Carving). | `fpt carve` |
| Defektes Laufwerk sichern | Schonendes Image mit Fehlerumgehung, fortsetzbar (Mapdatei). | `fpt rescue` |
| Verlorene Partitionen suchen | Auch über Sicherungs-Bootsektoren; optional neue Tabelle schreiben. | `fpt part scan` |
| GPT reparieren | Aus der Sicherungskopie; Sicherung ans Laufwerksende (nach Klonen). | `fpt part fix` |
| Bootsektor reparieren | NTFS/FAT32/exFAT aus der Sicherung. | `fpt part bootfix` |

#### 3.2.3 Verschlüsselung

| Assistent | Wozu | Befehl |
|---|---|---|
| Vergessenes Kennwort suchen | Eigenes LUKS-/BitLocker-Laufwerk mit Wortliste und Regeln durchprobieren. Nur für eigene Laufwerke! Starke Zufallskennwörter bleiben unknackbar. | `fpt crack` |
| Schlüssel im Speicherabbild suchen | AES-Schlüssel (z. B. BitLocker/LUKS eines laufenden Systems) in einem RAM-Abbild oder hiberfil.sys finden. Nur eigene Systeme. | `fpt findkey` |
| Dauerhaft entschlüsseln | Die Verschlüsselung entfernen oder das Laufwerk entschlüsselt an einen anderen Ort kopieren. | `fpt unlock` |
| Unterbrochene Entschlüsselung fortsetzen | Nach Abbruch, Stromausfall oder abgestecktem Laufwerk: am selben Rechner dort weitermachen, wo fpt aufgehört hat. Bis dahin NICHT formatieren! | `fpt unlock` |
| Laufwerk oder USB-Stick verschlüsseln | Mit Kennwort schützen. Die Dateien bleiben auf Wunsch erhalten. | `fpt encrypt` |
| Unterbrochene Verschlüsselung fortsetzen | Nach Abbruch, Stromausfall oder abgestecktem Laufwerk: am selben Rechner dort weitermachen, wo fpt aufgehört hat. | `fpt encrypt` |
| Dateien oder Ordner verschlüsseln (ZIP) | AES-256-ZIP zum Verschicken oder Ablegen. Öffnen mit 7-Zip, WinRAR, Keka oder fpt. | `fpt encrypt` |
| Verschlüsselte ZIP-Datei öffnen | Entpackt AES-verschlüsselte ZIP-Dateien, auch von 7-Zip oder WinRAR. Vorhandene Dateien werden nicht überschrieben. | `fpt decrypt` |
| Verschlüsselten Container anlegen | Eine Datei, die sich wie ein verschlüsseltes Laufwerk öffnen lässt – fertig formatiert. | `fpt encrypt` |
| Datei-Tresor anlegen | Einen Ordner verschlüsselt in eine Tresordatei packen. Optional ein zweiter, verborgener Ordner mit eigenem Kennwort. | `fpt vault create` |
| Datei-Tresor öffnen | Tresordatei entpacken. Das Kennwort entscheidet, welcher Inhalt (sichtbar oder verborgen) erscheint. | `fpt vault open` |
| Schlüssel aufteilen (Shamir) | Ein Kennwort in mehrere Teile aufteilen; eine Mindestzahl genügt zur Wiederherstellung. Teile getrennt aufbewahren. | `fpt keyshare split` |
| Verschlüsselung erkennen | BitLocker, LUKS, FileVault: Art und Schutzarten. VeraCrypt ist ohne Passwort nicht erkennbar – dafür direkt „Entschlüsseln“ verwenden. | `fpt unlock` |
| Verschlüsseltes Laufwerk öffnen | BitLocker, LUKS, VeraCrypt und FileVault. Die Art und die richtige Partition findet fpt selbst. | `fpt undelete` |
| Kennwort ändern | Kennwort eines verschlüsselten Laufwerks ändern, ein zweites einrichten oder eines entfernen. Die Dateien bleiben unberührt. | `fpt password` |
| Kopf sichern (Notfall-Datei) | Ist der Anfang eines verschlüsselten Laufwerks beschädigt, hilft auch das richtige Kennwort nicht mehr. Diese kleine Datei rettet dann alles. | `fpt password backup` |
| Kopf zurückspielen | Einen beschädigten Kopf durch die Notfall-Datei ersetzen. Danach gelten wieder die Kennwörter von damals. | `fpt password restore` |
| Geöffnetes Laufwerk schließen | Ein mit fpt geöffnetes verschlüsseltes Laufwerk wieder sperren, bevor es abgesteckt wird. | `fpt unlock` |
| Selbstverschlüsselnde SSD (Opal) | Status: gesperrt? Shadow-MBR? Profil. | `fpt opal` |
| Opal-SSD entsperren | Mit Kennwort bis zum nächsten Ausschalten entsperren. | `fpt opal` |
| Opal-Werksreset (PSID) | Gesperrtes Laufwerk ohne Kennwort: alle Daten werden kryptografisch gelöscht. | `fpt opal` |

#### 3.2.4 Fallakte

| Assistent | Wozu | Befehl |
|---|---|---|
| Fallakte anlegen | Ordner mit fälschungssicherem Protokoll (Hash-Kette) – danach werden alle Aufträge darin vermerkt. | `fpt fall neu` |
| Fallakte öffnen | Vorhandene Fallakte prüfen und aktivieren. | `fpt fall zeigen` |
| Beweismittel erfassen | Nummer, Beschreibung, Seriennummer, Zustand. | `fpt fall beweis` |
| Übergabe protokollieren | Wer hat das Beweismittel wann an wen gegeben (Chain of Custody). | `fpt fall uebergabe` |
| Vermerk | Freier Eintrag ins Protokoll. | `fpt fall notiz` |
| Prüfen und Bericht | Hash-Kette prüfen und druckbaren Bericht (bericht.html) erzeugen. | `fpt fall bericht` |
| Zeitachse erstellen | Alle Zeitstempel (geändert, Zugriff, Metadaten, erstellt) als CSV und Bodyfile für mactime/Autopsy/Plaso. | `fpt undelete` |
| Fallakte abschließen | Letzter Eintrag und digitale Signatur – danach unveränderlich. | `fpt fall abschliessen` |

#### 3.2.5 RAID & NAS

| Assistent | Wozu | Befehl |
|---|---|---|
| LVM-Volumes anzeigen (Synology SHR, QNAP, Linux) | Logische Volumes aus allen PVs der Gruppe zusammensetzen. Danach als Quelle „lvm:PV1+PV2#VOLUME“ in jedem Assistenten verwenden (Feld „Datei…“ bzw. eintippen). | `fpt lvm show` |
| Windows-Speicherplätze anzeigen (Storage Spaces) | Pool und virtuelle Datenträger aus allen Platten des Speicherpools zusammensetzen (einfach, Spiegel, Parität). Danach als Quelle „spaces:PLATTE1+PLATTE2#NAME“ in jedem Assistenten verwenden. Nur lesend. | `fpt spaces show` |
| RAID/NAS automatisch zusammensetzen | Mitglieder anhand ihrer Metadaten (md/Synology/QNAP) gruppieren, Reihenfolge und fehlende Platten bestimmen. | `fpt raid auto` |
| RAID-Parameter ermitteln | Ebene, Chunk, Layout, Reihenfolge – auch ohne Metadaten und mit fehlender Platte. | `fpt raid detect` |
| RAID als Image zusammensetzen | Zusammengesetzten Verbund als Image speichern (danach normal retten). | `fpt image create` |

#### 3.2.6 Klonen & Images

| Assistent | Wozu | Befehl |
|---|---|---|
| Laufwerk klonen | 1:1-Kopie mit SHA-256-Verifikation. Bricht es ab, geht es beim nächsten Start an derselben Stelle weiter. | `fpt clone` |
| Image erstellen / konvertieren | Komprimiert (.img.gz), roh (.img), verschlüsselt (.luks) oder als VHD für Windows/Hyper-V. | `fpt image create` |
| Forensische Sicherung (E01) | EnCase-kompatibles Abbild mit Fallangaben, MD5 und SHA-1 – lesbar in EnCase, X-Ways, FTK, Autopsy. | `fpt image create` |
| Image zurückspielen | Image auf ein Laufwerk schreiben, mit Verifikation. | `fpt image restore` |
| Schreibschutz | Laufwerk per Software schreibschützen, bevor es untersucht oder gesichert wird (Linux, Windows) – ersetzt keinen Hardware-Writeblocker. fpt prüft, dass der Schutz wirkt, und schreibt beim Aufheben ein signiertes Protokoll, ob das Laufwerk unverändert blieb. | `fpt writeblock` |
| Image prüfen | Prüfsumme gegen die Metadaten bzw. die im E01 gespeicherten Hashwerte kontrollieren. | `fpt image verify` |

#### 3.2.7 Sichern

| Assistent | Wozu | Befehl |
|---|---|---|
| Jetzt sichern | Sichert ein Laufwerk in einen Sicherungsordner (z. B. auf einer externen Platte). Jeder Stand ist vollständig, gespeichert werden aber nur Änderungen – die zweite Sicherung braucht meist nur wenige Prozent Platz. Unter Windows im laufenden Betrieb über eine Schattenkopie. | `fpt backup run` |
| Sicherung planen | Sichert automatisch nach Zeitplan – als Systemdienst, auch ohne Anmeldung (Windows: Aufgabenplanung, Linux: systemd, macOS: launchd). Alte Stände werden nach der Aufbewahrungsregel entfernt. | `fpt backup schedule` |
| Geplante Sicherungen | Zeigt alle Zeitpläne mit dem letzten Stand – oder entfernt einen Plan (der Sicherungsordner bleibt erhalten). | `fpt backup schedule` |
| Stände anzeigen | Alle Stände eines Sicherungsordners mit Datum, Quelle, Notiz und Platzbedarf. | `fpt backup list` |
| Dateien aus Sicherung holen | Holt einzelne Dateien und Ordner aus einem Stand – auch solche, die es auf dem Laufwerk längst nicht mehr gibt. Die Sicherung bleibt unverändert. | `fpt backup files` |
| Laufwerk zurückspielen | Spielt einen Stand vollständig auf ein Laufwerk zurück (z. B. nach einem Plattentausch). Freier Platz wird nicht geschrieben; ein etwas kleineres Ziel geht, wenn alles Belegte darauf passt. | `fpt backup restore` |
| Sicherung prüfen | Prüft, ob alle Stände vollständig wiederherstellbar sind. Gründlich: jeder Block wird gelesen und gegen seine Prüfsumme geprüft. | `fpt backup check` |
| Alte Stände aufräumen | Entfernt alte Stände nach einer Regel (z. B. 7 tägliche, 4 wöchentliche, 12 monatliche) und gibt den Platz frei. Der neueste Stand bleibt immer. | `fpt backup prune` |
| Stand als Image exportieren | Macht aus einem Stand eine Image-Datei – z. B. VHDX, um den alten Rechner in Hyper-V oder VirtualBox zu starten. | `fpt backup export` |

#### 3.2.8 Partitionen

| Assistent | Wozu | Befehl |
|---|---|---|
| Partitionen bearbeiten | Partitionen verschieben, verkleinern und vergrößern – samt Dateisystem (NTFS, ext2/3/4, btrfs, XFS nur größer, Swap). Balken ziehen oder Werte eingeben; fpt zeigt vorher jeden Schritt. Mit Journal: ein Stromausfall lässt sich fortsetzen. Vorher sichern! | `fpt part umbau` |
| C: vergrößern | Die Hauptpartition (z. B. Windows C:) bis ans Ende ausdehnen. Partitionen dahinter – etwa die Windows-Wiederherstellung – wandern dafür ans Ende des Laufwerks. Typisch nach dem Klonen auf eine größere Platte. | `fpt part ausdehnen` |
| Platz für Linux schaffen | Eine Partition (z. B. Windows) verkleinern, sodass am Ende des Laufwerks freier Platz für ein weiteres System entsteht. Partitionen dahinter rücken nach. | `fpt part platz` |
| Partition verkleinern | Dateisystem und Partition verkleinern (NTFS, ext2/3/4, btrfs, Swap) – etwa als Vorstufe zum Klonen auf eine kleinere SSD. Vorher sichern! | `fpt part shrink` |
| Unterbrochenen Umbau fortsetzen | Nach Abbruch oder Stromausfall: am selben Rechner dort weitermachen, wo fpt aufgehört hat. Die Partitionen bis dahin nicht benutzen. | `fpt part umbau` |
| Windows-Startreparatur | Prüft, ob Windows von diesem Laufwerk starten kann (UEFI und BIOS). Mit „Tatsächlich anwenden“ legt fpt fehlende oder beschädigte Startdateien und das Startmenü (BCD) neu an, auch wenn die EFI-Partition zerstört ist. Die Dateien kommen aus dem Windows-Ordner auf dem Laufwerk, Internet braucht es keines. Reparieren geht nur unter Linux mit Administratorrechten, am einfachsten vom fpt-Live-Stick. Zurücknehmen lässt es sich unter „System startet nicht“. | `fpt bootrepair` |
| Neue Partitionstabelle | GPT oder MBR – vorhandene Partitionen gehen verloren. | `fpt part create-table` |
| Partition anlegen | Im freien Bereich, optional gleich formatieren. | `fpt part add` |
| MBR ↔ GPT umwandeln | Tabellenart wechseln, ohne Daten zu verlieren (z. B. GPT für Windows 11/UEFI). Vorher wird die alte Tabelle gesichert. | `fpt part convert` |
| Partition löschen | Entfernt eine Partition aus der Tabelle. Die Daten darin sind danach nicht mehr erreichbar (mit „Verlorene Partitionen suchen“ oft wiederherstellbar). | `fpt part delete` |
| Partition formatieren | Legt auf einer Partition ein neues, leeres Dateisystem an (FAT32 ohne Zusatzwerkzeuge; NTFS, exFAT, ext4 mit den Werkzeugen des Systems). | `fpt part format` |
| Partitionstabelle sichern | Speichert die Partitionstabelle als Datei – vor jeder Änderung empfehlenswert. | `fpt part backup` |
| Partitionstabelle wiederherstellen | Schreibt eine zuvor gesicherte Partitionstabelle zurück auf das Laufwerk. | `fpt part restore` |

#### 3.2.9 USB & Start

| Assistent | Wozu | Befehl |
|---|---|---|
| System startet nicht | Windows oder Linux startet nicht mehr: Laufwerk wählen und untersuchen. Dabei wird nur gelesen. Repariert wird erst, wenn du zustimmst. | — |
| fpt-Live-Stick erstellen | Bootfähiger USB-Stick, der den Rechner direkt in fpt startet – auch ohne Betriebssystem. Damit lassen sich das eingebaute Systemlaufwerk sicher löschen, Daten retten oder verschlüsselte Platten öffnen. Einfach den Stick wählen – liegt keine passende ISO bereit, lädt fpt sie selbst und prüft die Prüfsumme. | `fpt usb live` |
| fpt-Live-Stick aktualisieren | Bringt einen vorhandenen fpt-Live-Stick auf die neueste Version, ohne ihn neu zu erstellen: fpt lädt die aktuelle fpt-live.iso / fpt-live-arm64.iso (Prüfsumme wird geprüft), schreibt nur die geänderten Bereiche und liest zur Kontrolle alles zurück. Andere Sticks werden nicht angetastet. Geht auch im Live-System selbst – die neue Version gilt dann ab dem nächsten Start. | `fpt usb update` |
| Linux-Stick erstellen | Installations- oder Live-Stick für Ubuntu, Debian, Linux Mint, Fedora, openSUSE, Arch, Alpine, Kali – für PCs und für ARM (Raspberry Pi, ARM-Laptops). fpt sucht die aktuelle Version auf der offiziellen Seite, lädt sie, prüft die Prüfsumme, entpackt beim Schreiben, entfernt alte Partitionsreste und liest zur Kontrolle alles zurück. | `fpt usb linux` |
| Stick wieder normal nutzbar machen | Nach einem Linux- oder Installationsstick zeigt Windows oft nur eine winzige Partition oder will den Stick nicht formatieren. Das löscht alle alten Reste (auch am Stick-Ende) und legt eine FAT32-Partition über den ganzen Stick an – lesbar unter Windows, macOS, Linux, am Fernseher und im Auto. | `fpt usb reset` |
| macOS-Installationsstick | Geht nur auf einem Mac: Das nötige Programm von Apple läuft nirgends sonst. Lade zuerst macOS bei Apple (App Store oder Softwareupdate), dann schreibt fpt es auf den Stick (mindestens 16 GB). | `fpt usb macos` |
| Windows-Installationsstick | Aus einem Windows-ISO: UEFI (Secure Boot) und BIOS, große install.wim wird geteilt. Auf Wunsch mit Voreinstellungen, z. B. ohne Microsoft-Konto oder für PCs ohne TPM. | `fpt usb windows` |
| Windows-Reparatur-Stick | Repariert ein Windows, das nicht mehr startet, mit Microsofts eigenen Werkzeugen. Die Windows-ISO muss dieselbe Ausgabe und Jahresversion haben wie das kaputte Windows. Für einen Rechner mit ARM-Prozessor braucht es eine Windows-ISO für ARM. Der Stick wird gelöscht. Das kaputte Windows wird erst nach einer Rückfrage geändert, und was Windows dabei repariert, lässt sich nicht zurücknehmen. | `fpt usb windows` |
| ISO/Image auf Stick schreiben | Beliebiges ISO/Abbild 1:1 – auch gepackt (.img.xz, .gz, .zst, .bz2), mit Verifikation. | `fpt usb write` |
| Multiboot-Stick | Mehrere Betriebssysteme auf einem Stick. Beim Start wählst du aus, welches du willst. | `fpt usb multiboot` |
| fpt-Werkzeugstick | Stick formatieren und fpt für alle Systeme draufkopieren. | `fpt usb kit` |

#### 3.2.10 Diagnose

| Assistent | Wozu | Befehl |
|---|---|---|
| Dauerüberwachung | Temperatur, defekte Sektoren und Zustand fortlaufend überwachen, mit Verlauf und Warnung. Läuft bis „Abbrechen“. | `fpt monitor` |
| Gesundheit / SMART | Zustand, Werte, Selbsttest starten. | `fpt smart` |
| Laufwerks-Check | Gesundheit, Lesestichprobe und Tempo in rund einer Minute, dann ein klares Urteil. Liest nur – praktisch auch beim Gebrauchtkauf. | `fpt check` |
| Oberflächentest | Latenzen, defekte Bereiche, Auffrischen. | `fpt surface` |
| Geschwindigkeit messen | Sequentiell, 4K zufällig, IOPS, Zugriffszeit. | `fpt bench` |
| Boot- & Firmware-Sicherheit | Secure-Boot-Status und Firmware-Version dieses Rechners anzeigen; die EFI-Partition eines Datenträgers auf auffällige Bootloader (mögliche UEFI-Bootkits) prüfen; und die Tasten je Hersteller, um einen Laptop vom fpt-Stick zu booten. | `fpt bootsec --keys` |
| Hardware-Prüfung (Protokoll) | Alle Laufwerksfunktionen testen und Prüfprotokoll schreiben – hilft, fpt auf weiterer Hardware zu bestätigen. | `fpt hwtest` |
| Hardware-Bericht einreichen | Zeigt den Bericht einer Hardware-Prüfung (Seriennummer gekürzt, keine Dateiinhalte) und öffnet ihn fertig ausgefüllt auf GitHub – dort nur noch absenden. Dafür braucht man ein kostenloses GitHub-Konto. | `fpt hwtest submit` |
| Reparaturbericht einreichen | Zeigt den Bericht der letzten Systemreparatur (ohne Namen, eigene Dateien und Seriennummern) und öffnet ihn fertig ausgefüllt auf GitHub. Dafür braucht man ein kostenloses GitHub-Konto. | `fpt sysrepair --submit` |
| Fälschungstest USB/SD | Echte Kapazität prüfen (schnell, schreibt kurz auf das Laufwerk). | `fpt fakecheck` |
| Rechner-Inventar | Hersteller, Modell, Seriennummer, Prozessor, Arbeitsspeicher und Akku-Zustand dieses Rechners. | `fpt inventory` |
| Laufwerksdetails | Identify, HPA/DCO, Löschfähigkeiten, Partitionen. | `fpt info` |
| Welches Betriebssystem ist drauf? | Erkennt je Partition Windows, Linux, macOS und Android – mit Version, Edition, Rechnername und Startpartition. Nur lesend. | `fpt os` |

#### 3.2.11 Netzwerk

| Assistent | Wozu | Befehl |
|---|---|---|
| Laufwerke im Netz freigeben | Nur lesend, TLS-verschlüsselt – Rettung von einem anderen Rechner. Läuft bis „Abbrechen“. | `fpt serve` |
| Entferntes Laufwerk sichern | Freigabe eines anderen Rechners als Image retten. | `fpt rescue` |

#### 3.2.12 Hersteller & Firmware

| Assistent | Wozu | Befehl |
|---|---|---|
| Hersteller & Firmware | Firmware-Stand, Slots, passende Hersteller-Werkzeuge. | `fpt vendor` |
| Firmware-Update | Nur mit offiziellem Image des Herstellers! | `fpt firmware` |

Insgesamt 132 Assistenten.

---

## 4. Kommandozeile

`fpt BEFEHL --help` erklärt jeden Befehl mit allen Optionen. Deutsche Namen funktionieren auch (Spalte „auch“).
Globale Optionen: `--yes` (Rückfragen bestätigen), `--json`, `--no-color`, `--lang en`, `--expect PFAD=SERIENNUMMER:GRÖSSE` (schreibt nur, wenn unter dem Pfad noch genau dieses Laufwerk steckt), `--basis DATEI` (Basis einer Snapshot-Kette in einem anderen Ordner, mehrfach möglich).

### Laufwerke

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt list` | ls, laufwerke | Alle Laufwerke anzeigen |
| `fpt info` |  | Details: Partitionen, Identify, HPA/DCO, Löschfähigkeiten |
| `fpt os` | system, betriebssystem | Zeigen, welches Betriebssystem auf einem Laufwerk installiert ist (Windows, Linux, macOS, Android) |

### Sicher löschen

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt clean` | reinigen, disinfect | Infizierte/fremde Platte sicher reinigen: ganz überschreiben, dann frische Partition + Dateisystem |
| `fpt crypto-erase` | krypto-loeschen, krypto-löschen | Verschlüsselte Laufwerke (LUKS, BitLocker, VeraCrypt) in Sekunden löschen: Schlüsselbereiche vernichten |
| `fpt destroy` | vernichtung, vernichten, destruction | Physische Vernichtung dokumentieren: signiertes Zertifikat nach DIN 66399 (Schreddern, Degaussen …) |
| `fpt fleet` | flotte, zentrale | Zentrale Flottenlöschung: Zertifikats-Zentrale mit Übersicht, Netzwerkstart, automatisches Löschen |
| `fpt mobile` | handy, phone | Smartphones (Android/iPhone): erkennen, sichern, löschen mit Zertifikat |
| `fpt opal` | sed | Selbstverschlüsselnde Laufwerke (TCG Opal/Pyrite/Enterprise): Status, Entsperren, PSID-Werksreset |
| `fpt station` | loeschstation | Löschstation: neu angeschlossene Laufwerke automatisch erkennen, löschen, Zertifikat und Etikett |
| `fpt wipe` | loeschen, löschen, erase | Laufwerke nach 25+ Standards überschreiben, verifizieren, Zertifikat |
| `fpt sanitize` | secure-erase | Firmware-Löschbefehle: ATA Secure Erase, NVMe/ATA/SCSI Sanitize, Crypto Erase |
| `fpt hpa` |  | Versteckte Bereiche (HPA/DCO) prüfen und entfernen |
| `fpt shred` | datei-loeschen | Dateien/Ordner sicher löschen (inkl. Namen und Slack) |
| `fpt wipe-free` | freespace | Freien Speicher überschreiben (Reste gelöschter Dateien) |
| `fpt cert` | zertifikat | Zertifikate prüfen (verify), ganze Prüfkette prüfen (chain), auf USB-Stick sichern (save), Etiketten mit QR-Code drucken (label), Liste als CSV/JSON (export), Zeitstempel nach RFC 3161 (timestamp), Signaturschlüssel anzeigen (key) |

### Datenrettung

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt advise` | berater, rescue-advice | Rettungsberater: aus SMART, Laufwerksart, Rettungskarte und Geräuschen die richtige Vorgehensweise ableiten |
| `fpt crack` | kennwort-suchen, recover-password | Vergessenes Kennwort EIGENER verschlüsselter Laufwerke suchen (LUKS, BitLocker, VeraCrypt) – Wörterbuch + Regeln |
| `fpt unlock` | entsperren | Verschlüsseltes Laufwerk öffnen: BitLocker, LUKS, VeraCrypt/TrueCrypt und FileVault – Dateien herausholen, im Dateimanager öffnen oder als Image sichern |
| `fpt datamap` | datenkarte, entropy | Datenkarte: wo auf dem Datenträger Text, Fotos/Videos, Verschlüsseltes, Leeres liegt |
| `fpt dbrecover` | db-retten | Beschädigte Datenbanken auslesen (SQLite) – rettet Datensätze, die ein Treiber ablehnt |
| `fpt encrypt` | verschluesseln, verschlüsseln | Laufwerk, Stick, Partition, Containerdatei oder Dateien und Ordner verschlüsseln (LUKS2, VeraCrypt, BitLocker, APFS, ZIP) |
| `fpt vault` | tresor | Verschlüsselter Datei-Tresor (Ordner hinein/heraus), optional mit verborgenem zweiten Tresor |
| `fpt fall` | case, akte, fallakte | Fallakte mit lückenlosem, fälschungssicherem Protokoll (Chain of Custody) |
| `fpt findkey` | schluessel-suchen | AES-Schlüssel in einem RAM-Abbild oder einer Ruhezustandsdatei (hiberfil.sys) suchen |
| `fpt decrypt` | entschluesseln | Verschlüsseltes Laufwerk dauerhaft entschlüsseln (→ offenes Image oder Laufwerk) oder verschlüsselte ZIP-Datei entpacken |
| `fpt keyshare` | schluesselteilen, shamir | Kennwort/Schlüssel in mehrere Teile aufteilen (Shamir) – k von n genügen zur Wiederherstellung |
| `fpt lvm` |  | Linux-LVM2 lesen (auch Synology SHR, QNAP): Volumegruppen und logische Volumes anzeigen |
| `fpt password` | kennwort, passwort | Kennwort eines verschlüsselten Laufwerks ändern, hinzufügen oder entfernen (LUKS, VeraCrypt) und den Kopf sichern |
| `fpt photos` | fotos | Gerettete Fotos nach Aufnahmedatum sortieren und Duplikate finden |
| `fpt raid` |  | RAID 0/1/4/5/6/10/JBOD rekonstruieren – auch ohne Metadaten und mit fehlenden Platten |
| `fpt rescue` | retten, ddrescue | Defekte Laufwerke sichern: mehrphasig, Fehler umgehen, fortsetzbar (ddrescue-kompatibel) |
| `fpt carve` | photorec | Dateien anhand Signaturen finden (auch ohne Dateisystem, exakte Längen) |
| `fpt undelete` | wiederherstellen | Gelöschte Dateien MIT Namen retten (NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, ZFS, HFS+, APFS) |
| `fpt repair` | reparieren | Beschädigte Bilder, Videos und Archive reparieren (JPEG, PNG, MP4/MOV, ZIP/Office) |
| `fpt rescue-report` | kundenbericht | Kundenbericht nach einer Rettung als PDF: Ergebnis, Datenträger, gerettete Dateien nach Art |
| `fpt search` | suchen, grep | Stichwort oder Bytefolge in einem Laufwerk/Image suchen (forensische Suche) |
| `fpt serve` | freigeben | Laufwerke verschlüsselt übers Netzwerk freigeben (nur lesend) – Rettung von einem anderen Rechner |
| `fpt slack` | dateislack | Datei-Slack auswerten: Reste alter Dateien hinter dem Ende vorhandener Dateien |
| `fpt spaces` |  | Windows-Speicherplätze (Storage Spaces) lesen: Pool und virtuelle Datenträger anzeigen |
| `fpt thumbs` | vorschaubilder, thumbcache | Vorschaubilder aus Windows und Linux retten – zeigt auch längst gelöschte und überschriebene Fotos |
| `fpt vss` | schattenkopien | Windows-Schattenkopien („Vorherige Versionen“) auflisten und als Quelle lesen |
| `fpt writeblock` | schreibschutz | Software-Schreibschutz für ein Laufwerk (forensisch: vor dem Sichern nichts verändern) |

### Sichern

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt backup` | sicherung, sichern | Laufwerke regelmäßig sichern: nur Änderungen, komprimiert, auf Wunsch verschlüsselt – mit Zeitplan und Wiederherstellen |

### Klonen & Images

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt clone` | klonen | Laufwerk 1:1 klonen mit SHA-256-Verifikation |
| `fpt image` | abbild | Images erstellen (parallel gzip), wiederherstellen, prüfen |

### Partitionen

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt bootrepair` | startreparatur, bootfix-win | Windows-Startreparatur: Startdateien und Startmenü (BCD) wiederherstellen (z. B. nach Klonen oder MBR→GPT) |
| `fpt part` | partition, partitionen | Partitionieren: anzeigen, anlegen, löschen, formatieren, vergrößern, reparieren, verlorene finden |
| `fpt sysrepair` | systemreparatur, kernelrepair | System startet nicht mehr: Linux (Kernel, Startdateien, Grundsystem) und Windows (Startdateien, Startmenü) reparieren (vom Live-Stick) |

### Diagnose

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt bootsec` | bootsicherheit, secureboot | Boot- und Firmware-Sicherheit: Secure Boot, EFI-Partition prüfen, Tasten zum Booten vom Stick |
| `fpt check` | laufwerkscheck, pruefen | Laufwerks-Check: Gesundheit, Lesestichprobe und Tempo, am Ende ein klares Urteil (liest nur, rund eine Minute) |
| `fpt surface` | scan-surface, oberflaechentest | Oberflächentest mit Latenz-Histogramm, Bad-Block-Liste, Remap/Refresh |
| `fpt bench` | benchmark | Geschwindigkeit messen (sequentiell, 4K zufällig, IOPS, Zugriffszeit) |
| `fpt fakecheck` | echtheit, h2testw, f3 | Gefälschte USB-Sticks/SD-Karten erkennen (schnelle Rohprobe oder volle Prüfung) |
| `fpt smart` | health | SMART/Health auslesen, Selbsttests (wie CrystalDiskInfo) |
| `fpt hwtest` | hardwaretest, pruefprotokoll | Hardware-Prüfprogramm: alle Laufwerksfunktionen testen und Prüfprotokoll schreiben |
| `fpt inventory` | inventar, rechner | Rechner-Inventar: Hersteller, Modell, Seriennummer, Prozessor, Arbeitsspeicher, Akku-Zustand |
| `fpt monitor` | ueberwachen, überwachen | Laufwerke dauerhaft überwachen: Temperatur, defekte Sektoren, Zustand – mit Verlauf und Warnung |

### USB & Hersteller

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt usb` |  | Bootfähige Sticks: Linux (PC + ARM/Raspberry Pi, geladen und geprüft), ISO/IMG, Windows, Multiboot, fpt-Werkzeugstick |
| `fpt vendor` | hersteller | Hersteller, Firmware-Slots, passende Hersteller-Tools |
| `fpt firmware` |  | Firmware-Update einspielen (NVMe/ATA, Hersteller-Image) |

### Werkzeuge

| Befehl | auch | Beschreibung |
|---|---|---|
| `fpt completion` | vervollstaendigung | Tab-Vervollständigung für bash, zsh, fish, PowerShell |
| `fpt man` |  | Handbuchseite (man) ausgeben |
| `fpt config` | einstellungen | Dauerhafte Einstellungen (Bearbeiter, Organisation, Firmenlogo, Zertifikatsordner, Zentrale) |
| `fpt install-desktop` | desktop, verknuepfung, einrichten | fpt mit Symbol ins Startmenü/App-Menü eintragen (Start per Klick, ohne Terminal) |
| `fpt hex` | hexdump | Hex-Ansicht und -Bearbeitung von Sektoren (Low-Level-Editor) |
| `fpt netz` | net, network | Netzwerk: Karten, Kabel, Adressen und fehlende Treiber anzeigen; im Live-System mit WLAN verbinden |
| `fpt neustart` | reboot | Live-System: Rechner neu starten |
| `fpt ausschalten` | poweroff | Live-System: Rechner ausschalten |
| `fpt report` | melden, berichte | Berichte über erledigte Aufträge ansehen und auf GitHub melden, auch später vom fpt-Stick |
| `fpt support` | diagnose | Diagnose speichern (Netzwerk, Hardware mit Treibern, Kernel-Meldungen, Laufwerke) für Fehlermeldungen |
| `fpt update` | version | Version anzeigen, online auf eine neuere Fassung prüfen und selbst aktualisieren |
| `fpt gui` | web, oberflaeche, app | Grafische Oberfläche im eigenen Programmfenster (lokal, mit Zugangsschlüssel) |
| `fpt menu` |  | Interaktives Menü (Standard ohne Befehl) |

