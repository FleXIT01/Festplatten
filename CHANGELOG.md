# Änderungen

Alle nennenswerten Änderungen am Festplatten-Toolkit. Versionen folgen [Semantic Versioning](https://semver.org/lang/de/).

## [2.18.0] – 2027-01-02

- **Bericht nach jedem Auftrag:** fpt schreibt jetzt selbst auf, was gemacht wurde, womit und mit welchem Ergebnis, ohne Namen, Seriennummern,
  Dateinamen und Kennwörter. Die neue Seite *Berichte* (Menüpunkt 30, `fpt report`) zeigt alle, auch zum späteren Melden auf GitHub. Von selbst
  schickt fpt nie etwas ab. Ganz abschalten: `FPT_KEIN_BERICHT=1`.
- **Arbeitsnachweis als PDF:** Auch nach dem Klonen, Retten, Prüfen oder Reparieren gibt es einen signierten Nachweis mit Seriennummer, für dich oder
  deine Kunden. Er heißt bewusst nicht Löschzertifikat. Abschalten: `fpt config set nachweis nein`.
- **Live-Stick merkt sich Ergebnisse:** Neu erstellte Live-Sticks haben einen Bereich `FPT-DATEN`, den auch Windows und macOS lesen. Dorthin sichert
  das Live-System Zertifikate, Nachweise und Berichte von selbst, und beim Aktualisieren des Sticks bleiben sie erhalten. Ein zweiter Stick geht
  weiterhin. Ältere Sticks musst du dafür einmal neu erstellen.
- **Später melden:** Steckst du den Live-Stick am PC an, zeigt fpt, wie viele Berichte darauf noch nicht gemeldet sind.
- **Mehrere Betriebssysteme auf einem Stick:** Beim Multiboot-Stick wählst du jetzt Systeme aus der Liste (Ubuntu, Debian, Fedora …). fpt lädt
  und prüft sie, bevor der Stick gelöscht wird, und gibt jedem eine eigene Partition. Dazu passen eigene ISO-Dateien, auch ein Windows. Beim Start
  erscheint eine Auswahl. Befehl: `fpt usb multiboot GERÄT --system ubuntu,debian --iso windows.iso`.
- **Sticks unter Windows:** Beim Erstellen eines Multiboot-Sticks brach fpt manchmal mit „Zugriff verweigert“ ab, wenn auf dem Stick schon ein
  Dateisystem war (#45). Windows hängte es mitten im Formatieren wieder ein. Jetzt räumt fpt den Stick zuerst leer und trägt die neue Partition erst
  ganz zum Schluss ein. Das gilt auch für Windows-, Werkzeug- und Datensticks. Außerdem scheiterte unter Windows das Kopieren der Dateien auf Multiboot- und
  Windows-Sticks, weil fpt nicht immer in ganzen Sektoren schrieb. Den falschen Hinweis auf gefälschte Kapazität gibt es dabei nicht mehr.
- **Seriennummer im Live-System:** Bei SATA-Laufwerken fehlte sie dort in der Laufwerksliste. Jetzt steht sie da und damit auch im
  Arbeitsnachweis.
- **Systemreparatur für ARM:** fpt repariert jetzt auch Raspberry Pi OS (ab Version 12), Ubuntu am Raspberry Pi und Ubuntu auf ARM-PCs. Am Raspberry Pi
  legt es auch eine zerstörte Startpartition samt Firmware, `config.txt` und `cmdline.txt` neu an.
- **Live-Stick für ARM:** `fpt-live-arm64.iso` startet auf ARM-PCs mit UEFI und auf Raspberry Pi 3, 4, 5 und Zero 2. Erstellen mit
  `fpt usb live GERÄT --arch arm64`. In der Oberfläche fragt *fpt-Live-Stick erstellen* jetzt *Für welchen Rechner?*; bei ARM geht die für Intel/AMD
  gefundene ISO nicht mit. Die Größenangaben zu den ISO-Dateien stimmen wieder (rund 130 MB, für ARM rund 245 MB).
- **Systemreparatur für Alpine und Void**, auch wenn die Paketdatenbank zerstört ist.
- **Systemreparatur auf GitHub melden:** Nach einer Reparatur steht wie bei der Hardware-Prüfung ein fertiger Bericht bereit: System, Rechner (Intel, AMD
  oder ARM), was kaputt war, was fpt gemacht hat und was offen blieb. Namen, eigene Dateien und Seriennummern sind nicht dabei. In der Oberfläche
  *Auf GitHub einreichen*, im Textmenü Punkt 29 → 3, sonst `fpt sysrepair --submit`. Ob der Rechner danach startet, kreuzt man später auf GitHub an.
- **Im Live-System melden:** Der QR-Code öffnete am Handy bisher nur ein leeres Formular. Nach einer Reparatur steht das Ergebnis jetzt schon drin,
  und das Textmenü fragt gleich danach, ob du es melden willst.
- **Betriebssystem erkennen geht viel schneller** (`fpt os`): fpt öffnet nur noch die Ordner, in denen ein System seine Kennung hat, statt alle Dateien
  aufzulisten und nach gelöschten zu suchen. Das gilt für NTFS, ext2/3/4, XFS, btrfs, F2FS und APFS. Ist ein Ordner beschädigt, liest fpt wie bisher alles.
- **Weniger Arbeitsspeicher auf Raspberry Pi und alten Rechnern:** fpt misst jetzt laufend, wie viel Speicher frei ist, und richtet sich danach. Wird es
  mitten im Auftrag eng, gibt es Speicher zurück und macht weniger gleichzeitig, danach nimmt es sich wieder mehr. Bisher beendete das System fpt bei
  der Dateisuche oder beim Anlegen eines verschlüsselten Containers einfach, wenn nur 256 MB da waren. Auf Rechnern mit genug Speicher bleibt alles
  gleich schnell. Neue Kennwörter bekommen auf solchen Rechnern weniger Speicher, dafür mehr Durchläufe.
- **Große `.xz`- und `.zst`-Archive** findet die Dateisuche jetzt auch über 512 MB. Die Länge ergibt sich aus dem Aufbau, fpt entpackt sie nicht mehr.
- **Liste der reparierten Systeme:** [Getestete Hardware](docs/HARDWARE.md) zeigt jetzt auch, welche Systeme nach der Reparatur wieder gestartet sind.
- **Windows-Reparatur-Stick:** `fpt usb windows ISO GERÄT --repair` macht aus deiner Windows-ISO einen Stick, der ein kaputtes Windows repariert:
  hängende Updates zurücknehmen, zerstörte Systemdateien samt Kernel ersetzen, Startmenü neu anlegen. Die Arbeit machen Microsofts eigene Werkzeuge.
  In der Oberfläche steht er unter *USB & Start* → *Windows-Reparatur-Stick*, und *System startet nicht* weist darauf hin, wenn bei Windows
  Systemdateien zerstört sind.
- **Debian und Ubuntu ganz ohne Paketliste:** Ist die Liste samt allen Sicherungen zerstört, baut fpt sie aus den Dateilisten, dem Protokoll und den
  Paketquellen neu auf.
- **Zerstörte Benutzerliste:** Ist `/etc/passwd` ohne Sicherung weg, baut fpt sie aus den übrigen Dateien und den Ordnern der Benutzer neu auf.
- **Fehlende Paketquellen:** Sind in einem Debian oder Ubuntu nicht alle offiziellen Quellen eingetragen (bei Ubuntu-Abbildern für den Raspberry Pi
  üblich), brach die Reparatur beim Einrichten der Pakete ab. fpt nimmt die fehlenden jetzt für die Dauer der Reparatur dazu.
- **Falsche Uhr:** Ein Raspberry Pi ohne eigene Uhr beginnt im Jahr 1970, dann scheitern Paketquellen, und auf Zertifikaten steht ein falsches Datum. Der
  ARM-Live-Stick und die Systemreparatur stellen eine offensichtlich falsche Uhr jetzt nach dem Internet.
- **Startdatei von Windows:** `fpt bootrepair` nimmt auf ARM und bei 32 Bit den richtigen Dateinamen.
- **Systemreparatur:** fpt erkennt jetzt, für welchen Prozessor das kaputte System gebaut ist. Passt es nicht zum Rechner (z. B. die SD-Karte eines
  Raspberry Pi im PC oder ein altes Linux mit 32 Bit), sagt fpt das und ändert nichts.
- **Systemreparatur, Fehlalarm behoben:** Hat ein Paket die Datei eines anderen absichtlich verlegt (`dpkg-divert`), hielt fpt sie
  für beschädigt. Jetzt prüft und ersetzt fpt sie am richtigen Ort.
- **Systemreparatur, eigene Startpartition:** Waren `/etc/fstab` und die Startpartition beide zerstört, legte fpt Kernel und
  Startmenü an der falschen Stelle an, und der Rechner startete trotz „Repariert“ nicht. Jetzt erkennt fpt die Startpartition
  bei Rechnern mit BIOS auch an der Startmarkierung in der Partitionstabelle.

## [2.17.0] – 2026-12-31

### Neu

- **Textmenü (auch auf dem Live-Stick):** neuer Punkt **29 „System startet nicht mehr“** – untersuchen (liest nur),
  erst dann die Frage, ob repariert werden soll, mit der Rückfrage des Befehls; dazu „Letzte Reparatur zurücknehmen“.
  Die Nummern der anderen Punkte bleiben.
- **Assistent „System startet nicht“** in der Oberfläche (USB & Start): Laufwerk wählen, untersuchen, erst dann
  reparieren – mit Rückfrage. Die letzte Reparatur lässt sich dort zurücknehmen. Vor dem Schreiben prüft fpt, ob noch
  dasselbe Laufwerk steckt. Die Windows-Startreparatur fragt vor dem Anwenden jetzt ebenfalls nach.
- **System startet nicht mehr** (`fpt sysrepair`, vom fpt-Live-Stick): fpt untersucht ein installiertes Linux auf
  Intel- und AMD-Rechnern und bringt es wieder zum Starten, auch wenn Kernel, Treiber, Startdateien und Teile des
  Grundsystems zerstört sind.
  - Zuerst liest fpt nur und sagt, was kaputt ist. Repariert wird erst mit `--apply` und nach einer Rückfrage.
  - Ersatz kommt aus den Paketquellen des Systems und wird nur mit gültiger Signatur eingebaut. Dafür braucht es Internet.
  - Ist sogar die Liste der installierten Pakete zerstört, baut fpt sie wieder auf: bei Debian und Ubuntu aus den
    Sicherungen des Systems, bei Fedora, Rocky, openSUSE, Arch und Verwandten aus den Protokollen der Paketverwaltung.
  - Eigene Dateien und Einstellungen bleiben. Ersetztes wird gesichert, `--undo` nimmt die letzte Reparatur zurück.
  - Für Systeme mit apt, rpm oder pacman, auch auf LUKS, LVM und btrfs. Systeme mit schreibgeschütztem Kern
    (z. B. Silverblue, Bazzite, SteamOS) erkennt fpt und lässt sie unverändert. ARM, Alpine und Void folgen später.
  - Zeigt das Laufwerk Zeichen eines Defekts, rät fpt zuerst zur Datenrettung.
- **Windows-Startdateien und Startmenü (BCD)** baut fpt jetzt auch vom Live-Stick aus neu, ohne laufendes Windows.
- **Verschlüsselung entfernen und die Dateien behalten:** geht jetzt auch bei LUKS und VeraCrypt direkt auf dem
  Laufwerk (`fpt unlock … --remove`). Nach einem Abbruch geht es dort weiter.
- **Verschlüsselung in der Oberfläche:** „Daten bleiben“ geht unter „Dauerhaft entschlüsseln“ auch bei LUKS und
  VeraCrypt, mit Rückfrage. Neuer Punkt „Unterbrochene Entschlüsselung fortsetzen“. Nach dem Verschlüsseln bietet die
  Oberfläche an, eine Notfall-Datei anzulegen.

### Verbessert

- **Verschlüsseln mit „Dateien behalten“:** Meldet sich das Laufwerk ab, wartet fpt, erkennt es wieder und macht selbst
  weiter. Vom Zwischenstand gibt es eine zweite Kopie. Lesen, Verschlüsseln und Schreiben laufen gleichzeitig.
- **Downloads:** Bei gestörter Verbindung versucht fpt es mehrmals und setzt fort.

### Behoben

- **FileVault unter Linux und Windows:** Beim Entfernen der Verschlüsselung hieß es, das Laufwerk sei nicht
  verschlüsselt. Jetzt sagt fpt, dass das nur ein Mac kann.
- **Falsches Kennwort beim Fortsetzen (Verschlüsseln und Entschlüsseln):** fpt sagt jetzt dazu, dass die Arbeit noch
  unterbrochen ist und nicht formatiert werden darf.

## [2.16.1] – 2026-12-29

### Behoben

- **Wichtig – Verschlüsseln mit „Dateien behalten“:** Meldete sich ein Laufwerk mittendrin ab, etwa ein USB-Stick mit
  Wackelkontakt, löschte fpt den Zwischenstand samt Schlüssel und behauptete, es sei nichts verschlüsselt worden.
  Fortsetzen ging dann nicht mehr. Jetzt bleibt der Zwischenstand liegen, solange nicht sicher ist, dass am Laufwerk
  nichts verändert wurde. fpt sagt, dass das Laufwerk nicht mehr antwortet und wie es weitergeht (#43).
- **Kurze Aussetzer beim Verschlüsseln:** fpt versucht das Lesen mehrmals, statt sofort abzubrechen. Mit `--skip-bad`
  gilt ein Laufwerk, das gar nicht mehr antwortet, nicht als defekte Stelle.
- **fpt schloss sich von selbst und brach Aufträge ab:** Das passierte, wenn das Terminal oder Programm verschwand, aus
  dem es gestartet war, oder wenn der Browser-Prozess endete, das Fenster aber offen blieb. Beides beendet fpt nicht mehr.
- Ein Programmfehler beim Einlesen eines Laufwerks beendet nicht mehr die ganze Oberfläche.

### Neu

- **Ablaufprotokoll der Oberfläche:** Start, Ende der Aufträge und der Grund, warum sich fpt beendet, stehen als
  `oberflaeche.txt` im Diagnosepaket.

## [2.16.0] – 2026-12-29

### Neu

- **Sticks fertig einrichten, ähnlich wie Rufus** (*USB & Start*, `fpt usb`):
  - **Windows:** auch für PCs ohne TPM 2.0 und Secure Boot, lokales Konto statt Microsoft-Konto, Datenschutzfragen
    überspringen, keine automatische Verschlüsselung, Sprache, Tastatur, Zeitzone und Rechnername vorgeben, MBR oder GPT.
    Auf welches Laufwerk Windows kommt, fragt das Setup weiterhin.
  - **Linux zum Mitnehmen:** Ubuntu, Linux Mint, Debian Live und Kali Live behalten Dateien, Programme und Einstellungen
    auf dem Stick (`--persistence 8G` oder `max`).
  - **Raspberry Pi:** Benutzer, WLAN, Fernzugriff (SSH), Region und Rechnername vorab einstellen. Kennwörter stehen nie
    lesbar auf der Karte.
  - **Datenstick:** FAT32, exFAT oder ext4, mit MBR oder GPT.
  - **macOS-Installationsstick:** nur auf einem Mac, mit dem Programm von Apple (`fpt usb macos`).
- **Bremsender Anschluss auch unter Windows und macOS:** Laufwerks-Check und `fpt bench` erkennen dort jetzt, wie ein
  Laufwerk angeschlossen ist (USB, SATA, NVMe), und sagen es, wenn der Anschluss bremst. Lässt sich das nicht sicher
  feststellen, bleibt die Angabe leer. Bisher nur unter Linux.
- **Browser für Links wählen:** Unter *Info & Hilfe* lässt sich einstellen, welcher Browser Seiten wie GitHub öffnet.
- **Verdacht auf gefälschte Kapazität:** Ist bei einem Stick, einer Karte oder einem USB-Laufwerk ab einer Stelle bis
  zum Ende nichts mehr lesbar, sagt der Laufwerks-Check das deutlich. Er liest dafür an höchstens 20 weiteren Stellen
  nach. Bei Sticks und Karten ohne Lesefehler steht dabei, dass nur der Fälschungstest Sicherheit gibt. In der
  Oberfläche führt ein Knopf direkt dorthin.
- **Bericht für den Händler:** Findet der Fälschungstest eine Fälschung oder einen Defekt, speichert fpt ein PDF
  (`fpt-kapazitaetsbericht-….pdf`) im Zertifikatsordner. Vorhandene Dateien werden nie überschrieben.

- **Musik wiederherstellen, viel gründlicher:** fpt findet jetzt auch MP3 ohne Vorspann (auch 22 kHz und Hörbücher), MP2,
  AAC, AC-3, WavPack, TTA, APE, Musepack, AU, CAF, DSD und WAV über 4 GB. In unserer Messung mit 25 Musikdateien kommen
  jetzt alle 25 Byte für Byte gleich zurück (vorher 13, PhotoRec 19).
- **Zerstückelte Lieder:** Liegt ein gelöschtes Lied in mehreren Teilen auf dem Laufwerk, setzt fpt es wieder zusammen
  (MP3, AAC, AC-3, FLAC, Ogg, Opus, M4A). In unserer Messung mit 70 gelöschten Liedern auf FAT32 kommen jetzt 66 Byte für
  Byte gleich zurück, vorher 29. ALAC klappt meist nicht, dort lässt sich die Trennstelle nicht sicher bestimmen.
- **Lieder mit Namen:** Gerettete Musik heißt nach „Interpret - Titel“, wenn das in der Datei steht.
- **Weiter hinter Schäden:** Fehlt mitten in einem MP3, AAC, AC-3, FLAC oder Ogg ein Stück, wird der Rest danach
  mitgenommen statt abgeschnitten. Der Bericht sagt bei diesen Formaten, ob die Datei heil oder nur teilweise da ist.
- **Webseiten, E-Mails, Kontakte und Kalender** (HTML, EML, VCF, ICS) sowie SVG, GPX und KML werden jetzt auch ohne
  Dateisystem gefunden.
- **Namen auf Linux-Laufwerken (ext3/ext4):** Neuere Linux-Versionen löschen den Dateinamen beim Löschen mit. fpt holt
  Namen und Ordner jetzt aus dem Journal zurück, solange sie dort noch stehen.

- **Kennwort ändern** (*Verschlüsselung → Kennwort ändern*, `fpt password`): bei LUKS und VeraCrypt, ohne neu zu
  verschlüsseln. Bei LUKS geht auch ein zusätzliches Kennwort für den Notfall. Fällt mittendrin der Strom aus, öffnet
  weiter das alte oder schon das neue Kennwort. BitLocker-Kennwörter ändert man in Windows.
- **Kopf sichern und zurückspielen:** Ist der Anfang eines verschlüsselten Laufwerks beschädigt, hilft auch das richtige
  Kennwort nicht mehr. Eine kleine Notfall-Datei rettet dann alles (LUKS, VeraCrypt, BitLocker). Bei LUKS ist es dieselbe
  Datei wie von `cryptsetup luksHeaderBackup`.
- **NVMe-Selbsttest auch unter Windows** (ab Windows 10, Version 1903, mit dem Windows-eigenen Treiber): Start,
  Fortschritt und Ergebnis wie unter Linux.

### Geändert

- **Verständlichere Meldungen:** Statt „weder NVMe- noch ATA-Befehle möglich“ oder „kein UDF-Medium“ sagt fpt jetzt in
  einfachen Worten, was los ist und was stattdessen geht. Die technischen Angaben stehen in Klammern dahinter.
- **Neue Bilder und Videos** in Anleitung, README und auf der Startseite, auf Deutsch und Englisch, dazu je ein Bild
  vom Laufwerks-Check und vom Fälschungstest (alles mit erfundenen Laufwerken).
- **„Unbekannter Herausgeber“ erklärt:** Startseite und READMEs sagen beim Windows-Download, warum Windows warnt, und
  führen zu einer kurzen Anleitung, wie man den Download prüft. Die Anleitung erklärt nicht mehr, wie man Smart App Control
  ausschaltet, sondern rät davon ab.
- **Fälschungstest fragt in der Oberfläche nach:** Er schreibt kurz auf das Laufwerk, und bei einer Fälschung können
  Dateien verloren gehen. Die Beschreibung verspricht nicht mehr „datenerhaltend“.
- **Fälschungstest und Laufwerks-Check** nennen dasselbe Laufwerk jetzt gleich (statt einmal „HDD“, einmal
  „USB-Stick / Speicherkarte“).
- **Klonen deutlich schneller:** Mit „Nur belegte Bereiche“ rechnet fpt nicht mehr über den leeren Platz. Im
  Arbeitsspeicher gemessen lief er rund 12-mal so schnell durch, das Kopieren voller Bereiche rund 1,5-mal. Auf echten
  Laufwerken zählt das vor allem bei großen, halb leeren Platten und schnellen SSDs. Jeder Block wird weiterhin
  geprüft; die SHA-256-Prüfsumme des ganzen Laufwerks gibt es jetzt mit `--sha256`.
- **Klonen mit defekten Stellen:** fpt braucht für eine kaputte Stelle unter 200 statt über 16 000 Leseversuche, füllt
  nur die unlesbaren Sektoren mit Nullen und sagt danach, welche Dateien beschädigt sind (NTFS, ext, FAT, exFAT).
- **Defekte Festplatten schonender retten** (`fpt rescue`): fpt liest an kaputten Stellen ganze physische Sektoren. Bei
  Platten mit 4096-Byte-Sektoren sind das bis zu achtmal weniger Fehlversuche, und jeder davon kann Sekunden dauern
  (simuliert: 2 666 statt 20 009). Stimmt die Angabe des Laufwerks nicht, merkt fpt das und liest einzeln weiter; kein
  lesbares Byte geht verloren. Gesunde Strecken liest es in größeren Blöcken. Am Ende stehen die beschädigten Dateien
  mit Namen da.
- **Abgebrochener Klon:** Der Stand wird spätestens alle 20 Sekunden und beim Abbruch selbst gesichert statt nur jedes GiB.
- **Sicherungen laufen rund 15 % schneller** (gemessen an 20 000 kleinen Dateien). Die gespeicherten Blöcke sind Byte
  für Byte dieselben wie bisher.
- **Löschen: Abbruch während der Prüfung kostet nichts mehr.** Bisher las fpt danach alles noch einmal von vorn, bei großen
  Festplatten stundenlang. Jetzt geht die Prüfung dort weiter, wo sie war.
- **Löschen auf sehr schnellen SSDs flotter:** Zufallsdaten entstehen auf mehreren Kernen, und Lesen und Vergleichen laufen
  nebeneinander. Im Arbeitsspeicher gemessen rund 1,4-mal so schnell; bei Festplatten und USB bremst weiter das Laufwerk.
- **Übersicht wartet nicht mehr auf ein träges Laufwerk:** Die Liste steht sofort da, und jedes Laufwerk wird angezeigt,
  sobald es gelesen ist.

### Behoben

- **Verschlüsseln mit „Dateien behalten“:** Wurde fpt genau beim Speichern oder Aufräumen des Journals beendet, blieben Reste davon liegen. Der nächste Anlauf räumt sie jetzt weg. Ein Journal-Ordner mit eckigen Klammern im Namen wird beim Fortsetzen gefunden.
- **Stromausfall oder abgezogener Stick:** Beim Kopieren auf den Werkzeug-Stick, beim Reparieren der Startdateien und
  beim Abschließen einer Fallakte bleibt keine halbe Datei mehr liegen.
- **Auswahl „Audio“ fand die meiste Musik nicht:** M4A, WAV und WMA wurden gar nicht gesucht und lagen sonst im Ordner
  *Video*. Jetzt zählt, was die Datei wirklich ist. Dasselbe gilt für HEIC, WebP und CR3 bei „Bilder“.
- **GIF-Bilder abgeschnitten:** Die Dateisuche hielt zwei Bytes mitten im Bild für das Ende.
- **EPUB und OpenDocument** bekamen manchmal die Endung `.pptx`; JPEG 2000 und tar hatten eine falsche Länge.
- **Zerstückelte gelöschte Dateien auf exFAT und FAT:** Steht die Kette auf exFAT noch da, nutzt fpt sie. Liegt eine ältere
  Datei dazwischen, wird sie ausgelassen statt mitkopiert.
- **Löschzertifikat nicht gespeichert:** Ließ sich das Zertifikat nach dem Löschen nicht speichern, meldete fpt trotzdem
  Erfolg. Jetzt prüft fpt schon **vor** dem Löschen, ob der Zertifikatsordner beschreibbar ist, und fängt sonst gar nicht
  erst an. Geht das Zertifikat danach doch verloren, endet der Befehl mit einem Fehler und sagt, dass die Löschung
  selbst erledigt ist.
- **„127.0.0.1 nicht erreichbar“ nach dem Standby:** War der Rechner länger im Standby, konnte sich fpt beim Aufwachen
  beenden, obwohl das Fenster noch offen war. Jetzt hat die Seite nach dem Aufwachen wieder volle 3 Minuten, um sich zu
  melden.
- **Schlafende Fenster:** Lässt Edge oder Chrome das Fenster im Hintergrund einschlafen, sagt die Seite vorher Bescheid.
  fpt wartet dann bis zu 4 Stunden statt 3 Minuten. Wird ein Fenster geschlossen, während es schläft, kann es sich nicht
  abmelden – fpt endet dann erst nach diesen 4 Stunden.
- **Läuft fpt nicht mehr,** steht das jetzt groß im offen gebliebenen Fenster, mit dem Hinweis, was zu tun ist (am Handy:
  Verbindung prüfen). Vorher reagierte die Seite einfach nicht mehr.
- **Falscher Browser unter Linux:** Läuft fpt mit Administratorrechten, fand es als Snap oder Flatpak installierte
  Browser nicht und nahm einen anderen, zum Beispiel Chrome statt des Standardbrowsers Firefox unter Ubuntu.
- **Hardware-Löschung: Bildschirm kurz schwarz, dann Fehler (#33):** Mit dem Haken zum Aufheben der BIOS-Sperre ging der
  Rechner immer in den Standby, auch bei USB-Sticks, die diese Sperre gar nicht kennen. Jetzt nur noch, wenn das Laufwerk
  wirklich gesperrt ist, der Standby die Sperre aufheben kann und das Löschen bestätigt ist. Danach prüft fpt, ob es
  noch dasselbe Laufwerk ist.
- **Hardware-Löschung abgelehnt:** Kennt ein Laufwerk den Löschbefehl nicht, steht jetzt klar da, dass es **nicht**
  gelöscht wurde und wie es geht, statt nur „SCSI-Fehler: Status 0x02“. In der Liste heißt so ein Verfahren „unbestätigt“.
- **Alte Festplatten mit schwachen Stellen löschen:** fpt schrieb an Fehlerstellen in 512-Byte-Stücken. Platten mit
  4096-Byte-Sektoren können die Stelle so nicht ersetzen, und das Löschen galt als gescheitert. Jetzt schreibt fpt dort
  ganze physische Sektoren. Was wirklich kaputt ist, steht weiter im Zertifikat.
- **Stromausfall bei „Security Erase“:** Das Laufwerk blieb mit einem Kennwort gesperrt, und fpt nahm es nicht mehr an. Jetzt
  genügt es, die Hardware-Löschung noch einmal zu starten. Ein fremdes Kennwort errät fpt nicht (`--password`).
- **Firmware-Löschung ohne Nachweis:** Ließ sich danach keine einzige Kontrollstelle lesen, galt die Kontrolle trotzdem als
  bestanden. Jetzt überschreibt `fpt wipe` in diesem Fall zusätzlich und prüft das.
- **Löschstufe im Zertifikat:** Beim einfachen ATA Security Erase auf SSDs und bei NVMe Format mit Datenlöschung stand
  immer „Purge“. Jetzt steht dort „Clear“ bzw. „Clear/Purge (herstellerabhängig)“, und dass die Reservebereiche nicht
  zugesichert sind.
- **Gesperrtes ATA Sanitize** erkennt fpt schon vor dem Start.
- **Keine halben Dateien mehr:** Nach Stromausfall, „Anhalten“ oder vollem Ziel sieht nichts Unfertiges wie eine fertige
  Datei aus – bei Abbildern, Klonen in eine Datei, geretteten Dateien, Fotos, ausgepackten Archiven und Tresoren,
  Containern, Berichten und Listen. Unfertiges heißt `fpt-unfertig-…`, `….fpt-neu`, `….UNVOLLSTAENDIG` oder
  `…-UNVOLLSTAENDIG`.
- **Klonen in eine vorhandene Datei:** Die alte Datei bleibt, bis die neue fertig ist, und ihr Inhalt steht danach nicht
  mehr in den freien Bereichen. Reicht der Platz nicht für beide, sagt fpt das vor dem Start mit beiden Zahlen. Rechte,
  Besitzer und Länge der Datei und Verknüpfungen bleiben wie bisher; ließe sich das nicht erhalten (etwa bei einer festen
  Verknüpfung), schreibt fpt wie bisher direkt hinein und sagt es. Nach einem Abbruch steht da, welche Datei die alte und
  welche unfertig ist. Ein mit 2.15.0 angefangener Klon wird fortgesetzt.
- **Klon mit anderer Sektorgröße:** Von 512- auf 4096-Byte-Sektoren entstand ein Klon, der sich nicht lesen ließ. Jetzt
  lehnt fpt das vor dem Schreiben ab. Ist die Quelle gerade eingehängt, warnt es.
- **Defekt im freien Platz:** Mit „Nur belegte Bereiche“ brach ein Klon manchmal an einer kaputten Stelle ab, die gar
  keine Daten enthielt.
- **Abbild-Datei mit krummer Größe klonen:** War die Größe einer Quelldatei kein Vielfaches von 4096 Byte, brach das
  Klonen am Ende mit „invalid argument“ ab (Linux).
- **Absturz bei beschädigtem XFS:** Ein Superblock mit unmöglicher Sektorgröße brachte fpt zum Absturz.
- **„Zeitachse erstellen“** scheiterte, wenn der Zielordner noch nicht existierte – beim vorgeschlagenen Ordner also
  beim ersten Mal. Jetzt legt fpt ihn an.
- **„Partitionen bearbeiten“** zeigte bei einem Laufwerk ohne Partitionstabelle nur eine Programmfehlermeldung
  („l.partitions is not iterable“). Jetzt steht da, woran es liegt.
- **Abgestecktes Laufwerk:** Wird ein Laufwerk beim Lesen abgesteckt, meldete fpt zum Teil Erfolg („keine Fundstelle“,
  „0 Dateien“), hielt es für defekt oder nannte nur „input/output error“. Jetzt hält der Auftrag an und sagt, dass das
  Laufwerk nicht mehr erreichbar ist. Ein Urteil fällt er dann nicht.

## [2.15.0] – 2026-12-28

### Neu

- **Laufwerks-Check** (`fpt check`, in der Oberfläche unter *Diagnose*): Gesundheit, Lesestichprobe und Tempo in rund
  einer Minute, dann ein klares Urteil: in Ordnung, bald sichern oder tauschen. Liest nur – praktisch auch beim
  Gebrauchtkauf.
- **Selbsttest mit Ergebnis:** Der kurze Selbsttest zeigt den Fortschritt und am Ende „bestanden“ oder „nicht
  bestanden“. Dem langen kann man jederzeit zusehen (`fpt smart GERÄT --wait`).
- **Benchmark mit Einschätzung:** Er sagt dazu, ob das Tempo für die Laufwerksart normal ist. Unter Linux erkennt er
  auch, wenn der Anschluss bremst, etwa ein USB-3-Stick an einem USB-2-Anschluss.
- **Neue Startseite** unter https://flexit01.github.io/Festplatten/: was fpt kann, Download für Windows, Mac und
  Linux, die wichtigsten Aufgaben und wie man testet (Deutsch und Englisch). Die Befehle für die Paketverwaltung
  stehen jetzt auf [pakete.html](https://flexit01.github.io/Festplatten/pakete.html), die Quellen selbst sind gleich.
- **Bessere Rückmeldungen:** „Auf GitHub melden“ fragt, was du wolltest und was stattdessen passiert ist, und
  verlinkt die offenen Meldungen. Nach einem Erfolg ist der Kasten nur noch eine kleine Zeile.
- **Camcorder-Videos finden:** `fpt carve` erkennt jetzt MPEG-Transportströme (`.ts`, AVCHD `.mts`/`.m2ts`).
- **MPEG-Videos finden** (`.mpg`, `.vob`): DVDs und ältere Kameras.
- **DjVu-Dokumente finden** (eingescannte Bücher).
- **DICOM-Dateien finden** (`.dcm`, Röntgenbilder).
- **Dateien aus SquashFS holen** (Live-Sticks, Snaps, Router), mit `--existing`. Abbilder mit dem
  xz-Zusatzfilter für x86 (BCJ) werden gelesen. Andere Zusatzfilter (etwa ARM) werden gemeldet, die betroffenen
  Dateien zählen als Fehler.
- **Dateien aus ISO-Abbildern und CDs holen:** „Gelöschte Dateien suchen“ mit `--existing` liest jetzt ISO9660,
  auch mit langen Namen (Rock Ridge und Joliet).
  Hat die Disc im UDF-Verzeichnis mehr Dateien (Windows-ISOs), werden diese gezeigt.
- **Aufnahmedatum aus viel mehr Formaten:** „Fotos sortieren“ liest das Datum jetzt auch aus HEIC/HEIF, CR3, RAF,
  PNG, WebP, MP4 und MOV.
- **Unsinnige Aufnahmedaten** (vor 1990 oder in der Zukunft) zählen nicht mehr; am Ende steht, wie viele Fotos ein
  Aufnahmedatum hatten.

### Behoben
- **LVM-Laufwerke unter Linux** (z. B. `/dev/vg/daten`): Sie gelten jetzt wie Partitionen als Teil eines Laufwerks,
  Löschbefehle der Firmware werden dort abgelehnt. Liegt das laufende System darauf, sind sie geschützt wie das
  Systemlaufwerk; bisher galten sie als Image-Datei.
- **Ergebnis des NVMe-Selbsttests:** Ein gescheiterter Test stand im Protokoll als „abgebrochen“. Die Ergebnisse folgen
  jetzt der NVMe-Spezifikation.
- **Gründe bei den Gesundheitswerten** (z. B. „neu zugewiesene Sektoren“) sind jetzt in alle Sprachen übersetzt.
- **Fälschungstest bei gefälschten Sticks und Karten:** Lese- oder Schreibfehler brechen die Prüfung nicht mehr ab,
  sie sind das Ergebnis. Steigt das Laufwerk aus, sagt fpt das. Die schnelle Prüfung schreibt jetzt von hinten nach
  vorne – bisher konnten dabei echte Daten verloren gehen, wenn ein Stick beim Schreiben ausstieg.
- **Volle Fälschungsprüfung unter Linux mit NTFS oder exFAT (FUSE):** Sie las aus dem Arbeitsspeicher zurück und
  konnte eine Fälschung als „echt“ melden. Geht das Lesen vom Laufwerk nicht (ohne Administratorrechte), steht jetzt
  „unklar“ da.
- **Fälschung erkannt ist kein Erfolg:** Der Befehl endet mit Fehler, die Oberfläche zeigt keinen grünen Haken.
- **Hinweis bei anderen Befehlen:** Scheitert etwas an Lese- oder Schreibfehlern eines USB-Sticks oder einer Karte,
  weist fpt auf den Fälschungstest hin.
- **Partition angegeben, ganze Platte gelöscht:** `fpt wipe`, `fpt sanitize`, `fpt hwtest --destructive` und der
  Opal-Werksreset konnten bei einer Partition (z. B. `/dev/sda2`) die Löschung der Firmware auslösen, die immer das
  ganze Laufwerk trifft. Jetzt wird eine Partition nur überschrieben bzw. mit Meldung abgelehnt.
- **Gesperrtes Löschverfahren schrieb trotzdem:** Bevor `fpt sanitize` ablehnte („frozen“, nicht vorhanden), waren
  schon Prüfmarken auf das Laufwerk geschrieben.
- **Hardware-Prüfung:** Ein Laufwerk mit Zustand „SCHLECHT“ gilt als nicht bestanden, „VORSICHT“ als Warnung. Schlägt
  das Speichern beim Schreibtest fehl, ist das ein Fehler. Gesperrte Verfahren stehen mit Grund als übersprungen da,
  ein falsch geschriebenes `--method` bricht sofort ab. In der Oberfläche ist das Systemlaufwerk für die reine
  (lesende) Prüfung wählbar.
- **Schutz der Systemplatte über Verknüpfungen:** Wurde ein Laufwerk über eine Verknüpfung angegeben
  (z. B. `/dev/disk/by-id/…`), galt es als Image-Datei – auch die Systemplatte war dann nicht geschützt.
- **Oberflächentest mit Defekten:** endet jetzt mit Fehler, die Oberfläche zeigt keinen grünen Haken mehr.
- **`fpt repair`:** Ein Ordner, der sich nicht lesen lässt, wird genannt und endet mit Fehler statt still übergangen.
- **Beschädigte Fotos nicht mehr als „heil“:** Stand in einer JPEG-Datei schon am Anfang eine Ende-Marke, konnte die
  Dateisuche sie trotzdem als heil führen, obwohl kein Programm sie öffnet.
- **Kein „1 Dateien“ mehr:** In Meldungen steht die Zahl jetzt hinten („Dateien gefunden: 1“), in allen Sprachen.
- **Fotos sortieren verschweigt nichts mehr:** Lässt sich ein Ordner oder ein Foto nicht lesen, nennt fpt den Namen und
  den Grund, macht mit den anderen weiter und meldet am Ende, was fehlt. Bisher fehlten Fotos ohne Hinweis, oder die
  Sortierung brach beim ersten unlesbaren Foto ab.
- **Seite eines Laufwerks, das sich nicht öffnen lässt:** Statt nur einer technischen Meldung zeigt sie Modell, Größe
  und Anschluss, sagt in einfachen Worten, ob Rechte fehlen, das Laufwerk weg ist oder nicht antwortet, und hat einen
  Knopf „Erneut versuchen“.
- **Englische Anleitung:** Sie ist jetzt so vollständig wie die deutsche, mit allen Warnungen. Knöpfe heißen darin wie
  in der Oberfläche.
- **Ziel voll oder gesperrt:** fpt hört sofort auf. Bei einem gesperrten Zielordner blieb es bisher endlos hängen.
- **Verschieben (`--move`):** Das Original wird erst gelöscht, wenn die Kopie vollständig und sicher gespeichert ist.
  Lässt es sich nicht löschen, sagt fpt das.
- **Doppelte Dateien:** Nicht lesbare Ordner und fehlgeschlagenes Löschen werden gemeldet. Vor jedem Löschen wird der
  Inhalt noch einmal Byte für Byte verglichen. Ein zweiter Name derselben Datei wird nicht gelöscht.
- **Falscher Quellordner:** Gibt es ihn nicht, meldet fpt einen Fehler statt „0 Fotos kopiert“.
- **Dateien reparieren:** Wurde keine einzige Datei geprüft, erscheint kein Haken mehr.

## [2.14.1] – 2026-12-26

### Für Tester und andere Sprachen
- **Warnungen vor dem Löschen** erscheinen jetzt in jeder Sprache vollständig übersetzt. Bisher waren viele davon auch bei
  englischer Einstellung deutsch, etwa beim Beschreiben eines USB-Sticks oder beim Klonen.
- **Bestätigungswort in der eigenen Sprache:** Englisch `ERASE`, Französisch `EFFACER`, Italienisch `CANCELLA` und so weiter.
  `LÖSCHEN` gilt überall weiter, auch als `LOESCHEN` oder ohne Umlaut.
- **Hardware-Prüfung, Prüfprotokoll und Meldungen auf dem Terminal** sind vollständig übersetzt.
- **Berichte für GitHub** sind englisch, wenn fpt nicht auf Deutsch läuft. So können sie alle lesen.
- **Neue Seite für Tester:** [docs/TESTEN.md](docs/TESTEN.md) und [docs/TESTING.md](docs/TESTING.md). Der schnelle Test dauert rund
  2 Minuten und löscht nichts. Es geht auch ohne GitHub-Konto.
- **Sprache bleibt nach der Passwortabfrage erhalten:** Startet fpt mit Administratorrechten neu, übernimmt es jetzt immer die
  Sprache des angemeldeten Benutzers. Auch der Text der Abfrage am Mac ist übersetzt.
- Eine neue Prüfung verhindert, dass wieder deutsche Texte in die anderen Sprachen rutschen.

### Behoben
- **Seriennummern in Fehlerberichten** werden jetzt in jeder Sprache gekürzt. Bei anderer Einstellung als Deutsch oder
  Englisch konnten sie vollständig im Bericht stehen.
- **Wiederherstellen auf ein volles Laufwerk:** fpt hört jetzt sofort auf und meldet einen Fehler. Bisher endete der Auftrag
  als erfolgreich, obwohl Dateien fehlten. Dasselbe gilt, wenn beim Herausholen vorhandener Dateien etwas fehlt.
- **Dateien reparieren:** Ließ sich eine Datei nicht lesen oder das Ergebnis nicht speichern, überging fpt das ohne Hinweis.
  Jetzt nennt es die Datei und den Grund.
- **Partitionstabelle ändern:** fpt überschreibt eine frühere Sicherung der Tabelle nicht mehr, und ohne gelungene Sicherung
  ändert `part scan --write` nichts.
- **Dateisystem ohne Partitionen:** `part scan --write mbr` hätte die neue Tabelle mitten in dessen Anfang geschrieben. fpt
  lehnt das jetzt ab.
- **Eigene Namen bleiben, wie sie sind:** Hieß der Zielordner „gerettet“, nannte ihn das englische fpt „recovered“.
- **Unverschlüsseltes Laufwerk öffnen:** `unlock` sagt sofort, dass die Dateien offen liegen, statt bis zu einer Minute nach
  VeraCrypt zu suchen.
- **Richtige Warnung:** Beim Umwandeln, Reparieren und Auffrischen stand „Alle Daten gehen verloren“, obwohl die Daten bleiben.
  Jetzt steht dort, was wirklich passieren kann.
- **Tippfehler beim Löschen:** Gibt es die angegebene Datei nicht, sagt fpt das vor der Bestätigung.
- **SMART ohne Werte:** Statt „-1 °C, 0 Betriebsstunden“ steht jetzt, dass das Laufwerk diese Werte nicht meldet.
- **Fortschritt** zeigte bei der Firmware-Löschung und beim Benchmark teils falsche Prozentwerte.
- **Nach einem Lesefehler** schlägt die Oberfläche jetzt in jeder Sprache das Retten vor, bisher nur auf Deutsch und Englisch.
- Viele kurze Meldungen wie „abgebrochen“ waren in den anderen Sprachen noch deutsch.

## [2.14.0] – 2026-12-25

### Schneller
- **E01-Abbilder** entstehen auf allen Prozessorkernen, im Test rund dreimal so schnell. Auch die Kontrolle danach und
  das Lesen komprimierter E01-, Ex01-, DMG-, QCOW2- und VMDK-Images nutzen alle Kerne.
- **Komprimierte Abbilder (`.img.gz`):** Prüfen und Zurückspielen gehen rund doppelt so schnell. Das gilt für Abbilder, die
  mit dieser Version erstellt sind; ältere lassen sich weiterhin lesen.
- **Verschlüsselte Laufwerke und Abbilder** (LUKS, BitLocker, VeraCrypt) lesen und schreiben mehrere Kerne gleichzeitig, und
  AES-XTS rechnet schneller. Ein LUKS-Abbild anzulegen oder zu prüfen dauert im Test etwa halb so lang.
- **Fernbedienung am Handy:** Die Seite wird komprimiert übertragen und beim nächsten Öffnen nicht noch einmal geladen.
- **fpt startet schneller:** 11 statt 80 Millisekunden bei jedem Befehl.
- **Schlüsselsuche in RAM-Abbildern (`fpt findkey`):** rund 290-mal so schnell, im Test 1075 statt 3,7 MB/s.
- **RAID-Suche (`fpt raid detect`):** rund 120-mal weniger Kopfbewegungen. Auf echten Festplatten hätte sie bisher Stunden
  gebraucht, im Test sind es bei vier Platten 0,3 statt 7,8 Sekunden.
- **Dateien nach Signatur suchen (`fpt carve`)** geht im Test vier- bis fünfmal so schnell, bei kleinen Dateien schneller als
  mit PhotoRec. Trotzdem prüft fpt weiterhin jedes Foto von Anfang bis Ende.
  Beschädigte Office- und ZIP-Dateien zusammenzusetzen dauert rund ein Zehntel der Zeit.
- **Zerteilte Fotos zusammensetzen (`fpt carve`)** nutzt alle Kerne: im Test 1,2 statt 5,5 Sekunden, mit genau demselben Ergebnis.
- **USB-Sticks aus Abbildern:** Entpacken oder Herunterladen, Prüfsumme und Schreiben laufen gleichzeitig. Im Test dauert es
  ein Drittel weniger, wenn das Laufwerk nicht bremst.
- **Tresore** brauchen kaum noch Arbeitsspeicher. Bisher musste der ganze Ordner mehrfach hineinpassen.

### Sicherer beim Löschen
- **Immer das richtige Laufwerk:** fpt merkt sich jetzt auch, wann ein Laufwerk angesteckt wurde. Wird ein Stick zwischen
  Auswahl und Löschen abgezogen oder gegen einen baugleichen getauscht, schreibt fpt nichts und du wählst neu aus. Bisher
  ging der falsche Stick durch, wenn Name, Größe und Seriennummer gleich waren. Das gilt jetzt auch für Partitionen und fürs
  Formatieren und Verschlüsseln.
- **Löschstation (`fpt station`):** Hatte ein beim Start vorhandenes Laufwerk einen Wackelkontakt und hieß danach anders,
  galt es als neu und wurde **gelöscht**. Jetzt erkennt fpt es wieder und lässt es in Ruhe.
- **Wackelkontakt mitten im Löschen:** fpt sagt jetzt, dass das Laufwerk weg ist, statt es für defekt zu halten. Startest du nach dem
  Anstecken das Löschen neu, macht es dort weiter, wo es war, auch wenn das Laufwerk anders heißt. Vorher prüft fpt, ob
  wirklich dasselbe steckt.
- **Wackelkontakt beim Retten (`fpt rescue`):** Wurde die Quelle abgezogen, galt der ganze Rest als defekt und die Rettung als
  fertig. War das Ziel voll oder abgesteckt, zählten heile Stellen der Quelle als defekt. Jetzt hält fpt an, und du kannst
  später weitermachen.
- **macOS:** Direkt nach dem Anstecken konnte die Laufwerksliste kurz leer sein. fpt fragt jetzt nach und schützt das
  Startlaufwerk auch dann, wenn macOS nicht antwortet.

### Behoben
- **Abstürze bei beschädigten Laufwerken und Abbildern:** Unsinnige Längenangaben ließen fpt auf 32-Bit-Systemen abstürzen,
  etwa bei btrfs, F2FS, LVM, Storage Spaces, DMG, Windows-ISOs und Videos. Bei der Suche nach Schattenkopien konnte fpt
  wegen einer kaputten Partitionstabelle bis zu 1 TB Speicher anfordern.
- **Laufwerk formatieren mit langem Namen:** Ein Datenträgername über der zulässigen Länge ließ den Formatierer abbrechen
  (exFAT: „input string is too long“). fpt kürzt den Namen jetzt passend zum Dateisystem und sagt es.
- **Hardware-Test an USB-Sticks:** Löschverfahren (SCSI Sanitize), die der Stick gar nicht beherrscht, zählten als Fehler.
  Jetzt stehen sie als „nicht unterstützt“ im Protokoll, nicht als Fehler.
- **Dauerhaft entschlüsseln:** scheiterte mit „no such file or directory“, wenn der Zielordner noch nicht angelegt war.
- **Dateiauswahl:** merkt sich den zuletzt verwendeten Ordner und kann alle Dateien zeigen, nicht nur die passenden. Bei der
  Kennwortsuche erklärt ein Hinweis, was eine Wortliste ist.
- **Einzelnes Zertifikat prüfen:** geht jetzt auch in der Oberfläche, zum Beispiel wenn du eines per E-Mail bekommen hast.
- **Nach einem Absturz weitermachen:**
  - `fpt backup`: Der Sicherungsordner blieb bis zu 10 Minuten gesperrt. Am selben Rechner geht es jetzt sofort weiter.
  - `fpt carve --resume` klappt auch, wenn der Absturz in den ersten 10 Sekunden war. Kam er ganz am Ende, sagt fpt jetzt,
    dass die Suche fertig ist, statt einen Fehler zu melden.
  - „Dateien behalten“: Kam der Absturz ganz am Ende, wenn schon alles verschlüsselt war, meldete fpt einen Fehler.
    Jetzt holt es die letzte Prüfung nach oder sagt, dass alles fertig ist.
- **Volles Ziellaufwerk:** fpt sagt jetzt klar, dass kein Platz mehr ist, und wie es weitergeht.
- **Fortschritt beim Klonen und beim Abbild:** Gezählt wird erst, was wirklich geschrieben ist. Bei einem Fehler sprang die
  Anzeige sonst nach vorn, bei kleinen Laufwerken bis auf 100 %.
- **`fpt carve` und defekte Sektoren:** Ein einziger unlesbarer Sektor löschte in der geretteten Datei bis zu 4 MB. Jetzt fehlt
  nur noch dieser eine Sektor.
- **`fpt carve --unaligned`:** Begannen zwei Dateien im selben Sektor, überschrieb die zweite die erste. Solche Funde haben
  jetzt den Abstand im Namen, etwa `f000000000008-200.bmp`.
- **`fpt carve` und BMP-Bilder:** Sie galten immer als beschädigt, auch wenn sie heil waren.
- **`fpt carve --dry-run`** setzte trotzdem Fotos zusammen und dauerte dadurch länger als nötig.
- **Anhalten bei `fpt carve`** wirkt jetzt auch mitten in einer großen Datei.
- **Fälschungstest für ganze Ordner (`fpt fakecheck ORDNER`):** Er las die Prüfdateien unter Linux und Windows aus dem
  Arbeitsspeicher zurück. Ein gefälschter Stick, der kleiner war als der Arbeitsspeicher, konnte so als echt gelten. Jetzt
  wird wirklich vom Stick gelesen, und Anhalten räumt die Prüfdateien weg.
- **Storage Spaces:** Eine Platte mit Lesefehlern in der Pool-Datenbank führte zu fehlenden Speicherplätzen. fpt nimmt jetzt
  die Datenbank einer anderen Platte des Pools.
- **Gegenproben lesen vom Laufwerk:** Komprimierte Images, verschlüsselte ZIP-Pakete, das Auffrischen des Live-Sticks und
  „Dateien behalten“ prüften teils nur, was noch im Arbeitsspeicher lag.
- **Schneller Fälschungstest:** Ein schreibgeschützter Stick galt als Fälschung. Ließen sich die gesicherten Blöcke nicht
  zurückschreiben, fehlte eine Meldung.
- **Oberflächentest:** Blöcke, die erst beim zweiten Versuch lesbar waren, führten trotzdem zu „GUT“. Jetzt rät fpt zur Vorsicht.
- **Update-Adresse:** Unverschlüsseltes `http://` ging auch bei fremden Rechnern durch, deren Name mit `127.` oder
  `localhost` beginnt.
- **Einstellungen:** Eine beschädigte Datei wird vor dem Speichern als `.defekt` aufgehoben statt überschrieben.
- **Multiboot- und Werkzeugstick:** Passte eine Datei nicht mehr auf den Stick, fehlte sie ohne Meldung.
- **`fpt backup check`** legte die Fortschrittsanzeige manchmal doppelt an, weil mehrere Kerne gleichzeitig meldeten.
- **Fortschritt mit falscher Einheit:** Die RAID-Suche, BitLocker unter Windows, die Duplikatsuche und das Lesen der
  Metadaten zeigten Anzahl oder Prozent als „B“ und „MB/s“ an.
- **RAID ohne Metadaten wurde meist falsch erkannt:** Bei gefüllten Laufwerken lag `fpt raid detect` fast immer daneben, etwa
  RAID 5 statt RAID 0 oder RAID 10. Jetzt prüft fpt Strukturen im Dateisystem, die ihre eigene Lage oder eine Prüfsumme
  enthalten, und rechnet bei RAID 6 auch die zweite Parität nach. Das klappt auch mit fehlenden Platten.
- **Gerettete Dateien mit Lücken:** Konnte `fpt undelete` eine Stelle nicht lesen, standen dort still Nullen, und die Datei
  galt als gerettet. Jetzt nennt fpt die Datei und wie viel fehlt. Um einen defekten Sektor gehen nur noch rund 4 KB
  verloren, bei NTFS war es bisher bis zu 1 MB.
- **btrfs:** Ist eine Stelle nicht lesbar, holt fpt sie jetzt aus der zweiten Kopie oder der Parität.
- **Dateien mit leeren Bereichen auf ext2, ext3 und ext4** (etwa Abbilder virtueller Maschinen) kamen mit verschobenem
  Inhalt heraus. Auf NTFS und exFAT konnten am Ende von Dateien, die noch nicht ganz beschrieben waren, alte Daten stehen.
- **Halbe `.gz`- und `.bz2`-Dateien galten als vollständig:** War ein Abbild abgeschnitten, zum Beispiel nach einem
  abgebrochenen Download, spielte `fpt image restore` nur den vorhandenen Teil zurück und meldete Erfolg. Auch
  `image verify` und das Erstellen von USB-Sticks waren betroffen. Jetzt kommt eine Fehlermeldung.
- **Beschädigte E01-Abbilder:** Ein kaputter Block wurde beim Lesen still mit Nullen aufgefüllt. Jetzt wird die Prüfsumme
  jedes Blocks kontrolliert, und fpt sagt, welcher beschädigt ist.
- **Unvollständige oder beschädigte virtuelle Laufwerke** (QCOW2, VMDK, VHD, VHDX, VDI, DMG, Ex01): War die Datei zum
  Beispiel nur halb kopiert, las fpt den fehlenden Teil als leeren Platz. Jetzt meldet es dort einen Fehler, alles andere
  bleibt lesbar. Bei VHDX galt auch eine nicht lesbare Blocktabelle als leerer Platz.
- **„Anhalten“ unter Windows** brach Aufträge hart ab, statt sie geordnet zu beenden. Beim Löschen fehlte dadurch der
  Zwischenstand zum Fortsetzen. Auch wenn man das Fenster schließt oder der Rechner herunterfährt, räumen Aufträge jetzt
  auf allen Systemen vorher auf.
- **„Anhalten“ wirkt jetzt auch** beim Schreiben von ISO- und Linux-Sticks, beim Prüfen von Abbildern und Sicherungen und
  bei `undelete`, `shred`, `thumbs`, `crack`, `photos`, `repair`, `findkey` und Tresoren.
- **Downloads** (Live-ISO, Linux-Systeme, Updates): „Anhalten“ wirkt jetzt auch dort, und die Live-ISO wird nach einer
  Unterbrechung fortgesetzt. Blieb die Verbindung stehen, wartete fpt bei Live-ISO und Update endlos. Die früher geladene
  Live-ISO bleibt erhalten, bis die neue geprüft ist.
- **Verlorene Partitionen suchen:** Mit LUKS verschlüsselte Partitionen, LVM, F2FS und ReFS fehlten im Ergebnis. Bei LUKS
  schätzt fpt die Größe, weil sie nirgends steht. Defekte Stellen halten die Suche weniger auf, „Anhalten“ wirkt auch dort,
  und aus einer angehaltenen Suche wird keine Tabelle mehr geschrieben.
- **Gelöschte Dateien suchen ohne Partitionstabelle:** War die Tabelle ganz weg, gab fpt sofort auf. Jetzt sucht es die
  Partitionen selbst, auch verschlüsselte.
- **Keine halben Dateien mehr nach einem Abbruch:** Abbilder und Tresore bekommen ihren endgültigen Namen erst, wenn sie
  fertig sind. Eine vorhandene Datei gleichen Namens bleibt bis dahin erhalten.
- **Abgebrochener Oberflächentest** meldete „GUT: keine Fehler gefunden“, obwohl nur ein Teil geprüft war. Jetzt steht dort
  „UNVOLLSTÄNDIG“. Auch Suche, Schlüsselsuche und Datenkarte sagen, dass der Rest fehlt.
- **Fortschritt beim Prüfen einer Sicherung** zeigte Blöcke als Bytes an.
- **Stromausfall oder volle Platte beim Speichern:** Einstellungen, Signaturschlüssel, Zertifikate, BitLocker-Schlüssel,
  Zwischenstände und die Dateien der Zentrale werden jetzt ganz oder gar nicht ersetzt und vor dem Weitermachen sicher
  gespeichert. Bisher konnte eine halbe Datei zurückbleiben.
- **Zentrale:** Konnte ein Zertifikat nicht ins Verzeichnis eingetragen werden, galt es bei der nächsten Zustellung als
  schon vorhanden und fehlte in der Liste.
  Das Prüfprotokoll läuft nach einem Absturz mitten im Schreiben richtig weiter.
- **`fpt slack --out`:** War das Ziellaufwerk voll, meldete fpt trotzdem „Geschrieben“, und die Dateien waren
  unvollständig. Jetzt bricht es mit einem Fehler ab.
- **Freien Speicher überschreiben (`fpt freespace`)** galt auch dann als „ERFOLGREICH“, wenn das Laufwerk mittendrin einen
  Schreibfehler meldete, also bevor der freie Platz ganz überschrieben war. Jetzt zählt nur ein wirklich volles Laufwerk
  als Erfolg, sonst steht „FEHLGESCHLAGEN“ im Zertifikat. „Anhalten“ und Strg+C wirken hier jetzt auch, die Fülldateien
  werden dabei weggeräumt.
- **Weitere Ergebnisse bei vollem Laufwerk:** Auch `fpt dbrecover --out` meldete Erfolg, obwohl die Datei unvollständig war.
  `fpt image create` sagt jetzt, wenn die Metadaten mit der Prüfsumme nicht gespeichert werden konnten, und
  `fpt monitor` warnt, wenn sich der Verlauf nicht schreiben lässt.
- **Dateien retten in der Oberfläche:** War der Platz für temporäre Dateien voll, konnte die Auswahl abgeschnitten werden,
  und es fehlten Dateien. Jetzt kommt eine Fehlermeldung.
- **Angehaltene Löschung fortsetzen:** Eine fortgesetzte Löschung lief zwar vollständig durch, wurde am Ende aber als
  „vom Benutzer abgebrochen“ gemeldet, und es gab kein Zertifikat. Außerdem vergaß fpt Sektoren, die sich vor der
  Unterbrechung nicht überschreiben ließen. Beides ist behoben, und das Zertifikat nennt die tatsächlich gemachte Prüfung.
- **Teillöschung:** Brach sie gleich am Anfang wegen zu vieler defekter Sektoren ab und wurde dann fortgesetzt, hätte fpt
  auch Daten vor dem gewählten Bereich überschrieben. Das ist jetzt ausgeschlossen.
- **Partitionen umbauen:**
  - Strg+C mitten im Verkleinern oder Vergrößern beendete auch das Hilfsprogramm (z. B. resize2fs) und konnte das
    Dateisystem beschädigen. Es läuft jetzt geschützt zu Ende.
  - Anhalten geht jetzt auch beim Umbauen, und zwar nach dem angefangenen Stück. Neu in der Oberfläche:
    **Unterbrochenen Umbau fortsetzen**. Nach einem Stromausfall weist die Übersicht darauf hin.
  - Mit `--no-verify` begonnen und ohne fortgesetzt, meldete fpt falsche Prüfsummen. Ein beschädigtes Journal wird nicht
    mehr überschrieben.
- **FAT32-Sticks mit Umlauten im Namen:** Aus „Büro“ wurde unter Windows Zeichensalat. fpt schreibt und liest solche Namen
  jetzt richtig. Unter Linux ließen sich Partitionen mit so einem Namen außerdem nicht umbauen, auch wenn Windows sie
  formatiert hatte. Das geht jetzt.
- **Laufwerksüberwachung (`fpt monitor`):** Kam eine Warn-E-Mail nicht durch, zum Beispiel ohne Internet, ging die Warnung
  verloren. Jetzt versucht fpt es nach der nächsten Messung noch einmal. „Anhalten“ und Strg+C wirken sofort.
- **PDF-Zertifikate und Berichte:** Ein Firmenlogo mit durchsichtigem Hintergrund bekam einen schwarzen Kasten. Im Titel der
  Datei waren Zeichen wie „–“ falsch.
- **Klonen auf ein kleineres Laufwerk:** Ein Fehler beim Sichern der Partitionstabelle wird jetzt gemeldet.
- **Anleitung ergänzt:** Was tun, wenn „Smart App Control“ in Windows 11 fpt blockiert (Live-Stick oder Einstellung ändern).
  Dazu der Hinweis, dass das Chocolatey-Paket `festplatten-toolkit` heißt und `fpt` dort ein fremdes Programm ist.

## [2.13.1] – 2026-12-25

### Behoben
- **Zurückspielen von VHD- und E01-Images zerstörte das Ziel:** `fpt image restore` schrieb die Containerdatei selbst auf
  das Laufwerk statt ihren Inhalt und meldete trotzdem Erfolg. Die Images sind in Ordnung und lassen sich mit dieser
  Version richtig zurückspielen. Das gilt jetzt auch für VHDX, VMDK, VDI, QCOW2 und DMG. Betroffen war auch „Image
  zurückspielen“ in der Oberfläche; Images mit den Endungen `.img`, `.img.gz` und `.luks` waren es nicht.
- **Unverschlüsselt gesicherte Images eines LUKS-Laufwerks** nannte `fpt image verify` beschädigt, und beim Zurückspielen
  kam der entschlüsselte Inhalt aufs Ziel. Jetzt wird das Laufwerk genau so wiederhergestellt, wie es gesichert wurde.
- `fpt image verify` prüft bei VHD-Images den Inhalt; die Prüfsumme passt damit zu der, die beim Erstellen angezeigt wird.
- **Dateien nach Inhalt suchen (Carving), „Anhalten“ beim Zusammensetzen:** Wer anhielt, während fpt zerstückelte Dateien
  zusammensetzte, bekam „fertig“ gemeldet, die restlichen Dateien fehlten, und Fortsetzen ging nicht mehr. Bei Fotos blieb
  womöglich nur das erste Stück übrig. Jetzt gilt der Lauf als angehalten, und Fortsetzen liefert dasselbe wie ein Lauf
  ohne Pause.
- **macOS, Partitionen umbauen:** Direkt nach dem Vergrößern konnte die Schlusskontrolle mit „Could not find disk“
  abbrechen, weil macOS das Laufwerk gerade neu einlas. Die Daten waren schon verschoben und geprüft. fpt wartet jetzt
  bis zu 20 Sekunden.
- **Versteckter Bereich (HPA) blieb womöglich ungelöscht:** Nach dem Freilegen kennt das Betriebssystem die neue Größe
  erst, wenn das Laufwerk neu angesteckt wird. `fpt wipe` und `fpt clean` löschten bis dahin nur den alten, sichtbaren
  Teil, im Zertifikat stand aber „entfernt“ und „ERFOLGREICH“. Jetzt bricht fpt ab, bevor etwas gelöscht wird, und sagt,
  dass das Laufwerk neu angesteckt werden muss. Betroffen sind nur SATA/ATA-Laufwerke mit HPA, das sind wenige.
- **`fpt clean` nannte ein Laufwerk sauber, dessen HPA sich nicht entfernen ließ.** Das Ergebnis ist jetzt „TEILWEISE“, und
  fpt meldet einen Fehler.
- Im Zertifikat von `fpt clean` standen in anderen Sprachen einige Angaben auf Deutsch.

## [2.13.0] – 2026-12-24

### Neu
- **Verschlüsseln, ohne dass die Dateien verloren gehen** (Oberfläche: voreingestellt, Kommandozeile: `--keep`): fpt
  verschlüsselt ein vorhandenes Laufwerk an Ort und Stelle mit LUKS2, VeraCrypt oder BitLocker und vergleicht danach alles
  mit dem Original. Es geht mit FAT32 und exFAT, unter Linux auch mit NTFS und ext2/3/4 (nicht mit BitLocker). Nach Abbruch
  oder Stromausfall geht es mit „Unterbrochene Verschlüsselung fortsetzen“ bzw. `--resume` weiter.
- **BitLocker auf jedem System anlegen:** fpt richtet BitLocker-Laufwerke, -Sticks und -Container (`.vhd`) jetzt selbst ein,
  auch unter Linux, macOS und Windows Home. Unter Windows Pro, Enterprise und Education gibt es weiterhin den Weg über
  Windows.
- **Verschlüsselung wählbar** (Oberfläche und `--cipher`): bei LUKS2 AES, Serpent, Twofish und Camellia, bei VeraCrypt dazu
  Kaskaden aus zwei oder drei Verfahren, bei BitLocker AES-128 und AES-256 in XTS oder CBC. Unter Linux gehen außer bei
  BitLocker auch die Dateisysteme NTFS und ext4.
- **Verschlüsseltes Laufwerk öffnen, ein Assistent für alles:** Dateien ansehen und auswählen, alles in einen Ordner
  kopieren, im Dateimanager öffnen (Linux: alle Arten, Windows: BitLocker, macOS: FileVault) oder nur das Kennwort prüfen.
  Die Art und die verschlüsselte Partition findet fpt selbst. Neu dazu: `fpt unlock --files`, `--mount`, `--lock` und
  `--remove`.
- **BitLocker To Go und Laufwerke mit 4096-Byte-Sektoren** lassen sich lesen.

### Verbessert
- **Falsches Kennwort:** Die Meldung sagt jetzt klar, woran es liegen kann (Leerzeichen am Rand, Feststelltaste, andere
  Tastatur), und „Noch einmal versuchen“ öffnet dasselbe Laufwerk wieder.
- **VeraCrypt prüfen:** Versteckte Bereiche öffnen rund doppelt so schnell, weil fpt an allen möglichen Stellen
  gleichzeitig rechnet. Ein falsches Kennwort braucht weiterhin bis zu einer Minute, aber nach 2 Sekunden sagt fpt jetzt,
  worauf man wartet.

### Behoben
- **Partitionen umbauen unter Linux:** Selten meldete fpt ein gesundes Dateisystem als beschädigt und brach ab, wenn das
  System im selben Moment mitlas.
- **Partitionen umbauen unter Windows:** Manchmal brach der Umbau mit „Access is denied“ ab, weil Windows eine verschobene
  Partition erst verspätet einband. fpt wartet jetzt darauf und schreibt nötigenfalls noch einmal.
- **Verschlüsselte Laufwerke zeigten in der Oberfläche 0 Dateien**, obwohl das Kennwort stimmte. Auf der Kommandozeile war
  die Liste richtig.
- **VeraCrypt mit unlesbarem Hauptkopf** (defekter Sektor): fpt nimmt jetzt den Sicherungskopf, statt aufzugeben.
- **32-Bit-Systeme:** Beim Durchprobieren vieler VeraCrypt-Kennwörter konnte fpt der Speicher ausgehen. Es braucht dabei
  jetzt weniger als halb so viel.

## [2.12.0] – 2026-12-23

### Neu
- **Verschlüsseln, fertig zum Benutzen:** USB-Stick, Laufwerk, Partition oder Containerdatei sind nach dem Verschlüsseln
  gleich formatiert (exFAT oder FAT32). Zur Wahl stehen VeraCrypt (Windows, macOS, Linux), LUKS2 (Linux), BitLocker
  (Windows Pro/Enterprise/Education, die Daten bleiben erhalten) und APFS (Mac). Auf Wunsch überschreibt fpt dabei alles
  Alte. Bisher ging in der Oberfläche nur LUKS2, und formatieren musste man selbst.
- **Dateien und Ordner als verschlüsselte ZIP** (AES-256), zu öffnen mit 7-Zip, WinRAR, Keka oder fpt. fpt entpackt auch
  AES-ZIP-Dateien anderer Programme.
- **Kennwort zweimal eingeben:** Die Oberfläche prüft neue Kennwörter vor dem Start (Länge, Tippfehler, Leerzeichen am
  Rand).

### Behoben
- **LÖSCHEN zweimal eintippen:** Wer den Dialog mit der Eingabetaste bestätigte, bekam ihn gleich noch einmal, obwohl der
  Auftrag schon lief.
- **VeraCrypt-Container aus fpt gingen im Programm VeraCrypt nicht auf:** VeraCrypt nahm das Kennwort an, das Laufwerk war
  dann aber nicht lesbar („kein erkanntes Dateisystem“). Betroffen sind Container, die fpt bis 2.11.2 angelegt hat. fpt
  selbst und cryptsetup lesen sie weiterhin: Dateien damit herausholen und in einen neuen Container kopieren. **Nicht
  formatieren**, auch wenn Windows es anbietet.
- **VeraCrypt-Laufwerke unter Windows und macOS:** Sticks und Platten, die ganz mit VeraCrypt verschlüsselt sind, konnte
  fpt dort nicht öffnen („The parameter is incorrect“). Containerdateien waren nicht betroffen.
- **Windows, Start aus PowerShell 7:** Funktionen, die Windows PowerShell brauchen, scheitern nicht mehr an falschen
  Modulen.
- **Chocolatey:** Das Paket enthält die Programme jetzt selbst, statt sie beim Installieren nachzuladen, und entfernt beim
  Deinstallieren auch den Eintrag im Startmenü.
- **Datei-Tresor mit verborgenem Ordner** ließ sich aus der Oberfläche nicht anlegen.
- **`fpt encrypt` ersetzt keine vorhandene Datei mehr**, auch keinen älteren Container.
- **Fehler auf GitHub melden:** Schlägt das Verschlüsseln oder Entschlüsseln fehl, steht jetzt die Fehlermeldung im
  Bericht (ohne Namen und Pfade). Bisher fehlte sie, und der Grund war nicht zu erkennen.

## [2.11.2] – 2026-12-23

### Geändert
- **Chocolatey:** Das Paket heißt dort `festplatten-toolkit`, weil der Name `fpt` schon einem anderen Programm gehört.
- **Aktualisieren:** Lehnt GitHub die Abfrage ab, weil zu viele vom selben Internetanschluss kommen, sagt fpt das
  jetzt verständlich. Bei Installation über einen Paketmanager nennt `fpt update --install` den passenden Befehl
  sofort, auch ohne Internet.

### Behoben
- **Oberfläche:** Wer gleich nach dem Start eine Funktion öffnet, während fpt noch die Laufwerke einliest, verliert
  seine Eingaben nicht mehr.

## [2.11.1] – 2026-12-23

### Neu
- **Alles auf GitHub melden:** Unter jedem fertigen Auftrag und unter *Info & Hilfe → Problem melden* gibt es jetzt
  „Auf GitHub melden“. fpt füllt die Meldung aus, man kann sie vorher lesen und ändern. Pfade, Namen, Adressen und
  Seriennummern werden entfernt; bei Befehlen mit Kennwörtern kommt keine Ausgabe hinein.

### Behoben
- **Hardware-Bericht einreichen:** „Auf GitHub einreichen“ öffnet jetzt den normalen Browser, in dem man angemeldet
  ist, statt des eigenen fpt-Fensters. Der Bericht ist kürzer, damit das ausgefüllte Formular auch nach dem Anmelden
  da ist. Das Ergebnis der Gegenprobe geht beim Kürzen nicht mehr verloren. Neu: Knopf „Bericht kopieren“.
- **Einreichen ging nur mit Schreibrecht im Projekt:** Laut GitHub führt die bisherige Adresse bei allen anderen zu
  einer Fehlerseite (404), weil sie eine Markierung setzen wollte. Die setzt jetzt die Vorlage.
- **Alle Browser:** Klappt der eingestellte Standardbrowser unter Linux nicht, nimmt fpt den nächsten vorhandenen
  (Firefox, Chrome, Chromium, Brave, Edge, Vivaldi, Opera …). Die Oberfläche wird jetzt auch mit Firefox und der
  Safari-Technik (WebKit) automatisch getestet.
- **iPhone:** Lange Pfade in Auftragsnamen haben die Seite „Aufträge“ seitlich hinausgeschoben. Sie werden jetzt umbrochen.
- **Android-App:** Der Hinweis auf eine neue Version verschwand, wenn man die App schloss und neu öffnete, und kam
  bis zu sechs Stunden lang nicht wieder. Er bleibt jetzt, bis die App aktualisiert ist.
- **Linux, alte Partitionen nach dem Löschen:** War eine Partition direkt danach noch kurz vom System belegt, blieben
  die alten Partitionen in der Anzeige stehen. fpt versucht das Einlesen der neuen Tabelle jetzt bis zu zwei Sekunden lang.

## [2.11.0] – 2026-12-22

### Neu
- **Neue Übersicht:** sechs Schnellaktionen (Löschen, Retten, Klonen, Sichern, Prüfen, Stick erstellen), alle
  Laufwerke als Tabelle mit Filter, laufende Aufträge mit Restzeit, Empfehlungen, letzte Aktionen und Zertifikate.
  Dazu ein neues dunkles Design in Blau; das helle bleibt wählbar.
- **Belegung je Laufwerk.** Bei verschlüsselten oder unbekannten Dateisystemen steht „unbekannt“, fpt rät nicht.
  Laufwerke, die gerade ausfallen, werden dafür nicht gelesen.
- **SMART-Verlauf:** fpt merkt sich Temperatur und Lebensdauer (höchstens zweimal am Tag, nur auf diesem Rechner)
  und zeigt sie als Kurve.
- **Suche mit Strg+K** über alle Assistenten, Seiten und Laufwerke.
- **Laufwerke werden von selbst erkannt:** Ein an- oder abgestecktes Laufwerk erscheint bzw. verschwindet nach rund
  2 Sekunden, mit Hinweis. Schlafende Platten weckt das nicht auf. „Aktualisieren“ gibt es weiterhin.
- **Warnung, wenn ein Laufwerk schlechter wird:** fpt vergleicht die gespeicherten SMART-Werte und meldet z. B.
  „Lebensdauer 90 % → 78 %“, neue defekte Sektoren oder zunehmende Übertragungsfehler (Kabel) – auch wenn das
  Laufwerk selbst noch „GUT“ meldet.
- **Neue Laufwerksseite:** Zustand, Temperatur, Belegung, Partitionen, SMART-Verlauf, Empfehlungen und alle passenden
  Aktionen auf einer Seite.
- **„Wie geht’s weiter?“ nach einem Auftrag:** z. B. nach dem Löschen „Zertifikat öffnen“, nach dem Klonen „Partition
  vergrößern“, nach dem Sichern „Sicherung prüfen“ – mit einem Klick und schon ausgefüllt.
- **Bedienung ganz ohne Maus und mit Screenreader:** Alles ist mit Tab, Pfeiltasten und Eingabe erreichbar, auch der
  Dateidialog (Anfangsbuchstaben springen, Rücktaste geht hoch). Felder sind mit Beschriftung und Hilfetext verknüpft,
  Dialoge halten den Fokus, Hinweise und Fortschritt werden angesagt. Knöpfe und Texte haben mehr Kontrast.

### Geändert
- **Fertige Programme gibt es nur noch bei den [Releases](https://github.com/FleXIT01/Festplatten/releases/latest),**
  der Ordner `Programm/` ist nicht mehr im Repository. README und Anleitungen haben dafür direkte Download-Knöpfe.
  `Starten-Windows.cmd`, `Starten-Mac.command` und `Starten-Linux.sh` laden das passende Programm beim ersten Mal
  selbst und prüfen die Prüfsumme.

### Sicherheit
- **Windows 7, 8 und 8.1:** fpt weist jetzt deutlich darauf hin, dass es dort keine Sicherheitsupdates mehr gibt. Die
  Fernbedienung über das Netz ist dort gesperrt; über den fpt-Live-Stick geht sie auf demselben Rechner weiterhin.
- Steckt man um, während ein Assistent oder der Löschdialog offen ist, hebt fpt die Auswahl auf. Vorher konnte sie
  auf ein anderes Laufwerk zeigen, das jetzt denselben Namen hat (das Löschen selbst war schon abgesichert).

### Behoben
- **„Freien Speicher überschreiben“ ließ unter Linux auf ext4 einen Rest übrig** (bis zu 2 % der Partition). Dieser
  Teil ist eine Reserve, die das Dateisystem sogar vor root zurückhält. Mit root-Rechten überschreibt fpt sie jetzt
  mit; einzelne 4-KB-Blöcke können bleiben. Bei XFS und btrfs geht das nicht – dort sagt fpt, wie viel nicht
  erreichbar war, und schreibt es ins Zertifikat.
- **Linux: Vor dem Schreiben auf eine Partition schaltete fpt manchmal auch einen fremden Auslagerungsspeicher ab,**
  wenn der Name gleich anfängt (z. B. sda1 und sda10). Beschrieben wurde er nicht.
- **Versteckter Bereich (HPA) hinter USB-Adaptern:** Liefert der Adapter die Größe nur verkürzt, meldet fpt jetzt
  „nicht prüfbar“ statt „nicht vorhanden“.
- **Wurde die Gegenprobe nach dem Löschen abgebrochen, stand im Zertifikat trotzdem „bestanden“.** Jetzt steht dort
  „abgebrochen – kein Ergebnis“. Dasselbe gilt für die Gegenprobe im Hardware-Test.
- **Dateisuche (Carving):** Ließ sich der Bericht am Ende nicht schreiben (z. B. Datenträger voll), sagte fpt nichts
  und löschte die gesicherte Liste der Funde. Jetzt warnt es, und `--resume` holt den Bericht nach.
- Beim Schreddern mit „Datei behalten“ war die Datei danach bis zu 4 KB größer.
- SSDs hatten in der Oberfläche das Symbol eines USB-Sticks.
- Das Löschverfahren „Nullen“ stand beim Bestätigen als „Nullen (1 Durchgang) (1 Durchgang)“ da.
- Bei langen Beschriftungen rutschte das Kästchen in eine eigene Zeile.
- In den Fremdsprachen war die Zeile mit Geschwindigkeit und Restzeit verstümmelt.
- **„Infizierte Platte sicher reinigen“:** Die eingegebene Bezeichnung ging in der Oberfläche verloren; war „Etikett mit
  QR-Code“ angehakt, hieß das Laufwerk danach „true“.
- Die Liste gefundener Dateien sprang bei jedem Häkchen nach oben.
- **macOS:** Eingehängte Abbilder (DMG, IMG) fehlten in der Laufwerksliste, auch mit „Virtuelle Laufwerke“.

## [2.10.1] – 2026-12-22

### Behoben
- **Windows: Beim Erstellen eines Linux-Sticks blieb das geladene Abbild liegen** (mehrere GB im
  Zwischenspeicher), obwohl fpt es danach löschen sollte. Klappt das Löschen einmal nicht, sagt fpt das jetzt.
- **Windows: Schreiben mehrere fpt-Vorgänge gleichzeitig in dieselbe Fallakte oder Zertifikats-Prüfkette,**
  konnte ein Eintrag mit „Zugriff verweigert“ scheitern. fpt wartet jetzt kurz und versucht es noch einmal.
- **fpt lief nach dem Schließen des Fensters bis zu 3 Minuten unsichtbar weiter,** wenn man die Oberfläche in den
  ersten 20 Sekunden wieder geschlossen hat oder der Browser dabei abgestürzt ist. Jetzt endet es nach rund
  10 Sekunden.
- **Eingereichte Hardware-Berichte landeten nie in der Liste der geprüften Hardware.** Die Liste suchte nach
  einem Label, das GitHub bei Einreichungen von außen gar nicht setzt. Jetzt erkennt sie die Berichte am Inhalt.
  Die neun Laufwerke aus dem ersten, von Hand geschriebenen Bericht sind nachgetragen.
- **Anleitung für apt, dnf und zypper:** In README und Anleitung fehlte in der Adresse der Paketquelle
  `/apt` bzw. `/rpm`, die Befehle endeten mit „404 Not Found“. Die Paketquelle selbst war in Ordnung.

### Projekt
- **Automatische Tests laufen wieder:** bei jeder Änderung alle Tests (64 und 32 Bit), alle Zielsysteme und
  alle Assistenten in 7 Sprachen mit echtem Browser; jede Woche der Volltest auf Windows und macOS und das
  Fuzzing aller Parser, auch als 32-Bit-Programm.
- **[CONTRIBUTING.md](CONTRIBUTING.md)** (Deutsch und Englisch) und eine Vorlage für Fehlermeldungen.
- `scripts/schluessel-pruefen.sh` prüft, ob gesicherte Signierschlüssel vollständig sind und passen.
- [VERGLEICH.md](docs/VERGLEICH.md) auf dem Stand von 2.10.0.

## [2.10.0] – 2026-12-21

### Neu
- **F2FS lesen und gelöschte Dateien finden** (Android-Handys, SD-Karten, manche Linux-Rechner):
  vorhandene und gelöschte Dateien mit Namen und Ordner, Inline-Dateien und -Verzeichnisse, große
  Dateien über indirekte Knoten, Zeitstempel samt Erstellzeit. F2FS-komprimierte Dateien (LZ4, Zstd,
  LZO, LZO-RLE) werden entpackt. Gelöschte Dateien findet fpt über ältere Fassungen der Inode-Knoten,
  die F2FS bis zur Wiederverwendung des Segments liegen lässt. Geprüft mit Images, die ein echter
  Linux-Kernel geschrieben hat (Standard und Android-Optionen; `scripts/f2fstest/mkf2fs.sh`). Mit
  fscrypt verschlüsselte Dateien werden erkannt und benannt, aber nicht entschlüsselt.
- LZO-Entpacker versteht jetzt auch LZO-RLE (Linux-Variante mit Null-Läufen).
- **Hardware-RAID-Controller erkennen** (Dell PERC, Broadcom/LSI MegaRAID, HPE Smart Array, Microchip/
  Adaptec, Areca, 3ware, Intel RST): `fpt info` zeigt es an; der Löschplan überschreibt das logische
  Laufwerk vollständig geprüft, sagt ehrlich, was dabei nicht erfasst wird (Parität, Hot Spares,
  Reservebereiche), und nennt die Befehle für den JBOD/HBA-Modus und für SMART der Einzelplatten.
  Mangels Server-Hardware nur mit simulierten Laufwerken geprüft.
- **Windows-Speicherplätze (Storage Spaces) lesen:** fpt findet die Pool-Datenbank auf den
  Mitgliedsplatten und setzt die virtuellen Datenträger zusammen – einfach, Spiegel und Parität; fehlt
  eine Platte, wird sie aus Spiegel bzw. Parität ergänzt. Quelle in allen Befehlen:
  `spaces:PLATTE1+PLATTE2+…#NAME`, Übersicht mit `fpt spaces`. Geprüft mit echten Pools von Windows
  Server 2025. Nicht unterstützt: doppelte Parität; ein Schreib-Cache (Write-Back) wird nicht gelesen –
  was nur dort liegt, fehlt.
- **ReFS 3.x lesen** (Windows Server ab 2016, „Dev Drive“ in Windows 11): Dateien, Ordner, Zeiten,
  zerstückelte und kleine (residente) Dateien. Geprüft mit echten ReFS-3.14-Abbildern von Windows Server
  2025 per Prüfsumme. Gelöschte Dateien findet fpt auf ReFS nicht (ReFS verwendet alte Stände sofort
  wieder) – dafür bleibt „Dateien nach Typ suchen“.
- **Apple Fusion Drive:** fpt liest beide Stufen eines APFS-Fusion-Containers (SSD und Festplatte) als
  ein Laufwerk und sagt deutlich, wenn die Festplatten-Stufe fehlt. Geprüft mit einem echten Fusion
  Drive, das macOS angelegt hat.
- **Zentrale 2.0** (`fpt fleet`): Benutzer mit Rollen (Verwaltung, Techniker, nur lesen) und optionaler
  Code-App als zweitem Faktor, Kunden sauber getrennt, Protokoll aller Änderungen als Hash-Kette,
  dokumentierte REST-Schnittstelle (OpenAPI), Webhooks, Aufträge („Kunde X, 40 Rechner“) mit eigener
  Melde-Adresse, Live-Ansicht laufender Löschungen, Sammel-PDF und JSON-Export.
- **Fünf weitere Sprachen:** Französisch, Italienisch, Spanisch, Niederländisch und Polnisch – für die
  Oberfläche, die Programmausgaben, Zertifikate (Text, HTML, PDF mit polnischen Buchstaben),
  Sammelberichte und Etiketten. Auswahl links unten in der Oberfläche, im Menü (Taste **s**) und im
  Startmenü des Live-Systems; beim ersten Start wird die Sprache des Systems erkannt. Je eine
  Kurzanleitung liegt in `docs/KURZANLEITUNG-xx.md`. Die signierten Zertifikatsdaten bleiben unverändert.
  **Ehrlich:** Die Übersetzungen sind noch nicht von Muttersprachlern gegengelesen – Korrekturen sind
  willkommen (*Info & Hilfe → Problem melden*).
- Automatische Prüfungen melden jeden Text, dem in einer Sprache die Übersetzung fehlt; der Browser-Test
  öffnet alle Assistenten in allen 7 Sprachen.

### Behoben
- Auftragsnamen in der Oberfläche (z. B. „Gelöschte Dateien suchen – Ordner“) blieben in jeder Sprache
  deutsch, auch auf Englisch.
- Zertifikate erschienen immer auf Deutsch, auch bei englischer Oberfläche.

## [2.9.0] – 2026-12-20

### Neu
- **ZFS RAID-Z1, RAID-Z2 und RAID-Z3 lesen** (TrueNAS, Proxmox): alle Dateien, gelöschte Dateien und
  Snapshots wie bisher bei Spiegeln – auch wenn so viele Platten fehlen, wie der Pool Parität hat. Liefert
  eine Platte still falsche Daten, rechnet fpt sie aus der Parität zurück, bis die ZFS-Prüfsumme stimmt.
  Geprüft mit echten OpenZFS-Pools (Z1/Z2/Z3, 512-Byte- und 4K-Sektoren, mit und ohne Kompression).
  Nicht gelesen werden dRAID und Pools nach einer RAID-Z-Erweiterung.
- **SMART-Datenbank je Laufwerksmodell:** fpt kennt die Eigenheiten von Samsung, Crucial/Micron, Intel,
  Kingston, SanDisk/WD, Seagate, WD, HGST, Toshiba, Transcend/ADATA und rechnet z. B. die geschriebenen
  Daten in der richtigen Einheit (bei Kingston und SanDisk bisher 1000-fach zu wenig, bei Intel 65 000-fach).
  Restlebensdauer kommt aus dem richtigen Attribut, die Modellfamilie wird angezeigt.
- **Bekannte Firmware-Fehler werden gemeldet**, z. B. Samsung 980 PRO/990 PRO (Verschleiß, Nur-Lese-Modus),
  840 EVO (langsames Lesen), Crucial m4 (Hänger nach 5184 Stunden), Intel 320 („8MB-Fehler“) – mit der
  Firmware-Version, die es behebt.
- **NVMe-Fehlerprotokoll:** `fpt smart` und die Oberfläche zeigen die letzten Einträge mit verständlicher
  Beschreibung; echte Lese-/Schreibfehler werden mit Block-Nummer hervorgehoben und fließen in die
  Bewertung ein.
- **NVMe-SSDs in USB-Gehäusen:** Bei Gehäusen mit JMicron- (JMS583), ASMedia- (ASM2362/2364, u. a.
  Samsung T7, SanDisk Extreme) oder Realtek-Chip (RTL9210/9220) liest fpt jetzt SMART, Gesundheit,
  Modell, Firmware und Fehlerprotokoll direkt von der SSD – bisher kam über USB nichts. Der Chip wird
  an der USB-Kennung erkannt und in `fpt smart`, der Oberfläche und im Hardware-Bericht angezeigt.
  Über die Chips werden nur lesende Befehle geschickt. Linux und Live-System; unter Windows und
  macOS werden die Chips noch nicht erkannt.
- **Kamera-RAW beim Carving richtig benannt und vollständig:** Gefundene RAW-Fotos heißen jetzt nach
  Hersteller – Canon `.cr2`, Nikon `.nef`, Sony `.arw`/`.sr2`, `.dng`, Pentax `.pef`, Samsung `.srw`,
  Olympus `.orf`, Panasonic `.rw2`, Leica `.rwl`, Epson `.erf`, Hasselblad `.3fr`, Phase One `.iiq`,
  Leaf `.mos`, Mamiya `.mef`, Kodak `.dcr` – statt alle als `.tif`. Die Rohdaten in Unterverzeichnissen
  (Nikon, DNG u. a.) werden jetzt mitgezählt; bisher konnten solche Dateien abgeschnitten sein.
  Olympus- und Panasonic-RAW werden überhaupt erst jetzt gefunden. Auswahl z. B. mit `--types nef`
  oder `--types raw`.
- **Weitere Carving-Typen:** Visio (`.vsd`), Publisher (`.pub`), Windows-Installer (`.msi`) und
  MIDI-Musik (`.mid`), jeweils mit exakter Länge.
- **Mit Paketmanager installieren:** eigene signierte Paketquellen für **apt** (Ubuntu, Debian, Mint) und
  **dnf/zypper** (Fedora, openSUSE), dazu **Homebrew** (macOS, Linux), **Scoop**, **winget**, **Chocolatey**,
  **AUR** (`fpt-bin`) und **Snap**. Jede Veröffentlichung enthält außerdem `.deb`, `.rpm`, Arch- und
  Alpine-Pakete (amd64, arm64, 32 Bit, ARMv7). Die Paketquellen und Beschreibungen werden bei jeder
  Version automatisch aktualisiert. Flatpak gibt es bewusst nicht (dort darf fpt keine Laufwerke öffnen).
- **Aktualisieren erkennt den Paketmanager:** Über apt, dnf, pacman, Homebrew, Scoop, winget, Chocolatey
  oder Snap installiert, verweist `fpt update` auf den passenden Befehl, statt sich selbst zu ersetzen.
- **Tab-Vervollständigung** für bash, zsh, fish und PowerShell (`fpt completion …`) – kennt alle Befehle,
  Unterbefehle und Optionen – und eine **man-Seite** (`man fpt`, `fpt man`).
- **Windows-Programme signiert (vorbereitet):** Mit einem kostenlosen Open-Source-Zertifikat von SignPath
  signiert der Release-Bau die `.exe` – dann keine SmartScreen-Warnung „Unbekannter Herausgeber“ mehr.
- **Hardware-Bericht mit einem Klick einreichen:** Nach `fpt hwtest` (und mit `fpt hwtest submit`) zeigt fpt
  den Bericht an und öffnet das fertig ausgefüllte GitHub-Formular – nur noch absenden. In der Oberfläche
  Knopf *Auf GitHub einreichen* bzw. *Diagnose → Hardware-Bericht einreichen*; im Live-System ein QR-Code.
  Seriennummern werden gekürzt.
- **Gegenprobe bei der Hardware-Prüfung:** Vor der Hardware-Löschung legt fpt echte Test-Fotos ab; danach
  darf die Dateisuche keines mehr finden.
- **Hinweis auf Hardware-RAID-Controller** in der Hardware-Prüfung (Löschbefehle erreichen die Platten nicht).
- **Liste „Geprüfte Hardware“** (`docs/HARDWARE.md`), wird aus den eingereichten Berichten automatisch erzeugt.
- **Signiertes Schreibschutz-Protokoll:** `fpt writeblock` nimmt beim Setzen einen Fingerabdruck und prüft
  mit einem Schreibversuch, dass wirklich abgelehnt wird; `--off` vergleicht und schreibt ein signiertes
  Protokoll „UNVERÄNDERT“/„VERÄNDERT“ (`--full`: Fingerabdruck über das ganze Laufwerk).
- **Sichern & Wiederherstellen (`fpt backup`, Menüpunkt 28, Oberfläche: neue Kategorie „Sichern“).**
  Laufwerke regelmäßig in einen Sicherungsordner sichern – jeder **Stand** ist vollständig, gespeichert
  werden aber nur Blöcke, die es im Ordner noch nicht gibt:
  - **Platzsparend:** Deduplizierung über alle Stände, Kompression, nur belegte Bereiche (NTFS, ext,
    FAT, exFAT; `--all` = alles). Die zweite Sicherung eines Laufwerks braucht meist nur wenige Prozent.
  - **Verschlüsselt auf Wunsch** (`--encrypt` beim ersten Lauf): AES-256-GCM, Schlüssel aus dem Kennwort
    über Argon2id. Ohne Kennwort sind weder Inhalte noch Dateinamen lesbar.
  - **Im laufenden Betrieb:** Unter Windows sichert fpt eingehängte Partitionen über eine Schattenkopie.
  - **Robust:** Jeder Block wird mit seiner Prüfsumme gespeichert und atomar geschrieben, der Stand
    erst ganz am Ende – ein Abbruch hinterlässt keinen halben Stand, der nächste Lauf nutzt alles
    schon Gespeicherte. Lesefehler brechen ab und verweisen auf `fpt rescue`. Eine Sperre verhindert
    zwei gleichzeitige Läufe auf denselben Ordner.
  - **Zeitplan** (`fpt backup schedule add`): täglich, wöchentlich oder stündlich als Systemdienst –
    Windows-Aufgabenplanung, systemd-Timer (sonst cron) oder launchd –, auch ohne Anmeldung. Mit
    Aufbewahrungsregel (z. B. 7 tägliche, 4 wöchentliche, 12 monatliche Stände) und Ergebnis per E-Mail.
  - **Zurückholen:** einzelne Dateien aus einem Stand (`fpt backup files`, auch Gelöschtes), ganzes
    Laufwerk zurückspielen (`fpt backup restore`, auch auf ein etwas kleineres Ziel), Stand als VHDX,
    IMG oder E01 exportieren (`fpt backup export`, z. B. um den alten Rechner in einer VM zu starten).
    Jeder Stand ist direkt als Quelle nutzbar: `sicherung:ORDNER@STAND`.
  - **Prüfen und aufräumen:** `fpt backup check [--full]` liest auf Wunsch jeden Block und prüft ihn
    gegen seine Prüfsumme; `fpt backup prune --keep-…` entfernt alte Stände und gibt den Platz frei.

### Geändert
- Der alte Kurzname `fpt backup create|verify` (= `fpt image`) funktioniert weiter; `image` heißt
  zusätzlich `abbild`.

### Behoben
- `fpt help` zeigte die Befehle der Gruppe „Sichern“ nicht an.

## [2.8.3] – 2026-12-17

### Neu
- **Welches Betriebssystem ist auf einem Laufwerk? (`fpt os GERÄT`, Menüpunkt 27, Oberfläche:
  Diagnose → „Welches Betriebssystem ist drauf?“)** Zeigt je Partition, was installiert ist – ohne
  etwas zu verändern und ohne das Laufwerk einzuhängen:
  - **Windows** mit Version, Edition, Build, Rechnername, Installationsdatum und Architektur – direkt aus
    der Registry gelesen (Windows 11 wird an der Build-Nummer erkannt, weil es sich in der Registry
    weiterhin „Windows 10“ nennt).
  - **Linux** (Distribution aus os-release, auch in btrfs-Subvolumes), mit Rechnername und Kernel;
    eigene /boot-Partitionen.
  - **macOS** (HFS+ und APFS, Version mit Namen wie „Sequoia“ und Build), **Android** (build.prop),
    **ChromeOS**.
  - **EFI-Startpartition** mit ihren Starteinträgen (Windows Boot Manager, Ubuntu, …) und
    **Windows-Wiederherstellung**.
  - **Verschlüsselte Partitionen** werden benannt (BitLocker → Windows, LUKS → Linux, FileVault → macOS);
    mit Kennwort bzw. Wiederherstellungsschlüssel werden sie entsperrt und ebenfalls gelesen.
  - Auch für Images (VHDX, VMDK, E01 …), RAID und `--json`.

### Verbessert
- **Laufwerk klonen: schneller und bricht nicht mehr so leicht ab.**
  - **Mehrere gleichzeitige Lese- und Schreibaufträge** (SSD/NVMe 4, Festplatten 2) mit 8-MiB-Blöcken; die
    Verifikation liest ebenfalls parallel. Unter Windows wird ohne „Write-Through“ geschrieben (gesichert
    wird an den Fortsetzungspunkten und am Ende).
  - **„Nur belegte Bereiche“ ist in der Oberfläche vorausgewählt** – freier Platz wird nicht kopiert.
  - **Kein Ruhezustand während des Klonens** (Linux, Windows, macOS): Bisher konnte der Rechner nach
    einiger Zeit ohne Eingabe einschlafen, die USB-Laufwerke wurden zurückgesetzt und der Auftrag brach ab.
  - **Aussetzer werden wiederholt:** einzelne Lese-/Schreibfehler (z. B. kurzer USB-Aussetzer) brechen nicht
    mehr sofort ab; ist die Quelle abgesteckt, sagt fpt das.
  - **Fortsetzen nach Abbruch:** Derselbe Klonauftrag macht beim nächsten Start dort weiter, wo er
    aufgehört hat (gesichert etwa jedes GiB, Prüfsumme über das ganze Laufwerk bleibt gültig;
    `--resume=false` für einen Neustart).
  - **Partitionstabelle zuletzt:** Die alte Tabelle des Ziels wird zuerst entfernt, die neue ganz am Ende
    geschrieben – Windows bindet während des Kopierens keine halbfertigen Partitionen mehr ein.
  - **Etwas kleineres Ziel** (z. B. 500 statt 512 GB): Passen alle Partitionen, wird bis zum Ende des Ziels
    geklont und die GPT-Sicherungskopie ans neue Ende gelegt; sonst sagt fpt, um wie viel die letzte
    Partition vorher verkleinert werden muss.

## [2.8.2] – 2026-12-15

### Behoben (aus einem externen Code-Review)
- **SCSI/SAS-Sanitize meldete bei unklarem Zustand „fertig“:** Jede Antwort des Laufwerks, die weder „läuft“
  noch „fehlgeschlagen“ war (z. B. kein Medium, Medien- oder Hardwarefehler, ungültige Antwort), galt als
  abgeschlossene Löschung mit 100 %. Jetzt gilt nur eine fehlerfreie Antwort als fertig, „wird bereit“ als
  läuft noch, alles andere bricht mit „Löschung NICHT bestätigt“ ab. Fortschritt wird auch aus
  Descriptor-Sense gelesen.
- **Ungültige Durchgangszahl bei Overwrite-Sanitize** (ATA, NVMe, SCSI, `fpt sanitize --passes`) wurde still
  durch 1 ersetzt. Jetzt Fehlermeldung mit dem erlaubten Bereich.
- **HPA ließ sich nicht entfernen → Löschen lief trotzdem:** Der versteckte Bereich blieb dann ungelöscht,
  obwohl der Plan ihn einschloss. Jetzt Abbruch vor dem ersten Schreibzugriff mit Abhilfe. Wer bewusst ohne
  HPA löscht (`--method zero`), bekommt sie im Zertifikat weiterhin als „AKTIV – versteckt“ ausgewiesen.
- **Löschen mit `--verify none`:** Das Zertifikat sagt jetzt deutlich „OHNE Verifikation“ (im Standard, in
  einer eigenen Zeile und bei der Einstufung), statt das nur im Prüfmodus-Feld zu vermerken.
- **`ParseIdentify`** stürzt bei zu kurzer Eingabe nicht mehr ab.
- **Oberfläche:** „Abbrechen“ und „Aus Liste entfernen“ nehmen nur noch POST an (vorher auch GET).
- Simulator: neue Option `hpalock` (HPA lässt sich nicht entfernen) für Tests.

## [2.8.1] – 2026-12-14

### Behoben
- **Vorschau gefundener Dateien in der Oberfläche:** Bilder, Videos, Ton und PDFs wurden seit der strengeren
  Sicherheitsrichtlinie (CSP) nicht mehr angezeigt – der Browser hat die `blob:`-Adressen blockiert. Jetzt
  erlaubt, Skripte bleiben weiterhin streng beschränkt.
- **„Miniaturen“ bei „Gelöschte Dateien suchen“** blieben leer: Die Anfrage schickte den Zugangsschlüssel
  nicht mit (401). Miniaturen und Vorschau nutzen jetzt dieselbe Anfrage. Der Browser-Test prüft beides.

### Neu
- **Demo-Video:** `scripts/demo/demo.js` nimmt die Oberfläche auf (echter Löschlauf auf simuliertem Stick,
  echte Rettung von einer Demo-Speicherkarte), `scripts/demo/schnitt.sh` macht MP4 und GIF daraus.

## [2.8.0] – 2026-12-14

Partitionen umbauen: verschieben, verkleinern und vergrößern samt Dateisystem – mit Probelauf, Journal
gegen Stromausfall und grafischem Editor. Dazu signierte Veröffentlichungen.

### Neu
- **`fpt part umbau GERÄT NR:start=…,size=… …`**: mehrere Partitionen in einem Durchgang verschieben,
  verkleinern und vergrößern (NTFS, FAT16/FAT32/exFAT, ext2/3/4, btrfs; XFS nur größer; Swap; HFS+/APFS
  unter macOS; Partitionen ohne bekanntes Dateisystem verschieben). fpt plant die Reihenfolge selbst, sodass nichts überschrieben wird;
  `--dry-run` zeigt nur den Plan. Dazu `part move GERÄT NR ZIEL` für eine einzelne Partition.
- **Sicher bei Stromausfall:** Verschieben in Stücken mit Journal und Prüfsumme je Stück;
  `fpt part umbau GERÄT --resume --journal …` setzt genau dort fort. Im Live-System gehört das Journal auf
  einen zweiten USB-Stick (`--journal /dev/sdX`).
- **Probelauf auf einer Zwischenschicht** (Linux, device-mapper-Snapshot): Der ganze Plan läuft zuerst auf
  einer Kopie-beim-Schreiben, alle Dateisysteme werden geprüft, erst dann echt. Vorher prüft fpt jedes
  betroffene Dateisystem und sichert die Partitionstabelle.
- **Assistenten:** `part ausdehnen` („C: vergrößern“, schiebt z. B. die Windows-Wiederherstellung ans Ende),
  `part platz` („Platz für Linux schaffen“), `clone --extend` (auf größere Platte klonen und ausdehnen).
- **Grafischer Partitionseditor** in der Oberfläche (*Partitionen → Partitionen bearbeiten*): Balken ziehen,
  Größe am Griff ändern, Werte in MiB, „Max“; darunter alle Schritte, bevor etwas geschieht; auch in der
  Handy-Ansicht. Neue Karten *C: vergrößern* und *Platz für Linux schaffen*, Klonen mit „danach ausdehnen“.
- **Signierte Veröffentlichungen (Ed25519):** `SHA256SUMS.txt.sig`; Selbst-Aktualisierung und Laden der
  Live-ISO prüfen die Signatur, sobald ein Schlüssel im Programm hinterlegt ist, und verweigern sonst.
  Einrichten einmalig mit `scripts/update-key.sh` (GitHub-Secret `FPT_UPDATE_KEY`).
- **Live-System:** resize2fs, e2fsck, ntfsresize, xfs_growfs, xfs_repair, btrfs, fsck.fat, fsck.exfat,
  mkswap, dmsetup und das Modul dm_snapshot an Bord.
- **FAT16/FAT32/exFAT selbst verkleinern und vergrößern** – eigener Code, ohne fremde Werkzeuge, auf jedem
  System: belegte Cluster werden umgesetzt, FAT bzw. Belegungsbitmap wachsen mit, Verzeichniseinträge und
  Prüfsummen werden angepasst; beschädigte Dateisysteme werden vor dem ersten Schreiben abgelehnt.
- **Umbau direkt unter Windows:** Verschieben und FAT/exFAT erledigt fpt auf dem gesperrten Laufwerk, NTFS
  verkleinert/vergrößert Windows selbst (Resize-Partition), geprüft wird mit Repair-Volume. Reine
  NTFS-Größenänderungen (z. B. C: vergrößern) laufen im laufenden Betrieb.
- **Umbau direkt unter macOS:** HFS+ und APFS über diskutil (resizeVolume, apfs resizeContainer,
  verifyVolume), Verschieben und FAT/exFAT macht fpt.
- **Prüfläufe auf GitHub:** Windows legt NTFS-, FAT32- und exFAT-Partitionen an, fpt baut sie unter Linux
  und direkt unter Windows um, Windows prüft mit `chkdsk` und vergleicht jede Datei; dasselbe unter macOS mit
  HFS+, FAT32, APFS und `diskutil verifyVolume`.

### Geändert
- Partitionstypen erscheinen in der englischen Oberfläche englisch.
- Reicht der Platz für die Schattenkopie des Probelaufs nicht, sagt fpt das deutlich (das Laufwerk bleibt
  dabei unberührt) und baut nach der Vorabprüfung der Dateisysteme trotzdem um; `--probe ja` verlangt den
  vollständigen Probelauf. Der Platzbedarf wird realistisch geschätzt statt mit der Obergrenze.

### Behoben
- **Live-System auf neueren Kerneln:** Mit den Umbau-Werkzeugen wurde der initrd so groß, dass ihn neuere
  Kernel (Wurzel auf nullfs) nicht mehr vollständig entpackt hätten („Initramfs unpacking failed: write
  error“) – es hätten u. a. der iPhone-Dienst, WLAN-Teile und die Neustart-Funktion gefehlt. Das
  Live-System und der Netzwerkstart der Zentrale geben dem RAM-Dateisystem jetzt ausreichend Platz.
  Veröffentlichte Versionen bis 2.7.3 sind nicht betroffen (in der VM geprüft).

## [2.7.3] – 2026-12-13

Diagnose zum Mitschicken (Live-System, Oberfläche, Handy), Prüfliste für echte Geräte und ein aktueller
Vergleich mit Profi-Software.

### Neu
- **Diagnose speichern** für Fehlermeldungen (Live-System: Menü 26 → zweiter USB-Stick; Oberfläche:
  *Info & Hilfe → Problem melden*; `fpt support [ZIEL]`): ZIP mit Zusammenfassung in ganzen Sätzen,
  Netzwerkkarten mit Treiber und Zustand, Standard-Gateway und Namensserver, PCI- und USB-Geräten mit Kennung
  und Treiber (fehlende Treiber markiert), Kernel-Meldungen (auffällige zuerst), geladenen Modulen, Boot-Modus
  und Secure Boot, Laufwerken und Einstellungen. Kennwörter, Schlüssel und Melde-Adressen – auch in den
  Startparametern – erscheinen nur mit ihrer Länge, MAC-Adressen und Dateiinhalte gar nicht. Ziel: Datei,
  Ordner (Name mit Rechner und Zeit) oder unter Linux ein USB-Stick, der dafür kurz eingehängt wird. In der
  Oberfläche speichert fpt lokal in *Downloads*; über die Fernbedienung (auch die Android-App) wird die Datei
  aufs Handy heruntergeladen – mit jeder Rechtestufe, damit auch „nur ansehen“ ein Problem melden kann.
  Ersetzt das bisherige, kleinere Support-Paket.
- **Prüfliste für echte Geräte** ([docs/PRUEFLISTE.md](docs/PRUEFLISTE.md)): Live-Stick (UEFI, Secure Boot,
  BIOS), Netzwerk, WLAN, Android- und iPhone-Tethering, Handy-Fernbedienung, Android-App, PC und Laufwerke –
  jeweils mit erwartetem Ergebnis zum Abhaken.

### Geändert
- [Vergleich mit Profi-Software](docs/VERGLEICH.md) auf den aktuellen Stand gebracht (erledigte Punkte,
  neue Lücken wie der Play-Protect-Fehlalarm, Reihenfolge bis 2.8.0).

### Geprüft
- Live-System in der VM: Menü 26 legt die Diagnose auf einen FAT32-Stick, hängt ihn aus; Inhalt vollständig,
  Netzwerkkarte mit Treiber erkannt, Melde-Schlüssel aus den Startparametern nicht enthalten
  (`scripts/livediag-test.py`). Browser-Test: Speichern lokal, Download über die Fernbedienung, ohne
  Zugangsschlüssel gesperrt.

## [2.7.2] – 2026-12-11

fpt-Live-Stick aktualisieren statt neu erstellen, Snapshot-Ketten mit Basis in einem anderen Ordner,
Sicherheitsüberarbeitung nach einem externen Review (jeder Fund nachgestellt, behoben und mit Test belegt)
und neue Fuzz-Tests für alles, was Daten aus dem Netz oder aus fremden Dateien liest.

### Neu
- **fpt-Live-Stick aktualisieren** (Oberfläche „USB & Start“, Menü 13 → 7, `fpt usb update [GERÄT]`):
  erkennt einen angesteckten fpt-Live-Stick samt Version, holt die neueste `fpt-live.iso` (Prüfsumme),
  schreibt nur geänderte Bereiche (Startbereich zuletzt) und prüft alles per SHA-256 nach – ohne
  Neuformatieren, Daten hinter dem ISO-Bereich bleiben erhalten. Andere Sticks werden nicht angetastet.
  Geht auch **im Live-System für den eigenen Startstick**; die neue Version gilt ab dem nächsten Start.
  Live-Sticks tragen ab jetzt ihre Version ein (`boot/fpt-live.id`); ältere werden als „älter“ erkannt.
- **`--basis DATEI`** (auch `FPT_BASIS`, in der Oberfläche ein Feld bei Snapshot-Images): Basis einer
  VHD/VHDX/VMDK/QCOW2-Kette ausdrücklich angeben, wenn sie nicht neben dem Image liegt – auch umbenannt.

### Sicherheit
- **Wiederherstellen:** Dateinamen aus dem Dateisystem (`../`, absolute Pfade, Windows-Pfade) können den
  Ausgabeordner nicht mehr verlassen.
- **Virtuelle Platten:** Extent- und Basisdateien (VMDK, QCOW2, VHD/VHDX) werden nur noch neben dem Image
  gesucht – ein manipuliertes Image kann weder `/dev/sda` noch fremde Dateien einbinden. Liegt die Basis
  woanders, nennt fpt das klar.
- **Speicher:** Tabellen aus Image-Headern (QCOW2, VDI, VHD, VMDK, Ex01, DMG) und das USN-Journal
  werden erst nach Größenprüfung angelegt; winzige Dateien können keinen riesigen Speicher anfordern.
- **Rechtestufen der Oberfläche:** `--bodyfile`, `--timeline`, `--timeline-html` und jede andere
  Ausgabe auf ein Laufwerk brauchen die Stufe „alles“; Berichte/Exporte prüfen das zusätzlich beim Schreiben.
- **Oberfläche:** keine Inline-Skripte mehr (strenge CSP) – eingeschleustes HTML wird nicht ausgeführt.
  Zertifikatsdateien nur aus Zertifikatsordnern, HTML-Zertifikate in einer Sandbox.
- **Updates:** nur über https (auch Weiterleitungen); `config set update-url` lehnt http ab.
- **Zentrale:** Netzwerkstart und Melde-Adresse enthalten nur noch einen Melde-Schlüssel, der
  ausschließlich Meldungen erlaubt – nicht mehr den Hauptschlüssel der Übersicht.
- **Löschen fortsetzen:** Die Fortsetzungsdatei ist mit HMAC geschützt; ein veränderter Stand wird verworfen.
- Zugangsschlüssel-Vergleich in konstanter Zeit, VeraCrypt-Container mit Rechten 0600,
  Doku-Hinweis zu `FPT_KEY` (Shell-Historie, `/proc`).

- **CSV-Exporte** (Zertifikate, Zentrale, Datenbank-Rettung, Vorschaubilder): Zellen, die mit `=`, `+`,
  `-` oder `@` beginnen, werden entschärft – eine manipulierte Seriennummer oder ein Dateiname kann in
  Excel/LibreOffice keine Formel mehr ausführen.

### Behoben
- Absturz beim Lesen manipulierter EXIF-Daten in der 32-Bit-Fassung (gefunden vom neuen Fuzz-Test).
- **Netzwerk-Rettung:** Eine zu kurze Antwort des Servers galt als vollständig gelesen – fehlende Bytes
  wurden still als Nullen weitergegeben. Jetzt wird erneut angefragt bzw. ein Fehler gemeldet. Ungültige
  Laufwerksdaten des Servers (negative Größe, unsinnige Sektorgröße) werden abgelehnt.
- **SQLite-Rettung:** Absturz bei manipulierten Datensätzen in der 32-Bit-Fassung (gefunden vom Fuzz-Test).
- **Netzwerkstart (TFTP):** ungewöhnliche Dateinamen werden einheitlich behandelt (gefunden vom Fuzz-Test).
- **Oberfläche:** „Live-Stick erstellen“, „Linux-Stick“ und „Stick zurücksetzen“ reservieren ihr Ziel –
  zwei Aufträge konnten bisher gleichzeitig auf denselben Stick schreiben.

### Intern
- Neue Fuzz-Tests: Netzwerk-Rettung (Server und Client), Zentrale (Meldungen, gespeicherte Felder in
  HTML/CSV, TFTP), Zertifikate, Zeitstempel, SQLite-Rettung, Tresor, Schlüsselsuche, CSV – jeweils auch
  als 32-Bit-Programm.
- Alle 64-Bit-Zähler auf `atomic.Int64`; ein Test verhindert die alte, auf 32 Bit absturzgefährdete Form.
- `scripts/liveupdate-test.py`: Aktualisieren des eigenen Startsticks im Live-System in der VM.

## [2.7.1] – 2026-12-09

Bedienung am Handy: eigene Handy-Ansicht, Web-App und Android-App „fpt Fernbedienung“, die sich wie das
PC-Programm mit einem Tipp aktualisiert. Fußleiste am PC wieder aufgeräumt.

### Neu
- **Android-App „fpt Fernbedienung“** (`fpt-fernbedienung.apk` im Release): QR-Code der Fernbedienung in
  der App scannen (oder Link aus der Kamera-App bzw. „Teilen“ öffnen) – die Oberfläche läuft im Vollbild.
  Keine Zertifikatswarnung mehr: Der QR-Code enthält ein Kennwort des Schlüssels (`k=`), die App prüft den
  Rechner damit und verbindet bei falschem Schlüssel nicht. Zuletzt verbundene Rechner, verständliche
  Meldungen bei abgelaufenem Zugang oder fehlendem Netz, Zertifikate und CSV landen in `Downloads/fpt`.
  **Aktualisieren wie am PC:** Die App findet neue Versionen selbst, lädt sie, prüft die Prüfsumme aus
  `SHA256SUMS.txt` und übergibt sie mit einem Tipp dem Android-Installer. Getestet im Android-Emulator.
- **Eigene Handy-Ansicht der Oberfläche:** Leiste oben, Tabs unten (Übersicht, Löschen, Retten, Aufträge,
  Mehr), Menü als Schublade, alles einspaltig mit großen Tippflächen; Eingabefelder lösen am iPhone keinen
  Zoom aus, Dialoge kommen von unten. Am PC bleibt alles wie gehabt.
- **Web-App:** Im Browser „Zum Startbildschirm hinzufügen“ (iPhone: Teilen → „Zum Home-Bildschirm“) – fpt
  öffnet dann im Vollbild mit eigenem Symbol. Nach einem Neustart von fpt erklärt eine Seite, dass der
  QR-Code neu gescannt werden muss (statt eines Fehlertexts).

### Behoben
- **Fußleiste links am PC:** „Neustart“ und „Ausschalten“ (nur fürs Live-System gedacht) wurden auch am
  normalen PC angezeigt, die fünf Knöpfe lagen übereinander. Jetzt am PC nur Darstellung, Sprache und
  Beenden; im Live-System alle fünf sauber in zwei Zeilen.
- **Fernbedienung:** Der Schlüssel bleibt während einer Sitzung gleich, auch wenn später eine neue
  Netzwerkadresse dazukommt – die App muss nicht neu verbinden.

## [2.7.0] – 2026-12-09

Linux-Installationssticks für PC und ARM (aktuelle Version, geprüft, richtig formatiert, Startfähigkeit
kontrolliert), Live-System mit WLAN, mehr Netzwerktreibern, Neustart und schnellerem Start, iPhone als
Netzwerk, Sprache und Darstellung bleiben erhalten.

### Neu
- **Linux-Sticks für PC und ARM:** „USB & Start → Linux-Stick erstellen“ bzw. `fpt usb linux NAME GERÄT`
  (Liste: `fpt usb linux liste`). Für PCs Ubuntu (Desktop/Server, LTS), Kubuntu, Xubuntu, Linux Mint, Debian
  (Netzinstallation, Live GNOME/KDE), Fedora Workstation, openSUSE Tumbleweed, Arch, Alpine, Kali (Installer); für ARM
  Raspberry Pi OS (64 und 32 Bit, Desktop und Lite), Ubuntu für Raspberry Pi, Ubuntu/Debian/openSUSE/Alpine/
  Kali für ARM-Rechner mit UEFI, Fedora Workstation (ARM), Alpine für Raspberry Pi. fpt ermittelt die aktuelle
  Version auf der offiziellen Seite (keine Versionsnummern im Programm), prüft die offizielle SHA-256, setzt
  abgebrochene Downloads fort und lädt bei Bedarf ohne Zwischendatei direkt auf den Stick (`--direkt`, im
  Live-System automatisch).
- **Richtig formatiert:** Vor dem Schreiben wird die GPT-Sicherung einer früheren Nutzung am Stick-Ende
  gelöscht (sonst melden Firmware und Windows eine beschädigte Partitionstabelle), danach 1 MiB hinter dem
  Abbild; anschließend wird der ganze Stick zurückgelesen und verglichen. Dateisammlungen (Alpine für
  Raspberry Pi) kommen auf eine MBR-/FAT32-Partition.
- **Startfähigkeit wird kontrolliert:** Nach dem Schreiben liest fpt den Stick zurück und sucht die
  Startdateien für das Zielgerät – UEFI-Startdatei der richtigen Architektur (`BOOTX64.EFI`/`BOOTAA64.EFI`,
  auch in der EFI-Partition von Hybrid-ISOs), BIOS-Startcode, Raspberry-Pi-Firmware (`config.txt`,
  `start*.elf` bzw. `kernel*.img`). Fehlt etwas, meldet fpt einen Fehler statt „fertig“.
- **Stick wieder normal nutzbar machen:** `fpt usb reset GERÄT` bzw. der gleichnamige Assistent – alte Reste
  am Anfang und Ende weg, eine FAT32-Partition über den ganzen Stick.
- **Gepackte Abbilder beim Schreiben entpacken:** `.img.xz`, `.zst`, `.bz2` (zusätzlich zu `.gz`) – für
  `usb write`, `usb linux` und `image restore`, auch größer als der Arbeitsspeicher (neue streamende xz- und
  zstd-Entpacker, gegen xz-utils und zstd getestet und gefuzzt).
- **iPhone als Netzwerk im Live-System:** Treiber `ipheth` und der Kopplungsdienst `usbmuxd` sind dabei.
  iPhone per USB anstecken, „Persönlicher Hotspot“ einschalten und „Vertrauen“ tippen – dann bekommt das
  Live-System eine Adresse und die Handy-Fernbedienung funktioniert auch ohne Netzwerkkabel (bisher nur
  Android). In der VM geprüft; mit einem echten iPhone noch nicht.

- **WLAN im Live-System:** Menüpunkt 25 bzw. `fpt netz wlan [NAME]` – Netze suchen, Passwort eingeben
  (WPA2, WPA3, offen), Adresse holen. Treiber und Firmware für Intel, Realtek, MediaTek, Qualcomm/Atheros
  und Broadcom. Die Fernbedienung bietet die WLAN-Verbindung an, wenn noch kein Netz da ist.
- **Netzwerk-Diagnose:** `fpt netz` (Menüpunkt 25) zeigt jede Karte mit Treiber, Kabel-Zustand und Adresse
  sowie Karten ohne passenden Treiber (mit PCI-Kennung). Die Fernbedienung zeigt sie statt eines
  Pauschalhinweises.
- **Neustart und Ausschalten im Live-System:** Menü `n`/`a`, Knöpfe in der Oberfläche (auch am Handy, nur
  mit Rechtestufe „alles“), `fpt neustart` / `fpt ausschalten`; laufende Aufträge werden vorher sauber
  abgebrochen.

### Verbessert
- **Live-System startet schneller:** Das Startabbild ist mit zstd statt gzip gepackt, RAID- und WLAN-Treiber
  samt Firmware werden erst nach dem Menü im Hintergrund entpackt und geladen, die Fernbedienung wartet nicht
  mehr bis zu 30 Sekunden aufs Netz, und eine feste Pause beim Start entfällt.
- **Prüfung im echten Live-System:** Neuer VM-Test (`scripts/livetest.py`, Teil von `scripts/check.sh`)
  startet die Fernbedienung ohne Netz, steckt die Netzwerkkarte erst danach an und prüft Hinweis, Adresse,
  Erreichbarkeit und den iPhone-Dienst, verbindet sich mit einem simulierten WPA2-WLAN, prüft Treiber und
  Firmware und den Neustart. Ein Workflow „Linux-Quellen prüfen“ löst alle Distributionen gegen
  die echten Server auf und schreibt zwei davon wirklich auf einen Stick.

### Behoben
- **Live-System: Netzwerkkabel ohne Verbindung:** Für viele Realtek-Netzwerkchips (RTL8125/8126 und neuere
  RTL8168/8111) fehlte der zugehörige PHY-Treiber, außerdem fehlte die Firmware der Netzwerkkarten – das
  Kabel steckte, aber es kam keine Verbindung zustande, und die Fernbedienung meldete „keine
  Netzwerkadresse“. Jetzt sind PHY-Treiber, Firmware und zahlreiche weitere Ethernet- und USB-Netzwerktreiber
  dabei.
- **Live-System: „reboot“ tat nichts:** Ohne `-f` schickten `reboot`/`poweroff` nur ein Signal an das
  Startskript, das darauf nicht reagierte; nur `poweroff -f` ging. Jetzt funktionieren beide direkt.
- **Sprache und Hell/Dunkel nach Neustart vergessen:** Wie bei der Fallakte lagen beide Einstellungen nur im
  Browser-Speicher des (bei jedem Start neuen) Ports – wer auf Englisch umgestellt hatte, sah nach dem nächsten
  Start wieder Deutsch. fpt speichert sie jetzt selbst und liefert sie gleich mit der Seite aus. Wird fpt mit
  `--lang en` gestartet (z. B. Live-System auf Englisch), ist auch die Oberfläche englisch.
- **Langsame Seiten überschrieben die inzwischen geöffnete Seite:** Laufwerksdetails, SMART-Werte,
  Zertifikatsliste und Fehlermeldungen landeten nach dem Nachladen auch dann im Fenster, wenn man schon
  weitergeklickt hatte (z. B. SMART-Werte von Laufwerk A im Kasten von Laufwerk B). Jetzt zeichnet nur noch die
  Seite, die gerade offen ist.
- **`sha256sum -c SHA256SUMS.txt` meldete „FAILED“:** Die Prüfsummenliste der Veröffentlichung enthielt einen
  Eintrag für sich selbst, der nie stimmen kann. Die Programmdateien waren nicht betroffen. Ab der nächsten
  Veröffentlichung fehlt dieser Eintrag.

## [2.6.1] – 2026-12-08

Fehlerbehebungen für die Oberfläche: Fallakte und Handy-Fernbedienung.

### Behoben
- **Fallakte in der Oberfläche nach Neustart „verschwunden“:** Die Oberfläche läuft bei jedem Start auf einem
  neuen Port, die aktive Fallakte lag aber nur im Browser-Speicher dieses Ports. *Prüfen und Bericht* (ebenso
  Beweismittel, Übergabe, Vermerk, Abschließen) zeigte dann eine leere Karte und nach *Starten* nur „Keine
  Fallakte aktiv“. Jetzt speichert fpt die aktive Fallakte selbst, und diese Assistenten haben ein Feld
  *Ordner der Fallakte* – vorbelegt mit der aktiven Akte, sonst direkt auswählbar. Ein Ordner ohne
  `fall.json` wird vor dem Start gemeldet.
- **Oberfläche sprang zurück zur Übersicht:** Wer gleich nach dem Start eine Aufgabe öffnete, während die
  Laufwerke noch gelesen wurden, sah danach wieder die Übersicht. Jetzt bleibt die geöffnete Seite stehen.
- **Fernbedienung per Handy: „Seite nicht erreichbar“ (127.0.0.1):** Hatte der Rechner beim Start der
  Fernbedienung noch keine Netzwerkadresse (Kabel oder USB-Tethering erst danach, DHCP langsam), stand
  `https://127.0.0.1:8444` im QR-Code – am Handy ist das das Handy selbst. Jetzt zeigt fpt dann einen Hinweis
  (Kabel anstecken oder USB-Tethering einschalten), erkennt neue Adressen laufend und zeigt dafür den
  QR-Code; die Adresse wird erlaubt und ins Zertifikat aufgenommen.

## [2.6.0] – 2026-12-08

Schwerpunkt Datenrettung in der Tiefe und Selbst-Aktualisierung: fpt aktualisiert sich ab jetzt selbst
(von 2.5.x einmal von Hand laden), liest ZFS-Pools, setzt zerstückelte Dateien zusammen, rettet beschädigte
Dateien teilweise, wertet Datei-Slack aus, zeigt eine Datenkarte des Datenträgers und kennzeichnet jede
gerettete Datei als Original, rekonstruiert oder Hypothese.

### Behoben
- **„Auf neue Version …“ in der Oberfläche öffnete nur ein Fenster mit Rohdaten (JSON):** Der Link zeigte auf
  die Programmierschnittstelle von GitHub statt auf die Seite der Veröffentlichung. Jetzt führt er zur
  Veröffentlichungsseite.
### Neu
- **fpt aktualisiert sich selbst** – in der Oberfläche mit *Jetzt aktualisieren* (Info & Hilfe → Version &
  Aktualisierung), auf der Kommandozeile mit `fpt update --install`. fpt wählt die passende Datei (Windows/
  Linux/macOS, Prozessor, Oberflächen- oder Konsolenfassung, Fassung für ältere Systeme, macOS-App →
  Universal), prüft sie gegen `SHA256SUMS.txt`, startet sie probeweise (`version` muss die neue Nummer melden)
  und ersetzt erst dann das Programm. Bei falscher Prüfsumme, falscher Version oder fehlendem Schreibrecht
  bleibt die alte Fassung unverändert und die Oberfläche nennt den Grund samt Link zur Download-Seite.
  Danach startet die Oberfläche neu – gleiches Fenster, gleicher Zugang, die Seite lädt die neue Fassung von
  selbst. Unter Windows wird die laufende Datei beiseite gelegt und beim nächsten Start aufgeräumt.
  Bewiesen: Browser-Test im echten Chromium (2.5.1 → 99.0.0 über einen Test-Server: geladen, geprüft,
  ersetzt, neu gestartet, gleiche Prozessnummer, kein Neuladen in Schleife) und gegen das echte GitHub
  (2.5.0 → 2.5.1, Prüfsumme gleich der veröffentlichten). Hinweis: Wer noch 2.5.1 oder älter hat, lädt
  einmal von Hand – ab dieser Fassung geht es von selbst.
- **ZFS lesen (TrueNAS, Proxmox, FreeBSD, Ubuntu) – ohne ZFS-Treiber, nur lesend:** `fpt undelete` und alle
  Rettungswege öffnen jetzt ZFS-Pools aus Einzelplatte, Spiegel oder Stripe (weitere Mitglieder werden
  automatisch gesucht, bei Images `--member`). Alle Datasets und zvols, Kompression lz4/lzjb/gzip/zle/zstd,
  eingebettete Blöcke, Gang-Blöcke, große Dnodes, System-Attribute, alte Pools (Version 23). **Gelöschte
  Dateien und frühere Versionen** kommen aus Snapshots und älteren Transaktionsständen; jeder Block wird per
  ZFS-Prüfsumme bestätigt (fletcher2/4, SHA-256, SHA-512/256), beim Spiegel wird die richtige Kopie gewählt.
  RAID-Z und verschlüsselte Datasets werden klar gemeldet, nicht gelesen. Geprüft an echten Pools aus
  zfs-fuse und OpenZFS 2.2 (Linux-Kernel): alle Dateien bitgenau, Spiegel mit zerstörter Platte vollständig.
- **Datei-Slack auswerten (`fpt slack`):** Hinter dem Ende jeder Datei bleibt der Rest ihres letzten
  Clusters ungenutzt und enthält oft Reste gelöschter, längst überschriebener Dateien, die weder undelete
  noch Carving finden. fpt liest diesen Slack für alle vorhandenen Dateien (NTFS, FAT, exFAT, ext2/3/4),
  zeigt Text (auch UTF-16) und Art der Daten, erkennt Dateianfänge und legt Bericht (CSV), Textfunde,
  alle Slack-Inhalte und Bruchstücke ab. In der Oberfläche *Daten retten → Datei-Slack auswerten*.
  Geprüft an echten Abbildern (mkfs.vfat/mtools, mkfs.ntfs/ntfscp, mkfs.ext4) und an der Speicherkarte
  einer Canon-Kamera aus dem NPS-Testkorpus (12 von 34 Fotos mit Resten früherer Bilddaten).
- **Datenkarte (`fpt datamap`): was liegt wo auf dem Datenträger?** Ordnet jeden 64-KiB-Block ohne
  Dateisystem einer Art zu – Nullen, gelöschter Flash, Muster, Text, Binärdaten, komprimiert (Fotos, Videos,
  ZIP/Office), zufällig/verschlüsselt, nicht lesbar – über Entropie und χ²-Test. Zeigt Anteile und die größten
  Bereiche; `--html` schreibt eine Karte mit Legende (Position beim Zeigen mit der Maus), `--png`/`--csv`
  Bild bzw. Bereichsliste, `--quick` eine Stichprobe (1 TB in rund 10 s). In der Oberfläche *Daten retten →
  Datenkarte*, die Karte erscheint direkt im Auftrag. Gemessen an echten Daten: 97–100 % richtig je Art;
  xz/7z ist von Verschlüsseltem nicht unterscheidbar und wird ehrlich als „zufällig/verschlüsselt“ geführt.
- **Teilrettung beschädigter Dateien (`fpt repair`): nur das Kaputte wird ersetzt, alles andere bleibt
  bitgenau.** JPEG mit Neustartmarken: jeder Abschnitt wird einzeln geprüft, nur beschädigte werden grau;
  JPEG ohne Marken: alles bis zum ersten defekten Bildblock bleibt, der Rest wird grau aufgefüllt. PNG:
  einzelne gekippte Bits werden über die CRC-32 zurückgerechnet (bitgenau). **ZIP und Office-Dateien**
  (docx, xlsx, pptx, odt, jar, apk, epub) neu: alle Einträge mit stimmender CRC-32 kommen in ein neues
  Archiv – auch ohne zentrales Verzeichnis –, bei ungepackten Einträgen wird ein gekipptes Bit korrigiert,
  kaputte werden namentlich gemeldet. Gegengeprüft mit `unzip -t`, ImageMagick und Pillow.
- **Carving setzt zerstückelte Dateien wieder zusammen – ohne Dateisystem und ohne KI.** Auf vollen
  Datenträgern liegen Dateien oft in mehreren Bruchstücken; am Stück gelesen sind sie kaputt. Jetzt setzt
  `fpt carve` sie von selbst zusammen: **Videos (MP4/MOV, H.264/H.265)** über das Inhaltsverzeichnis der
  Datei (Lage und Größe jedes Bildes), **ZIP und Office-Dateien** (docx, xlsx, pptx, odt, jar, apk, epub)
  über das zentrale Verzeichnis und die CRC-32 jedes Eintrags, **JPEG-Fotos** über die Huffman-Daten,
  die genaue Zahl der Bildblöcke und die Neustartmarken. Bruchstückgrenzen liegen an Clustergrenzen; ist
  das Dateisystem noch erkennbar (FAT, exFAT, NTFS, ext), nimmt fpt dessen Clustergröße. Auch Dateien,
  die über das Ende des Datenträgers hinaus weiter vorne fortgesetzt sind, und Bruchstücke von nur 4 KiB.
  Bewiesen an echten FAT32-Abbildern (mkfs.vfat, Dateien voll geschrieben, jede zweite gelöscht, Testdateien
  hineinkopiert und gelöscht): 6 von 6 bitgenau (Lücken mit Text/Nullen) bzw. 5 von 6 plus eine als
  Hypothese gekennzeichnete (Lücken mit Zufallsdaten) – vorher 1 von 6. Abschaltbar mit `--no-fragments`.
- **Herkunft jeder geretteten Datei: Original, rekonstruiert oder Hypothese.** Bericht
  (`fpt-carve-bericht.csv`, Spalten `klasse` und `nachweis`), Zusammenfassung und Kundenbericht
  (`fpt rescue-report`) zeigen, ob eine Datei unverändert am Stück gefunden wurde, zusammengesetzt bzw.
  repariert und durch eine Prüfung belegt ist (Dekoder, Prüfsumme, Inhaltsverzeichnis) – oder nur
  plausibel ist; dann nennt der Nachweis die unsicheren Stellen.


## [2.5.1] – 2026-12-07

Schwerpunkt Datenrettung: Carving um ein Vielfaches schneller und fortsetzbar, neue Rettung über
Vorschaubilder (hilft auch, wenn die Fotos selbst schon überschrieben sind), fpt-Live-Stick ohne
Vorbereitung direkt aus der Oberfläche.

### Schneller
- **Carving („Dateien per Signatur suchen“) um ein Vielfaches schneller, v. a. an USB-Sticks:** Bei Laufwerken
  liest fpt ohne Zwischenspeicher des Betriebssystems, jeder Lesezugriff kostet am USB-Stick einige
  Millisekunden. Die Längenbestimmung las aber in winzigen Stücken – eine MP3-Datei kostete rund 10 000
  Zugriffe zu 4 Byte –, jede gefundene Datei wurde zweimal gelesen, und ein PDF las bis zum nächsten PDF weiter
  (bis 2 GiB je PDF). Jetzt: Lesepuffer für Längenbestimmung, Prüfung und Herausschreiben (32 MiB, liest in
  großen Stücken, nutzt den gerade durchsuchten Block mit), Blöcke innerhalb einer schon gefundenen Datei
  (z. B. Video) werden nicht ein zweites Mal gelesen, das PDF-Ende ist das erste `%%EOF` ohne nachfolgende
  Aktualisierung, und die Bildprüfung („heil/beschädigt“) läuft parallel auf bis zu 4 Kernen. Gemessen an einem
  2-GiB-Abbild mit Fotos, MP3, PDF, Office und Videos als Blockgerät: Lesezugriffe 413 345 → 1 789, gelesene
  Menge 2,9 → 1,05 × Laufwerksgröße, Dauer 29 s → 7,5 s; hochgerechnet auf einen USB-Stick (0,5 ms je Zugriff,
  30 MB/s) 7 min 19 s → 1 min 23 s je 2 GiB, also 64 GB in gut 40 statt rund 4 Stunden (bei langsamerem
  Zugriff wie unter Windows entsprechend mehr). Die Funde sind gleich: dieselben 393 Dateien mit
  denselben SHA-256-Werten und Zuständen; ein Test vergleicht das Ergebnis mit und ohne Puffer auch bei
  Lesefehlern. PDF: eine im Rest des Clusters liegende überschriebene Altversion wird nicht mehr angehängt, und
  ein abgeschnittenes PDF wird nach höchstens 256 MiB ohne Objekt (bzw. sofort bei Nullen) verworfen.
- **Carving: abgeschnittene und beschädigte Dateien kosten kein Lesen mehr bis weit dahinter.** FLAC las bis
  zum nächsten FLAC (bis 2 GB), ein ZIP/Office-Dokument ohne Inhaltsverzeichnis bis zum nächsten (bis 4 GB),
  ein JPEG ohne Ende-Marke bis zum nächsten Ende-Marker (bis 100 MB) – und die dahinterliegenden Dateien galten
  als Teil davon und wurden übersprungen. Jetzt: FLAC wird Rahmen für Rahmen geprüft (Kopf-CRC-8, Daten-CRC-16,
  Anzahl der Abtastwerte aus STREAMINFO) und endet exakt bzw. beim letzten heilen Rahmen; ZIP wird Eintrag für
  Eintrag abgelaufen (lokale Köpfe, Deflate-Daten, nachgestellte Größen, Inhaltsverzeichnis, ZIP64) und endet
  am Ende des Inhaltsverzeichnisses bzw. nach dem letzten heilen Eintrag; JPEG endet an der ersten Markierung,
  die mitten im Bild nicht vorkommen darf (z. B. Anfang des nächsten Fotos), oder vor leerem Bereich. Mit
  „zweiteilige JPEGs zusammensetzen“ wird zuerst das Zusammensetzen versucht, sonst bleibt das abgeschnittene
  Bild. Gemessen an einem 2-GiB-Abbild mit je 4 halbierten JPEGs, ZIPs und FLACs: vorher 4 Funde mit 1,01 GB
  (ein 100-MB-„JPEG“ und drei 302-MB-„FLAC“, die übrigen 8 Dateien verschluckt), jetzt alle 12 Dateien mit
  zusammen 4 MB. Exakte Längen geprüft an FLAC von ffmpeg (16/24 Bit, mono/stereo/5.1) und ZIP von Go, Info-ZIP
  (auch ZIP64 und Datenstrom von stdin) sowie ZIP in ZIP.
- **Restzeit realistischer (alle Fortschrittsanzeigen):** Rate und Restzeit beruhten auf dem Durchschnitt seit
  Beginn. Beim Carving liegen die Dateien meist vorne (Herausschreiben und Prüfen bremsen), dahinter ist es
  schnell – die Restzeit war dann lange viel zu hoch; Festplatten lesen außen etwa doppelt so schnell wie innen
  – die Restzeit war zu niedrig. Jetzt zählt das jüngste Viertel der Laufzeit (mind. 5 s); am Ende zeigt fpt
  weiterhin den Durchschnitt. Durchgespielt (Test mit simulierter Uhr, 64 GB): Dateien im ersten Viertel bei
  50 % Fortschritt +2 % statt +106 % Abweichung, bei 75 % ±0 statt +71 %; Festplatte bei 90 % −12 % statt
  −32 %; gleichmäßige Geschwindigkeit unverändert exakt. Am echten Carving-Lauf (gedrosseltes Laufwerk, Fotos
  im ersten Viertel) bei 50 %: +16 % statt +60 %.

### Neu
- **Vorschaubilder retten – Windows und Linux (`fpt thumbs`, Oberfläche: Datenrettung → „Vorschaubilder
  retten (Windows/Linux)“):** Windows und Linux speichern von jedem angesehenen Foto, Video und Dokument ein
  Vorschaubild – Windows in `thumbcache_*.db` (bis 2560 Pixel), Linux (GNOME, KDE, XFCE …) als PNG in
  `~/.cache/thumbnails`, dort samt Pfad und Änderungszeit des Originals. Diese Ablagen liegen anderswo als
  die Originale – sind die Fotos gelöscht und überschrieben, ist das Vorschaubild oft noch da. fpt liest die
  Datenbanken von Vista, 7, 8, 8.1, 10 und 11 sowie Linux-Vorschaubilder (jeder PNG-Block per CRC geprüft) und
  durchsucht auf Wunsch das ganze Laufwerk Byte für Byte, findet also auch Reste gelöschter Ablagen; Bilder
  werden einmal gespeichert (SHA-256), dazu `fpt-vorschaubilder.csv`. Geprüft an echten Datenbanken von
  Vista, 7, 8.1, 10 und 11 (alle JPEG/PNG dekodierbar, BMP mit gültigem Kopf), an echten Vorschaubildern von
  tumbler (XFCE) und an Abbildern: NTFS, Datenbank gelöscht und 100 MB darübergeschrieben – noch 85
  Vorschaubilder; ext4, 5 Fotos gelöscht und das Laufwerk danach zu 100 % vollgeschrieben – Carving fand 1
  Foto heil und 1 Bruchstück, `fpt thumbs` alle 5 samt Namen.
- **Carving fortsetzen:** Eine lange Suche (z. B. 64 GB am USB-Stick) begann nach einem Abbruch wieder bei
  null. Jetzt sichert fpt alle 10 s den Stand im Zielordner (`fpt-carve-stand.json`) und schreibt die Funde
  laufend mit; `fpt carve … --resume` (in der Oberfläche: Knopf „Carving fortsetzen“ am abgebrochenen Auftrag)
  macht dort weiter. Geprüft wird, dass es dasselbe Laufwerk ist (Größe und Anfang – der Laufwerksname darf
  sich ändern) und dieselben Einstellungen. Wird der Stick abgezogen, liest fpt nicht mehr Nullen bis zum
  Ende, sondern hält an; der Stand liegt dann vor dem ersten unlesbaren Block, damit nichts fehlt. Ohne
  `--resume` wird ein abgebrochener Lauf nicht versehentlich überschrieben (`--restart` beginnt bewusst neu).
  Geprüft: angehalten (Strg+C bzw. „Abbrechen“), hart beendet (`kill -9`, wie ein Absturz) und „Stick
  abgezogen“ – jedes Mal nach dem Fortsetzen exakt derselbe Bericht wie bei einem Lauf am Stück (2031 Fotos
  auf 2 GiB, im Test zusätzlich JPEG/MP3/PDF), keine Datei doppelt; anderes Laufwerk oder andere Typen werden
  abgelehnt. Fortschritt und Restzeit zählen nach dem Fortsetzen nur den neuen Teil.
- **Oberfläche:** Statt „(--yes gesetzt, Bestätigung übersprungen)“ steht nach der LÖSCHEN-Bestätigung
  „In der Oberfläche bestätigt“.
- **fpt-Live-Stick ohne Vorbereitung:** Fehlte die `fpt-live.iso`, blieb der Assistent „fpt-Live-Stick
  erstellen“ stehen; Multiboot- und Windows-Sticks meldeten fehlende Bootbausteine. Jetzt lädt fpt beides
  selbst aus der Veröffentlichung der eigenen Version (sonst der neuesten): `fpt-live.iso` (ca. 65 MB) bzw.
  `boot-assets.tar.gz` (ca. 6 MB), jeweils geprüft gegen `SHA256SUMS.txt` derselben Veröffentlichung (falsche
  Prüfsumme: Datei wird verworfen, der Stick nicht beschrieben), abgelegt im Zwischenspeicher (Windows
  `%LocalAppData%\fpt`, Linux `~/.cache/fpt`); beim nächsten Mal wird nur verglichen, ohne Internet die früher
  geladene Fassung verwendet. Neu: `fpt usb live GERÄT [--iso DATEI]` und `fpt usb fetch` (vorab laden). Im
  Assistenten ist das ISO-Feld jetzt optional – nur noch den Stick wählen. Selbst bauen
  (`scripts/build-live.sh`) braucht Debian/Ubuntu, Root, rund ein Dutzend Pakete und einen Linux-Kernel und
  geht unter Windows/macOS nicht; die geladene ISO ist dieselbe, reproduzierbar gebaute. Geprüft: echter
  Download von GitHub (ISO und Bausteine, Prüfsummen stimmen), Live- und Multiboot-Stick auf ein Loop-Gerät
  geschrieben und in QEMU (BIOS) gestartet – fpt-Menü bzw. GRUB-Menü erscheinen; Tests für Download,
  Wiederverwendung, offline, manipulierte Prüfsumme und unzulässige Pfade im Archiv. Zusätzlich in der
  Oberfläche mit echtem Browser durchgespielt (Stick wählen → LÖSCHEN bestätigen → Download mit Fortschritt
  und Restzeit → Schreiben → Verifikation; Stick-Inhalt bit-genau gleich der ISO), einmal mit leerem und
  einmal mit gefülltem Zwischenspeicher. Danach zeigt fpt, wie man vom Stick startet (Startmenü-Taste,
  Secure Boot darf an bleiben); mit schon geladener ISO heißt es „Prüfe die früher geladene …“ statt
  „Keine fpt-live.iso gefunden“; doppeltes „(optional)“ im Feldnamen entfernt.

### Behoben
- **Windows: Programmfenster zeigte „127.0.0.1 hat die Verbindung verweigert“:** fpt läuft nach der
  UAC-Abfrage mit Administratorrechten und startet daraus Edge. Edge läuft aber nie mit Administratorrechten:
  Es startet sich über den Explorer ohne diese Rechte neu, und der von fpt gestartete Prozess endet sofort. fpt
  hielt das für „Fenster geschlossen“ und beendete sich – das neue Edge-Fenster fand niemanden mehr. Jetzt gilt
  ein Browser-Prozess, der binnen 20 Sekunden nach dem Start endet, als übergeben; ob das Fenster offen ist,
  entscheiden dann die Lebenszeichen der Seite. Beim Schließen meldet sich die Seite ab (`sendBeacon`), fpt endet
  8 Sekunden später – außer sie wurde nur neu geladen. Laufen noch Aufträge, öffnet fpt das Fenster wie bisher
  erneut. Nachgestellt unter Linux mit einem Browser-Starter, der sich genauso verhält: Der alte Stand beendet
  sich sofort und die Seite ist nicht erreichbar, der neue bleibt erreichbar; Neuladen, Schließen sowie Schließen
  bei laufendem Auftrag (Fenster öffnet sich neu, nach Auftragsende endet fpt beim Schließen) verhalten sich
  richtig.
- **Zertifikat-PDF in der Oberfläche:** Der Knopf „PDF ⭳“ überließ den Download dem Browser im App-Modus.
  Der hat keine eigene Download-Leiste und öffnete dafür je nach Chrome-Version und Fenstermanager ein
  Zusatzfenster bzw. einen Speichern-Dialog, der auch außerhalb des Bildschirms landen konnte. Jetzt legt fpt
  das PDF selbst im Download-Ordner des angemeldeten Benutzers ab (Linux: XDG-Download-Ordner) und zeigt den
  Pfad mit „Öffnen“ und „Ordner öffnen“ – ohne Browser-Download, ohne Zusatzfenster. Bei der Fernbedienung
  bleibt es beim normalen Download auf dem anderen Gerät.
- **„Gelöschte Dateien suchen“ schlägt fehl:** Der rote Kasten verwies nur pauschal auf die Ausgabe. Er nennt
  jetzt die tatsächlichen Gründe (z. B. „Partition 3: LUKS2-verschlüsselt – Kennwort angeben“).

## [2.5.0] – 2026-12-04

### Sicherheit beim Löschen
- **Laufwerksidentität vor dem ersten Schreiben:** Zwischen Anzeige/Bestätigung und Start kann ein Laufwerk
  getauscht worden sein (Wechselrahmen, Dock, neu vergebene Gerätenamen). Löschen, Hardware-Löschung, Reinigen
  und alle anderen schreibenden Befehle vergleichen unmittelbar vor dem ersten Schreibzugriff Seriennummer und
  Größe mit dem angezeigten Laufwerk und brechen bei Abweichung ab, ohne etwas zu schreiben. Die Oberfläche gibt
  das im Bestätigungsdialog gezeigte Laufwerk mit; auf der Befehlszeile: `--expect PFAD=SERIENNUMMER:GRÖSSE`.
- **Zertifikate nach NIST SP 800-88 Rev. 2 und IEEE 2883-2022:** Jedes Löschzertifikat trägt eine Einstufung
  (Clear/Purge/Destroy nach Rev. 2 vom September 2025) und das Verfahren in den Begriffen von IEEE 2883 – in
  JSON, PDF, HTML, Text und in der Zertifikatsübersicht der Oberfläche. Teillöschung, TRIM, fehlgeschlagene
  und nur eingeleitete Löschungen erhalten ausdrücklich keine Stufe; Vernichtung nennt die Grenze von IEEE 2883
  (Schreddern allein ist kein „Destruct“) und den Beleg einer vorherigen Purge-Löschung.
- **Zeitstempel nach RFC 3161:** `--tsa URL` (oder `fpt config set tsa URL`) holt beim Erstellen eines Zertifikats
  einen qualifizierbaren Zeitstempel; `fpt cert timestamp` ergänzt ihn nachträglich, `fpt cert verify` prüft
  Hash, Signatur, Dienstzertifikat und – mit `--tsa-ca` oder dem Systemspeicher – die Vertrauenskette. Gesendet
  wird nur der SHA-256. Eigene Umsetzung ohne Fremdbibliotheken, gegengeprüft mit OpenSSL in beide Richtungen
  (OpenSSL als Dienst, OpenSSL prüft fpt-Zeitstempel). Neuer Assistent in der Oberfläche.

- **Löschdauer vorher schätzen:** Vor dem Bestätigen nennt fpt je Laufwerk die geschätzte Dauer als Spanne –
  aus kurz gemessenem Lesetempo (Anfang, Mitte, Ende), Durchgängen, Prüfung und der Laufwerksart; bei ATA
  Secure Erase die Zeitangabe des Laufwerks, bei mehreren Laufwerken die Gesamtdauer. Auch im
  Bestätigungsdialog der Oberfläche und mit `--plan`.
- **Strichcodes und Zertifikatsliste:** PDF- und HTML-Zertifikate zeigen Inventar- und Seriennummer als
  Code-128-Strichcode (für Handscanner), das Etikett den Strichcode der Inventarnummer. Eigener Kodierer, geprüft
  durch Einscannen mit zbar – auch das gerasterte PDF. `fpt cert export ORDNER --out liste.csv|liste.json`
  (Assistent „Zertifikatsliste“) exportiert alle Zertifikate mit geprüfter Signatur für Excel, Inventar- und
  Ticketsysteme; veränderte Zertifikate erscheinen nur als „ungültig“.

### Datenrettung
- **TRIM-Hinweis bei SSD/NVMe:** `undelete` und `carve` warnen vor der Suche, dass gelöschte Blöcke auf SSDs
  meist per TRIM genullt sind (auch im Assistenten der Oberfläche). Gelöschte Dateien mit genulltem Anfang
  heißen „Inhalt nur Nullen – auf SSDs typisch nach TRIM“; nach dem Carving nennt fpt den genullten Anteil der
  Fläche. Festplatten, Images und USB-Sticks bleiben ohne Hinweis.
- **Rettungsberater `fpt advise`:** wertet SMART (schwebende/nicht korrigierbare/neu zugewiesene Sektoren,
  CRC-Fehler, Temperatur, SSD-Zustand), Laufwerksart, eine Mapdatei und angegebene Geräusche aus und empfiehlt
  die nächsten Schritte nach Dringlichkeit – mit passendem Befehl (z. B. `rescue --fs-first --direct
  --power-cycle auto`) und einer „Nicht tun“-Liste. Liest nur; bei Klick- oder Schleifgeräuschen wird das
  Laufwerk nicht angesprochen. Auch als Assistent in der Oberfläche; `rescue` verweist bei Fehlerbereichen
  darauf.
- **Kundenbericht `fpt rescue-report`:** PDF nach einer Rettung, verständlich für Kunden: Auftrag, Datenträger
  samt SMART-Zustand, gelesener Anteil mit farbiger Übersicht über die Fläche, gerettete Dateien nach Art und
  Größe, vermutlich beschädigte Dateien (Dateianfang passt nicht zum Typ, nur Nullen, leer), optional eine
  Dateiliste als Anhang. Mit Firmenname und Logo aus den Einstellungen; `--json` für Skripte; Assistent in der
  Oberfläche. Ein Laufwerk als Ziel wird abgelehnt.
- **Videos ohne Index reparieren (`fpt repair --ref`):** Ging Kamera oder Handy beim Filmen aus, fehlt der
  Index (moov). Mit einer heilen Aufnahme desselben Geräts baut fpt ihn neu auf: Codec-Einstellungen, Zeitbasis
  und Bildrate aus der Referenz, Bildgrenzen und Schlüsselbilder aus dem H.264-/HEVC-Datenstrom, bei B-Frames
  die Darstellungsreihenfolge aus den Bildnummern (POC). PCM-Ton wird übernommen, AAC-Ton entfällt (ohne
  Decoder nicht zerlegbar). Geprüft mit ffmpeg: jedes gerettete Bild gleicht dem Original, auch bei B-Frames
  und HEVC; unpassende Referenzen werden abgelehnt. Auch im Assistenten „Bilder/Videos reparieren“.
- **APFS-Snapshots (Mac):** `fpt undelete QUELLE --snapshots` listet Volumes und Snapshots (lokale
  Time-Machine-Sicherungen, Stand vor macOS-Updates); `--snapshot NAME|TRANSAKTION` zeigt, was der Snapshot
  noch hat und der aktuelle Stand nicht mehr – seither gelöschte Dateien und ältere Fassungen geänderter –,
  `--all` den ganzen Stand. `--apfs-volume` wählt ein anderes Volume; ohne Angabe öffnet fpt jetzt das
  Datenvolume statt des schreibgeschützten Systemvolumes. Geprüft mit einem echten APFS-Image mit 512
  Snapshots. Auch im Assistenten „Gelöschte Dateien suchen“; die Chance-Spalte ist jetzt übersetzt.
- **Zweiteilige (zerstückelte) JPEGs zusammensetzen:** `fpt carve … --bifragment` stellt JPEG-Dateien
  wieder her, die das Dateisystem in zwei blockausgerichtete Bruchstücke mit einer Lücke dazwischen gelegt
  hat (typisch auf vollen Datenträgern). Eine beschränkte Suche setzt Kopf + erstes + zweites Bruchstück
  zusammen und prüft jede Zusammensetzung mit dem JPEG-Dekoder – nur ein fehlerfrei und in den
  angekündigten Maßen dekodierbares Bild wird angenommen, Fehltreffer sind damit ausgeschlossen. Nur für
  Fundstellen, an denen das zusammenhängende Carving versagt; wegen des Aufwands ausdrücklich zuzuschalten.
  Geprüft, indem ein echtes JPEG zerstückelt und wieder exakt zum Originalbild zusammengesetzt wird.

### Verschlüsselung
- **VeraCrypt vollständig:** fpt liest jetzt alle Verfahren des aktuellen VeraCrypt im XTS-Modus – die
  Einzelchiffren **AES, Serpent, Twofish, Camellia und Kuznyechik** sowie sämtliche **Kaskaden**
  (AES-Twofish, Serpent-Twofish-AES, Kuznyechik-Serpent-Camellia usw.) – mit Schlüsselableitung über
  PBKDF2-HMAC-**SHA-512, -SHA-256, -BLAKE2s-256, -Whirlpool, -Streebog** oder über **Argon2id**, jeweils mit
  PIM. Verfahren und Hash stehen nicht im Kopf, daher probiert fpt (wie VeraCrypt) alle Kombinationen durch,
  die Hashfunktionen parallel. Serpent, Twofish, Camellia, Kuznyechik, Whirlpool, Streebog und BLAKE2s sind
  neu und in reinem Go umgesetzt; geprüft gegen die offiziellen Testvektoren der jeweiligen Norm, gegen
  libgcrypt und – für das Zusammenspiel von Chiffren, XTS, Schlüsselanordnung und Kaskadenreihenfolge –
  bitgenau gegen VeraCrypts eigene Selbsttest-Prüfsummen aller 15 Verfahren. `fpt crack` kann das
  Durchprobieren mit `--vc-hash` und `--cipher` auf ein Verfahren eingrenzen (viel schneller).
  `fpt encrypt --veracrypt --cipher …` legt Container auch mit Serpent, Twofish, Camellia oder einer Kaskade
  an.
- **VeraCrypt-Systemverschlüsselung (Windows-Bootlaufwerk):** fpt erkennt und entschlüsselt jetzt auch
  ein ganz mit VeraCrypt systemverschlüsseltes Laufwerk (Kennwort schon vor dem Windows-Start). Der Kopf
  liegt in Sektor 62; die Schlüsselableitung nutzt die Boot-Rundenzahlen (SHA-256/BLAKE2s/Streebog
  200 000, SHA-512/Whirlpool 500 000, mit PIM entsprechend), Argon2 gibt es hier nicht. Es wird nur der
  tatsächlich verschlüsselte Bereich entschlüsselt. Dafür das ganze Laufwerk angeben: `fpt unlock /dev/sdX`
  erkennt die Systemverschlüsselung automatisch, `fpt crack --veracrypt --system` sucht das Vorstart-Kennwort,
  `fpt crypto-erase --veracrypt --system` vernichtet den Kopf in Sekunden (Hinweis: die Rettungsdisk enthält
  eine Kopie). Geprüft gegen die echten VeraCrypt-System-Abbilder der cryptsetup-Testsammlung (MBR- und
  EFI-Start). Nicht unterstützt: verstecktes Betriebssystem und die alte TrueCrypt-Systemverschlüsselung.

### Stabilität
- **E01-Leser gegen manipulierte Köpfe gehärtet:** Ein beschädigtes/absichtlich falsches EnCase-E01-Abbild
  mit riesigen Werten für „Sektoren pro Chunk“ und „Bytes pro Sektor“ konnte beim Lesen abstürzen (das
  Produkt lief über den Zahlenbereich und wurde negativ). Die Werte werden jetzt einzeln begrenzt, und die
  Blockaufteilung lehnt eine unplausible Blockgröße ab, statt zu rechnen. Vom Dauerfuzzing gefunden, mit dem
  Fundeingang als Regressionsfall abgesichert.
- **Systematische Prüfung auf Zahlen-Überläufe (besonders 32-Bit-Programme):** Alle Leser wurden nach
  demselben Muster durchsucht – Werte aus dem Kopf einer Datei, die multipliziert werden oder auf 32-Bit-
  Systemen (Windows/Linux 386, ARM) ab 2³¹ negativ werden. Zehn Stellen konnten mit absichtlich
  beschädigten Daten abstürzen bzw. hängen und sind behoben, jede mit einem Test, der am alten Stand
  nachweislich fehlschlägt:
  - **mdadm-RAID-Superblock:** negative Gerätenummer bzw. Milliarden „Mitglieder“ (Absturz bzw. riesige
    Speicheranforderung) – unplausible Werte werden jetzt verworfen.
  - **VHDX-Elternpfade und -Metadaten**, **XFS-Verzeichnisblöcke**, **UDF-Fortsetzungsblöcke** (Windows-ISOs),
    **TCG-Opal-Antworten**: Längen/Offsets werden einzeln begrenzt, bevor gerechnet wird.
  - **LUKS1:** Ein Kopf mit 4 Milliarden Runden für die Schlüsselprüfung ließ fpt praktisch endlos rechnen –
    jetzt gleich begrenzt wie die Schlüsselplätze.
  - **LZFSE- und xz-Entpacker** (APFS-Komprimierung, DMG, Carving): Vom neuen 32-Bit-Fuzzing gefunden –
    eine Blocklänge nahe 2³¹ bzw. ein riesiger Rückverweis-Abstand ließ die Prüfung überlaufen. Behoben; die
    Fundeingaben laufen als Regressionsfälle bei jedem Test mit.
  - **Partitionstabellen und Sektorlesen allgemein:** Eine beschädigte erweiterte Partition (EBR-Kette) mit
    Verweis weit hinter das Laufwerksende ließ fpt als 32-Bit-Programm vor dem Lesen eines einzigen Sektors
    1,7 GB Speicher anfordern (Abschneiden einer 64-Bit-Differenz). Jetzt lehnt das zentrale Sektorlesen
    solche Bereiche vorher ab – das schützt alle Leser; zusätzlich ist die GPT-Eintragsgröße nach oben begrenzt.
  - **mdadm:** zweite Stelle im selben Superblock (Gerätenummer ab 2³⁰), ebenfalls vom 32-Bit-Fuzzing gefunden.
  - **GPT-Kopf:** Eine Kopfgröße ab 2³¹ wurde beim längeren 32-Bit-Fuzzing gefunden – `int(hs)` wurde negativ,
    die Längenprüfung unterlief, und `parseGPTHeader` stürzte mit „slice bounds out of range“ ab. Der Vergleich
    läuft jetzt in `uint64`.
- **Fuzzing ausgebaut:** neuer Fuzzer für md-RAID-Superblöcke; `scripts/check.sh --voll` fuzzt zusätzlich als
  32-Bit-Programm (nur dort fallen „negativ gewordene“ Werte auf).
- **Prüfskript:** Der gelegentliche Fehlschlag „go test (32 Bit)“ war ein Fehlalarm – die Krypto-Tests brauchen
  als 32-Bit-Programm fast die vollen 10 Minuten, die Go einem Testpaket standardmäßig gibt, und überschritten
  sie unter Last (gemessen: 572 s im Paket `fde`). Das 32-Bit-Zeitlimit ist jetzt ausdrücklich gesetzt, das
  simulierte Testlaufwerk kopiert am Stück statt Byte für Byte (RAID-Erkennungstest als 32-Bit-Programm:
  286 s → 15 s), und bei jedem Fehlschlag zeigt das Skript das betroffene Paket, den Test, Panics bzw.
  Zeitüberschreitungen und den Pfad zum vollständigen Protokoll. Dabei fiel eine fehlende englische
  Übersetzung einer Fehlermeldung aus der E01-Härtung auf – ergänzt.
- **32-Bit: „out of memory“ bei VeraCrypt mit Argon2 behoben** (ließ den Release-Lauf für v2.5.0 scheitern):
  Eine VeraCrypt-Argon2-Matrix belegt schon mit Standardwerten 416 MiB. `fpt crack --veracrypt` probiert
  ein Kennwort je Prozessorkern gleichzeitig; zusammen mit dem Spielraum der Speicherbereinigung wuchs der
  Speicher eines 32-Bit-Programms auf über 3,3 GB und sprengte dessen Adressraum (rund 4 GB). Große
  Argon2-Matrizen (ab 64 MiB) laufen auf 32-Bit-Systemen jetzt nacheinander, und der Speicher der vorigen
  wird vor der nächsten freigegeben – gemessen: Spitze 3382 MB → 832 MB. 64-Bit-Programme bleiben unverändert
  parallel. Außerdem setzen die GitHub-Workflows für den 32-Bit-Test jetzt dasselbe Zeitlimit wie
  `scripts/check.sh` (30 min): Das Paket `fde` brauchte auf dem Runner 595 s – 5 s unter Gos Standardlimit.
- **Release-Workflow, Live-ISO:** `scripts/build-live.sh` läuft als root; danach gehörte `dist/` root, und das
  Packen der Multiboot-Bausteine (`boot-assets.tar.gz`) scheiterte mit „Permission denied“. Über `sudo`
  gestartet, gibt das Skript `dist/` jetzt dem aufrufenden Benutzer zurück (auch lokal praktisch); der
  Workflow setzt die Rechte zusätzlich ausdrücklich.

### Bedienung & Oberfläche
- **Virtuelle Laufwerke werden standardmäßig ausgeblendet:** Loop-Geräte (darunter die `.snap`-Pakete von
  Ubuntu), eingehängte Abbilder (DMG/VHD) und ähnliche virtuelle Datenträger standen bisher in der Übersicht
  oben – vor den echten Platten. Jetzt stehen **echte Laufwerke immer zuerst**, virtuelle sind standardmäßig
  ausgeblendet. Zuschaltbar: in der Oberfläche das Kästchen **„Virtuelle Laufwerke“**, auf der Befehlszeile
  `fpt list --all`, dauerhaft `fpt config set show-virtual ja` (oder `FPT_SHOW_VIRTUAL=1`). Loop-Rückdateien
  heißen jetzt sprechend „Snap-Paket <Name>“. Ein Hinweis nennt die Zahl ausgeblendeter Laufwerke.
- **Zertifikat bei jedem Auftrag, PDF direkt herunterladen:** Jeder Löschauftrag erzeugt weiterhin automatisch
  ein Zertifikat; der neue, auffindbare Schalter **`--no-cert`** schaltet es ausdrücklich ab (bisher nur über
  ein leeres `--cert-dir`). In der Zertifikatsübersicht der Oberfläche gibt es jetzt den Knopf **„PDF ⭳“**, der
  das PDF-Zertifikat direkt herunterlädt. Das PDF trägt zudem eine **Fußzeile auf jeder Seite** (Werkzeug,
  Version, Zertifikat-ID, Seitennummer), damit auch lose Ausdrucke eindeutig zuzuordnen sind.
- **fpt-Live-Stick direkt in der Oberfläche:** Neuer Assistent **„USB & Start → fpt-Live-Stick erstellen“**. Er
  sucht die passende `fpt-live.iso` selbst (neben dem Programm, im Download-Ordner, im Live-System unter
  `/fpt-assets`) und füllt sie vor – dann nur noch den Stick wählen. Wird keine ISO gefunden, hilft der
  Assistent beim Auswählen bzw. verweist aufs Selbstbauen (`scripts/build-live.sh`).
- **Aktualisierung verbessert:** `fpt update --check` prüft jetzt **ohne Voreinstellung** die neueste
  Veröffentlichung im GitHub-Projekt (eigene Quelle weiterhin über `fpt config set update-url`), zeigt die
  **Neuerungen** der neuen Version an und meldet, ob eine neuere Fassung vorliegt. In der Oberfläche unter
  **„Info & Hilfe → Version & Aktualisierung“** ein Knopf **„Auf neue Version prüfen“** mit Ergebnis und
  Download-Link. Die Prüfung läuft nur auf Knopfdruck und sendet keine persönlichen Daten.

## [2.4.0] – 2026-11-30

### Nach vierter externer Prüfung (Stand 80107dd)
- **Rettung fortsetzen, ältere Maps ohne Zeugenstellen:** Der erste Fortsetzungsversuch lehnte ein gekürztes
  Ziel zwar ab, hatte es aber vorher schon wieder auf volle Größe gebracht – der zweite Versuch meldete dann
  „Vollständig gerettet“. Jetzt wird die Map vollständig geprüft, **bevor** das Ziel verändert wird; ein
  abgelehnter Versuch lässt das Ziel unangetastet, jeder weitere Versuch lehnt ebenso ab. Test mit zwei
  Versuchen hintereinander.
- `fpt clean` verwendet unter Linux für Image-Dateien gepufferte Zugriffe. Damit gelingt die GPT- und FAT32-Neuanlage
  auch auf Dateisystemen, deren Direktzugriff eine größere Ausrichtung als die Sektorgröße des Images verlangt.

### Nach dritter externer Prüfung (Stand db4cefd)
- **Rettung fortsetzen – Datenintegrität:** Bei einem überwiegend aus Nullbytes bestehenden Abbild lagen alle
  Stichproben in Nullbereichen; ein gekürztes Ziel wurde vorher automatisch wieder vergrößert und galt erneut
  als „Vollständig gerettet“. Jetzt wird die Zielgröße **vor** dem Vergrößern gegen die Map geprüft, und fpt
  vermerkt beim Retten bis zu 32 **Zeugenstellen** (Sektoren mit echtem Inhalt samt Prüfsumme, als
  Kommentarzeile in der Map). Beim Fortsetzen wird nur das Ziel an diesen Stellen gelesen – ein gekürztes,
  genulltes oder ausgetauschtes Ziel fällt so auch bei dünn verteilten Daten auf, ohne die Quelle zu belasten.
  Maps ohne Zeugen (GNU ddrescue) werden weiter per Stichprobe gegen die Quelle geprüft. Bereiche außerhalb
  von Start/Ende werden dabei nicht mehr fälschlich verglichen. Tests mit dünnen Daten und Gegenprobe.
- **Oberfläche, Rechtestufen:** Laufwerke werden nicht mehr am Pfadanfang erkannt, sondern so aufgelöst wie
  beim Öffnen (Kurzformen wie `sdb`, `disk2`, `3`, `E:`, Verknüpfungen, Geräteknoten). Zusätzlich setzt jeder
  Auftrag die Stufe selbst durch: Mit `lesen`/`retten` öffnet er kein Laufwerk zum Schreiben – auch wenn die
  Vorprüfung ein Ziel nicht erkennt (z. B. `rescue --block 64K bild.img /dev/sdb`).
- **Englische Oberfläche ohne Administratorrechte:** die Hinweise „ohne Administrator-/Root-Rechte“ und „Keine
  Laufwerke gefunden“ blieben deutsch. Übersetzt; der Browsertest prüft diesen Zustand jetzt mit (und die
  Info-Seite, die er bisher übersah).
- **Formatprüfung mit Go 1.27:** gofmt richtet das Übersetzungswörterbuch je nach Go-Version anders aus. Es
  steht jetzt als Paarliste, die keine Version umformatiert (geprüft mit Go 1.24, 1.26.8 und 1.27.4); ein Test
  meldet doppelte Einträge.
- Race-Detector: Ein Test stellte die globale Zeitzone um (Datenrennen mit Timern) – umgebaut.

### Nach zweiter externer Prüfung – Randfälle nachgestellt und geschlossen
- **Teillöschung:** Ein leerer/umgekehrter Bereich (`--range 5M:5M`, `10M:5M`) und ein Bereich ab Byte 0 über das
  Laufwerksende hinaus zeigten auf simulierter NVMe noch eine geräteweite Firmware-Löschung in der Vorschau. Jetzt
  werden solche Bereiche abgewiesen, und jeder angegebene Bereich bleibt eine Teillöschung – auch einer, der das
  ganze Laufwerk umfasst (`0:64M` → nur Überschreiben). Test mit acht Randfällen.
- **Rettung fortsetzen:** Ein am selben Ort auf 0 Byte gekürztes oder genulltes Ziel ergab „Vollständig gerettet“.
  Beim Fortsetzen prüft fpt jetzt Zielgröße und 16 gerettete Stellen gegen die Quelle (je ein Sektor, schont die
  Quelle) und bricht bei Abweichung ab.
- **Oberfläche, Stufe „retten“:** `rescue`/`image create` mit einem Laufwerk als Ziel und `--out`/`--map` auf ein
  Laufwerk verlangen jetzt „alles“. Die Ablehnung erscheint in der Sprache der Oberfläche (englisch in der
  englischen GUI).
- **Forgejo-Release:** dieselbe Testfreigabe wie bei GitHub; ein Test prüft beide Workflows.

### Nach externer Prüfung (Stand 1505abe) – alle Befunde nachgestellt, behoben und mit Tests abgesichert
- **Kritisch – Teillöschung:** `wipe --range/--part` konnte auf SSD/NVMe eine **geräteweite** Firmware-Löschung
  bzw. TRIM auslösen. Jetzt ist der Plan an den Bereich gebunden (schon in der Vorschau vor `LÖSCHEN`): nur
  Überschreiben genau dieses Bereichs; geräteweite Verfahren und `--quick`/`--remove-hpa`/`--sanitize-first`
  sind ausgeschlossen; Zertifikat nennt den Bereich. Test: kein Byte außerhalb ändert sich (NVMe, SSD, HDD, Stick).
- **Rettung:** Die Mapdatei ist an Quelle und Ziel gebunden – ein verschobenes Abbild führte vorher zu „vollständig
  gerettet“ bei einem Abbild voller Nullen. Fremde ddrescue-Maps nur mit `--accept-map`. Die Map wird erst nach dem
  Sync des Ziels gespeichert.
- **image create:** Quelle = Ziel mit `.gz` kürzte die Quelle auf 0 Byte. Jetzt erkennt fpt dieselbe Datei auch
  über Verknüpfungen und Geräte-Aliase (auch bei restore, clone, rescue), schreibt Images nur als Datei und ersetzt
  ein vorhandenes Ziel erst nach Erfolg.
- **Fallakte und Zertifikatskette:** parallele Prozesse erzeugten doppelte Nummern/gebrochene Ketten. Neue
  prozessübergreifende Sperre (flock bzw. Sperrdatei unter Windows); Tests mit 20–30 echten Kindprozessen.
- **Ehrliche Zertifikate:** `clean` weist Löschung und Neuanlage getrennt aus (fehlt das Dateisystem → TEILWEISE,
  Exitcode ≠ 0; Gegenprobe mit Funden → FEHLGESCHLAGEN). `sanitize` leitet die Klasse aus dem tatsächlichen
  Verfahren ab – TRIM ist „ohne Löschnachweis“, nicht Purge.
- **Oberfläche/Fernbedienung:** Rechtestufen `--rights lesen|retten|alles`, vom Server durchgesetzt; Menü 20 fragt.
- **Release:** Testfreigabe (gofmt, vet, Tests 64/32 Bit) vor dem Bauen und Veröffentlichen.
- Nebenbei gefunden: `fpt firmware` startete die Boot-Sicherheitsprüfung (Alias-Kollision) – behoben, ein Test
  verhindert doppelte Befehlsnamen.

### Glaubwürdigkeit: Echtdaten, Chaos, Fehlerbehandlung, Messungen
- **Echtdaten-Tests** gegen Images von Digital Corpora (NPS 2009) und CIRCL (2023) mit Musterlösung
  (`scripts/realdata.sh`): NTFS 19/19, Kamera-FAT 34/34, HFS+ 7/7 bitgenau, ext3 389 Dateien, CIRCL-Übung
  „gelöschte Platte“ wie in der Lösung erkannt. Dabei gefunden und behoben:
  - **NTFS-komprimierte Dateien** wurden nur roh ausgegeben – eigener LZNT1-Entpacker;
  - **stark fragmentierte NTFS-Dateien** (Attributliste) kamen mit 0 Byte heraus;
  - **ext-Verknüpfungen** (Ziel im Inode) brachen die Wiederherstellung ab;
  - gelöschte Dateien mit **überschriebenen Clustern** galten als „gut“ – jetzt Prüfung des Dateianfangs gegen
    den Typ (40 Endungen) → „überschrieben“.
- **Chaos-Tests**: je Dateisystem 118 gezielte Beschädigungen, dazu echte Images und 35 beschädigte E01 – mit
  Zeitlimit und Speichergrenze. Gefunden und behoben: Absturz bei abgeschnittenem HFS+-Image.
- **Fehlerbehandlung**: Ein fehlgeschlagenes Sync macht eine Löschung jetzt zu „fehlgeschlagen“ (vorher stand im
  Zertifikat „erfolgreich“). Klonen, Image zurückspielen und Fälschungstest verifizieren nicht mehr aus dem Cache.
  Rettung, Prüfkette und Fortsetzungsstand melden Fehler statt sie zu verschlucken. Einschränkungen (z. B. Cache
  nicht geleert) stehen im Zertifikat. Tests mit Fehlerinjektion.
- **Abbruch-Tests** für Löschen und Retten: viele zufällige Unterbrechungen samt simuliertem Stromausfall –
  Ergebnis jedes Mal bitgenau.
- **Benchmarks** gegen dd, ddrescue, shred und PhotoRec (`scripts/benchmark.sh`, [docs/BENCHMARKS.md](docs/BENCHMARKS.md)):
  Rettung gleichauf mit ddrescue, Löschen so schnell wie dd/shred (mit Verifikation), Carving ~45 % schneller
  als PhotoRec bei gleicher Trefferzahl. `fpt rescue` schreibt jetzt parallel zum nächsten Lesen.

### Aus den Rückmeldungen (Issues #1, #2)
- **hwtest** zeigt jetzt, wenn Löschverfahren vorhanden, aber **gesperrt** sind (meist „frozen“ durch das BIOS),
  samt Ausweg – vorher stand dort irreführend „kein Verfahren nutzbar“ (Issue #1: 870 QVO, Toshiba DT01, EMTEC).
- **SCSI/USB**: fpt fragt per REPORT SUPPORTED OPERATION CODES nach, ob das Gerät SANITIZE wirklich kann, statt es
  anzunehmen. Antwortet es nicht (typisch für USB-Sticks), heißt es „nicht bestätigt“ statt „OK“.
- **FAT-Zeitstempel** bleiben Ortszeit (wie Windows, Linux und The Sleuth Kit): Ein Foto von 14:15 erscheint auch
  in Wien als 14:15. Ein kurzzeitiger Commit las sie als UTC (Anzeige und wiederhergestellte Dateien 1–2 Stunden
  daneben); der Zeitachsen-Test läuft jetzt in jeder Zeitzone, ein neuer Test sichert die Anzeige ab.
- Bestätigt an einem echten Windows 11 (Issue #2): Schattenkopien, NTFS-Änderungsjournal, Zeitachse,
  123 178 Dateien aus der Schattenkopie ohne Fehler.

### Neu: Forensik und Überwachung
- **NTFS-Änderungsjournal** (`$UsnJrnl`) in der Zeitachse: Erstellen, Ändern, Umbenennen, Löschen mit Zeitstempel.
- **Hashlisten-Filter** `--known` (NSRL, hashdeep, sha256sum) für `undelete` und `carve`, auch in der Oberfläche.
- **Monitor**: Schwellen für neu zugewiesene/schwebende Sektoren, NVMe-Abnutzung und Gesamtzustand, Warnung bei
  jeder Verschlechterung (auch mit `--once` per Zeitplan), **E-Mail bei neuen Warnungen** (`--mail-to`, `--smtp`).

### Programm
- **`Programm/`** auf **2.4.0** (Go 1.26.8). Erstmals sind **alle** Programme mit `go run ./scripts/reproduce Programm`
  bitgleich nachbaubar: Bisher schrieb der Bauablauf die Windows-Datei direkt in das versionierte `Programm/`, wodurch Go
  alle folgenden Builds als „Arbeitsbaum geändert“ markierte (`vcs.modified=true`) – auch in 2.3.0. Jetzt wird zuerst
  nach `tmp/` gebaut und danach kopiert.
- **GitHub Actions sparsam**: Alle Workflows laufen nur noch auf Knopfdruck; `Programm/` baut der Forgejo-Server
  automatisch. Der macOS-Runner (zählt zehnfach) entfällt ganz – der Apple-Silicon-Teil der Mac-App wird von Go
  beim Bauen ad hoc signiert, Intel-Macs brauchen keine Signatur.

### Tiefe & Qualität
- **Carving mit exakter Länge** für xz, zstd und bzip2 statt „bis zur nächsten Signatur“: xz über die
  Stream-Struktur, zstd über die Frames, bzip2 über die Suche des 48-Bit-Stream-Endes auf Bitebene. Die
  extrahierten Dateien sind damit byte-genau und enthalten keine nachfolgenden Fremddaten mehr – gegen die
  echten Werkzeuge (xz/zstd/bzip2: komprimieren → carven → entpacken) geprüft.
- **Beweis NTFS-Wiederherstellung**: Ein Durchlauf-Test legt mit `mkntfs` ein echtes NTFS an, befüllt es
  über `ntfs-3g` mit Dateien (klein/resident und groß/nicht-resident) in verschachtelten Ordnern, löscht
  sie und hängt aus; fpt findet sie anschließend über den Voll-MFT-Scan mit korrektem Pfad und
  byte-identischem Inhalt wieder.
- **Dauerfuzzing-Korpus**: Die aufbewahrten Fuzz-Eingaben (carve, vdisk, fsx, udf, part) wurden deutlich
  erweitert. Alle Parser laufen panik-frei; die Eingaben werden bei jedem `go test` als
  Regressionsfälle erneut abgespielt.

### Löschen gerichtsfest
- **Statistische Konfidenz** im Löschzertifikat: Aus der Zahl der zufälligen Stichproben ohne Restdaten
  wird die obere Schranke des möglicherweise nicht gelöschten Anteils berechnet (z. B. „99 % sicher, dass
  höchstens 0,9 % nicht gelöscht wurden“) – eine belastbare, nachrechenbare Zahl statt nur „bestanden“.
- **SMART vorher/nachher**: Das Zertifikat hält den SMART-Zustand vor und nach der Löschung fest
  (zugewiesene/schwebende Sektoren, Betriebsstunden). So ist belegt, dass es derselbe Datenträger ist und
  während des Vorgangs keine neuen Defekte entstanden sind.
- **HPA/DCO lückenlos**: Versteckte Bereiche (HPA) und per DCO reduzierte Kapazität werden immer
  ausgewiesen – auch wenn keine vorhanden sind bzw. es sich nicht um ein ATA/SATA-Laufwerk handelt – samt
  nativer Kapazität.
- **Prüfkette über mehrere Läufe**: Jedes Zertifikat nennt den Hash seines Vorgängers. Mehrere Löschungen
  in denselben Ordner bilden so eine lückenlose, fälschungssichere Reihe. `fpt cert chain ORDNER` prüft die
  ganze Kette; Entfernen, Austauschen oder Verändern eines Zertifikats bricht sie nachweisbar.

### Wiederherstellung genauer
- **FLV-Prüfer neu nach Spezifikation**: Der alte Prüfer übernahm den Datenbeginn aus dem Kopf ungeprüft und las
  die Tag-Größe aus den falschen Bytes. Folge: Echte FLV-Videos wurden **nie** gefunden, dafür erzeugte er in
  Zufalls-/Nullbereichen Schein-Videos von Hunderten MB, die echte Dateien „verdeckten“. Bei der gründlichen
  Suche (`--unaligned`) fand fpt auf einem Testimage dadurch nur 26 von 99 Dateien – jetzt alle 99. Belegt mit
  echten FLV-Dateien von ffmpeg (Video+Ton, nur Video, nur Ton; byte-genau) und einem Fehltreffer-Test.
- **bzip2/xz/zstd: Kopf vor dem Lesen prüfen**: Zufällige Kennungen lösten bisher das Lesen von bis zu 2 GiB
  und einen Entpackversuch aus; jetzt scheiden sie nach wenigen Bytes aus (Blockkennung, CRC der Stream-Flags,
  reserviertes Bit).
- **Gründliche Suche schneller**: In Null- und FF-Bereichen wird nach dem ersten seltenen Byte der Signatur
  gesucht (identische Funde, Vergleichstest) – `--unaligned` auf 1 GiB: 10,9 s → 4,9 s.
- **GUI**: Häkchen „Gründliche Suche“ beim Carving.

### Schneller
- **Carving rund 7× schneller** (1-GiB-Testimage: 7,9 s → 1,1 s, ~980 MB/s statt 135 MB/s): Statt jedes der
  47 Formate einzeln über den ganzen Block zu suchen, wird an jeder sektorausgerichteten Position nur das Byte
  an der Signaturstelle in einer Tabelle nachgeschlagen. Die PDF-Endsuche nutzt eine schnelle Vorwärtssuche
  statt `bytes.LastIndex`. Funde nachweislich identisch (Vergleichstest gegen das alte Verfahren, gleiche
  Offsets, Größen, Typen und SHA-256 auf dem Testimage).
- **Image erstellen −15 %, Klonen −30 %**: Hashen läuft parallel zum Schreiben, bei der Nachprüfung überlappen
  Lesen und Hashen. Prüfsummen unverändert (gegen `sha256sum` geprüft); die ehrliche Nachprüfung von der
  Platte bleibt Standard.

### Neu: Infizierte Platte sicher reinigen
- **`fpt clean`** (Assistent „Infizierte Platte sicher reinigen“): Für Datenträger mit Schadsoftware oder
  unbekanntem Inhalt. fpt hängt den Datenträger **nicht ein** und führt **nichts** von ihm aus – es schreibt
  nur Rohblöcke, sodass Schadcode nicht aktiv werden kann. Zuerst wird das ganze Laufwerk überschrieben
  (inklusive Bootsektoren, Partitionstabellen und – bei ATA – versteckter Bereiche HPA/DCO), was den
  Schädling zerstört; danach legt fpt eine frische Partitionstabelle und ein leeres Dateisystem an (FAT32
  ohne Zusatzwerkzeuge; ntfs/exfat/ext4 über die System-Werkzeuge). Ein Zertifikat belegt den Vorgang.
  Empfehlung: die Platte über einen Schreibschutz-Adapter oder vom Live-System aus anschließen, damit das
  Betriebssystem sie nicht einhängt.

### Neu: Boot- & Firmware-Sicherheit
- **`fpt bootsec`** (Assistent „Boot- & Firmware-Sicherheit“): zeigt Secure-Boot-Status, Firmware-Version und
  – anhand des Herstellers – die wahrscheinliche Taste zum Booten vom Stick. `fpt bootsec GERÄT` durchsucht
  die EFI-Systempartition und markiert unbekannte Bootloader-Dateien (mögliche UEFI-Bootkits; Heuristik über
  die Namen). `fpt bootsec --keys` zeigt die Boot-Tasten je Hersteller.
- Ehrliche Einordnung zu Firmware-Schädlingen: Auf dem Datenträger liegende Bootteile entfernt `fpt clean`/
  `fpt wipe` vollständig; ein echter Implantat im BIOS-/UEFI-Flash braucht ein Hersteller-BIOS-Update und
  Secure Boot – fpt flasht bewusst keine Firmware.

### Oberfläche
- **Zertifikatsansicht erweitert**: Oben zeigt ein Banner, ob die **Prüfkette** des Ordners lückenlos und
  unverändert ist; je Zertifikat gibt es eine Nummer-Spalte (rot markiert, wenn die Kette an dieser Stelle
  bricht) und eine Detailzeile mit **statistischer Konfidenz**, **SMART vorher→nachher** und **HPA/DCO**.

### Krypto vertieft
- **VeraCrypt/TrueCrypt lesen**: `fpt unlock` (und das `crypt:`-Schema) öffnen jetzt auch VeraCrypt- und
  TrueCrypt-Container (AES-256 im XTS-Modus, PBKDF2-HMAC-SHA-512/-SHA-256) – als normales **und** als
  verstecktes Volume. Der Kopf wird gemäß VeraCrypt-Spezifikation entschlüsselt (Magie, beide CRC-32,
  Schlüsselbereich) und das Datenvolume on-the-fly entschlüsselt gelesen.
- **Gegen echtes VeraCrypt geprüft**: Im Repository liegen drei mit der VeraCrypt-Konsolenversion angelegte
  Container (SHA-512, SHA-256 sowie äußeres + verstecktes Volume, je mit FAT und einer Textdatei). fpt öffnet
  sie, liest das Dateisystem darin und liefert die Dateien byte-genau; falsche bzw. vertauschte Passwörter
  scheitern. Dabei zeigte sich: Die XTS-Sektornummer ist die Byte-Position im Container / 512 (der
  Datenbereich beginnt also bei Sektor 256, nicht 0) – das ist jetzt so umgesetzt, ebenso der richtige
  Datenbeginn für Container innerhalb einer Partition. Zusätzlich erzeugt ein Test mit einer unabhängigen
  Implementierung (Python `hashlib` + `cryptography`) weitere Volumes; der XTS-Baustein ist gegen den
  IEEE-1619-Vektor geprüft.
- **BitLocker-Hash gegengeprüft**: Der exportierte `$bitlocker$`-Hash (hashcat-Modus 22100) wird von einer
  unabhängigen Implementierung (BitLocker-Schlüsselableitung + AES-CCM in Python) gegen das bekannte
  Kennwort verifiziert – der Export ist damit nachweislich korrekt.
- **VeraCrypt in allen Krypto-Befehlen**: VeraCrypt/TrueCrypt steht jetzt überall dort, wo es LUKS und
  BitLocker schon gab:
  - `fpt crack … --veracrypt [--hidden]` sucht ein vergessenes Kennwort (normales und verstecktes Volume);
  - `fpt crack … --veracrypt --hash` nennt die passenden hashcat-Modi (13721/13751), da hashcat den
    Container direkt liest;
  - `fpt crypto-erase … --veracrypt` vernichtet Haupt- und Sicherungsköpfe mit allen Salzen (Sekunden-Löschung),
    mit `FPT_KEY` wird vorher bestätigt, dass es wirklich ein VeraCrypt-Volume ist;
  - `fpt decrypt`/`fpt unlock` entschlüsseln VeraCrypt ohnehin schon.
  Gegen die echten Testcontainer geprüft.
- **VeraCrypt-Container erstellen**: `fpt encrypt DATEI.hc --veracrypt --size 2G` legt einen
  VeraCrypt-Container an (AES-256-XTS, SHA-512), den das echte VeraCrypt öffnet; in der GUI über das
  Häkchen „VeraCrypt-Format“ bei „Verschlüsselten Container anlegen“. Haupt- und Sicherungskopf werden
  geschrieben. Beweis: Ein von fpt erzeugter Container wird von einer unabhängigen Implementierung
  (Python) an beiden Köpfen entschlüsselt, und fpt liest ihn selbst wieder.
- **VeraCrypt robuster**: **PIM** wird unterstützt (`fpt crack --pim N`, sonst `FPT_PIM`; Iterationen
  15000 + PIM·1000). Ist der Hauptkopf beschädigt, öffnet fpt automatisch über den **Sicherungskopf** am
  Ende des Volumes (mit echtem Container geprüft: Hauptkopf genullt, Datei trotzdem gelesen).

### Praxis & Dokumentation
- **Neuer [Praxis-Leitfaden](docs/PRAXIS.md)**: komplette Abläufe für Windows, Linux und macOS – fpt holen und
  aktualisieren, Live-Stick erstellen, fremde Rechner und Laptops vom Stick starten (Boot-Tasten, BIOS-Einstellungen,
  schwarzer Bildschirm), infizierte Platte reinigen (mit und ohne Ausbau, Dauer je Laufwerksart, Daten vorher
  retten), Windows 11 neu installieren, Verdacht auf BIOS-Schädling, Löschen für Verkauf/Entsorgung, Datenrettung,
  VeraCrypt, Zertifikate sichern, Schnellhilfe und der Ablauf einer neuen Version ohne GitHub-Actions-Kosten.
- **Neue [Funktionsreferenz](docs/FUNKTIONEN.md)**: jeder Menüpunkt (mit Erklärung und gleichwertigem Befehl), die
  Starteinträge des Live-Sticks, die Fernbedienung per Handy, alle 89 Assistenten der Oberfläche und alle Befehle.
  Sie wird aus dem Programm erzeugt; ein Test schlägt fehl, sobald eine Funktion nicht beschrieben ist. Vier
  Partitions-Assistenten hatten bisher keinen Beschreibungstext – ergänzt (Deutsch und Englisch).
- README mit Aufgaben-Wegweiser („Was möchtest du tun?“) und aktualisierten Funktionstabellen (Reinigen,
  Boot-Sicherheit, VeraCrypt, Carving); Handbuch, Anleitung und englische Texte verweisen auf den Leitfaden.
- **`scripts/programm.sh`**: baut `Programm/` lokal genau wie der Workflow (alle Systeme samt Mac-App auf Linux,
  bitgleich nachbaubar) und verweigert den Bau bei nicht committeten Änderungen.

### Live-System
- **Menü wieder auf dem Bildschirm** statt auf der seriellen Schnittstelle (bei manchen Laptops blieb der
  Bildschirm nach dem Start schwarz); in QEMU mit UEFI und Secure Boot geprüft.
- **USB-Sticks lassen sich wieder einhängen**: Das Zeichensatzmodul `nls_iso8859-1` fehlte (falscher Name im
  Bauskript), deshalb schlug `mount` eines FAT-Sticks mit „Invalid argument“ fehl. Wichtig, um Zertifikate aus dem
  Live-System auf einen Stick zu sichern – in QEMU mit FAT32- und exFAT-Stick geprüft.
- **Live-Stick geschützt**: Im Live-System verweigern `clean`, `wipe`, `usb`, `part` und die übrigen schreibenden Laufwerksbefehle ein
  fpt-Live-Medium („… ist ein fpt-Live-Medium“, bewusst nur mit `--force-system`). Bisher galt das nur für die
  Flottenlöschung – der nicht eingehängte Stick war für das Betriebssystem kein Systemlaufwerk.
- Boot-Tasten-Tabelle (`fpt bootsec --keys`) um **Terra/Wortmann** und **Clevo** (F7) ergänzt.
- **Neu: Zertifikate auf USB-Stick sichern** – Menüpunkt **24**, `fpt cert save ZIEL` und Assistent in der Oberfläche
  (auch per Handy). Ziel ist ein Ordner (Windows `E:\`, Mac `/Volumes/STICK`) oder unter Linux/im Live-System direkt
  ein USB-Stick, der kurz eingehängt wird (FAT32, exFAT, NTFS; nur USB-/Wechseldatenträger, nie die interne Platte,
  nie der Live-Stick). Jede Datei wird zurückgelesen und verglichen, danach die Prüfkette am Ziel geprüft; je Sitzung
  ein eigener Ordner, damit Prüfketten nicht vermischt werden. Im Live-System erinnert fpt nach jedem Zertifikat
  daran. In QEMU über das Menü durchgespielt (22 → 24, FAT32-Stick).
- **Secure-Boot-Status im Live-System** (Punkt 23): Die UEFI-Variablen wurden nicht eingehängt, deshalb stand dort
  immer „unbekannt“. Jetzt nur lesend eingehängt – geprüft mit echtem Start über shim/GRUB bei aktivem Secure Boot
  („EIN“) und mit einer Firmware ohne Secure Boot („nicht vorhanden“).
- Auswahllisten markieren den Live-Stick als `[LIVE-STICK]`; Menüpunkt 17 nennt VeraCrypt.

## [2.3.0] – 2026-11-29

### Programm
- **`Programm/`**: Version **2.3.0**; die **Mac-App wird vorerst nicht mehr ausgeliefert** (Signatur nur auf einem Mac möglich; der Workflow „Programme im Repository“ baut Windows und Linux neu).

### Neu: Verschlüsselung entfernen (nur eigene Laufwerke)
- **`fpt crack`** (Assistent „Vergessenes Kennwort suchen“): LUKS/BitLocker mit Wortliste, Regeln oder
  Maske durchprobieren (parallel). `--hash` gibt für BitLocker einen Hashcat/John-Hash aus. Keine
  Hintertür – starke Zufallskennwörter bleiben unknackbar.
- **`fpt findkey`** (Assistent „Schlüssel im Speicherabbild suchen“): AES-Schlüssel in RAM-Abbildern/
  hiberfil.sys finden (aeskeyfind-Verfahren, gegen FIPS-197 geprüft).
- **`fpt decrypt`** (Assistent „Dauerhaft entschlüsseln“): verschlüsseltes Laufwerk mit Kennwort in ein
  offenes Image/Laufwerk umwandeln.
- Wiederherstellungsschlüssel/.BEK-Datei öffnet weiterhin `fpt unlock` direkt.

### Neu: Verschlüsseln
- **`fpt encrypt`** (Assistenten „Container anlegen“, „Laufwerk/USB-Stick verschlüsseln“): Laufwerk,
  Partition oder neue Containerdatei als LUKS2 (AES-256-XTS, Argon2id) verschlüsseln – überall mit `crypt:`
  und unter Linux mit cryptsetup zu öffnen.
- **`fpt vault`** (Assistenten „Datei-Tresor anlegen/öffnen“): einen Ordner verschlüsselt in eine
  Tresordatei packen; optional ein **verborgener zweiter Tresor** mit eigenem Kennwort (einfache
  Abstreitbarkeit – kein vollwertiges verstecktes Volume wie VeraCrypt).
- **`fpt keyshare`** (Assistent „Schlüssel aufteilen“): ein Kennwort nach **Shamir** in n Teile aufteilen,
  von denen k genügen; je Teil optional ein QR-Code. Weniger als k Teile verraten nichts.

### Neu: Wiederherstellung – mehr Möglichkeiten
- **`fpt raid auto`** (Assistent „RAID/NAS automatisch zusammensetzen“): Mitglieder anhand ihrer
  md-/Synology-/QNAP-Metadaten gruppieren, Reihenfolge und fehlende Platten bestimmen, fertige
  `raid:md:…`-Angabe ausgeben und beurteilen, ob der Verbund (degradiert) lesbar ist.
- **`fpt carve --signatures DATEI`**: eigene Formatsignaturen (`endung:name:hex[:offset[:maxMB[:ende]]]`).
- **`fpt dbrecover`** (Assistent „Datenbank retten“): beschädigte **SQLite**-Datenbanken seitenweise
  auslesen (auch bei zerstörtem Schema) – rettet Datensätze, die ein Treiber ablehnt. PST/OST/EDB als
  ganze Datei per Carving/undelete retten und im Programm öffnen.
- **`fpt undelete --timeline-html`**: Zeitachse als **durchsuchbare, sortierbare HTML-Seite**.
- Vorschau liest schon bisher direkt vom (defekten) Laufwerk, ohne alles vorher zu kopieren.

### Neu: Löschung – mehr Möglichkeiten
- **Teillöschung**: `fpt wipe GERÄT --part N` löscht nur eine Partition, der Rest bleibt erhalten
  (Schalter in der Oberfläche).
- **Wiederherstellungs-Gegenprobe**: `fpt wipe … --proof` durchsucht den gelöschten Bereich danach per
  Carving und vermerkt im Zertifikat, dass nichts mehr auffindbar ist.
- **Sammel-Löschbericht als PDF**: `fpt cert report ORDNER` fasst viele Zertifikate zu einem Nachweis
  zusammen – mit Firmenlogo (`fpt config logo`), Summen und Unterschriften-Feldern (Assistent in der GUI).
- **Zweitunterschrift/Zeuge** auf jedem Zertifikat (HTML und Text); die erreichte NIST-Stufe und das
  Verfahren stehen ausgewiesen im Zertifikat.
- Automatische Löschung beim Anschließen bleibt die **Löschstation** (`fpt station`); zeitgesteuert über
  die Aufgabenplanung des Betriebssystems.

### Neu: Praktische Extras
- **`fpt photos sort`** (Assistent „Fotos nach Datum sortieren“): gerettete Fotos nach EXIF-Aufnahmedatum
  in Jahr/Monat-Ordner einsortieren, Duplikate überspringen.
- **`fpt photos dups`** (Assistent „Doppelte Dateien finden“): inhaltsgleiche Dateien finden, optional löschen.
- **`fpt part shrink`** (Assistent „Partition verkleinern“, Linux): Dateisystem und Partition verkleinern
  (ext2/3/4 via resize2fs, NTFS via ntfsresize) als Vorstufe zum Klonen auf eine kleinere SSD (dann
  `clone --used-only`).
- **`fpt bootrepair`** (Assistent „Windows-Startreparatur“): EFI-Bootdateien (bootmgfw.efi) auf der ESP
  wiederherstellen, z. B. nach Klonen oder MBR→GPT; liest die Datei direkt aus dem NTFS, ohne Windows.

### Neu: Für den Profi-Einsatz
- **`fpt config`**: dauerhafte Einstellungen (Bearbeiter, Organisation, **Firmenlogo**, Zertifikatsordner,
  Zentrale) – Vorgaben für alle Befehle. Das Logo erscheint oben auf jedem Zertifikat.
- **`fpt support`**: Support-Paket (Version, Betriebssystem, Laufwerksliste, Einstellungen ohne Geheimnisse)
  als ZIP für Fehlerberichte.
- **`fpt update --check`**: zeigt die Version und prüft gegen eine einstellbare Update-Quelle.
- **`fpt monitor`** (Assistent „Dauerüberwachung“): Temperatur, defekte/schwebende Sektoren und Zustand
  fortlaufend überwachen, Verlauf als JSONL, Warnung bei Schwellwerten; `--once` für Cron/Zeitpläne.
- **`fpt search`** (Assistent „Stichwortsuche im Laufwerk“): Text, Hex-Folge oder UTF-16 in den Rohdaten
  eines Laufwerks/Images suchen – auch in freiem Speicher und gelöschten Bereichen.

### Neu: Smartphones
- **`fpt mobile`** (Assistenten „Smartphone: Infos / sichern / löschen“): Android über adb, iPhone/iPad über
  libimobiledevice. `list`/`info` (Modell, IMEI, OS, Verschlüsselung, Konten), `backup` (Fotos, Videos,
  Dokumente auf Dateiebene), `wipe` (Werksreset = Krypto-Löschung bei verschlüsselten Geräten, mit
  Zertifikat). Warnt vor der Aktivierungssperre. Mit nachgebildetem adb getestet.

### Neu: Wiederherstellung deutlich besser
- **Über 100 Carving-Formate** (vorher ~20): zusätzlich RAR, 7z-Varianten, tar, xz, zstd, lz4, bzip2, CAB,
  PSD, ICO/CUR, JPEG 2000, Fujifilm/Sigma-RAW, ASF/WMV/WMA, FLV, AIFF, AMR, pcap, Outlook-PST/OST, RTF,
  PEM, ELF, TrueType/OpenType/WOFF. Jede gefundene Datei wird auf Unversehrtheit geprüft (**heil/
  teilweise/beschädigt**, Spalte „zustand“ im CSV).
- **`fpt repair`** (Assistent „Bilder/Videos reparieren“): abgeschnittene JPEG/PNG bekommen ihre
  Abschlussmarke, Müll vor dem Bildanfang wird entfernt, MP4-Atomlänge korrigiert.
- **`fpt undelete --deep`** (Schalter „Tiefensuche“): durchsucht das ganze Laufwerk nach verlorenen oder
  formatierten Dateisystemen, nicht nur die ersten 2 GiB.
- **Trefferansicht in der Oberfläche**: Filter nach Typ und Größe, „Gute Chance wählen“ mit einem Klick,
  Miniaturansicht (Galerie) für Bilder.

### Neu: Löschen passend zur Laufwerksart
- **`fpt wipe` wählt selbst** (`--method auto`, Standard auch für Löschstation, Flottenlöschung, Textmenü
  und Oberfläche): Festplatte überschreiben; SSD/NVMe/SSD am USB-Adapter per **Firmware-Löschung** (erfasst
  Reserve- und Over-Provisioning-Bereiche); Hybridfestplatte Firmware-Löschung + Überschreiben;
  USB-Stick/Speicherkarte einmal überschreiben, vollständig prüfen, TRIM. `--plan` zeigt das Vorgehen vorher.
- **Markerkontrolle**: vor jeder Firmware-Löschung 64 Zufallsmarker – entlarvt Firmware, die „gelöscht“
  meldet, ohne zu löschen, auch auf leeren Laufwerken; dann automatisch Ersatzweg (Überschreiben + TRIM).
- **Mehrfachdurchgänge auf Flash** nur noch mit ausdrücklicher Bestätigung (`--flash-passes`), mit Anzeige
  der Schreibmenge und der bisher geschriebenen Datenmenge.
- **Ehrliches Zertifikat**: Laufwerksart, Vorgehen, erreichte NIST-Stufe (Clear/Purge), was erfasst wurde
  (Reservebereiche ja/NEIN), umgeleitete Sektoren, Markerkontrolle, Stichprobe danach.
- **Krypto-Löschung** (`fpt crypto-erase GERÄT[#PARTITION]`, Assistent): LUKS1/LUKS2 und BitLocker in
  Sekunden – Schlüsselbereiche vernichten, Kontrolle, Zertifikat. Geprüft mit cryptsetup und echten
  BitLocker-Abbildern.
- Simulator um Festplatte, Hybridplatte, USB-Stick und USB-Adapter erweitert (Tests aller Laufwerksarten).

### Behoben
- **„Wiederherstellung für GPT-Laufwerk nicht unterstützt“** bei „Gelöschte Dateien suchen“: Fand sich in der
  GPT keine Partition mit erkanntem Dateisystem, wurde das ganze Laufwerk als Dateisystem geöffnet. Jetzt:
  gelöschte Partitionen werden in den ersten 2 GiB automatisch wiedergefunden, BitLocker-/LUKS-Partitionen
  mit dem angegebenen Kennwort entsperrt, überschriebene Dateisysteme und falsche Partitionsnummern klar
  gemeldet – mit dem Hinweis auf „Verlorene Partitionen suchen“ und „Dateien nach Signatur suchen“.

### Neu (Vergleich mit Profi-Software, Punkte 1–10)
- **MBR ↔ GPT ohne Datenverlust** (`fpt part convert GERÄT gpt|mbr [--dry-run]`, Assistent „MBR ↔ GPT
  umwandeln“): Typen werden übersetzt, alte Tabelle automatisch gesichert; gegen sfdisk/sgdisk/fsck geprüft.
- **Rechner-Inventar** (`fpt inventory`, `--computer` beim Löschen, automatisch bei der Flottenlöschung):
  Hersteller, Modell, Seriennummer, Typ, CPU, Arbeitsspeicher (SMBIOS), Akku-Zustand – Linux (DMI/SMBIOS),
  Windows (CIM), macOS (system_profiler); im signierten Zertifikat und in der Zentrale.
- **Etiketten mit QR-Code** (`--label`, `fpt cert label`, Zentrale, Assistent „Etiketten drucken“): A4-Bogen
  oder Etikettendrucker 62 × 29 mm; eigener QR-Erzeuger (Versionen 1–10, UTF-8), gegen zbar geprüft.
- **Dateivorschau** in der Liste gefundener Dateien: Bilder, Video, Audio, PDF, Text, sonst Hex – vor dem
  Wiederherstellen, ohne das Laufwerk zu verändern (`fpt undelete … --limit 20M` holt nur den Anfang).
- **LVM2 lesen** (Synology SHR, QNAP, Linux): `fpt lvm show`, Quelle `lvm:PV1+PV2#VOLUME` in allen
  Befehlen, auch verschachtelt (`lvm:raid:md:…#volume_1`); linear, gestreift, Spiegel; Hinweis, wenn ein
  PV direkt angegeben wird. Testdaten mit echtem lvm2 erzeugt (`scripts/mklvmtest.sh`).
- **Rettung mit Vorrang** (`fpt rescue --fs-first`, in der Oberfläche voreingestellt): zuerst
  Dateisystem-Metadaten, dann belegte Daten, freier Platz zuletzt – wie DeepSpar/HDDSuperClone.
- **Fernbedienung per Handy/Laptop** (`fpt gui --remote`, Live-Starteintrag „Fernbedienung“, Menüpunkt):
  grafische Oberfläche über HTTPS mit eigenem Zertifikat und Zugangsschlüssel, QR-Code im Terminal;
  in der VM Ende zu Ende geprüft. Live-Menü zusätzlich mit Löschstation.
- **Windows-Schattenkopien** (`fpt vss list`, Quelle `vss:QUELLE#N`, Assistent „Frühere Versionen“): frühere
  Dateistände aus Schattenkopien lesen – nach libvshadow umgesetzt, mit nachgebildeten Schattenkopien
  auf echtem NTFS geprüft; noch nicht mit Schattenkopien eines echten Windows.
- **Löschstation** (`fpt station --confirm-station`, Assistent „Löschstation“): neu angeschlossene Laufwerke
  automatisch erkennen und parallel löschen, mit Zertifikat, Etikett und Meldung an die Zentrale;
  Wartezeit, in der Herausziehen abbricht; vorhandene Laufwerke bleiben unberührt.
- **Nur belegte Bereiche klonen/sichern** (`--used-only` bei `clone` und `image create`): Belegungskarten
  für NTFS, ext2/3/4, FAT, exFAT; gegen fsck und e2fsprogs geprüft (freier Platz genullt → keine Fehler).
- **Software-Schreibschutz** (`fpt writeblock GERÄT [--off] [--status]`, `--write-block` bei `image create`
  und `rescue`, Assistent „Schreibschutz“): Linux per Kernel (BLKROSET, samt Partitionen), Windows per
  Datenträgerattribut; in der Fallakte vermerkt. Unter Linux am Loop-Gerät geprüft.
- **PDF-Zertifikate**: jedes Lösch-/Prüfzertifikat zusätzlich als PDF (eigener PDF-Erzeuger, Umlaute,
  QR-Code), gegen pdfinfo/pdftotext und zbar geprüft.
- **Auftragsverlauf**: abgeschlossene Aufträge der Oberfläche bleiben über Neustarts erhalten (letzte 200).
- **Verschlüsselte Images** (`fpt image create … --encrypt` bzw. Endung `.luks`): LUKS2-Container mit
  AES-256-XTS und Argon2id, mit `cryptsetup open` und als `crypt:DATEI` lesbar; `image verify` und
  `image restore` entschlüsseln selbst. Gegen cryptsetup und eine unabhängige AES-XTS-Implementierung geprüft.

### Neu
- **Netzwerkstart mit Secure Boot** für die Flottenlöschung: `fpt fleet server --iso` liefert den signierten
  shim und den signierten Netz-GRUB aus dem Live-ISO über einen **eingebauten TFTP-Server** (nur lesend,
  blksize/tsize) und per HTTP (UEFI-HTTP-Boot). Secure Boot muss nicht mehr abgeschaltet werden.
  In einer VM mit erzwungenem Secure Boot Ende zu Ende geprüft (Start, Löschen, Zertifikat, Ausschalten).
- **Englische Befehlsausgaben**: `fpt --lang en …` bzw. `FPT_LANG=en` übersetzt Hilfe, Optionen, Meldungen,
  Fortschritt und Fehlermeldungen (rund 1 150 Einträge, eingebettete Teilmeldungen werden mitübersetzt).
  Die GUI startet ihre Aufträge in der gewählten Sprache.
- **Zentrale ausgebaut**: benannte Zugänge je Mitarbeiter/Standort (`fpt fleet zugang`, sofort gültig und
  widerrufbar, in der Übersicht vermerkt); Filter nach Kunde, Zeitraum und Suchtext für Übersicht und
  CSV-Export; **Sammelbericht** (druckbarer Löschnachweis je Kunde).
- Mehr Tests auf Befehlsebene (rescue, clone, carve, hex, bench, surface, info/smart/vendor am Simulator,
  Zentrale-Zugänge) – Abdeckung der Befehle von 23 % auf 41 %.
- **Englische Dokumentation**: [README.en.md](README.en.md) und [docs/GUIDE.md](docs/GUIDE.md).
- Live-System: Startmenüeintrag „English, US keyboard“ (`kbd=us fpt.lang=en`).

- **Oberflächentest aller Assistenten** (`scripts/guitest`, Playwright): alle 56 Assistenten auf Deutsch und Englisch,
  Prüfung auf JavaScript-Fehler und vergessene deutsche Texte, 17 Aufträge per Klick gegen Image-Dateien und
  den Laufwerkssimulator (inkl. Bestätigungsdialog); läuft in `scripts/check.sh`, wenn Node.js + Playwright da sind.
- Übersetzungsprüfung als Test (`TestAllTextsTranslated`), Zugänge der Zentrale in der Oberfläche,
  weitere Befehlstests (Partitionieren, RAID, LUKS mit cryptsetup, USB) – Befehlsabdeckung 45 %.

### Behoben
- Oberfläche: „Dateien per Signatur suchen“, „Verlorene Partitionen suchen“, „Gesundheit/SMART“ und
  „Defektes Laufwerk sichern“ ließen sich mit der Standardauswahl („alle“, „kein Selbsttest“, „nur anzeigen“)
  nicht starten („Bitte … angeben“).
- Oberfläche: JavaScript-Fehler, wenn die Auftragsansicht verlassen wurde, während der Auftrag noch lief.
- Englische Oberfläche: Knopf „Starten“ und Tooltip „Laufwerke neu einlesen“ waren nicht übersetzt; Live-System
  zeigt bei `fpt.lang=en` auch Menü und Begrüßung auf Englisch.

### Geändert
- **Standardsprache ist immer Deutsch** (österreichische Schreibweise, Datumsformat de-AT) – auch die GUI
  richtet sich nicht mehr nach der Browsersprache; Englisch nur auf ausdrücklichen Wunsch.
- Windows: Verknüpfungen landen im tatsächlichen Desktop-/Startmenü-Ordner (auch bei OneDrive-Umleitung);
  der Relais-Befehl (`--power-cycle cmd:`) wird unverändert an cmd.exe übergeben (Anführungszeichen, Leerzeichen).

### Hinweis
- `Programm/`: Windows und Linux sind Version 2.2.0 (lokal mit offiziellem Go 1.27.4 gebaut,
  per `scripts/reproduce` bitgleich nachgebaut); die **Mac-App bleibt vorerst 2.1.0**, bis der Mac-Bauschritt
  wieder läuft (Signatur nur auf einem Mac möglich).

### Verbessert
- **GitHub-Actions-Minuten drastisch reduziert**: Pushes starten keine Workflows mehr; `scripts/check.sh`
  prüft lokal alles, was die CI geprüft hat (Format, vet für 9 Zielsysteme, Tests 64/32 Bit,
  Kreuzkompilieren, GUI-Test; `--voll` mit Fuzzing und Live-ISO). „Programme im Repository“ baut auf
  Linux und nutzt macOS nur noch ~30 s zum Signieren; Release ohne teuren 3-System-Testjob;
  „Test und Build“ und „Volltest“ nur noch auf Knopfdruck.

## [2.2.0] – 2026-11-25

### Neu
- **Lizenz: Apache License 2.0** (`LICENSE`, `NOTICE`); Lizenzangabe in `fpt version`, in der GUI,
  in der Mac-App und im Release. Das Live-ISO enthält unter `/LIZENZEN` die Paketversionen und
  Lizenztexte aller enthaltenen Fremdprogramme (Linux, BusyBox, GRUB, shim, SYSLINUX).

### Neu (Sicherheit)
- **Hardware-Löschung entlarvt lügende Firmware**: `fpt sanitize` nimmt vor der Löschung Fingerabdrücke
  (SHA-256) von 256 zufälligen Blöcken und vergleicht danach. Meldet die Firmware Erfolg, obwohl Daten
  unverändert sind, lautet das Zertifikat **FEHLGESCHLAGEN** (bisher nur beschreibende Nachkontrolle).
- **Simuliertes Laufwerk** (ATA und NVMe, im Arbeitsspeicher): beantwortet IDENTIFY, Security Erase,
  Sanitize, NVMe Format, HPA/DCO wie echte Hardware; Varianten „lügende Firmware“, HPA, frozen.
  Nutzbar für Tests und Trockenläufe: `FPT_SIM=1 fpt sanitize sim:ata` (auch `sim:nvme:lie` u. a.).
- Tests: Hardware-Löschung (vorher 0 %, jetzt 69 % Abdeckung) und Befehle (1 % → 23 %:
  sanitize, hpa, wipe mit Zertifikatsprüfung und Manipulationserkennung, part, image, undelete, shred).

- **Hardware-Prüfprogramm** `fpt hwtest GERÄT [--destructive] [--all-methods]` (GUI: Diagnose →
  Hardware-Prüfung): Identifikation, SMART, Löschverfahren, HPA/DCO, Opal, Direktlesen; mit
  `--destructive` Schreib-/Lesetest, HPA setzen/entfernen und jede Hardware-Löschung mit
  Fingerabdruck-Kontrolle. Prüfprotokoll als JSON/Text zum Einreichen.
- **Flottenlöschung**: `fpt fleet server` – Zentrale nimmt Löschzertifikate per TLS (fester Fingerabdruck,
  Zugangsschlüssel) entgegen, prüft jede Signatur, Übersicht im Browser, CSV-Export; mit `--iso` Netzwerkstart
  (iPXE, dnsmasq-Vorlage) des Live-Systems, das bei `fpt.auto=wipe` nach einem Countdown alle Laufwerke außer
  Startmedium und eingehängten löscht und meldet (`fpt fleet agent`). `--report` bzw. `FPT_REPORT` für
  `wipe`, `sanitize`, `destroy`. Ende-zu-Ende in einer VM mit dem echten Live-System geprüft.
- **Englische Oberfläche**: Umschalter 🌐 in der Seitenleiste (Standard nach Systemsprache); alle
  Rubriken, Assistenten, Felder, Meldungen und Hilfetexte übersetzt. Ausgaben der Befehle im
  Auftragsprotokoll bleiben deutsch.
- **Vernichtungszertifikat** `fpt destroy` (GUI: Sicher löschen → Physische Vernichtung dokumentieren):
  signiert, mit DIN-66399-Stufe (Prüfung Materialklasse ↔ Medienart, Degausser nur für magnetische
  Medien), Vernichtungsgerät, Dienstleister, Zeuge, Fotos (SHA-256) und Verknüpfung mit dem geprüften
  Löschzertifikat. Handbuch: Entscheidungstabelle „Löschen oder vernichten?“ inkl. ehrlicher Grenze bei
  Verschlusssachen.
- **Hängende Laufwerke automatisch wiederbeleben**: `fpt rescue … --power-cycle auto|usb-port:HUB:PORT|
  scsi-reattach|cmd:BEFEHL` erkennt Hänger (Zeitlimit) und verschwundene Laufwerke, sichert die
  Mapdatei, schaltet aus/ein (USB-Hub-Port, SCSI-Neuerkennung oder Relais/smarte Steckdose), erkennt das
  Laufwerk an der Seriennummer wieder und rettet weiter; GUI-Option im Rettungsassistenten.
- **Zeitachse / Bodyfile**: `undelete --timeline zeitachse.csv` (chronologisch, MACB) und `--bodyfile`
  (The-Sleuth-Kit-Format für mactime, Autopsy, Plaso); alle Dateisysteme liefern jetzt Änderungs-,
  Zugriffs-, Metadaten- und Erstellungszeit (auch gelöschter Dateien); gegen TSK `fls -m` geprüft.
- **Fallakte mit lückenlosem Protokoll** (Chain of Custody): `fpt fall neu|beweis|uebergabe|notiz|datei|
  zeigen|pruefen|bericht|abschliessen`; Protokoll als SHA-256-Hash-Kette (Ändern, Löschen, Einfügen wird
  erkannt), Abschluss mit Ed25519-Signatur, HTML-Bericht. Mit `--fall ORDNER`/`FPT_FALL` werden alle
  Befehle samt Ergebnis-Hashwerten (E01, Images, Zertifikate, Prüfprotokolle, Hashliste geretteter
  Dateien) vermerkt. GUI: Rubrik „Fallakte“, aktive Akte gilt für alle Aufträge.
- **E01 schreiben** (forensische Sicherung, EnCase-6-kompatibel): `fpt image create QUELLE beweis.E01
  --case … --evidence … --examiner … --description … --notes …`, Segmente (`--segment-size`), MD5 und
  SHA-1 im Abbild, unlesbare Bereiche vermerkt (`--skip-errors`); `fpt image verify beweis.E01` prüft
  gegen die gespeicherten Hashwerte. Gegen libewf geprüft (ewfverify, ewfinfo). GUI: *Klonen & Images →
  Forensische Sicherung (E01)*.
- **Reproduzierbare Builds**: jede Ausgabe (Release, `Programm/`) enthält `BUILDINFO.txt`;
  `go run ./scripts/reproduce ORDNER` baut alle Dateien aus dem angegebenen Commit nach und vergleicht
  bitgenau. `fpt version` zeigt den Quellcode-Stand (Commit).

### Verbessert
- Stichproben-Verifikation beim Löschen und die Inhaltskontrolle wählen ihre Prüfstellen mit
  kryptographischem Zufall (`crypto/rand`) – nicht vorhersagbar, auch nicht für manipulierte Firmware.
- CI sparsam für private Repositories: bei jeder Änderung nur Linux (inkl. 32 Bit und GUI-Test);
  Windows/macOS im neuen Workflow „Volltest“ (manuell und bei neuer Versionsnummer); Doku-Änderungen
  lösen keinen Lauf aus. Neuer Workflow „Fuzzing“ für alle 14 Fuzz-Ziele mit wählbarer Dauer.

## [2.1.0] – 2026-11-25

### Neu
- **Grafische Oberfläche im eigenen Programmfenster** (`fpt gui`): Übersicht mit Laufwerkskarten und
  Partitionsgrafik, Laufwerksansicht mit SMART, Assistenten für alle Funktionen, Dateiauswahl,
  parallele Aufträge mit Fortschritt/Restzeit/Benachrichtigung, Ergebnisliste gelöschter Dateien mit
  Auswahl, Zertifikatsübersicht, Hell/Dunkel-Modus. Fenster schließen beendet fpt.
- Windows: Doppelklick auf `fpt.exe` öffnet die GUI; zusätzlich `fpt-gui-*.exe` ohne Konsolenfenster;
  Administratorrechte werden per UAC angefordert.
- **Einfacher Start auf allen Systemen**: macOS-Programm „Festplatten-Toolkit.app“ (Universal: Intel und
  Apple Silicon, `fpt-macos-app.zip`); Start ohne Terminal (Doppelklick) öffnet auf Windows, macOS und
  Linux direkt die GUI; Administratorrechte per Systemdialog (UAC, macOS-Administratordialog, polkit),
  das Fenster läuft als angemeldeter Benutzer; `fpt install-desktop` bzw. *Info → Einrichten* legt
  Startmenü-/Desktop-Verknüpfung (Windows) bzw. Anwendungsmenü-Eintrag (Linux) mit Programmsymbol an.
- **Fertige Programme im Repository** (Ordner `Programm/`): nach „Download ZIP“ oder `git clone` sofort
  startbar über `Starten-Windows.cmd`, `Programm/Mac/Festplatten-Toolkit.app` bzw. `Starten-Linux.sh`.
  Die CI erneuert sie nur bei einer neuen Versionsnummer (ca. 20 MB je Version).
- Windows: das Fensterprogramm öffnet auch ohne „gui“ im Namen direkt die Oberfläche.
- **Anleitung für Einsteiger** (`docs/ANLEITUNG.md`): Herunterladen, Starten auf allen Systemen, die
  Oberfläche und die häufigsten Aufgaben Schritt für Schritt mit Bildschirmfotos; in der GUI unter
  *Info & Hilfe → Erste Schritte* verlinkt.
- `undelete --json` (Ergebnisliste) und `--select DATEI` (nur ausgewählte Dateien retten).
- Maschinenlesbarer Fortschritt aller Befehle (`FPT_PROGRESS=json`).
- **zstd**-Decoder (RFC 8878): btrfs-Dateien mit zstd-Kompression (Standard bei Fedora/openSUSE).
- **btrfs über mehrere Laufwerke**: RAID0/1/1C3/1C4/10/5/6, RAID5 mit einer und RAID6 mit zwei
  fehlenden Platten (P/Q-Parität, Daten und Metadaten); Anzeige „x von y Geräten“;
  Mitglieder automatisch gefunden oder per `undelete --member`.
- **xz/LZMA**-Decoder: LZMA-komprimierte Apple-DMG (ULMO).
- **Ex01 (EWF2)**: forensische Abbilder von EnCase 7+, auch mehrteilig (zlib/bzip2, Füllmuster-Chunks).
- **Mehrteilige DMG** (`.dmg` + `.002.dmgpart` …) mit Plausibilitätsprüfung.
- **GUI-Rauchtest in der CI** mit echtem Browser im App-Modus auf Windows (Edge), macOS und Linux.

### Behoben
- `image create` scheiterte bei Quelldateien, deren Größe kein Vielfaches von 512 Byte ist
  (Direktmodus jetzt nur noch für Laufwerke).
- Oberfläche: Anzeige „2 Durchgänge“ statt „2 Durchgange“ bei Löschverfahren.
- Oberfläche: Fehler „d.table.parts is not iterable“ in allen Assistenten, sobald ein Laufwerk eine
  Partitionstabelle ohne Partitionen hat (z. B. neue oder leere Platte).
- Interaktives Menü: bei geschlossener Eingabe (z. B. Start ohne Terminal) endet fpt, statt das Menü
  endlos neu auszugeben.

## [2.0.0] – 2026-11-24

### Neu
- **Windows-Installationssticks** (`fpt usb windows`, automatisch bei `usb write`): eigener UDF-Leser,
  FAT32-Stick mit UEFI-Start (Secure Boot bleibt möglich) und BIOS-Start über GRUB; `install.wim`
  über 4 GiB wird verlustfrei in `.swm`-Teile geteilt.
- **Secure Boot** für Live-ISO und Multiboot-Stick (signierter shim und GRUB, signierter Kernel).
- **APFS/FileVault**-Entschlüsselung mit Kennwort oder Wiederherstellungsschlüssel (auch aus
  CoreStorage konvertierte Volumes); `fpt unlock` erkennt FileVault.
- **Transparente Kompression**: APFS (zlib, LZVN, LZFSE) und btrfs (zlib, LZO) – Decoder selbst
  implementiert.
- **btrfs**: Dateien, gelöschte Dateien und frühere Versionen retten (ein Gerät, Subvolumes).
- **Apple-DMG** als Quelle für alle Befehle (roh, zlib, bzip2, ADC, LZFSE).
- **HFS+**: stark fragmentierte Dateien über den Extents-Overflow-Baum.
- **TCG Opal**: Entsperren und Sperren mit Kennwort (sedutil-kompatibel oder Klartext),
  Sperrbereiche, Shadow-MBR.
- Live-System: **deutsche Tastatur** als Standard, Umschalten mit `tastatur`, Bootmenü-Eintrag für US.
- Browser-Oberfläche und Menü mit allen Funktionen (RAID, Entschlüsselung, Opal, Netzwerk,
  Multiboot, Windows-Stick, VHD-Export); Kennwörter nur über Umgebungsvariablen.
- Handbuch (`docs/HANDBUCH.md`), Release-Workflow mit Prüfsummen.

### Verbessert
- FAT32-Schreiber: Groß-/Kleinschreibung wie FAT, gleichnamige Dateien werden ersetzt.
- `undelete` meldet Fehler (z. B. falsches Kennwort) mit Rückgabewert ≠ 0.
- CI testet zusätzlich als 32-Bit-Programm.

### Behoben
- Absturz von `rescue --direct` auf 32-Bit-Systemen (Ausrichtung atomarer Zähler).
- Alias `oberflaeche` war doppelt vergeben (jetzt: `gui`; Oberflächentest: `oberflaechentest`).

## [1.0.0] – 2026-11-24

Erste Version: sicheres Löschen nach 25 Standards mit signierten Zertifikaten, Hardware-Löschung
(ATA/NVMe/SCSI), HPA/DCO, Rettungs-Imaging (ddrescue-kompatibel, Direktmodus), Undelete für NTFS, FAT,
exFAT, ext2/3/4, XFS, HFS+, APFS, File Carving, Partitionierung und Partitionssuche, Klonen und Images,
SMART, Oberflächentest, Benchmark, Fälschungstest, virtuelle Datenträger (VHD, VHDX, VMDK, QCOW2,
VDI, E01), RAID-Rekonstruktion, BitLocker/LUKS, Netzwerk-Rettung, TCG-Opal-Status und PSID-Reset,
bootfähiges Live-System und Multiboot-Stick, Browser-Oberfläche.
