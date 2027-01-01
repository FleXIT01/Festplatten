# Anleitung: Festplatten-Toolkit installieren und benutzen

🇬🇧 **English: [GUIDE.md](GUIDE.md)**

Diese Anleitung erklärt Schritt für Schritt, wie man das Festplatten-Toolkit (kurz **fpt**) auf
Windows, macOS oder Linux startet und die wichtigsten Aufgaben erledigt. Vorkenntnisse sind nicht
nötig. Alle Einzelheiten und Sonderfälle stehen im [Handbuch](HANDBUCH.md), komplette Abläufe für
konkrete Aufträge (z. B. infizierten Laptop reinigen und Windows neu installieren) im
[Praxis-Leitfaden](PRAXIS.md), jede Funktion auf einen Blick in der [Funktionsreferenz](FUNKTIONEN.md).

**Was fpt kann:** Festplatten, SSDs, USB-Sticks und Speicherkarten sicher löschen (mit Zertifikat),
gelöschte Dateien zurückholen, defekte Laufwerke retten, Laufwerke klonen, prüfen und reparieren,
verschlüsselte Laufwerke öffnen und startfähige USB-Sticks erstellen.

> **Wichtig:** Löschen, Klonen und Partitionieren überschreiben Daten **unwiderruflich**. fpt fragt
> vorher nach und verlangt das Eintippen von „LÖSCHEN“. Prüfen Sie trotzdem immer, welches Laufwerk
> ausgewählt ist (Modell und Größe).

---

## Schnellhilfe: Welches Problem?

Finden Sie Ihre Lage in der linken Spalte – rechts steht, was zu tun ist. Die Spalte „Befehl“ ist für
die Kommandozeile; in der Oberfläche heißt der Weg wie in der mittleren Spalte.

