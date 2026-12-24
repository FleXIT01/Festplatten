# Praxis-Leitfaden: typische Aufträge Schritt für Schritt

Dieser Leitfaden beschreibt **komplette Abläufe aus der Praxis**: vom Herunterladen über den Live-Stick und
das Starten fremder Rechner bis zum fertigen Zertifikat. Er gilt für **Windows, Linux und macOS**. Wo sich
die Systeme unterscheiden, steht es dabei.

* Jede Funktion auf einen Blick (alle Menüpunkte, Assistenten, Befehle): [Funktionsreferenz](FUNKTIONEN.md)
* Einzelne Befehle und alle Optionen: [Handbuch](HANDBUCH.md)
* Installieren und Oberfläche mit Bildern: [Anleitung](ANLEITUNG.md)

## Inhalt

1. [Vorab: Gerätenamen, Rechte, Programmdatei](#1-vorab-gerätenamen-rechte-programmdatei)
2. [fpt holen und aktuell halten](#2-fpt-holen-und-aktuell-halten)
3. [Live-Stick erstellen](#3-live-stick-erstellen)
4. [Einen Rechner vom Stick starten](#4-einen-rechner-vom-stick-starten)
5. [Auftrag: Infizierte Platte reinigen](#5-auftrag-infizierte-platte-reinigen)
6. [Danach: Betriebssystem neu installieren](#6-danach-betriebssystem-neu-installieren)
7. [Verdacht auf BIOS-/UEFI-Schädling](#7-verdacht-auf-bios-uefi-schädling)
8. [Auftrag: Platte verkaufen, zurückgeben, entsorgen](#8-auftrag-platte-verkaufen-zurückgeben-entsorgen)
9. [Auftrag: Daten retten](#9-auftrag-daten-retten)
10. [VeraCrypt in der Praxis](#10-veracrypt-in-der-praxis)
11. [Zertifikate sichern und prüfen](#11-zertifikate-sichern-und-prüfen)
12. [Wenn es hakt: Schnellhilfe](#12-wenn-es-hakt-schnellhilfe)
13. [Für Betreuer: neue Version herausbringen](#13-für-betreuer-neue-version-herausbringen)

---

## 1. Vorab: Gerätenamen, Rechte, Programmdatei

| | Windows | Linux | macOS |
|---|---|---|---|
| **Programm** | `fpt-gui-windows-amd64.exe` (Oberfläche) | `fpt-linux-amd64` | `Festplatten-Toolkit.app` |
| **Kommandozeile** | `fpt-windows-amd64.exe`, in einer **Eingabeaufforderung als Administrator** | `sudo ./fpt-linux-amd64 …` | `sudo /Applications/Festplatten-Toolkit.app/Contents/MacOS/fpt …` |
| **Laufwerke anzeigen** | Oberfläche → Übersicht, oder `fpt list` | `lsblk -o NAME,SIZE,MODEL,TRAN` oder `fpt list` | `diskutil list` oder `fpt list` |
| **Gerätename** | `\\.\PhysicalDrive2` oder kurz `2` | `/dev/sdb`, `/dev/nvme0n1` | `disk4` |
| **Partition** | `2#1` | `/dev/sdb1` oder `/dev/sdb#1` | `disk4s1` oder `disk4#1` |

In diesem Leitfaden steht `fpt` für das Programm des jeweiligen Systems. Laufwerksbefehle brauchen
Administrator- bzw. Root-Rechte. Die Oberfläche fragt beim Start selbst danach.

> **Goldene Regel:** Vor jedem löschenden Schritt das Ziel **an Größe und Modell** erkennen, nicht nur am
> Namen. `/dev/sdb` von gestern kann heute ein anderes Laufwerk sein. fpt zeigt vor jeder Löschung Modell,
> Seriennummer und Größe an und verlangt ein Bestätigungswort. Lies diese Zeile wirklich.

---

## 2. fpt holen und aktuell halten

**Erstmals:** Die Datei für das eigene System von der
[Release-Seite](https://github.com/FleXIT01/Festplatten/releases/latest) laden. Welche das ist, steht in der
[Anleitung](ANLEITUNG.md#1-herunterladen). Es muss nichts gebaut oder installiert werden.

**Aktualisieren:**

| Weg | So geht's |
|---|---|
| Oberfläche | *Info & Hilfe → Version & Aktualisierung → Jetzt aktualisieren* |
| Kommandozeile | `fpt update --install` |
| Paketverwaltung (`apt`, `dnf`, `winget`, `brew` …) | wie jedes andere Programm, z. B. `sudo apt upgrade` |

**Version prüfen:** `fpt version`, oder in der Oberfläche unter **Info**.

**Echtheit prüfen (optional):** Die Dateien samt `BUILDINFO.txt` aus dem Release in einen Ordner laden und im
Repository `go run ./scripts/reproduce ORDNER` aufrufen: Das baut sie aus dem Quellcode nach und vergleicht Bit für
Bit. Siehe README, Abschnitt „Echtheit prüfen“.

---

## 3. Live-Stick erstellen

Das Live-System ist ein eigenes, kleines Linux mit fpt. Es startet **jeden PC und Laptop** (BIOS, UEFI und
Secure Boot) ohne dessen Betriebssystem. Die Laufwerke des Rechners werden dabei **nicht eingehängt**. Das
ist der sicherste Weg für infizierte Rechner, für Systemlaufwerke und für Laptops, deren Platte sich schwer
ausbauen lässt.

### 3.1 Das ISO beschaffen

* **Automatisch (empfohlen):** Nichts tun – „fpt-Live-Stick erstellen“ in der Oberfläche bzw.
  `fpt usb live GERÄT` lädt die passende `fpt-live.iso` selbst aus der Veröffentlichung und prüft die
  SHA-256-Prüfsumme. Vorab (für später ohne Internet): `fpt usb fetch`.
* **Fertig von Hand:** `fpt-live.iso` aus einem GitHub-Release (Seite *Releases*).
* **Selbst bauen** (Debian/Ubuntu, ca. 2–5 Minuten):

  ```bash
  sudo apt install busybox-static isolinux syslinux-common grub-efi-amd64-bin grub-pc-bin \
       grub-common xorriso mtools zstd kbd console-data golang-go
  cd Festplatten && git pull
  sudo -E env "PATH=$PATH" VERSION=$(sed -n 's/^var Version = "\(.*\)"/\1/p' version.go) ./scripts/build-live.sh
  # Ergebnis: dist/fpt-live.iso
  ```

  `sudo -E env "PATH=$PATH"` ist nötig, weil `sudo` sonst den Pfad zu Go verliert. Fragt das Paket
  `console-data` beim Installieren nach einer Tastatur, einfach **„Keymap nicht anfassen“** wählen.

### 3.2 Auf den Stick schreiben

Der Stick wird **komplett überschrieben**. 1 GB genügt.

| System | So geht's |
|---|---|
| **Oberfläche (alle)** | *USB & Start → fpt-Live-Stick erstellen*, nur den Stick wählen (ISO wird gefunden oder geladen). fpt prüft nach dem Schreiben jedes Byte. |
| **Linux** | `lsblk -o NAME,SIZE,MODEL,TRAN` (Stick hat `TRAN usb`), dann `sudo ./fpt-linux-amd64 usb live /dev/sdX` (eigene ISO: `--iso dist/fpt-live.iso`) |
| **macOS** | `diskutil list` (Stick: „external, physical“), dann `sudo …/fpt usb live disk4` |
| **Windows** | Oberfläche (siehe oben). Kommandozeile als Administrator: `fpt usb live 2` |

Systemlaufwerke lehnt fpt von sich aus ab. Trotzdem gilt die goldene Regel: Größe und Modell prüfen.

> **Tipp:** Einen **zweiten, normalen USB-Stick** (FAT32 oder exFAT) bereithalten. Darauf kommen später die
> Zertifikate, denn das Live-System selbst hat keinen dauerhaften Speicher (siehe [Abschnitt 11](#11-zertifikate-sichern-und-prüfen)).

---

## 4. Einen Rechner vom Stick starten

### 4.1 Bootmenü öffnen

Rechner ganz ausschalten, Stick anstecken, einschalten und **sofort mehrmals** die Bootmenü-Taste drücken:

| Hersteller | Bootmenü | BIOS-Setup |
|---|---|---|
| Acer | F12 | F2 / Entf |
| Asus | Esc oder F8 | F2 / Entf |
| Dell | F12 | F2 |
| Fujitsu | F12 | F2 |
| HP | F9 | Esc / F10 |
| Lenovo | F12 (ThinkPad auch Enter) | F2 bzw. F1, Novo-Knopf |
| Medion | F12 | Entf / F2 |
| MSI | F11 | Entf |
| Samsung | Esc oder F12 | F2 |
| Toshiba / Dynabook | F12 | F2 |
| **Terra / Wortmann**, Clevo-Barebones | **F7** | F2 / Entf |
| Microsoft Surface | Leiser-Taste halten, dann einschalten | Lauter-Taste halten |
| Mac (Intel) | Wahltaste ⌥ halten | — |

Die vollständige Tabelle zeigt `fpt bootsec --keys`. Läuft auf dem Rechner noch ein fremdes fpt oder Linux,
nennt `fpt bootsec` die wahrscheinliche Taste genau dieses Geräts.

**Taste unbekannt oder Fenster zu kurz?**
* Ist die Taste unbekannt, zuerst **F12** probieren, dann **Esc**, **F11**, **F10**, **F9** und **F7**.
* Startet Windows noch, hilft dieser Weg: **Umschalt gedrückt halten + Neustart**, dann *Ein Gerät verwenden → USB*.
  Bei einem infizierten Rechner ist das nur die Notlösung, weil das infizierte Windows dafür kurz läuft.
* Manche Laptops reagieren nur auf die Taste mit gehaltener **Fn**-Taste.

### 4.2 Den richtigen Eintrag wählen

* **„UEFI: …USB…“** oder **„EFI USB Device“** wählen. Das ist richtig, auch wenn kein Name des Sticks dabei steht.
* „Windows Boot Manager“ wäre die interne Platte, also nicht wählen.

Danach erscheint das GRUB-Menü des Live-Systems. Mit Enter oder nach wenigen Sekunden startet es, und
nach etwa 10 bis 40 Sekunden steht das **fpt-Menü** auf dem Bildschirm.

### 4.3 Startet nicht? BIOS-Einstellungen

Im BIOS-Setup nacheinander prüfen und jeweils neu versuchen:

1. **USB Boot** bzw. „Boot from external device“ ist **erlaubt**.
2. **Fast Boot / Schnellstart** ist **aus**. Sonst wird USB beim Start gar nicht abgefragt.
3. **Secure Boot** darf eingeschaltet bleiben, das Live-System ist signiert. Wird der Stick trotzdem
   abgewiesen („Security Violation“), Secure Boot **vorübergehend** ausschalten. Danach wieder einschalten!
4. **CSM/Legacy** ist nicht nötig. Nur sehr alte Rechner ohne UEFI brauchen es.
5. **Anderen USB-Anschluss** probieren. Am besten direkt am Gerät, kein Hub, gern ein USB-2.0-Port (schwarz).
6. Bleibt der Bildschirm nach der Auswahl **schwarz**: Der Stick stammt wahrscheinlich von einer Version
   vor 2.4.0, die das Menü auf die serielle Schnittstelle schrieb. **Stick neu erstellen** (Abschnitt 3).
   Danach im GRUB-Menü „Fernbedienung per Handy/Laptop“ wählen und das Menü am Handy bedienen.

### 4.4 Bedienung im Live-System

* Das Menü ist nummeriert: Zahl eintippen, dann Enter.
* **Tastatur ist deutsch.** In der Shell sitzt `/` auf **Umschalt+7**, `-` rechts neben dem Punkt.
  Andere Belegung: `tastatur at|ch|fr|uk|us`.
* **Neustart / Ausschalten:** im Menü `n` bzw. `a` (auch per Knopf in der Oberfläche am Handy).
* `0` öffnet eine Shell, `exit` führt zurück ins Menü, `reboot` startet neu, `poweroff` schaltet aus.
* **Bequemer am Handy:** Menüpunkt **20** zeigt einen QR-Code. Damit öffnet sich die volle Oberfläche im
  Browser des Handys. Handy und Rechner müssen dafür im selben Netz sein: Netzwerkkabel zum Router, oder
  **Laptop ohne Netzwerkbuchse:** Handy per USB-Kabel anstecken und am Handy *USB-Tethering* einschalten
  (Android: Einstellungen → Netzwerk → Hotspot & Tethering; iPhone: Persönlicher Hotspot einschalten, beim Anstecken „Vertrauen“ tippen). Das Live-System
  bekommt dann nach wenigen Sekunden selbst eine Adresse. Menüpunkt 20 kann schon vorher laufen – der QR-Code erscheint, sobald die Adresse da ist. USB-Netzwerkadapter
  (Realtek, ASIX) funktionieren genauso.
* **Über WLAN:** Menüpunkt **25** (Netzwerk & WLAN) bzw. Menüpunkt 20 fragt, ob er sich mit einem WLAN
  verbinden soll: Netz aus der Liste wählen, Passwort eingeben. Handy ins selbe WLAN, dann QR-Code scannen.
* **Steht „keine Netzwerkadresse“, obwohl ein Kabel steckt:** Menüpunkt **25** zeigt, was los ist – kein
  Kabel erkannt, wartet auf den Router, oder die Karte hat keinen Treiber (mit Kennung, bitte melden).

---

## 5. Auftrag: Infizierte Platte reinigen

**Ziel:** Ein Datenträger mit Schadsoftware (auch einer, die sich beim Anschließen selbst verbreitet)
wird restlos überschrieben und danach neu angelegt, **ohne dass der Schädling je startet**.

**Warum das sicher ist:** fpt **hängt nichts ein und führt nichts aus**. Es schreibt nur Rohblöcke vom
ersten bis zum letzten Sektor. Dabei werden Bootsektoren, Partitionstabelle, EFI-Partition und bei ATA
auch versteckte Bereiche (HPA) mit erfasst. Danach existiert der Schadcode nicht mehr.

### 5.1 Welcher Weg?

| Lage | Empfohlener Weg |
|---|---|
| **Laptop/PC, Platte bleibt drin** | **Weg A:** Rechner vom fpt-Live-Stick starten. Kein Ausbau, das infizierte System läuft nie. |
| Platte ist schon ausgebaut / externe Platte / USB-Stick | **Weg B:** an einem Arbeitsrechner anschließen, aber mit abgeschaltetem automatischem Einhängen. |
| Intel-Mac mit Thunderbolt | Weg A, oder Target-Disk-Modus (Taste **T** beim Start) und dann Weg B am zweiten Mac |
| Mac mit Apple Silicon | siehe [5.5](#55-sonderfall-mac) |
| **Zwei Laptops per USB-Kabel verbinden** | **Geht nicht.** PCs haben keinen USB-Massenspeicher-Modus, die Platte wird so nicht sichtbar. Weg A nehmen. |

> **Niemals** eine infizierte Platte einfach ins **laufende Windows** des eigenen Arbeitsrechners stecken.
> Windows hängt sie sofort ein, zeigt Ordner an und führt unter Umständen Autostart-Dateien aus, noch
> bevor fpt läuft.

### 5.2 Weg A: Laptop/PC vom Live-Stick (empfohlen)

1. **Strom anschließen.** Bei einem Laptop gehört das Netzteil dran, denn das Überschreiben dauert lange.
   Netzwerkkabel ab, WLAN gibt es im Live-System ohnehin nicht.
2. Vom Live-Stick starten ([Abschnitt 4](#4-einen-rechner-vom-stick-starten)).
3. **Menü 1** *Laufwerke anzeigen*: Die interne Platte an Größe und Modell erkennen, z. B. `/dev/nvme0n1` oder
   `/dev/sda`. Den Live-Stick erkennt man an seiner Größe. fpt verweigert ihn ohnehin („ist ein fpt-Live-Medium“).
4. *Optional, nur zur Dokumentation:* **Menü 23** *Boot- & Firmware-Sicherheit*. Punkt 23 **ändert nichts**,
   er schaut nur nach:
   * **Boot-Modus** (UEFI oder altes BIOS), **Secure Boot** (EIN, AUS oder „nicht vorhanden“), **BIOS-Version** und
     Rechnermodell samt wahrscheinlicher Boot-Taste. Das braucht man für die Frage, ob ein BIOS-Update nötig ist
     (Abschnitt 7) und ob Secure Boot nach der Neuinstallation wieder an ist.
   * Auf „EFI-Partition eines Laufwerks prüfen?“ mit `j` antworten und die interne Platte wählen. fpt liest die
     EFI-Partition (dort liegen die Startdateien von Windows) **nur lesend** und listet alle `.efi`-Dateien.
     Bekannte Namen (`bootmgfw.efi`, `bootx64.efi`, `grubx64.efi` …) gelten als unauffällig, alles andere wird
     mit „⚠ unbekannt – prüfen“ markiert – ein möglicher Hinweis auf ein Bootkit. Das ist eine Namensprüfung,
     kein Virenscanner.
   * Auf „Tabelle der Boot-Tasten zeigen?“ mit `j` die Tasten aller Hersteller anzeigen (nützlich für den nächsten
     Rechner), sonst `n`.
   * Die Ausgabe fotografieren, als Befund für den Kunden. **Die EFI-Prüfung geht nur vor Schritt 5**, danach ist
     die Platte leer. Secure Boot und BIOS-Version lassen sich jederzeit anzeigen.
5. **Menü 22** *Infizierte/fremde Platte sicher reinigen*:
   * die interne Platte wählen;
   * das Dateisystem einfach mit Enter bestätigen (`fat32`). Wird danach ohnehin Windows installiert, ist
     die Wahl egal;
   * Modell, Seriennummer und Größe **genau lesen** und `REINIGEN` eintippen.
6. Warten. Ungefähre Dauer bis zum Ende:

   | Laufwerk | Schreibrate | 256 GB | 512 GB | 1 TB |
   |---|---|---|---|---|
   | NVMe-SSD | 1–3 GB/s | 2–5 min | 4–9 min | 6–17 min |
   | SATA-SSD | ~450 MB/s | ~10 min | ~20 min | ~40 min |
   | Laptop-HDD | 80–140 MB/s | 30–55 min | 1–2 h | 2–3,5 h |

   Die Gegenprobe (`--proof`, im Menü immer dabei) liest danach noch einmal alles und sucht Dateireste. Das
   verlängert die Dauer etwa auf das Doppelte. Fertig ist es mit **„Gegenprobe bestanden“** und
   **„Fertig. Der Datenträger ist überschrieben und neu angelegt“**.
7. **Zertifikat sichern**, bevor der Rechner ausgeschaltet wird: zweiten USB-Stick anstecken, **Menü 24**, den Stick
   wählen. fpt erinnert nach dem Reinigen selbst daran. Einzelheiten:
   [Abschnitt 11.1](#111-im-live-system-zertifikate-auf-einen-stick-kopieren).
8. Im Menü `a` (Ausschalten) wählen und Live-Stick abziehen. Weiter mit [Abschnitt 6](#6-danach-betriebssystem-neu-installieren).

**Kommandozeile** (im Live-System über die Shell oder auf jedem Linux-Rechner):

```bash
fpt clean /dev/nvme0n1 --fs fat32 --proof --customer "Auftrag 2026-123" --operator "M. Muster"
fpt cert save /dev/sdc          # Zertifikate auf den zweiten Stick
```

### 5.3 Weg B: Platte am Arbeitsrechner

Erst das **automatische Einhängen abschalten**, dann die Platte anschließen, z. B. per
USB-SATA-/USB-NVMe-Adapter:

| System | Vorher | Nachher |
|---|---|---|
| **Windows** | Eingabeaufforderung als Administrator: `mountvol /N` (neue Laufwerke bekommen keinen Buchstaben). Zusätzlich *Einstellungen → Bluetooth und Geräte → Automatische Wiedergabe → Aus* | `mountvol /E` |
| **Linux (GNOME)** | `gsettings set org.gnome.desktop.media-handling automount false` | `… automount true` |
| **Linux (KDE)** | *Systemeinstellungen → Wechselmedien*: automatisches Einhängen aus | wieder ein |
| **macOS** | Lässt sich nicht verlässlich abschalten. Windows-Schadsoftware läuft auf dem Mac nicht, trotzdem besser Weg A. fpt hängt die Platte vor dem Schreiben selbst aus. | — |

Dann:

* **Oberfläche:** *Sicher löschen → Infizierte Platte sicher reinigen*, Laufwerk wählen, Dateisystem wählen
  (FAT32 ohne Zusatzwerkzeuge; NTFS, exFAT und ext4 nutzen die Werkzeuge des Systems), starten.
* **Kommandozeile:** `fpt clean GERÄT --fs exfat --proof`

**Schreibschutz-Adapter:** Soll die Platte vorher **nur begutachtet** werden (Beweise, Daten retten), dann
über einen Hardware-Schreibschutz anschließen oder `fpt writeblock GERÄT` verwenden. Für das Reinigen
selbst muss der Schreibschutz natürlich aus sein.

### 5.4 Müssen vorher Daten gerettet werden?

Nur **Dokumente, Fotos und Ähnliches** retten, **keine Programme** (`.exe`, `.scr`, `.js`, `.vbs`,
Makro-Dateien `.docm`/`.xlsm`, Verknüpfungen `.lnk`). Die Kopie anschließend auf einem sauberen Rechner
mit einem aktuellen Virenscanner prüfen. Bewährt hat sich ein Ablauf im Live-System, bevor gereinigt wird:

```bash
fpt undelete /dev/nvme0n1 --all --filter "*.jpg" --out /mnt/stick/rettung
fpt undelete /dev/nvme0n1 --all --filter "*.docx" --out /mnt/stick/rettung
```

fpt liest dabei nur und führt nichts aus. In der Oberfläche: *Datenrettung → Gelöschte Dateien suchen*,
Haken „auch vorhandene Dateien“, dann gezielt auswählen.

### 5.5 Sonderfall Mac

* **Intel-Mac ohne T2-Chip** (bis ca. 2018): startet vom fpt-Live-Stick mit gedrückter **Wahltaste ⌥** und
  „EFI Boot“.
* **Intel-Mac mit T2-Chip:** vorher im *Startsicherheitsdienstprogramm* (macOS-Wiederherstellung, ⌘R)
  **„Keine Sicherheit“** und **„Starten von externen Medien erlauben“** wählen. Danach wie oben.
* **Apple Silicon (M1 und neuer):** Das Live-System (x86) startet dort nicht. Der interne Speicher ist aber
  **immer hardwareverschlüsselt**. In der Wiederherstellung (Einschaltknopf halten → Optionen) mit
  *Festplattendienstprogramm → Löschen* oder *Mac löschen* wird der Schlüssel vernichtet. Das ist eine
  vollwertige Krypto-Löschung. Danach macOS neu installieren.

---

## 6. Danach: Betriebssystem neu installieren

### 6.1 Windows 11 / 10

1. **Installationsstick** erstellen: das Windows-ISO von Microsoft laden, dann *USB & Start →
   Windows-Installationsstick* in der Oberfläche oder `fpt usb windows Win11_German_x64.iso GERÄT`.
   fpt teilt eine zu große `install.wim` automatisch, der Stick startet per UEFI mit Secure Boot.
2. **BIOS-Update** einspielen, falls der Hersteller ein neueres anbietet (siehe [Abschnitt 7](#7-verdacht-auf-bios-uefi-schädling)).
3. Im BIOS **Secure Boot einschalten**, Windows 11 verlangt es. Wurde Secure Boot für den Live-Stick
   ausgeschaltet: jetzt wieder an. Ist der Eintrag ausgegraut, vorher ein BIOS-Administratorkennwort setzen.
   **TPM** (fTPM, PTT, Security Device) einschalten.
4. Vom Windows-Stick starten (Bootmenü-Taste → „UEFI: …USB…“).
5. Bei **„Wo möchten Sie Windows installieren?“** jede vorhandene Partition **löschen**, „Nicht zugewiesener
   Speicher“ markieren und **Weiter** klicken. Windows legt EFI-, MSR- und Systempartition selbst an.
6. Nach der Installation die **Treiber vom Hersteller** laden (bei Terra: wortmann.de → Service → Treiber)
   und Windows Update laufen lassen.

> „Dieser PC erfüllt nicht die Anforderungen“ hat mit der Reinigung nichts zu tun. Dann fehlen
> TPM 2.0, Secure Boot oder ein unterstützter Prozessor, siehe BIOS-Einstellungen.

### 6.2 Linux

Installationsstick mit `fpt usb write ubuntu.iso GERÄT` erstellen, starten und im Installer „Festplatte
löschen und … installieren“ wählen.

### 6.3 macOS

In der macOS-Wiederherstellung *macOS erneut installieren* wählen.

---

## 7. Verdacht auf BIOS-/UEFI-Schädling

**Ehrliche Einordnung:** Was **auf dem Datenträger** liegt, beseitigt die Reinigung restlos. Dazu gehören
Bootsektor, EFI-Partition und Bootloader, also auch der sichtbare Teil der meisten UEFI-Bootkits. Ein
Schädling **im Firmware-Chip** (SPI-Flash auf dem Mainboard) überlebt dagegen jede Plattenreinigung. Das ist
sehr selten, aber möglich. fpt flasht bewusst **keine** Firmware, weil ein falscher Flash das Mainboard
unbrauchbar machen kann.

**Hinweise auf einen Firmware-Schädling:**
* Nach einer Reinigung und sauberen Neuinstallation tritt der Befall erneut auf.
* Secure Boot lässt sich nicht einschalten oder schaltet sich von selbst ab.
* Unbekannte Booteinträge erscheinen immer wieder.
* Die BIOS-Version passt zu keiner Version des Herstellers.

**Vorgehen:**

1. **Befund aufnehmen:** `fpt bootsec` (oder Menü 23) zeigt Secure-Boot-Status, Boot-Modus und BIOS-Version.
   Vor der Reinigung prüft `fpt bootsec GERÄT` zusätzlich die EFI-Partition auf unbekannte Bootloader.
   Das ist eine Heuristik über die Dateinamen, kein Virenscanner.
2. **BIOS-Update vom Hersteller.** Die Datei an einem **sauberen** Rechner von der offiziellen
   Herstellerseite laden (Modell und Seriennummer stehen meist unten am Gerät). Danach mit dem **eingebauten
   Flash-Werkzeug des BIOS** einspielen (z. B. „EZ Flash“, „Q-Flash“, „Flash Update“ im Setup) und **nicht**
   aus dem infizierten Windows. Das schreibt den Firmware-Chip neu.
3. Im BIOS-Setup **„Load Setup Defaults“** wählen, dann bei Secure Boot **„Restore Factory Keys“** bzw.
   „Werksschlüssel wiederherstellen“. So kommen untergeschobene Schlüssel wieder heraus.
4. **Secure Boot einschalten** und ein **BIOS-Administratorkennwort** setzen.
5. Platte reinigen ([Abschnitt 5](#5-auftrag-infizierte-platte-reinigen)), Betriebssystem neu installieren.
6. Kommt der Befall trotzdem wieder: Bei Mainboard-Implantaten hilft nur, den Flash-Chip mit einem
   **externen Programmiergerät** (Fachwerkstatt) neu zu beschreiben oder das **Mainboard zu tauschen**.

---

## 8. Auftrag: Platte verkaufen, zurückgeben, entsorgen

1. Laufwerk anschließen oder Rechner vom Live-Stick starten.
2. **Oberfläche:** *Sicher löschen → Laufwerk sicher löschen*. **Kommandozeile:** `fpt wipe GERÄT`.
   fpt wählt das Verfahren selbst nach der Laufwerksart:

   | Laufwerk | Verfahren |
   |---|---|
   | HDD | überschreiben |
   | SSD und NVMe | Firmware-Löschung, mit Markerkontrolle |
   | Stick und Karte | einmal überschreiben plus TRIM |

   Mit `--method` lässt sich ein bestimmter Standard erzwingen, z. B. `--method nist-clear` oder `bsi-vsitr`.
3. Für Kunden: `--customer`, `--asset` (Inventarnummer) und `--operator` angeben. Mit `--computer` kommen
   auch die Rechnerdaten aufs Zertifikat, mit `--label` ein Etikett mit QR-Code.
4. Ergebnis: ein **signiertes Zertifikat** als PDF, HTML, JSON und TXT. Alle Zertifikate eines Ordners bilden
   eine Prüfkette (`fpt cert chain zertifikate`).
5. Wird die Platte zusätzlich **physisch vernichtet**: `fpt destroy GERÄT --method shred --din H-5`
   dokumentiert das nach DIN 66399.

Verschlüsselte Laufwerke (BitLocker, LUKS, VeraCrypt) lassen sich in Sekunden **krypto-löschen**:
`fpt crypto-erase GERÄT#N` vernichtet die Schlüsselbereiche, VeraCrypt mit `--veracrypt`.

---

## 9. Auftrag: Daten retten

**Grundregel:** Auf einem Laufwerk, von dem gerettet wird, **nie schreiben**. Bei einem defekten Laufwerk
zuerst ein Abbild ziehen und dann nur noch mit dem Abbild arbeiten.

| Lage | Vorgehen |
|---|---|
| Laufwerk gesund, Dateien gelöscht | `fpt undelete GERÄT --out ZIEL` (Oberfläche: *Datenrettung → Gelöschte Dateien suchen*) |
| Laufwerk formatiert / Partition weg | `fpt part scan GERÄT --deep`, danach `undelete` |
| Kein Dateisystem mehr erkennbar | `fpt carve GERÄT ZIEL` (Carving, über 40 Dateitypen) |
| **Laufwerk klickt, hängt, wird langsam** | **zuerst** `fpt rescue GERÄT abbild.img --direct`, dann `undelete`/`carve` auf `abbild.img` |
| BitLocker / LUKS / VeraCrypt | Quelle `crypt:GERÄT#N`, z. B. `fpt undelete "crypt:/dev/sdb#3" --all --out ZIEL` |
| NAS / RAID | `fpt raid detect …`, dann Quelle `raid:…` (siehe Handbuch, Kapitel 7) |

Das Ziel muss **ein anderes Laufwerk** sein als die Quelle. Im Live-System dafür einen zweiten Stick oder
eine USB-Platte einhängen (siehe 11.1) oder über das Netzwerk retten (`fpt serve`, Menü 19).

---

## 10. VeraCrypt in der Praxis

| Aufgabe | Befehl |
|---|---|
| Container/Partition prüfen und öffnen | `fpt unlock container.hc`, bzw. `fpt unlock GERÄT --part N` |
| Dateien direkt herausholen | `FPT_KEY='Passwort' fpt undelete "crypt:container.hc" --all --out ZIEL` |
| Mit PIM | zusätzlich `FPT_PIM=123` setzen |
| Verstecktes Volume | wird automatisch versucht. Welches sich öffnet, entscheidet nur das Passwort. |
| Neuen Container anlegen | `fpt encrypt geheim.hc --type veracrypt --size 2G`, fertig formatiert, öffnet auch im echten VeraCrypt |
| USB-Stick verschlüsseln (für alle Systeme) | `sudo fpt encrypt /dev/sdb --keep --type veracrypt` – Dateien bleiben; ohne `--keep` wird der Stick geleert |
| Eigenes vergessenes Passwort suchen | `fpt crack container.hc --veracrypt --wordlist woerter.txt --rules` (`--hidden`, `--pim N`) |
| Hash für hashcat | `fpt crack container.hc --veracrypt --hash`, Modus 13721 bzw. 13751 |
| In Sekunden unbrauchbar machen | `fpt crypto-erase GERÄT#N --veracrypt` (Haupt-, versteckter und Sicherungskopf) |
| Windows-Bootlaufwerk (Systemverschlüsselung) | ganzes Laufwerk angeben: `fpt unlock /dev/sdX`; Passwort suchen `fpt crack /dev/sdX --veracrypt --system …`; löschen `fpt crypto-erase /dev/sdX --veracrypt --system` |

Unterstützt: alle Verfahren des aktuellen VeraCrypt im XTS-Modus – AES, Serpent, Twofish, Camellia,
Kuznyechik und alle Kaskaden, mit PBKDF2-HMAC-SHA-512/-SHA-256/-BLAKE2s/-Whirlpool/-Streebog **oder
Argon2id** –, dazu PIM, verstecktes Volume, Sicherungskopf und die **VeraCrypt-Systemverschlüsselung**
des Windows-Bootlaufwerks (Kopf in Sektor 62, Boot-Rundenzahlen; MBR- und EFI-Start, geprüft gegen die
echten cryptsetup-Testabbilder). **Nicht unterstützt:** verstecktes Betriebssystem und die alte
TrueCrypt-Systemverschlüsselung.

In der Oberfläche: *Verschlüsselung → Verschlüsselten Container anlegen*, Haken „VeraCrypt“.

---

## 11. Zertifikate sichern und prüfen

Jede Löschung und jede Reinigung erzeugt ein signiertes Zertifikat in einem Ordner `zertifikate`. Auf dem
eigenen Rechner liegt er neben dem Programm bzw. im eingestellten Ordner (*Einstellungen*).

### 11.1 Im Live-System: Zertifikate auf einen Stick kopieren

Das Live-System läuft **komplett im Arbeitsspeicher**. Was dort gespeichert wird, ist nach dem Ausschalten
weg, auch die Zertifikate in `/root/zertifikate`. **Vor dem Ausschalten** deshalb sichern:

1. Einen **zweiten USB-Stick** anstecken (FAT32, exFAT oder NTFS, also praktisch jeder gekaufte Stick). Der
   Live-Stick selbst geht nicht; er ist in der Liste als `[LIVE-STICK]` markiert.
2. **Menü 24** *Zertifikate auf USB-Stick sichern* wählen und den Stick aus der Liste wählen (Nummer oder z. B.
   `/dev/sdc`).
3. fpt hängt den Stick kurz ein und kopiert alle Zertifikate in einen Ordner `fpt-zertifikate-DATUM-UHRZEIT`. Jede
   Datei wird zurückgelesen und verglichen, danach wird die Prüfkette geprüft. Zum Schluss wird der Stick
   ausgehängt. Fertig ist es mit **„Stick ist ausgehängt und kann abgezogen werden“**.

Mehrmals sichern ist kein Problem: Dieselbe Sitzung landet immer im selben Ordner, neue Zertifikate kommen
dazu. Aus Sicherheitsgründen hängt fpt nur USB-Sticks und Wechseldatenträger ein, niemals die interne Platte.

Kommandozeile: `fpt cert save /dev/sdc`. Auf Windows oder dem Mac den Ordner des Sticks angeben:
`fpt cert save E:\` bzw. `fpt cert save /Volumes/STICK`. In der Oberfläche: *Sicher löschen → Zertifikate auf
USB-Stick sichern*.

**Ältere Live-Sticks (vor diesem Menüpunkt)** – von Hand in der Shell (Menü `0`). Statt `/dev/sdc1` den Namen
aus `fpt list` nehmen, meist der Stick mit einer `1` am Ende:

   ```sh
   fpt list
   mkdir -p /mnt/stick
   mount -o iocharset=utf8 /dev/sdc1 /mnt/stick
   cp -r /root/zertifikate /mnt/stick/
   ls /mnt/stick/zertifikate
   umount /mnt/stick
   exit
   ```

   `exit` führt zurück ins Menü. Bei deutscher Tastatur liegt `/` auf **Umschalt+7**.

**Am Handy:** Menü 20 starten, QR-Code scannen. In der Oberfläche *Zertifikate* das PDF öffnen und am Handy
speichern oder teilen, oder dort *Sicher löschen → Zertifikate auf USB-Stick sichern* ausführen.

### 11.2 Prüfen

```bash
fpt cert verify zertifikate/fpt-zertifikat-XYZ.json    # Signatur und Inhalt
fpt cert chain zertifikate                             # ganze Kette: nichts entfernt oder verändert
```

In der Oberfläche: *Zertifikate*. Dort stehen auch Prüfkette, Konfidenz, SMART vorher/nachher und HPA/DCO.
Die Datei `.fpt-chain-state` gehört zum Ordner und wird mitgesichert.

---

## 12. Wenn es hakt: Schnellhilfe

| Problem | Lösung |
|---|---|
| Bootmenü erscheint nicht | Taste früher und öfter drücken; mit Fn; Fast Boot im BIOS aus ([4.3](#43-startet-nicht-bios-einstellungen)) |
| Nur „EFI USB Device“ zu sehen | Das ist der Stick, genau den wählen. |
| Nach der Auswahl passiert nichts / schwarzer Bildschirm | Stick mit aktueller Version neu erstellen; Secure Boot kurz aus; anderer USB-Port |
| „Security Violation“ / „Secure Boot Violation“ | Secure Boot vorübergehend aus, danach wieder an |
| Die interne Platte fehlt in der Liste | Im BIOS **SATA-Modus „AHCI“** statt „RAID/Intel RST“; bei Intel VMD: VMD aus. Danach ggf. Windows neu installieren, was nach der Reinigung ohnehin ansteht. |
| „… ist ein fpt-Live-Medium“ oder „Systemlaufwerk“ | Richtig so: fpt schützt den Live-Stick bzw. das laufende System. Anderes Laufwerk wählen. |
| „Formatieren fehlgeschlagen“ am Ende von `clean` | Die Platte ist trotzdem sauber überschrieben. Das Dateisystem legt die Neuinstallation an, oder `fpt part format`. |
| Windows: Programm startet nicht („Computer wurde geschützt“) | *Weitere Informationen → Trotzdem ausführen* |
| macOS: „kann nicht geöffnet werden“ | *Systemeinstellungen → Datenschutz & Sicherheit → Dennoch öffnen* |
| Live-System: Tastatur vertauscht (z/y) | `tastatur de` bzw. `tastatur us` in der Shell |
| `mount` im Live-System meldet „Invalid argument“ | Menü 24 verwenden, oder bei `mount` `-o iocharset=utf8` mit angeben (siehe 11.1) |
| Menü 24: „kein FAT32-, exFAT- oder NTFS-Dateisystem“ | Stick ist leer oder anders formatiert. Am PC als FAT32/exFAT formatieren, oder im Live-System: Menü 10 → neue Tabelle → Partition mit fat32 |
| Menü 24: „kein USB-Stick oder Wechseldatenträger“ | Absicht: fpt hängt keine internen Platten ein. Einen USB-Stick nehmen. |

Weitere Fälle: [Handbuch, Kapitel 13](HANDBUCH.md#13-fehlerbehebung) und
[Anleitung, Kapitel 7](ANLEITUNG.md#7-probleme-lösen).

---

## 13. Für Betreuer: neue Version herausbringen

Geprüft und gebaut wird lokal auf einem Linux-Rechner mit Go. GitHub prüft nach dem Hochladen alles noch
einmal und baut nach dem Tag die Veröffentlichung.

```bash
# 1. Versionsnummer in version.go erhöhen, CHANGELOG.md ergänzen
# 2. Alles prüfen (Format, vet für 9 Systeme, alle Tests, GUI-Test) – muss grün sein
scripts/check.sh
git commit -am "…" 

# 3. Live-ISO bauen und testen (optional, für Live-Sticks)
sudo -E env "PATH=$PATH" VERSION=X.Y.Z ./scripts/build-live.sh

# 4. Hochladen und veröffentlichen – GitHub baut, prüft und signiert dann alles
git push origin main
git tag vX.Y.Z && git push origin vX.Y.Z
```

* **Zum Ausprobieren vor dem Tag** baut `scripts/programm.sh` Windows-, Linux- und Mac-Programm nach `Programm/`.
  Der Ordner bleibt lokal; ins Repository kommen seit 2.11.0 keine fertigen Programme mehr.
* **GitHub Actions** (für öffentliche Repositorys kostenlos): „Test und Build“ läuft bei jeder Änderung auf
  `main`, „Volltest Windows und macOS“ und „Fuzzing“ jede Woche. Alle drei gibt es auch auf Knopfdruck
  (*Actions → Workflow → Run workflow*). **Vor dem Tag** nachsehen, ob „Test und Build“ grün ist.
* **Release mit Live-ISO:** Ein Tag `vX.Y.Z` (`git tag v2.5.0 && git push origin v2.5.0`) startet
  `release.yml`. Das dauert rund 30 Minuten und legt alle Programme, das Live-ISO, die Android-App und die
  signierten Prüfsummen in ein GitHub-Release. Danach verteilt `verteilen.yml` an die Paketquellen.
* **Schlüssel sichern:** `scripts/schluessel-pruefen.sh` prüft, ob die gesicherten Signierschlüssel
  vollständig sind und zu den veröffentlichten Versionen passen.