| Ihre Lage | In der Oberfläche | Befehl |
|---|---|---|
| Datei/Ordner versehentlich gelöscht, Papierkorb geleert | Datenrettung → **Gelöschte Dateien suchen** | `fpt undelete` |
| Speicherkarte/Stick formatiert, nichts mehr sichtbar | Datenrettung → **Dateien per Signatur suchen** (Carving) | `fpt carve` |
| Fotos, Videos, Musik, Office-Dateien von voller Karte zerstückelt, nur halb lesbar | **Dateien per Signatur suchen** – setzt Bruchstücke von selbst zusammen | `fpt carve` |
| Gerettetes Foto/Office-Dokument öffnet nicht oder nur halb | Datenrettung → **Bilder/Videos reparieren** – heile Teile bleiben bitgenau | `fpt repair` |
| Unklar, ob auf der Karte/Platte überhaupt noch etwas ist (oder ob sie verschlüsselt ist) | Datenrettung → **Datenkarte** – zeigt in Minuten, wo Fotos, Text, Verschlüsseltes, Leeres liegt | `fpt datamap --quick` |
| Gelöschtes Dokument schon überschrieben – sind noch Reste da? | Datenrettung → **Datei-Slack auswerten** – Reste hinter dem Ende vorhandener Dateien | `fpt slack` |
| Fotos gelöscht und schon überschrieben (Windows/Linux) | Datenrettung → **Vorschaubilder retten (Windows/Linux)** | `fpt thumbs` |
| Carving abgebrochen (Strom weg, Stick abgezogen) | Auftrag → **Carving fortsetzen** | `fpt carve … --resume` |
| Laptop/PC defekt, Daten herunterholen | Datenrettung → **Defektes Laufwerk sichern**, danach Dateien suchen | `fpt rescue`, dann `fpt undelete` |
| Festplatte klickt oder ist sehr langsam | **Defektes Laufwerk sichern** (schonend, direkt) – nicht mehr normal zugreifen | `fpt rescue --direct --fs-first` |
| PC/Platte verkaufen oder entsorgen | Sicher löschen → **Laufwerk löschen** (mit Zertifikat) | `fpt wipe --method auto` |
| Einzelne Dateien spurlos entfernen | Sicher löschen → **Dateien/Ordner löschen** | `fpt shred` |
| Auf eine neue, größere SSD umziehen | Klonen & Images → **Laufwerk klonen** (Häkchen „Hauptpartition ausdehnen“) | `fpt clone --extend` |
| C: ist zu klein, dahinter ist Platz | Partitionen → **C: vergrößern** | `fpt part ausdehnen` |
| Platz für ein zweites System (z. B. Linux) | Partitionen → **Platz für Linux schaffen** | `fpt part platz` |
| Partitionen verschieben oder in der Größe ändern | Partitionen → **Partitionen bearbeiten** | `fpt part umbau` |
| Verschlüsseltes Laufwerk öffnen (BitLocker/LUKS/VeraCrypt/FileVault) | Verschlüsselung → **Verschlüsseltes Laufwerk öffnen** | `fpt unlock` |
| USB-Stick oder Laufwerk verschlüsseln | Verschlüsselung → **Laufwerk oder USB-Stick verschlüsseln** | `fpt encrypt` |
| Dateien verschlüsselt verschicken | Verschlüsselung → **Dateien oder Ordner verschlüsseln (ZIP)** | `fpt encrypt … --zip` |
| Eigenes Kennwort vergessen | Verschlüsselung → **Kennwort suchen** | `fpt crack` |
| Ist das (gebrauchte) Laufwerk in Ordnung? | Diagnose → **Laufwerks-Check** | `fpt check` |
| Ist der billige Stick wirklich so groß? | Diagnose → **Fälschungstest USB/SD** | `fpt fakecheck` |
| Ist die Platte noch gesund? | Diagnose → **Gesundheit / SMART** | `fpt smart` |
| Windows startet nach Klonen/Umbau nicht mehr | USB & Start → **Windows-Startreparatur** | `fpt bootrepair` |
| Rechner (Linux oder Windows) startet nicht mehr | Vom Live-Stick: USB & Start → **System startet nicht** ([Anleitung](#mein-rechner-startet-nicht-mehr)) | `fpt sysrepair` |
| Windows startet nicht, Systemdateien sind zerstört | USB & Start → **Windows-Reparatur-Stick** ([Anleitung](#windows-der-reparatur-stick)) | `fpt usb windows ISO GERÄT --repair` |
| Bootfähigen USB-Stick erstellen | USB & Start → **Stick erstellen** | `fpt usb` |

Jede dieser Aufgaben ist unten ausführlich beschrieben; ganz durchgespielte Beispiele mit allen
Schritten stehen im [Handbuch](HANDBUCH.md#durchgespielte-beispiele).

---

## Inhalt

1. [Herunterladen](#1-herunterladen)
2. [Installieren und starten](#2-installieren-und-starten)
   – [Windows](#windows) · [macOS](#macos) · [Linux](#linux) · [Rechner startet nicht mehr](#rechner-startet-nicht-mehr-live-system)
3. [Die Oberfläche](#3-die-oberfläche)
4. [Laufwerk sicher löschen (vor Verkauf oder Entsorgung)](#4-laufwerk-sicher-löschen)
5. [Gelöschte Dateien zurückholen](#5-gelöschte-dateien-zurückholen)
6. [Weitere häufige Aufgaben](#6-weitere-häufige-aufgaben)
7. [Probleme lösen](#7-probleme-lösen)
8. [Deinstallieren](#8-deinstallieren)

---

## 1. Herunterladen

Sie brauchen genau **eine** Datei für Ihr System. Ein Klick lädt die neueste Version:

| Ihr System | Datei |
|---|---|
| Windows 10 / 11 | [`fpt-gui-windows-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) |
| Windows auf ARM (z. B. Surface Pro X) | [`fpt-gui-windows-arm64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-arm64.exe) |
| Windows 7 / 8 / 8.1 (ohne Fernbedienung, siehe unten) | [`fpt-gui-windows-legacy-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-legacy-amd64.exe) |
| Mac (Intel oder Apple M1/M2/M3/M4), macOS 11 oder neuer | [`fpt-macos-app.zip`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip) |
| Linux (normaler PC) | [`fpt-linux-amd64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) |
| Linux auf Raspberry Pi | [`fpt-linux-arm64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-arm64) (64 Bit) bzw. [`fpt-linux-armv7`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-armv7) (32 Bit) |
| Rechner startet nicht mehr | [`fpt-live.iso`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-live.iso) (siehe [Live-System](#rechner-startet-nicht-mehr-live-system)) |

> **Windows 7, 8 und 8.1** bekommen von Microsoft keine Sicherheitsupdates mehr. fpt läuft dort, die Fernbedienung über
> das Netz ist aber gesperrt. Trennen Sie so einen Rechner am besten vom Internet, oder starten Sie ihn vom
> fpt-Live-Stick – dort geht auch die Fernbedienung.


fpt ist **ein einziges Programm** ohne Installation. Es verändert nichts am System, solange Sie
keine Aufgabe ausführen.

**Auf eine neue Version aktualisieren:** Gibt es eine neuere Fassung, zeigt die Oberfläche einen Hinweis.
Unter *Info & Hilfe → Version & Aktualisierung* auf **Jetzt aktualisieren** klicken: fpt lädt die passende
Datei, prüft sie per Prüfsumme, startet neu – das Fenster bleibt offen und zeigt danach die neue Version.
Geht etwas schief, bleibt die alte Fassung unverändert. **Ausnahme:** Wer noch Version 2.5.x oder älter hat,
lädt die neue Version **einmal von Hand** (wie oben beschrieben) – ab 2.6.0 geht es von selbst.

---

### Download prüfen

Windows zeigt bei fpt „**Unbekannter Herausgeber**“, weil es noch keine bezahlte Signatur hat. Der Quellcode ist offen,
und GitHub baut das Programm daraus. Lade fpt nur von der [offiziellen Seite](https://github.com/FleXIT01/Festplatten/releases/latest).
Mit der Prüfsumme siehst du, ob deine Datei unverändert ist:

1. Von derselben Seite auch [`SHA256SUMS.txt`](https://github.com/FleXIT01/Festplatten/releases/latest/download/SHA256SUMS.txt) laden. Beide Dateien bleiben
   im Ordner „Downloads“.
2. Im Startmenü „**PowerShell**“ öffnen, das hier einfügen und Enter drücken:

```powershell
cd $HOME\Downloads
if (Select-String -Path .\SHA256SUMS.txt -SimpleMatch "$((Get-FileHash .\fpt-gui-windows-amd64.exe).Hash)  fpt-gui-windows-amd64.exe" -Quiet) { "OK: Die Datei stimmt." } else { "NICHT GLEICH: Datei nicht starten." }
```

Steht da **NICHT GLEICH**, die Datei nicht starten und neu laden. Hast du eine andere Datei geladen (etwa die für
ARM), setze ihren Namen an beiden Stellen ein. Hat der Browser „(1)“ an den Namen gehängt, lösche beide und lade neu.
Wer auch die Unterschrift der Prüfsummenliste prüfen will: [SECURITY.md](../SECURITY.md#echtheit-von-downloads-prüfen).

---

## 2. Installieren und starten

Für den Zugriff auf Laufwerke braucht fpt **Administratorrechte**. Es fragt beim Start selbst
danach: mit dem gewohnten Dialog Ihres Systems. Danach öffnet sich das **Programmfenster**.
Wenn Sie ablehnen, läuft fpt eingeschränkt weiter (Laufwerke sind dann nicht erreichbar,
Abbilddateien schon).

### Windows

1. `fpt-gui-windows-amd64.exe` herunterladen, z. B. in den Ordner „Downloads“.
2. **Doppelklick** auf die Datei.
3. Beim ersten Start erscheint eventuell „**Der Computer wurde durch Windows geschützt**“
   (SmartScreen, Herausgeber unbekannt – siehe [Download prüfen](#download-prüfen)):
   auf **Weitere Informationen** klicken, dann auf **Trotzdem ausführen**.
4. Frage „Möchten Sie zulassen, dass durch diese App Änderungen an Ihrem Gerät vorgenommen
   werden?“ mit **Ja** beantworten.
5. Das Programmfenster öffnet sich (es nutzt Microsoft Edge, das bei Windows immer dabei ist).

**Dauerhaft einrichten (empfohlen):** Im Programm links **Info & Hilfe** → Karte **Einrichten** →
**Einrichten** klicken. Danach gibt es „Festplatten-Toolkit“ im **Startmenü** und auf dem
**Desktop**, und die heruntergeladene Datei kann gelöscht werden.

#### Smart App Control

Meldet Windows 11 „**Smart App Control hat eine App blockiert, die möglicherweise unsicher ist**“, startet fpt auf
diesem PC nicht. Das ist kein Virenfund: Windows lässt mit dieser Einstellung nur Programme zu, die Microsoft kennt
oder die mit einem Herausgeber-Zertifikat signiert sind, und fpt hat noch keines. Ein „Trotzdem ausführen“ und eine
Ausnahme für einzelne Programme gibt es dabei nicht, egal ob fpt heruntergeladen oder mit Chocolatey, winget oder
Scoop installiert wurde.

* **Empfohlen: fpt vom Live-Stick starten** (`fpt-live.iso`, an einem anderen PC auf einen USB-Stick schreiben). Der PC
  startet dann vom Stick statt mit Windows, die Einstellung bleibt unverändert, und fpt kann alle Laufwerke bearbeiten.
* **Smart App Control nicht deswegen ausschalten.** Das würde den Schutz für **alle** Programme abschalten.

### macOS


1. `fpt-macos-app.zip` herunterladen. Safari entpackt die ZIP-Datei meist automatisch; sonst
   Doppelklick auf die ZIP-Datei.
2. **„Festplatten-Toolkit.app“** in den Ordner **Programme** ziehen.
3. **Doppelklick** auf die App. Beim ersten Start meldet macOS, dass die App nicht von Apple
   geprüft wurde. So öffnen Sie sie trotzdem (nur einmal nötig):
   * **macOS 15 (Sequoia) und neuer:** Meldung mit **Fertig** schließen → Apple-Menü → **Systemeinstellungen**
     → **Datenschutz & Sicherheit** → ganz nach unten scrollen → bei „Festplatten-Toolkit wurde
     blockiert“ auf **Dennoch öffnen** klicken → mit Ihrem Kennwort bestätigen.
   * **macOS 11 bis 14:** **Rechtsklick** (oder Ctrl-Klick) auf die App → **Öffnen** → **Öffnen**.
4. fpt fragt nach dem **Administratorkennwort** (Ihr Anmeldekennwort, wenn Sie Administrator sind).
5. Das Programmfenster öffnet sich. Es nutzt Google Chrome, Microsoft Edge, Chromium oder Brave;
   ist keiner davon installiert, öffnet sich Safari.

Danach starten Sie fpt wie jede andere App aus dem Launchpad oder dem Ordner Programme.

> Auf dem Mac sind manche Laufwerksfunktionen eingeschränkt, weil macOS den direkten Zugriff auf
> die Laufwerks-Firmware nicht erlaubt (z. B. SMART bei manchen Laufwerken, Hardware-Löschung).
> Für alles Weitere eignet sich das [Live-System](#rechner-startet-nicht-mehr-live-system) auf
> Intel-Macs bzw. einem PC.

### Linux

1. `fpt-linux-amd64` herunterladen.
2. Ausführbar machen: im Dateimanager Rechtsklick → **Eigenschaften** → **Berechtigungen** →
   „**Als Programm ausführen**“ anhaken. Oder im Terminal:
   ```
   chmod +x ~/Downloads/fpt-linux-amd64
   ```
3. **Doppelklick** auf die Datei. Startet Ihr Dateimanager Programme nicht per Doppelklick
   (z. B. GNOME „Dateien“), einmal im Terminal eingeben:
   ```
   ~/Downloads/fpt-linux-amd64 install-desktop
   ```
   Dann steht **„Festplatten-Toolkit“ im Anwendungsmenü** und startet per Klick.
4. Die Kennwortabfrage kommt vom System (polkit): Ihr eigenes Kennwort eingeben.
5. Das Programmfenster öffnet sich (Chrome, Chromium, Edge oder Brave; sonst der Standardbrowser).

Im Terminal geht auch: `sudo ./fpt-linux-amd64 gui`.

**Lieber über die Paketverwaltung?** Ubuntu und Debian (Mint ebenso) – einmal im Terminal:
```
curl -fsSL https://flexit01.github.io/Festplatten/fpt.gpg | sudo tee /usr/share/keyrings/fpt.gpg >/dev/null
echo "deb [signed-by=/usr/share/keyrings/fpt.gpg] https://flexit01.github.io/Festplatten/apt stable main" | sudo tee /etc/apt/sources.list.d/fpt.list
sudo apt update && sudo apt install fpt
```
Danach steht „Festplatten-Toolkit“ im Anwendungsmenü und fpt kommt mit den normalen Aktualisierungen
(`sudo apt update && sudo apt upgrade`). Fedora, openSUSE, Arch, Snap, Homebrew, winget, Scoop und
Chocolatey: siehe [README](../README.md#mit-paketmanager-installieren-ab-290).

### Rechner startet nicht mehr (Live-System)

Wenn Windows nicht mehr startet oder Sie ein Laufwerk ohne installiertes System bearbeiten möchten,
starten Sie fpt direkt von einem USB-Stick:

1. Auf einem funktionierenden Rechner (mit Internet) fpt starten.
2. **USB & Start** → **fpt-Live-Stick erstellen** → den USB-Stick wählen → **Ausführen** (der Stick wird
   dabei gelöscht). Bei **Für welchen Rechner?** bleibt „PC oder Laptop (Intel/AMD)“ stehen; für einen ARM-PC
   oder Raspberry Pi 3, 4, 5 und Zero 2 wählst du den anderen Eintrag. Die ISO lädt fpt selbst und prüft sie
   (`fpt-live.iso` ca. 130 MB, `fpt-live-arm64.iso` ca. 245 MB). Eine schon vorhandene `fpt-live.iso` wird
   automatisch verwendet.
   **Neue fpt-Version?** Den Stick nicht neu erstellen, sondern **USB & Start** → **fpt-Live-Stick
   aktualisieren** wählen: fpt ersetzt nur, was sich geändert hat (geht auch im Live-System, Menüpunkt 13 → 7).
3. Den Stick in den defekten Rechner stecken und beim Einschalten das **Startmenü** öffnen
   (je nach Hersteller **F12**, **F11**, **F8**, **Esc** oder **F9**), dann den USB-Stick wählen. Beim Raspberry Pi
   gibt es kein Startmenü, siehe [Raspberry Pi](#raspberry-pi).
4. Das Live-System startet mit deutscher Tastatur direkt in fpt (Menü in Textform; die Befehle
   entsprechen den Aufgaben in der Oberfläche).
5. **Bequemer am Handy:** Im Startmenü **„Fernbedienung per Handy/Laptop“** wählen (oder im Menü Punkt
   **20**) und den QR-Code scannen. Das Handy braucht dazu eine Verbindung zum Rechner: Netzwerkkabel bzw.
   WLAN am selben Router, oder das Handy per USB anstecken und **USB-Tethering** (iPhone: „Persönlicher
   Hotspot“) einschalten. Die Oberfläche hat am Handy eine eigene Ansicht mit Tabs unten.
   * **Android:** Die App **„fpt Fernbedienung“** (`fpt-fernbedienung.apk` auf der
     [Release-Seite](https://github.com/FleXIT01/Festplatten/releases/latest)) einmal installieren. Sie
     scannt den QR-Code selbst, verbindet ohne Zertifikatswarnung, merkt sich die Rechner und meldet neue
     Versionen – aktualisieren mit einem Tipp auf **„Jetzt aktualisieren“**.
   * **iPhone:** Im Browser Teilen → **„Zum Home-Bildschirm“**, dann startet fpt wie eine App.

---

## 3. Die Oberfläche

### Übersicht

![Übersicht mit allen Laufwerken](bilder/01-uebersicht.png)

Ganz oben stehen die **Schnellaktionen**: Löschen, Retten, Klonen, Sichern, Prüfen und Stick erstellen.
Darunter sehen Sie **alle angeschlossenen Laufwerke** in einer Tabelle:

* **Name**, darunter die Gerätebezeichnung (Windows: `\\.\PhysicalDrive1`, Linux: `/dev/sdb`,
  Mac: `/dev/disk2`), dazu **Typ** und **Größe**.
* **Zustand:** **GUT**, **VORSICHT** (erste Warnzeichen – Daten sichern!) oder
  **SCHLECHT** (Ausfall droht – sofort sichern), daneben die Temperatur.
* **Belegt:** wie voll das Laufwerk ist. Bei verschlüsselten oder unbekannten Laufwerken steht „unbekannt“.
* Antwortet ein Laufwerk langsam, steht bei ihm noch „…“ – die anderen erscheinen trotzdem sofort.
* Das Laufwerk, auf dem Ihr System läuft, ist mit **System** markiert. Es kann mit fpt
  nicht gelöscht oder überschrieben werden – ein Schutz vor Versehen.

Rechts stehen **aktive Aufträge**, **Empfehlungen** (z. B. „SMART-Warnung: jetzt sichern“) und die letzten
**Zertifikate**, unten der **SMART-Verlauf**. Er füllt sich mit der Zeit. Mit **Suchen** (Strg+K) finden Sie
jede Funktion und jedes Laufwerk. Am Handy steht alles untereinander:

<img src="bilder/08-handy.png" width="280" alt="Übersicht am Handy">

Links ist die **Seitenleiste** mit allen Aufgaben, den **Aufträgen** (laufende und fertige
Vorgänge), den **Zertifikaten** und **Info & Hilfe**. Unten: **Darstellung** (hell/dunkel),
die **Sprachauswahl** (Deutsch, Englisch, Französisch, Italienisch, Spanisch, Niederländisch, Polnisch – gilt auch für die Meldungen der Aufträge und für Zertifikate) und **Beenden**.

### Laufwerksansicht

Ein Klick auf ein Laufwerk öffnet die Details:

![Laufwerksansicht mit Partitionen und Aktionen](bilder/02-laufwerk.png)

Links stehen die **Partitionen** und der **SMART-Verlauf**, rechts **Empfehlungen** und **alle Aktionen** für
dieses Laufwerk, nach Themen geordnet. Darunter steht die **Gesundheit** mit den Werten der
Laufwerks-Selbstüberwachung (SMART):

![Gesundheit des Laufwerks](bilder/02b-gesundheit.png)

Hier im Beispiel hat die Festplatte bereits defekte Stellen ersetzt („neu zugewiesene Sektoren“) –
ein typisches Warnzeichen. Wichtige Daten sollten jetzt gesichert werden.

### Aufgaben und Assistenten

Jede Aufgabe in der Seitenleiste öffnet eine Liste passender Assistenten:

![Aufgaben im Bereich „Sicher löschen“](bilder/03-aufgaben.png)

Ein **Assistent** fragt alle Einstellungen ab. Rechts steht immer eine **Zusammenfassung**: was
genau passieren wird – mit dem entsprechenden Befehl für die Kommandozeile. Erst **Ausführen**
startet den Vorgang. Felder mit „(optional)“ dürfen leer bleiben.

### Aufträge

Jeder gestartete Vorgang ist ein **Auftrag** mit Fortschritt, Geschwindigkeit und Restzeit. Es
können mehrere Aufträge gleichzeitig laufen. Ist ein Auftrag fertig, erscheint eine Meldung. Wird
das Fenster geschlossen, während noch etwas läuft, öffnet es sich wieder – fpt bricht nichts
unbemerkt ab.

---

## 4. Laufwerk sicher löschen

Vor dem Verkauf, Verschenken oder Entsorgen eines Laufwerks reicht normales Löschen oder Formatieren
**nicht** – die Daten lassen sich leicht wiederherstellen. So löschen Sie richtig:

1. Laufwerk anschließen (USB-Stick, externe Platte) bzw. bei eingebauten Laufwerken das
   [Live-System](#rechner-startet-nicht-mehr-live-system) verwenden.
2. Links **Sicher löschen** → **Laufwerk sicher löschen**.
3. **Laufwerk** auswählen – an **Modell und Größe** erkennen Sie das richtige.

   ![Assistent „Laufwerk sicher löschen“](bilder/04-assistent-loeschen.png)

4. **Verfahren:** **Automatisch – passend zur Laufwerksart** stehen lassen. Festplatten werden einmal
   überschrieben. SSDs und NVMe-Laufwerke löscht ihre eigene Firmware – das erreicht auch die
   Reservebereiche, an die kein Überschreiben herankommt. USB-Sticks und Speicherkarten werden einmal
   überschrieben und vollständig geprüft. Verfahren mit mehreren Durchgängen (z. B. „US DoD 5220.22-M (ECE)“
   mit 7 Durchgängen) dauern nur länger, sind aber nicht sicherer. Verlangt eine Behörde oder ein Kunde
   ein bestimmtes Verfahren, können Sie es hier auswählen.
5. **Bearbeiter**, **Kunde/Auftrag** und **Inventarnummer** sind optional und erscheinen im
   Löschzertifikat.
6. **Ausführen** klicken, die Angaben prüfen und zur Bestätigung **LÖSCHEN** eintippen:

   ![Bestätigung vor dem Löschen](bilder/04b-bestaetigen.png)

7. Der Fortschritt wird angezeigt. Ein USB-Stick braucht wenige Minuten, eine große Festplatte
   mehrere Stunden.

   ![Laufender Löschvorgang](bilder/05-auftrag-laeuft.png)

8. Danach liegt das **Löschzertifikat** (zum Ausdrucken, mit Prüfsignatur) im Ordner
   `Dokumente/fpt-Zertifikate` und unter **Zertifikate** in der Seitenleiste.
9. Alle Zertifikate eines Ordners bilden eine **Prüfkette**. Unter **Zertifikate** → **Prüfkette prüfen**
   sehen Sie, ob alle vollständig und unverändert sind – fehlt oder ändert sich eines, nennt fpt die Stelle.

**Tipps**

* **SSDs und NVMe-Laufwerke:** Gründlicher und viel schneller ist die **Hardware-Löschung**
  (Sicher löschen → Hardware-Löschung): Das Laufwerk löscht sich selbst, auch Reservebereiche, an die
  kein Programm herankommt. Alternativ im Assistenten „Bei SSD zuerst Hardware-Löschung“ anhaken.
* Wird ein Löschvorgang unterbrochen (Abbrechen, Stromausfall), einfach mit denselben Einstellungen
  erneut starten – er wird **fortgesetzt**.
* Einzelne Dateien oder Ordner löschen: **Dateien/Ordner sicher löschen**. Reste früher gelöschter
  Dateien beseitigen: **Freien Speicher überschreiben**.

---

## 5. Gelöschte Dateien zurückholen

Datei versehentlich gelöscht, Papierkorb geleert, Speicherkarte formatiert? Die Chancen stehen gut –
wenn Sie **sofort aufhören, auf dieses Laufwerk zu schreiben** (nichts speichern, nichts installieren,
keine Fotos mehr aufnehmen). Jede neue Datei kann gelöschte Daten überschreiben.

1. Links **Datenrettung** → **Gelöschte Dateien suchen** (oder in der Laufwerksansicht
   „Gelöschte Dateien“ bzw. bei einer Partition „Dateien retten“).
2. **Laufwerk, Partition oder Image** wählen und **Ausführen**. Die Suche dauert Sekunden bis
   wenige Minuten und verändert nichts am Laufwerk.
3. Es erscheint die **Liste der gefundenen Dateien** mit Ordner, Größe, Datum und **Chance**:

   ![Gefundene gelöschte Dateien](bilder/06-geloeschte-dateien.png)

   * **gut:** Die Datei ist sehr wahrscheinlich vollständig.
   * **teilweise überschrieben:** Teile wurden schon von neuen Daten belegt – trotzdem versuchen,
     oft sind z. B. Textdokumente noch teilweise lesbar.
   * **unbekannt:** Das Dateisystem gibt keine sichere Auskunft – einfach versuchen.
   * **vorhanden:** Die Datei ist gar nicht gelöscht (nur sichtbar, wenn der Filter „alle“ zeigt).
   * Mit dem **Suchfeld** und dem Filter (nur gelöschte, gute Chance, alle) finden Sie schnell,
     was Sie suchen. Bei manchen Dateisystemen (FAT, z. B. Speicherkarten) fehlt der erste
     Buchstabe des Namens – er wird als „_“ angezeigt.
   * Mit dem **Auge** neben einer Datei öffnet sich eine **Vorschau** (Bilder, Videos, Musik, PDF, Text;
     sonst der Anfang der Datei als Hex). So sieht man vor dem Retten, ob die Datei noch in Ordnung ist –
     das Laufwerk wird dabei nicht verändert.
4. Gewünschte Dateien anhaken → **Wiederherstellen …** → einen Zielordner wählen, der auf einem
   **anderen Laufwerk** liegt (z. B. auf der internen Platte, wenn Sie von einer Speicherkarte retten).
   Die Vorgabe ist `Dokumente/fpt-Rettung`.

**Nichts gefunden?**

* **Dateien per Signatur suchen** (Carving) findet Fotos, Videos, Dokumente und Archive auch dann,
  wenn das Dateisystem zerstört oder neu formatiert ist – allerdings ohne die ursprünglichen Namen.
  Auf vollen Datenträgern zerfallen Dateien oft in mehrere Bruchstücke. fpt setzt Fotos (JPEG), Videos
  (MP4/MOV) und ZIP-/Office-Dateien (docx, xlsx, …) von selbst wieder zusammen. In der Ergebnisliste und
  im Bericht steht bei jeder Datei, woher sie stammt: **Original** (am Stück gefunden), **rekonstruiert**
  (zusammengesetzt und durch eine Prüfung belegt) oder **Hypothese** (plausibel, aber nicht bewiesen –
  vor Weitergabe ansehen).
* Nach versehentlichem Löschen einer ganzen Partition: **Verlorene Partitionen suchen**.
* Verschlüsselte Laufwerke (BitLocker, FileVault, LUKS): Kennwort oder Wiederherstellungsschlüssel
  im Feld „Kennwort“ des Assistenten eintragen.

Unterstützt werden NTFS, FAT, exFAT (Windows, USB-Sticks, Kameras), APFS und HFS+ (Mac),
ext2/3/4, XFS, btrfs und ZFS (Linux, NAS wie Synology, TrueNAS, Proxmox).

Auch aus CDs, ISO-Abbildern und SquashFS-Dateien lassen sich Dateien holen. Dort gibt es nichts Gelöschtes, also
**Auch vorhandene Dateien anzeigen** ankreuzen.

---

## 6. Weitere häufige Aufgaben

### Mein Rechner startet nicht mehr

fpt kann ein installiertes **Linux** wieder zum Starten bringen, auch wenn Kernel, Treiber, Startdateien oder Teile
des Grundsystems kaputt sind: auf Intel- und AMD-Rechnern, auf dem **Raspberry Pi** und auf **ARM-PCs**, auch bei
**Alpine** und **Void**. Bei **Windows** erneuert es die Startdateien und das Startmenü. Sind bei Windows auch
Systemdateien zerstört, nimmst du den [Windows-Reparatur-Stick](#windows-der-reparatur-stick).

Dafür startest du den kaputten Rechner vom **fpt-Live-Stick** (bei zerstörten Windows-Systemdateien vom
Reparatur-Stick): Ein laufendes System kann sich nicht selbst reparieren.

1. **Stick erstellen** – an einem Rechner, der funktioniert: **USB & Start** → **fpt-Live-Stick erstellen**. Für
   Intel und AMD bleibt **Für welchen Rechner?** wie vorgegeben, für ARM siehe [Raspberry Pi](#raspberry-pi) und
   [ARM-PC](#arm-pc). Ein älterer Stick kennt nicht alles: zuerst **fpt-Live-Stick aktualisieren**.
2. **Vom Stick starten** – am defekten Rechner, siehe [Live-System](#rechner-startet-nicht-mehr-live-system).
3. **Internet** – zum Reparieren von Linux holt fpt die Originalpakete aus dem Netz. Netzwerkkabel anstecken oder im
   Menü Punkt **25** „Netzwerk & WLAN“ wählen. Für die Windows-Startdateien braucht es kein Internet.
4. **Menüpunkt 29 „System startet nicht mehr“** → **1) Untersuchen und reparieren**, dann das Laufwerk wählen. Bei einem
   verschlüsselten System fragt fpt nach dem Kennwort.
5. **Untersuchen** – dabei wird nur gelesen. fpt sagt, was kaputt ist.
6. **Reparieren** – fpt fragt „Jetzt reparieren?“ und vor dem Schreiben noch einmal nach dem Wort „JA“ (bei einem
   verschlüsselten System auch noch einmal nach dem Kennwort). Den Rechner dabei eingeschaltet lassen.
7. **Neu starten** – Stick abziehen. Startet es nicht oder ist etwas schlechter als vorher: Punkt **29** →
   **2) Letzte Reparatur zurücknehmen**.

**Lieber am Handy?** Menüpunkt **20** wählen und den QR-Code scannen. Dann **USB & Start** → **System startet nicht**:
dieselben Schritte mit Knöpfen (**Untersuchen**, **Reparieren**, **Letzte Reparatur zurücknehmen**). So sieht das aus
(Beispiel mit erfundenem Laufwerk):

![Untersuchung mit zwei Fehlern und dem Knopf „Reparieren“ (Beispiel)](bilder/11-system-untersucht.png)
![Fertige Reparatur mit dem Knopf „Letzte Reparatur zurücknehmen“ (Beispiel)](bilder/12-system-repariert.png)

**Als Befehl:** im Menü **0** (Beenden) wählen, dann in der Befehlszeile:

```bash
fpt sysrepair                      # sucht alle Laufwerke ab und liest nur
fpt sysrepair /dev/sda --apply     # repariert
fpt sysrepair /dev/sda --undo      # nimmt die letzte Reparatur zurück
```

Meldet fpt, dass das **Laufwerk selbst** Zeichen eines Defekts zeigt, zuerst die Daten sichern
(**Defektes Laufwerk sichern**) und erst danach reparieren.

#### Raspberry Pi

Für **Raspberry Pi 3, 4, 5 und Zero 2** mit Raspberry Pi OS (ab Version 12) oder Ubuntu. Ist die Startpartition
zerstört, legt fpt sie samt Firmware, `config.txt` und `cmdline.txt` neu an. Eigene Einträge in einer zerstörten
`config.txt` sind dann weg.

1. An einem Rechner, der funktioniert: **USB & Start** → **fpt-Live-Stick erstellen** → bei **Für welchen Rechner?**
   „**ARM-PC oder Raspberry Pi 3, 4, 5, Zero 2**“ wählen → USB-Stick oder eine zweite SD-Karte wählen → **Ausführen**.

   ![Live-Stick für ARM: Auswahl „Für welchen Rechner?“ (Beispiel)](bilder/13-live-stick-arm.png)

2. Stick oder SD-Karte mit dem Live-System in den Pi stecken.
3. Die **kaputte SD-Karte in einen USB-Kartenleser** stecken und diesen an den Pi (eine kaputte USB-Platte direkt
   anstecken). Nicht in den SD-Steckplatz.
4. Bildschirm und Tastatur anschließen, dann einschalten. fpt startet.
5. **Internet:** Netzwerkkabel anstecken oder Menüpunkt **25** (WLAN). Meldet fpt, dass der Arbeitsspeicher für die
   WLAN-Treiber zu klein ist, nimm ein Kabel oder USB-Tethering.
6. Weiter wie oben ab Schritt 4: Menüpunkt **29** → **1)**, das kaputte Laufwerk wählen, untersuchen, reparieren.
7. Ausschalten, Live-Stick abziehen, die reparierte SD-Karte zurück in den SD-Steckplatz.

#### ARM-PC

Für ARM-Rechner mit UEFI. Den Stick erstellst du wie beim Raspberry Pi (Schritt 1). Dann wie bei Intel und AMD: im
Startmenü des Rechners den USB-Stick wählen und Menüpunkt **29**. Nachgewiesen ist das mit Ubuntu; Debian und Fedora
gehen denselben Weg, sind auf ARM aber noch nicht einzeln geprüft.

#### Alpine und Void

Dieselben Schritte wie oben. fpt holt die Originalpakete aus den Quellen von Alpine bzw. Void und prüft ihre
Signatur, auch wenn die Paketdatenbank zerstört ist. Dafür braucht es Internet.

#### Windows: der Reparatur-Stick

Wenn Windows-Systemdateien oder die Registry zerstört sind oder ein Update auf halbem Weg hängt. Die Arbeit machen
Microsofts eigene Werkzeuge (`dism`, `sfc`, `bcdboot`), die Dateien kommen aus deiner Windows-ISO.

**Wichtig:** Zuerst deine Dateien sichern, wenn es geht (siehe [Defektes Laufwerk retten](#defektes-laufwerk-retten)).
Was Windows dabei ändert, lässt sich **nicht zurücknehmen**.

1. **Windows-ISO laden** (von Microsoft, möglichst die neueste): **dieselbe Ausgabe** (z. B. Home oder Pro) und
   **Jahresversion** wie das kaputte Windows. Hat der Rechner einen **ARM-Prozessor**, brauchst du die ISO **für ARM**.
2. An einem Rechner, der funktioniert und Internet hat: **USB & Start** → **Windows-Reparatur-Stick** → ISO und
   USB-Stick wählen → **Ausführen**. **Der Stick wird gelöscht.** Als Befehl: `fpt usb windows ISO GERÄT --repair`.

   ![Windows-Reparatur-Stick: Windows-ISO und USB-Stick gewählt (Beispiel)](bilder/14-windows-reparatur-stick.png)

3. Den kaputten Rechner **vom Stick starten** (Startmenü, meist **F12**, **F11**, **F8** oder **Esc**).
4. Kommt ein Fenster des Windows-Setups, auf **Weiter** klicken. Danach startet fpt von selbst. Installiert wird
   nichts. Der Stick spricht die Sprache, die fpt beim Erstellen hatte.
5. fpt sucht das kaputte Windows. Bei BitLocker fragt es nach dem Wiederherstellungsschlüssel, bei mehreren Windows,
   welches es sein soll.
6. fpt zeigt, was es gefunden hat, und fragt, bevor es etwas ändert. Erst nach **JA** geht es los. Vorher sichert fpt
   die alte Registry in den Ordner `fpt-reparatur` auf dem Laufwerk. Das Ganze kann **über eine Stunde** dauern.
7. Am Ende den Stick abziehen und mit der Eingabetaste neu starten.

Meldet fpt, dass die **Startpartition fehlt oder zerstört ist**, repariere das zuerst mit dem fpt-Live-Stick
(Menüpunkt 29) und starte danach noch einmal den Reparatur-Stick. Der Bericht liegt auf dem Stick im Ordner
`fpt\fpt-Reparaturberichte`.

#### Was die Reparatur nicht kann

* Überschriebene eigene Dateien kommen nicht zurück. Eigene Dateien und Einstellungen lässt fpt, wie sie sind.
* Nach einem Virus startet das System vielleicht wieder, sauber ist es damit nicht.
* **32-Bit-Systeme**, **Raspberry Pi OS vor Version 12** und **Arch Linux ARM** gehen nicht.
* macOS repariert nur Apples eigene Wiederherstellung.
* Systeme mit schreibgeschütztem Kern (Silverblue, Bazzite, SteamOS, MicroOS) lässt fpt unverändert.
* Gentoo, Slackware und NixOS kennt die Reparatur nicht. Dort bleibt die Datenrettung.

#### Wie weit ist das erprobt?

**Nur in virtuellen Rechnern, noch nicht an echten Rechnern.** Welche Systeme dort nach der Reparatur wieder
gestartet sind, steht in [Getestete Hardware](HARDWARE.md#reparierte-systeme--repaired-systems); Raspberry Pi und
ARM-PC sind nachgebildet. **Ob ein zerstörtes Windows danach wieder startet, ist noch nicht gezeigt.** Der
Reparatur-Stick ist auch noch nicht mit einer echten Windows-ISO ausprobiert. Wichtige Daten deshalb, wenn möglich,
vorher sichern.

### Laufwerk prüfen

* **Gesundheit** zeigt bereits die Übersicht. Genauer: **Diagnose** → **Gesundheit / SMART** (dort
  lässt sich auch ein Selbsttest des Laufwerks starten).
* **Ist der Anschluss zu langsam?** Der **Laufwerks-Check** und der Geschwindigkeitstest (`fpt bench`) sagen es
  dazu, zum Beispiel wenn ein USB-3-Stick an einem USB-2-Anschluss steckt. Lässt sich nicht sicher feststellen, wie
  das Laufwerk angeschlossen ist, steht nichts da. Unter macOS erfährt fpt nur bei USB, ob es schneller ginge.
* **Oberflächentest** (Diagnose): liest das ganze Laufwerk und zeigt langsame oder defekte Stellen.
  Der Modus „Lesen (sicher)“ verändert nichts.
* **Fälschungstest USB/SD:** prüft, ob ein günstiger Stick wirklich so groß ist wie angegeben. Er schreibt kurz
  auf den Stick und stellt danach den alten Inhalt wieder her. Bei einer Fälschung können trotzdem Dateien verloren
  gehen – deshalb fragt er vorher nach. Sichere zuerst, was dir wichtig ist. Bei **FÄLSCHUNG/DEFEKT** dem Stick keine
  Daten anvertrauen. Steigt er während der Prüfung aus, abziehen, neu einstecken und noch einmal prüfen. Ganz sicher
  ist die volle Prüfung (`fpt fakecheck ORDNER-AUF-DEM-STICK`), sie dauert aber lange.
* **Verdacht auf gefälschte Kapazität:** Das meldet der **Laufwerks-Check**, wenn bei einem Stick, einer Karte oder
  einem USB-Laufwerk ab einer Stelle bis zum Ende nichts mehr lesbar ist. Es bleibt ein Verdacht, denn auch ein
  defektes Laufwerk kann so aussehen. Der Check liest nur und erkennt nicht jede Fälschung: Liefert ein Stick statt
  Fehlern nur leere oder falsche Daten, fällt das erst beim Fälschungstest auf.
* **Bericht für den Händler:** Findet der Fälschungstest etwas, legt fpt ein PDF
  (`fpt-kapazitaetsbericht-….pdf`) in den Zertifikatsordner; in der Oberfläche öffnet es ein Knopf unter
  **Wie geht's weiter?**. Darin stehen angegebene und gefundene Größe, Modell, Seriennummer, Datum und wie geprüft
  wurde. Ob es eine Fälschung oder ein Defekt ist, kann der Test nicht sicher sagen, und das steht auch drin. Es ist
  kein Löschzertifikat.
  So sieht das aus – ein Beispiel mit einem nachgebauten Stick, der 2 TB angibt und 34 GB speichert. Zuerst der
  Laufwerks-Check, dann der Fälschungstest:

  ![Laufwerks-Check mit Verdacht auf gefälschte Kapazität (Beispiel)](bilder/09-laufwerks-check.png)

  ![Ergebnis des Fälschungstests (Beispiel)](bilder/10-faelschungstest.png)

* **Welches Betriebssystem ist drauf?** (Diagnose): zeigt je Partition, ob Windows (mit Version,
  Edition und Rechnername), Linux, macOS oder Android installiert ist – praktisch bei unbekannten
  Platten oder vor dem Löschen. Verändert nichts.

### Defektes Laufwerk retten

Klickt die Festplatte, wird sie sehr langsam oder zeigt **VORSICHT/SCHLECHT**? Dann zuerst eine
Kopie erstellen und erst danach an der Kopie arbeiten – jeder weitere Zugriff kann das Laufwerk
weiter schädigen.

1. **Datenrettung** → **Defektes Laufwerk sichern**.
2. Quelle wählen und als Ziel eine **Image-Datei auf einem anderen, ausreichend großen Laufwerk**.
3. fpt liest zuerst alle gut lesbaren Bereiche und versucht die schwierigen Stellen zuletzt.
   Abbrechen und später Fortsetzen ist jederzeit möglich.
4. Danach in **Gelöschte Dateien suchen** statt des Laufwerks die **Image-Datei** wählen.

### Auf eine neue Festplatte oder SSD umziehen (Klonen)

1. Neues Laufwerk anschließen (gleich groß oder größer).
2. **Klonen & Images** → **Laufwerk klonen** → Quelle (alt) und Ziel (neu) wählen.
3. Alles auf dem Ziel wird überschrieben; nach dem Kopieren prüft fpt die Kopie (SHA-256). „Nur belegte
   Bereiche“ ist vorausgewählt und spart viel Zeit – freier Platz wird nicht kopiert.
   Während des Klonens geht der Rechner nicht in den Ruhezustand. Bricht es trotzdem ab (Kabel, Strom),
   starten Sie denselben Auftrag einfach noch einmal – fpt macht dort weiter, wo es aufgehört hat.
4. Ist das Ziel größer, setzen Sie das Häkchen **„Auf größerem Ziel die Hauptpartition ausdehnen“**: fpt schlägt den zusätzlichen Platz
   gleich der größten Partition (meist C:) zu. Das geht unter Linux und im fpt-Live-System; unter Windows
   und am Mac nehmen Sie dafür danach die Datenträgerverwaltung bzw. das Festplattendienstprogramm.

### Laufwerk regelmäßig sichern

1. Externe Platte anschließen.
2. **Sichern** → **Jetzt sichern** → bei „Was sichern?“ das Laufwerk wählen, bei „Sicherungsordner“ einen
   Ordner auf der **externen** Platte. Auf Wunsch beim ersten Mal **Verschlüsseln** ankreuzen und ein
   Kennwort vergeben – gut aufheben, ohne es gibt es keine Wiederherstellung.
3. Jede weitere Sicherung in denselben Ordner speichert nur noch Änderungen und geht viel schneller.
4. Automatisch: **Sichern** → **Sicherung planen** (z. B. täglich um 02:30). Der Rechner muss dazu laufen
   und die externe Platte angesteckt sein; verpasste Läufe holt fpt unter Linux beim nächsten Start nach.
5. Zurückholen: **Dateien aus Sicherung holen** (einzelne Dateien) oder **Laufwerk zurückspielen**
   (ganzes Laufwerk, z. B. auf eine neue Platte). **Stände anzeigen** zeigt, welche Stände es gibt.

### Partitionen vergrößern, verkleinern oder verschieben

Typische Fälle: C: ist voll, aber die Platte hätte noch Platz; neben Windows soll Linux Platz bekommen;
eine Partition soll an eine andere Stelle.

1. Am besten im **fpt-Live-System** starten – das Laufwerk, auf dem das laufende System liegt, kann man
   nicht umbauen. Einen zweiten USB-Stick für das Journal anstecken (schützt bei Stromausfall).
2. Kategorie **Partitionen** → **Partitionen bearbeiten** und das Laufwerk wählen. Ein Balken zeigt die
   Partitionen: Ziehen verschiebt, der Griff am rechten Rand ändert die Größe; daneben geht es auch mit
   Zahlen. Für die häufigsten Fälle gibt es fertige Assistenten: **C: vergrößern** und **Platz für Linux
   schaffen**.
3. Unter dem Balken steht jeder einzelne Schritt. Erst mit **Ausführen** und dem Wort **UMBAUEN** geht es los.
4. fpt prüft vorher alle Dateisysteme, probiert den Umbau auf einer Zwischenschicht aus und prüft danach
   noch einmal. Fällt mittendrin der Strom aus: das Live-System neu starten, den Journal-Stick wieder
   anstecken und **Partitionen** → **Unterbrochenen Umbau fortsetzen** wählen (oder in der Konsole, Menü 0:
   `fpt part umbau GERÄT --resume --journal /dev/sdX`). fpt macht genau dort weiter, wo es aufgehört hat.

> Trotz aller Prüfungen: **vorher sichern** (Klonen & Images → Image erstellen). Verschlüsselte Partitionen
> (BitLocker, LUKS) lassen sich nur als Ganzes verschieben; BitLocker vorher in Windows ausschalten, wenn
> die Größe geändert werden soll.

Zum Sichern ohne zweites Laufwerk: **Image erstellen** speichert das ganze Laufwerk als Datei
(auf Wunsch komprimiert als `.img.gz` oder als VHD für virtuelle Maschinen/Hyper-V).

### Startfähige USB-Sticks

* **Windows-Installationsstick:** Windows-ISO von Microsoft herunterladen → **USB & Start** →
  **Windows-Installationsstick**. Auf Wunsch gleich mit Voreinstellungen: ohne TPM, mit lokalem Konto statt
  Microsoft-Konto, ohne Datenschutzfragen.
* **Windows reparieren:** **Windows-Reparatur-Stick**, siehe [Anleitung](#windows-der-reparatur-stick).
* **Linux (Ubuntu, Mint, Debian, Fedora, Raspberry Pi OS …):** **Linux-Stick erstellen** → System aus der
  Liste wählen (*PC* für normale Rechner, *ARM* für Raspberry Pi) → Stick oder SD-Karte wählen → **Ausführen**.
  fpt lädt die aktuelle Version selbst, prüft sie und kontrolliert am Ende den ganzen Stick. Sie müssen
  vorher nichts herunterladen. Bei Ubuntu, Linux Mint und Debian Live kann der Stick Ihre Dateien und Einstellungen
  behalten, beim Raspberry Pi stellen Sie Benutzer und WLAN gleich mit ein.
* **Stick danach wieder normal nutzen:** **Stick wieder normal nutzbar machen** – danach ist er wieder ein
  ganz normaler Stick für Fotos und Dokumente (auch wenn Windows vorher „Datenträger formatieren?“ fragt oder
  nur einen winzigen Teil anzeigt).
* **Andere Systeme aus einer eigenen Datei:** **ISO/Image auf Stick schreiben**.
* **Mehrere Systeme auf einem Stick:** **Multiboot-Stick** → Systeme aus der Liste hinzufügen, auf Wunsch eigene
  ISO-Dateien dazu (auch ein Windows) → **Ausführen**. fpt lädt und prüft alles, bevor es den Stick löscht. Beim
  Einschalten des PCs wählen Sie dann aus, welches System starten soll.

  ![Multiboot-Stick mit Ubuntu, Debian und Fedora (Beispiel)](bilder/15-multiboot-stick.png)

### Verschlüsselte Laufwerke

**Verschlüsselung** → **Verschlüsseltes Laufwerk öffnen** öffnet BitLocker (Windows), FileVault (Mac), LUKS (Linux) und
VeraCrypt/TrueCrypt (auch versteckte Volumes) mit Kennwort oder Wiederherstellungsschlüssel – z. B. um Daten von der Platte eines defekten Laptops
zu retten. Den BitLocker-Wiederherstellungsschlüssel finden Sie meist unter
`account.microsoft.com/devices/recoverykey`.

Laufwerk wählen, Kennwort eingeben, dann aussuchen: Dateien ansehen und einzeln holen, alles in einen Ordner kopieren
oder im Dateimanager öffnen (Linux: alle Arten, Windows: BitLocker, Mac: FileVault). Die richtige Partition findet fpt selbst.

**Selbst verschlüsseln:** **Verschlüsselung** → **Laufwerk oder USB-Stick verschlüsseln**. Für Windows nehmen Sie BitLocker
(geht auch unter Linux und auf dem Mac), für alle Systeme VeraCrypt, nur für Linux LUKS2. Bei „Verschlüsselung“ passt die
Voreinstellung AES fast immer.

**Die Dateien bleiben dabei erhalten**, das ist die Voreinstellung. Es geht mit FAT32 und exFAT (fast alle USB-Sticks und
Speicherkarten), unter Linux und im fpt-Live-System auch mit NTFS und ext4. Bis fpt fertig ist, lässt sich das Laufwerk
nicht benutzen. Wird es vorher abgesteckt oder fällt der Strom aus: am selben Rechner **Unterbrochene Verschlüsselung
fortsetzen** wählen und **auf keinen Fall formatieren**, auch wenn Windows das vorschlägt. Eine Sicherung wichtiger
Dateien ist trotzdem ratsam. Mit „löschen und Laufwerk neu anlegen“ wird das Laufwerk geleert.

**Verschlüsselung wieder entfernen:** **Verschlüsselung** → **Dauerhaft entschlüsseln** → „Verschlüsselung entfernen, Daten
bleiben“. LUKS und VeraCrypt gehen auf jedem System, BitLocker nur unter Windows, FileVault nur auf dem Mac. Das Laufwerk
nicht abstecken und den Rechner eingeschaltet lassen. Bricht es bei LUKS oder VeraCrypt trotzdem ab: am selben Rechner
**Unterbrochene Entschlüsselung fortsetzen** wählen und **auf keinen Fall formatieren**. Wichtige Dateien vorher sichern.

### Kommandozeile

Alles geht auch ohne Oberfläche, z. B. für Skripte. Jeder Assistent zeigt den passenden Befehl.
`fpt` ohne Angaben öffnet ein Textmenü, `fpt help` listet alle Befehle, `fpt BEFEHL --help` erklärt
einen Befehl. Siehe [Handbuch](HANDBUCH.md).

---

## 7. Probleme lösen

**Es öffnet sich kein Fenster.**
fpt braucht für das Programmfenster Edge, Chrome, Chromium oder Brave und nimmt sonst den
Standardbrowser. Unter Linux ohne grafische Oberfläche (Server) im Terminal `sudo fpt gui --no-window`
starten und die angezeigte Adresse (per SSH-Tunnel) im Browser öffnen.

**„fpt läuft nicht mehr.“ / „127.0.0.1 ist nicht erreichbar“.**
fpt wurde beendet, das Fenster ist offen geblieben. Fenster schließen und fpt neu starten. Am Handy (Fernbedienung)
steht stattdessen „Keine Verbindung zu fpt“: Dann prüfen, ob der Rechner läuft und beide Geräte im selben WLAN sind.
Edge und Chrome lassen Fenster im Hintergrund manchmal einschlafen. fpt wartet dann bis zu 4 Stunden auf das Aufwachen.

**„fpt läuft ohne Administrator-/Root-Rechte“ / keine Laufwerke zu sehen.**
Die Rechteabfrage wurde abgelehnt. fpt beenden und neu starten, die Abfrage bestätigen. Unter
Windows alternativ Rechtsklick → „Als Administrator ausführen“, unter Linux/macOS im Terminal
`sudo fpt gui`.

**Mein Laufwerk fehlt in der Liste.**
Angesteckte Laufwerke erscheinen nach rund 2 Sekunden von selbst. Sonst auf **Aktualisieren** klicken
(Übersicht). USB-Laufwerke direkt am Rechner anschließen, nicht über
einen passiven Hub. Defekte Laufwerke melden sich manchmal erst nach einer Minute.

**Ein Laufwerk kann nicht ausgewählt werden.**
Das Systemlaufwerk ist absichtlich gesperrt. Zum Löschen das
[Live-System](#rechner-startet-nicht-mehr-live-system) verwenden.

**macOS: „Festplatten-Toolkit ist beschädigt und kann nicht geöffnet werden.“**
Im Terminal einmal eingeben (entfernt die Download-Markierung):
`xattr -dr com.apple.quarantine "/Applications/Festplatten-Toolkit.app"`

**Linux: Doppelklick tut nichts.**
Datei ausführbar machen (siehe [Linux](#linux)) oder `fpt install-desktop` verwenden.

**Der Virenscanner meldet das Programm.**
Neue, unsignierte Programme mit Laufwerkszugriff werden manchmal vorsorglich gemeldet. Prüfe zuerst, ob deine
Datei unverändert ist ([Download prüfen](#download-prüfen)); der Quellcode ist vollständig einsehbar.

**Ein Vorgang wurde unterbrochen.**
Sicheres Löschen und „Defektes Laufwerk sichern“ setzen beim erneuten Start mit denselben
Einstellungen dort fort, wo sie aufgehört haben.

**Da liegt eine Datei `fpt-unfertig-…`, `….fpt-neu` oder `…UNVOLLSTAENDIG…`.**
Das ist ein Rest eines Vorgangs, der nicht fertig wurde (Stromausfall, Anhalten, Ziel voll, Laufwerk abgesteckt).
Er ist mit Absicht so benannt, damit man ihn nicht für die fertige Datei hält. `fpt-unfertig-…` und `.fpt-neu` kann man
löschen und den Vorgang neu starten – außer beim Klonen, das sich mit „Fortsetzen“ weiterführen lässt.
`UNVOLLSTAENDIG` enthält, was bis dahin gerettet oder aufgelistet werden konnte.

**Klonen in eine vorhandene Datei.**
Die alte Datei bleibt, bis die neue fertig ist. Dafür braucht es so lange Platz für beide; reicht er nicht, sagt fpt das
vor dem Start. Unfertig heißt die neue `<Name>.fpt-neu`. Nur wenn sich Besitzer, Rechte oder ein zweiter Name der Datei
(feste Verknüpfung) sonst nicht erhalten ließen, wird direkt hineingeschrieben – fpt sagt das dazu.

**„… ist nicht mehr erreichbar – abgesteckt oder Wackelkontakt?“**
Das Laufwerk ist während des Lesens verschwunden. Neu anstecken (möglichst direkt am Rechner, anderes Kabel) und den
Vorgang noch einmal starten. Passiert es wieder an derselben Stelle, ist das Laufwerk wahrscheinlich defekt – dann
zuerst [sichern](#defektes-laufwerk-retten).

**Wo landen Zertifikate und gerettete Dateien?**
In `Dokumente/fpt-Zertifikate` und `Dokumente/fpt-Rettung` (in jedem Assistenten änderbar). Den
genauen Pfad zeigt **Info & Hilfe**.

**Ein Auftrag ist fehlgeschlagen, oder ich will eine Rückmeldung geben.**
Unter einem fehlgeschlagenen Auftrag steht **Auf GitHub melden** (nach einem Erfolg klein: **Etwas Unerwartetes
bemerkt?**). Aufklappen, bei **Gibt es das schon?** kurz nachsehen, die zwei Fragen beantworten (was du wolltest, was
stattdessen passiert ist), den Text darunter durchlesen, dann **Auf GitHub öffnen** und dort absenden (kostenloses Konto). Pfade, Namen und
Seriennummern entfernt fpt vorher. Geöffnet wird der Standardbrowser des Systems. Einen
anderen wählt man unter **Info & Hilfe → Browser für Links**.

**Ich will einen Auftrag erst später melden.**
Links auf **Berichte** klicken (Textmenü: Punkt **30**). Dort liegt zu jedem Auftrag ein kurzer Bericht ohne Namen, Seriennummern,
Dateinamen und Kennwörter. Hast du ihn auf GitHub abgeschickt, drück **Abhaken**. Von selbst schickt fpt nichts ab.

**Ich war im Live-System. Wo sind meine Zertifikate und Berichte?**
Auf dem Live-Stick, im Bereich **FPT-DATEN**. Steck ihn an einem PC an: Windows, macOS und Linux zeigen ihn als normales Laufwerk, und
fpt meldet auf der Übersicht, wie viele Berichte noch offen sind. Das geht mit Sticks ab 2 GB, die mit fpt 2.18.0 oder neuer erstellt
sind. Bei älteren sicherst du mit Menüpunkt **24** auf einen zweiten Stick.

**Ich brauche einen Nachweis für eine Arbeit, bei der nichts gelöscht wurde.**
Nach Klonen, Retten, Prüfen oder Reparieren steht unter dem Auftrag **Nachweis als PDF**. Alle findest du unter **Zertifikate →
Arbeitsnachweise**. Darin steht die Seriennummer, darum gehört er nicht auf GitHub.

**Etwas anderes klappt nicht (Netzwerk, WLAN, Laufwerk wird nicht erkannt …).**
Diagnose speichern und dem Fehlerbericht beilegen: in der Oberfläche **Info & Hilfe → Problem melden →
Diagnose speichern** (landet in *Downloads*; über die Fernbedienung am Handy wird sie heruntergeladen), im
Live-System Menüpunkt **26** (auf einen zweiten USB-Stick). Die ZIP-Datei enthält keine Kennwörter,
Schlüssel oder Dateiinhalte. Was man an einem neuen Rechner der Reihe nach prüfen kann, steht in der
[Prüfliste](PRUEFLISTE.md).

**Ich will mithelfen, fpt auf echten Laufwerken zu bestätigen.**
**Diagnose → Hardware-Prüfung** an einem Laufwerk laufen lassen, danach **Auf GitHub einreichen** drücken.
Der Bericht ist fertig ausgefüllt (Seriennummer gekürzt) – nur noch mit einem kostenlosen GitHub-Konto
anmelden und absenden. Alle Berichte stehen in der Liste [Geprüfte Hardware](HARDWARE.md).

---

## 8. Deinstallieren

fpt hinterlässt außer den Ordnern `Dokumente/fpt-Zertifikate` und `Dokumente/fpt-Rettung` nichts
auf dem Rechner.

* **Windows:** Wurde „Einrichten“ benutzt, im Terminal (Eingabeaufforderung) eingeben:
  `"%LOCALAPPDATA%\Programs\fpt\fpt.exe" install-desktop --remove` – sonst einfach die
  heruntergeladene Datei löschen.
* **macOS:** „Festplatten-Toolkit.app“ aus dem Ordner Programme in den Papierkorb ziehen.
* **Linux:** `~/.local/bin/fpt install-desktop --remove` (bzw. mit `sudo … --system --remove`
  für alle Benutzer) – sonst einfach die Datei löschen. Über die Paketverwaltung installiert:
  `sudo apt remove fpt` (bzw. `dnf remove`, `zypper remove`, `pacman -R fpt-bin`, `snap remove`).
* **Homebrew, winget, Scoop, Chocolatey:** `brew uninstall fpt`, `winget uninstall FleXIT01.Festplatten-Toolkit`,
  `scoop uninstall fpt`, `choco uninstall festplatten-toolkit`.
