# Festplatten-Toolkit (`fpt`)

[![Release](https://img.shields.io/github/v/release/FleXIT01/Festplatten?label=Version)](https://github.com/FleXIT01/Festplatten/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/FleXIT01/Festplatten/total?label=Downloads)](https://github.com/FleXIT01/Festplatten/releases)
[![Test und Build](https://github.com/FleXIT01/Festplatten/actions/workflows/build.yml/badge.svg)](https://github.com/FleXIT01/Festplatten/actions/workflows/build.yml)
[![Lizenz](https://img.shields.io/github/license/FleXIT01/Festplatten?label=Lizenz)](LICENSE)
[![Plattformen](https://img.shields.io/badge/Windows%20%C2%B7%20Linux%20%C2%B7%20macOS-eine%20Datei-blue)](#download-und-plattformen)

**Sicher löschen, Daten retten, Partitionen umbauen – eine Programmdatei für Windows, Linux und macOS.**
Ohne Installation, ohne Abhängigkeiten, Open Source.

🇬🇧 **English: [README.en.md](README.en.md)** · [Guide](docs/GUIDE.md)

🇫🇷 [Français](docs/KURZANLEITUNG-fr.md) · 🇮🇹 [Italiano](docs/KURZANLEITUNG-it.md) · 🇪🇸 [Español](docs/KURZANLEITUNG-es.md) · 🇳🇱 [Nederlands](docs/KURZANLEITUNG-nl.md) · 🇵🇱 [Polski](docs/KURZANLEITUNG-pl.md) – Kurzanleitungen; fpt selbst spricht diese Sprachen ab 2.10.0

<p align="center">
  <img src="docs/bilder/fpt-demo-de.gif" width="880" alt="fpt in Aktion: Laufwerksübersicht, USB-Stick sicher löschen mit Zertifikat, gelöschte Fotos von einer Speicherkarte zurückholen">
  <br><sub>Ungeschnitten: echter Löschlauf mit Zertifikat und echte Rettung gelöschter Fotos (45 Sekunden).</sub>
</p>

<p align="center">
  <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe"><img src="https://img.shields.io/badge/Download-Windows-0078D4?style=for-the-badge" alt="Download Windows" height="42"></a>
  <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip"><img src="https://img.shields.io/badge/Download-Mac-333333?style=for-the-badge&logo=apple&logoColor=white" alt="Download Mac" height="42"></a>
  <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64"><img src="https://img.shields.io/badge/Download-Linux-E95420?style=for-the-badge&logo=linux&logoColor=white" alt="Download Linux" height="42"></a>
  <br><sub>Weitere: <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-live.iso">Live-Stick (ISO)</a> · <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-fernbedienung.apk">Handy-App (Android)</a> · <a href="https://github.com/FleXIT01/Festplatten/releases/latest">alle Dateien, auch ARM, 32 Bit und Windows 7/8</a></sub>
</p>

> 🧪 **Tester gesucht!** Zeig fpt dein Laufwerk: 2 Minuten, es wird nichts gelöscht, keine Vorkenntnisse nötig.
> **[So geht es →](docs/TESTEN.md)** · Schon geprüft: [Liste der Laufwerke](docs/HARDWARE.md)

## Warum fpt?

* **Eine Datei statt zehn Werkzeugen.** Löschen, Retten, Entschlüsseln, Klonen, Partitionieren, Live-USB –
  alles selbst implementiert, keine Hüllen um hdparm, ddrescue, TestDisk, PhotoRec, GParted oder Ventoy.
* **Nachweisbar gelöscht.** Löschplan je Laufwerksart (HDD, SSD, NVMe, Stick) nach NIST 800-88 / IEEE 2883,
  Verifikation und fälschungssicher signiertes PDF-Zertifikat.
* **Retten ohne Risiko.** Die Quelle wird nur gelesen; Vorschau vor dem Wiederherstellen; auch von
  BitLocker, LUKS, VeraCrypt, RAID, ZFS und defekten Platten.
* **Partitionen umbauen mit Netz.** Verschieben, verkleinern, vergrößern samt Dateisystem – mit Probelauf
  und Journal, das einen Stromausfall übersteht.
* **Überall einsetzbar.** Oberfläche im eigenen Fenster, Kommandozeile, bootfähiger Live-Stick und
  Fernbedienung per Handy.
* **Vertrauenswürdig.** Open Source (Apache-2.0), reproduzierbare Builds, signierte Veröffentlichungen,
  keine Telemetrie. Sicherheitslücken bitte vertraulich melden: [SECURITY.md](SECURITY.md).

```
fpt                     # interaktives Menü
fpt gui                 # grafische Oberfläche im eigenen Programmfenster
fpt help                # alle Befehle,  fpt <befehl> --help für Details
```

## Sofort starten

1. **Programm herunterladen:** [Windows](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) · [Mac](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip) ·
   [Linux](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) – eine einzige Datei, nichts installieren.
2. **Starten:**
   * **Windows:** Doppelklick. Windows zeigt „Unbekannter Herausgeber“, weil fpt noch keine bezahlte Signatur hat. Der
     Quellcode ist offen, und GitHub baut das Programm daraus. Lade fpt nur von dieser offiziellen Seite
     ([So prüfst du den Download](docs/ANLEITUNG.md#download-prüfen)). Meldet sich SmartScreen:
     *Weitere Informationen → Trotzdem ausführen*.
   * **Mac:** ZIP entpacken, „Festplatten-Toolkit.app“ öffnen (beim ersten Mal fragt macOS nach: [so geht’s](docs/ANLEITUNG.md#macos)).
   * **Linux:** `chmod +x fpt-linux-amd64 && ./fpt-linux-amd64 gui`
3. Administratorkennwort bestätigen – das Programmfenster öffnet sich. Neue Versionen holt fpt danach auf Knopfdruck selbst.

Lieber über die Paketverwaltung (`apt`, `dnf`, `winget`, `brew` …)? Siehe [Mit Paketverwaltung installieren](#mit-paketmanager-installieren-ab-290).
Wer das ganze Projekt geladen hat (*Code → Download ZIP*), startet `Starten-Windows.cmd`, `Starten-Mac.command` oder
`Starten-Linux.sh`: Das holt beim ersten Mal das passende Programm und prüft die Prüfsumme.

🚀 **Neu hier? → [Anleitung: installieren und benutzen](docs/ANLEITUNG.md)** (Schritt für Schritt, mit Bildern)

🧰 **Konkreter Auftrag? → [Praxis-Leitfaden](docs/PRAXIS.md)**: komplette Abläufe für Windows, Linux und macOS

📋 **Alle Funktionen auf einen Blick → [Funktionsreferenz](docs/FUNKTIONEN.md)**: jeder Menüpunkt (auch Live-Stick), jeder Assistent der Oberfläche, jeder Befehl

📖 Alle Einzelheiten: [Handbuch](docs/HANDBUCH.md) · Am echten Gerät prüfen: [Prüfliste](docs/PRUEFLISTE.md) · Änderungen: [CHANGELOG.md](CHANGELOG.md) · Was noch fehlt: [Vergleich mit Profi-Software](docs/VERGLEICH.md)

### Was möchtest du tun?

| Aufgabe | Oberfläche | Kommandozeile | Schritt für Schritt |
|---|---|---|---|
| Platte/SSD **sicher löschen** (Verkauf, Rückgabe, Entsorgung) | *Sicher löschen → Laufwerk sicher löschen* | `fpt wipe GERÄT` | [Praxis 8](docs/PRAXIS.md#8-auftrag-platte-verkaufen-zurückgeben-entsorgen) |
| **Infizierte Platte** reinigen, auch im Laptop ohne Ausbau | *Sicher löschen → Infizierte Platte sicher reinigen* | `fpt clean GERÄT` | [Praxis 5](docs/PRAXIS.md#5-auftrag-infizierte-platte-reinigen) |
| **Gelöschte Dateien** zurückholen | *Datenrettung → Gelöschte Dateien suchen* | `fpt undelete QUELLE --out ZIEL` | [Praxis 9](docs/PRAXIS.md#9-auftrag-daten-retten) |
| **Defekte Platte** retten | *Datenrettung → Defektes Laufwerk sichern* | `fpt rescue GERÄT abbild.img` | [Praxis 9](docs/PRAXIS.md#9-auftrag-daten-retten) |
| Rechner startet nicht / Platte im Laptop bearbeiten | — | **Live-Stick** `fpt usb live GERÄT` | [Praxis 3–4](docs/PRAXIS.md#3-live-stick-erstellen) |
| BitLocker, LUKS, **VeraCrypt** öffnen | *Verschlüsselung* | `fpt unlock` | [Praxis 10](docs/PRAXIS.md#10-veracrypt-in-der-praxis) |
| Stick, Laufwerk, Dateien **verschlüsseln** | *Verschlüsselung* | `fpt encrypt` | [Handbuch](docs/HANDBUCH.md#selbst-verschlüsseln-laufwerk-container-dateien-tresor) |
| Verdacht auf **BIOS-/Boot-Schädling**, Boot-Taste unbekannt | *Diagnose → Boot- & Firmware-Sicherheit* | `fpt bootsec`, `fpt bootsec --keys` | [Praxis 7](docs/PRAXIS.md#7-verdacht-auf-bios-uefi-schädling) |
| **C: zu klein**, Partition verschieben/vergrößern | *Partitionen → C: vergrößern* bzw. *Partitionen bearbeiten* | `fpt part umbau GERÄT NR:size=…` | [Funktionsreferenz](docs/FUNKTIONEN.md) |
| **Kennwort ändern**, Kopf sichern (LUKS, VeraCrypt) | *Verschlüsselung → Kennwort ändern* | `fpt password` | [Handbuch](docs/HANDBUCH.md#kennwort-ändern-und-kopf-sichern) |
| Laufwerk **regelmäßig sichern** (nur Änderungen, verschlüsselt, Zeitplan) | *Sichern → Jetzt sichern* bzw. *Sicherung planen* | `fpt backup run GERÄT ORDNER` | [Anleitung 6](docs/ANLEITUNG.md#laufwerk-regelmäßig-sichern) |
| Auf neue SSD umziehen | *Klonen & Images* | `fpt clone QUELLE ZIEL` | [Anleitung 6](docs/ANLEITUNG.md#auf-eine-neue-festplatte-oder-ssd-umziehen-klonen) |
| Windows-Installationsstick | *USB & Start → Windows-Installationsstick* | `fpt usb windows ISO GERÄT` | [Praxis 6](docs/PRAXIS.md#6-danach-betriebssystem-neu-installieren) |

![Die Oberfläche von fpt](docs/bilder/01-uebersicht.png)

Demo-Video und alle Bilder entstehen mit [`scripts/demo/`](scripts/demo/) – reproduzierbar aus dem Quellcode.

---

## Inhalt

0. [Was möchtest du tun?](#was-möchtest-du-tun)
1. [Download und Plattformen](#download-und-plattformen)
2. [Funktionsumfang](#funktionsumfang)
3. [Bedienung](#bedienung)
4. [Sicherheit](#sicherheit)
5. [Beispiele](#beispiele)
6. [Qualität und Tests](#qualität-und-tests)
7. [Grenzen](#grenzen)
8. [Bauen und Mitarbeit](#bauen-und-mitarbeit)

---

## Download und Plattformen

Alle Programme gibt es unter [**Releases**](https://github.com/FleXIT01/Festplatten/releases/latest) – auch für 32 Bit,
ARM und Windows 7/8, dazu die Live-ISO. Jede Version baut GitHub automatisch aus dem Quellcode. Zur Windows-Warnung siehe
[Code-Signatur und Datenschutz](#code-signatur-und-datenschutz).

### Starten – auf jedem System per Doppelklick

Ausführlich mit Bildern: **[Anleitung](docs/ANLEITUNG.md)**.

| System | Herunterladen | Starten |
|---|---|---|
| **Windows** | `fpt-gui-windows-amd64.exe` (ARM: `-arm64`, Windows 7/8: `-legacy-amd64`) | Doppelklick → Windows fragt nach Administratorrechten (UAC) → Programmfenster öffnet sich |
| **macOS** | `fpt-macos-app.zip` (Intel und Apple Silicon) | entpacken, „Festplatten-Toolkit.app“ in „Programme“ ziehen, Doppelklick → Kennwortabfrage → Programmfenster |
| **Linux** | `fpt-linux-amd64` (bzw. `-arm64`, …) | ausführbar machen und starten, z. B. Doppelklick im Dateimanager oder `./fpt-linux-amd64 gui` → Kennwortabfrage (polkit) → Programmfenster |

Dauerhaft einrichten (Startmenü, Desktop bzw. Anwendungsmenü, mit Symbol): in der Oberfläche unter
**Info → Einrichten** oder mit `fpt install-desktop` (Linux für alle Benutzer: `sudo fpt install-desktop --system`).
Danach startet fpt wie jedes andere Programm per Klick, ohne Terminal.

Gut zu wissen:

* **Aktualisieren:** ab 2.6.0 aktualisiert sich fpt selbst (*Info & Hilfe → Version & Aktualisierung →
  Jetzt aktualisieren* bzw. `fpt update --install`, mit Prüfsummen- und Signaturkontrolle). Von 2.5.x oder
  älter einmal von Hand herunterladen. Über einen Paketmanager installiert: dort aktualisieren (siehe unten).
* **Rechte:** Für den Zugriff auf Laufwerke fragt fpt beim Start selbst mit dem Dialog des Systems
  nach dem Administratorkennwort. Wird abgelehnt, läuft es eingeschränkt weiter (Images und Dateien
  gehen trotzdem). Im Terminal geht weiterhin `sudo fpt gui`.
* **Fenster:** fpt öffnet ein eigenes Programmfenster mit Edge, Chrome, Chromium oder Brave (unter
  Windows ist Edge immer vorhanden); fehlt ein solcher Browser, öffnet sich der Standardbrowser.
  Schließen des Fensters beendet fpt.
* **macOS, erster Start:** Die App ist nicht von Apple beglaubigt. macOS 15+: *Systemeinstellungen →
  Datenschutz & Sicherheit → „Dennoch öffnen“*; macOS 11–14: Rechtsklick auf die App → *Öffnen*.
  Details stehen in der beiliegenden `LIESMICH.txt`.
* **„Smart App Control hat eine App blockiert“ (Windows 11):** Diese strengere Prüfung lässt unbekannte Programme ohne
  Herausgeber-Zertifikat nicht zu und bietet kein „Trotzdem ausführen“. Was dann geht: [Anleitung](docs/ANLEITUNG.md#smart-app-control).
* **Linux, Doppelklick:** Manche Dateimanager (z. B. GNOME Dateien) starten Programmdateien nicht per
  Doppelklick – dann einmal im Terminal `./fpt-linux-amd64 install-desktop` ausführen; danach steht
  „Festplatten-Toolkit“ im Anwendungsmenü.

### Mit Paketmanager installieren (ab 2.9.0)

Wer fpt lieber über den gewohnten Paketmanager installiert, bekommt Aktualisierungen dann auch von dort.
fpt erkennt das und verweist bei `fpt update` auf den richtigen Befehl.

| System | Einmal einrichten und installieren | Aktualisieren |
|---|---|---|
| **Ubuntu, Debian, Mint** | `curl -fsSL https://flexit01.github.io/Festplatten/fpt.gpg \| sudo tee /usr/share/keyrings/fpt.gpg >/dev/null`<br>`echo "deb [signed-by=/usr/share/keyrings/fpt.gpg] https://flexit01.github.io/Festplatten/apt stable main" \| sudo tee /etc/apt/sources.list.d/fpt.list`<br>`sudo apt update && sudo apt install fpt` | `sudo apt update && sudo apt upgrade` |
| **Fedora, RHEL** | `sudo curl -fsSL -o /etc/yum.repos.d/fpt.repo https://flexit01.github.io/Festplatten/rpm/fpt.repo`<br>`sudo dnf install fpt` | `sudo dnf upgrade` |
| **openSUSE** | `sudo zypper addrepo https://flexit01.github.io/Festplatten/rpm/fpt.repo`<br>`sudo zypper install fpt` | `sudo zypper update` |
| **Arch, Manjaro** *(in Vorbereitung)* | `yay -S fpt-bin` (AUR) | `yay -Syu` |
| **Snap** *(in Vorbereitung)* | `sudo snap install fpt --classic` | automatisch |
| **macOS, Linux (Homebrew)** | `brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten`<br>`brew install fpt` | `brew upgrade fpt` |
| **Windows (winget)** *(ab Freigabe durch Microsoft)* | `winget install FleXIT01.Festplatten-Toolkit` | `winget upgrade FleXIT01.Festplatten-Toolkit` |
| **Windows (Scoop)** | `scoop bucket add festplatten https://github.com/FleXIT01/Festplatten`<br>`scoop install fpt` | `scoop update fpt` |
| **Windows (Chocolatey)** | `choco install festplatten-toolkit` | `choco upgrade festplatten-toolkit` |
| **Einzelne Pakete** | `.deb`, `.rpm`, `.pkg.tar.zst` (Arch) und `.apk` (Alpine) liegen bei jeder Veröffentlichung unter **Releases** | – |

Die Pakete enthalten Programm, man-Seite (`man fpt`), Tab-Vervollständigung für bash, zsh und fish sowie
den Eintrag im Anwendungsmenü. Ohne Paket richtet `fpt completion bash|zsh|fish|powershell` die
Vervollständigung ein (Anleitung mit `fpt completion --help`).

Paketquellen und Pakete sind signiert (apt/dnf mit eigenem GPG-Schlüssel). Chocolatey prüft jede neue
Version und ist deshalb manchmal ein paar Tage hinten. winget, AUR und Snap werden nach der ersten Freischaltung durch die jeweiligen Betreiber automatisch bei jeder Version
aktualisiert; bis dahin gelten die anderen Wege. **Flatpak gibt es bewusst nicht:** Flatpak-Programme
laufen abgeschottet und dürfen keine Laufwerke direkt öffnen – genau das muss fpt aber können.

⚠️ **Bei Chocolatey heißt das Paket `festplatten-toolkit`, nicht `fpt`:** `choco install fpt` installiert ein ganz anderes
Programm (Flexera Policy Tool).

### Alle Dateien

| Datei | System |
|---|---|
| `fpt-windows-amd64.exe` / `-arm64.exe` / `-386.exe` | Windows 10/11, Server 2016+ (Doppelklick öffnet die GUI) |
| `fpt-gui-windows-amd64.exe` / `-arm64.exe` / `-legacy-amd64.exe` | wie oben, reine Fensteranwendung ohne Konsolenfenster |
| `fpt-windows-legacy-amd64.exe` / `-legacy-386.exe` | **Windows 7, 8, 8.1, Server 2008 R2/2012** (gebaut mit Go 1.20) |
| `fpt-linux-amd64` / `-arm64` / `-386` / `-armv7` | Linux ab Kernel 3.2 (PC, Server, Raspberry Pi) |
| `fpt-linux-legacy-amd64` / `-legacy-386` | sehr alte Linux-Systeme ab Kernel 2.6.32 (z. B. CentOS 6) |
| `fpt-macos-app.zip` | **macOS-Programm „Festplatten-Toolkit.app“** (Intel + Apple Silicon, Doppelklick startet die GUI) |
| `fpt-macos-universal` / `fpt-macos-arm64` / `fpt-macos-amd64` | macOS 11+ für das Terminal (Universal / Apple Silicon / Intel) |
| `fpt-macos-legacy-amd64` | macOS 10.13 – 10.15 |
| `fpt-live.iso` | **bootfähiges Rettungssystem** (CD/DVD/USB, BIOS + UEFI + Secure Boot) |
| `fpt-live-arm64.iso` | ab 2.18.0: dasselbe für **ARM-PCs mit UEFI** und **Raspberry Pi 3, 4, 5 und Zero 2** |
| `fpt-fernbedienung.apk` | **Android-App „fpt Fernbedienung“**: QR-Code scannen, Oberfläche ohne Zertifikatswarnung bedienen, aktualisiert sich mit einem Tipp (iPhone: Web-App über „Zum Home-Bildschirm“) |
| `boot-assets/` | Bootbausteine für Multiboot- und Windows-Sticks (liegen auch im Live-ISO unter `/fpt-assets`; fehlen sie, lädt fpt sie automatisch) |

Laufwerkszugriff braucht **Administrator-** (Windows: „Als Administrator ausführen“) bzw.
**Root-Rechte** (`sudo`). Dateien und Images lassen sich ohne besondere Rechte bearbeiten.

Warum Go? Statische Programme ohne Laufzeitumgebung, Kreuzkompilierung für alle Systeme von einem
Rechner, direkte Systemaufrufe ohne C-Compiler, Speichersicherheit, AES-Hardwarebeschleunigung – und
der Code bleibt Go‑1.20‑kompatibel, damit auch Windows 7 und alte Linux-Systeme versorgt werden.
Es wird ausschließlich die Go-Standardbibliothek verwendet.

---

## Funktionsumfang

### Sicher löschen

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| Überschreiben nach **25 Standards** (DoD 5220.22‑M, NIST 800‑88 Clear, BSI VSITR, BSI-Grundschutz, Gutmann, Schneier, HMG IS5, RCMP TSSIT, CSEC ITSG‑06, AFSSI‑5020, AR 380‑19, NAVSO, NATO, GOST, Pfitzner, ISM, NZSIT …) | `fpt wipe` | **auch Zufallsdurchgänge zu 100 % verifizierbar** (positionsadressierbarer AES‑CTR‑Strom); Verifikation letzter/alle Durchgänge/Stichprobe |
| Mehrere Laufwerke gleichzeitig | `fpt wipe A B C --parallel` | Sammel-Fortschrittsanzeige |
| **Server mit Hardware-RAID** (PERC/MegaRAID, Smart Array, Adaptec …) | `fpt info`, `fpt wipe` | erkennt logische RAID-Laufwerke, löscht das Volume geprüft und sagt ehrlich, was fehlt; nennt den Befehl für den JBOD/HBA-Modus |
| Fortsetzen nach Abbruch/Stromausfall | automatisch | Statusdatei; Verifikation bleibt gültig |
| HPA/DCO (versteckte Bereiche) | `fpt hpa`, `fpt wipe --remove-hpa` | eigene ATA-Befehle |
| **Hardware-Löschung** (NIST 800‑88 Purge) | `fpt sanitize` | ATA Security Erase, ATA/NVMe/SCSI Sanitize (Crypto/Block/Overwrite), NVMe Format, TRIM; Frozen-Aufhebung |
| **Selbstverschlüsselnde Laufwerke** | `fpt opal` | TCG Opal/Opalite/Pyrite/Ruby/Enterprise: Status, **Entsperren/Sperren mit Kennwort** (sedutil-kompatibel oder Klartext, Sperrbereiche, Shadow-MBR), **PSID-Werksreset** |
| **Löschen je Laufwerksart** | `fpt wipe GERÄT` | HDD überschreiben, SSD/NVMe per **Firmware-Löschung mit Markerkontrolle**, Stick/Karte einmal + TRIM; ehrliches Zertifikat (NIST Clear/Purge) |
| **Krypto-Löschung** | `fpt crypto-erase GERÄT#N` | LUKS, BitLocker und VeraCrypt (`--veracrypt`, Systemverschlüsselung mit `--veracrypt --system`) in Sekunden – Schlüsselbereiche vernichten |
| **Infizierte Platte reinigen** | `fpt clean GERÄT [--fs fat32\|ntfs\|exfat\|ext4] [--proof]` | nichts wird eingehängt oder ausgeführt; ganzes Laufwerk samt Bootsektoren, EFI-Partition und HPA überschreiben, Gegenprobe, dann frische Partition + Dateisystem; Zertifikat. Im Laptop ohne Ausbau über den Live-Stick (Menü 22) |
| **Löschzertifikate** | automatisch | JSON + **PDF** + HTML + TXT, **Ed25519-signiert**, prüfbar mit `fpt cert verify` oder in der Oberfläche; statistische Konfidenz, SMART vorher/nachher, **Prüfkette** über alle Läufe (`fpt cert chain`), auf USB-Stick sichern (`fpt cert save`) |
| **Berichte und Arbeitsnachweise** | `report` | nach jedem Auftrag ein Bericht ohne persönliche Daten, sofort oder später auf GitHub meldbar; dazu ein signierter Arbeitsnachweis als PDF, auch wenn nichts gelöscht wurde |
| Dateien/Ordner, freier Speicher, Schnell-Löschen | `fpt shred`, `fpt wipe-free`, `fpt wipe --quick` | inkl. Namen und Cluster-Slack |
| **Flottenlöschung** | `fpt fleet server --iso fpt-live.iso`, `fpt wipe … --report fpts://…` | Zentrale sammelt und prüft Zertifikate (Übersicht, CSV), Rechner starten per Netzwerk und löschen automatisch |
| **Löschstation** | `fpt station --confirm-station` | neu angeschlossene Laufwerke automatisch und parallel löschen, mit Zertifikat und Etikett (QR-Code) |
| Physische Vernichtung dokumentieren | `fpt destroy [GERÄT] --method shred --din H-5 …` | signiertes Zertifikat nach DIN 66399, mit Fotos, Zeugen und Verknüpfung zum Löschzertifikat |

### Sichern & Wiederherstellen

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| **Laufwerk sichern** | `fpt backup run QUELLE ORDNER` | jeder Stand vollständig, gespeichert werden nur neue Blöcke (Deduplizierung, Kompression, nur belegte Bereiche); unter Windows im laufenden Betrieb über eine Schattenkopie; abbruchsicher |
| **Verschlüsselt** | `--encrypt` beim ersten Lauf | AES-256-GCM, Schlüssel aus dem Kennwort per Argon2id; auch Dateinamen und Blocknamen geschützt |
| **Zeitplan** | `fpt backup schedule add NAME QUELLE ORDNER --every täglich` | als Systemdienst (Aufgabenplanung, systemd/cron, launchd), Aufbewahrungsregel (täglich/wöchentlich/monatlich/jährlich), Ergebnis per E-Mail |
| **Zurückholen** | `fpt backup files`, `fpt backup restore`, `fpt backup export` | einzelne Dateien (auch Gelöschtes), ganzes Laufwerk (auch auf ein etwas kleineres Ziel), Stand als VHDX/IMG/E01; jeder Stand als Quelle `sicherung:ORDNER@STAND` |
| **Prüfen & aufräumen** | `fpt backup check --full`, `fpt backup prune --keep-…` | jeder Block gegen seine Prüfsumme; alte Stände entfernen, Platz freigeben |

### Datenrettung

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| Image von sterbenden Laufwerken | `fpt rescue` | 5 Phasen, **ddrescue-kompatible Mapdatei**, fortsetzbar; **Direktmodus** (`--direct`): ATA/NVMe/SCSI-Lesebefehle mit eigenen kurzen Timeouts und Geräte-Reset |
| **Gelöschte Dateien mit Namen** | `fpt undelete` | **NTFS, FAT12/16/32, exFAT, ext2/3/4** (auch über das Journal), **XFS, btrfs, ZFS, F2FS, HFS+, APFS** – aus **CDs/ISO-Abbildern** (ISO9660) und **SquashFS** alle Dateien – bei btrfs, ZFS und APFS auch **frühere Dateiversionen** (Copy-on-Write, ZFS: Snapshots und ältere Transaktionen, per Prüfsumme bestätigt); Bewertung der Wiederherstellungschance |
| Komprimierte Dateien | automatisch | APFS (zlib, LZVN, LZFSE), btrfs (zlib, LZO, **zstd**), ZFS (lz4, lzjb, gzip, zle, zstd) – alle Decoder selbst implementiert |
| File Carving | `fpt carve` | über 70 Dateitypen (Fotos, **Kamera-RAW aller großen Hersteller** mit richtiger Endung, Video auch von Camcordern und DVD, Audio, DjVu, DICOM, Office alt und neu, Visio, MSI, PDF, Archive, SQLite, Outlook-PST, EXE, Schriften …) mit **exakten Dateilängen**, ca. 1 s pro GiB; `--unaligned` auch für Dateien mitten im Sektor; **fortsetzbar** nach Abbruch (`--resume`) |
| Datei-Slack | `fpt slack` | Reste überschriebener Dateien hinter dem Ende vorhandener Dateien (NTFS, FAT, exFAT, ext): Text auch UTF-16, Dateianfänge als Bruchstücke |
| Datenkarte | `fpt datamap` | was wo liegt – Text, Fotos/Videos, Verschlüsseltes, Leeres, Lesefehler – ohne Dateisystem, per Entropie und χ²-Test; HTML-Karte, `--quick`: 1 TB in rund 10 s |
| **Vorschaubilder** | `fpt thumbs` | Windows (thumbcache Vista bis 11) und Linux (GNOME/KDE/XFCE, **mit Name des Originals**), auch aus **gelöschten Resten** auf dem ganzen Laufwerk – zeigt Fotos, deren Original längst überschrieben ist |
| Verlorene Partitionen | `fpt part scan [--deep] [--write gpt\|mbr]` | auch über Sicherungs-Bootsektoren/-Superblöcke |
| Reparatur | `fpt part fix`, `fpt part bootfix` | GPT aus Sicherung, NTFS/FAT32/exFAT-Bootsektoren |
| **Entschlüsselung** | `fpt unlock`, Quelle `crypt:GERÄT#PART` | **BitLocker** Vista–Windows 11 (Kennwort, Wiederherstellungsschlüssel, .BEK), **LUKS1/2** (PBKDF2, Argon2), **VeraCrypt/TrueCrypt** (AES-256-XTS, SHA-512/SHA-256, PIM, verstecktes Volume, Sicherungskopf; **Systemverschlüsselung** des Windows-Bootlaufwerks (Kopf in Sektor 62)), **APFS FileVault** (Kennwort oder Wiederherstellungsschlüssel, auch aus CoreStorage konvertiert); Dateien ansehen, herauskopieren oder im Dateimanager öffnen |
| **Verschlüsseln** | `fpt encrypt` | Laufwerk, Stick, Partition oder Containerdatei mit **VeraCrypt** (alle Systeme), **LUKS2** (Linux), **BitLocker** (auf jedem System) oder **APFS** (Mac); **die Dateien bleiben auf Wunsch erhalten** (`--keep`: FAT32, exFAT, unter Linux auch NTFS und ext4; nach Stromausfall fortsetzbar), Verfahren wählbar (AES, Serpent, Twofish, Camellia, Kaskaden), sofort formatiert; Dateien und Ordner als **AES-256-ZIP** |
| **RAID-Rekonstruktion** | `fpt raid detect`, Quelle `raid:…` | RAID 0/1/4/5/6/10/JBOD, md-Metadaten (mdadm, Synology, QNAP), **fehlende Platten**, **Parametersuche ohne Metadaten** |
| **Windows-Schattenkopien** | `fpt vss list`, Quelle `vss:QUELLE#N` | frühere Dateistände („Vorherige Versionen“), z. B. nach Erpressungssoftware |
| **LVM2** (Synology SHR, QNAP) | `fpt lvm show`, Quelle `lvm:PV1+PV2#VOLUME` | lineare, gestreifte und gespiegelte Volumes über mehrere PVs, auch auf RAID; gegen echtes lvm2 geprüft |
| **Netzwerk-Rettung** | `fpt serve`, Quelle `fpt://…` | Laufwerke TLS-verschlüsselt mit Zertifikats-Pinning und Zugangsschlüssel nur lesend freigeben |
| Hex-Editor | `fpt hex` | Vorher/Nachher-Anzeige, Bestätigung beim Schreiben |

**Virtuelle und forensische Datenträger** werden überall automatisch erkannt: VHD, VHDX, VMDK,
QCOW2, VDI, EnCase **E01** und **Ex01** (EWF2, jeweils auch mehrteilig) und **Apple-DMG** (roh, zlib, bzip2, ADC,
LZFSE, xz/LZMA, auch mehrteilig `.dmgpart`).
**btrfs über mehrere Laufwerke** (RAID0/1/10/5/6 innerhalb von btrfs) wird automatisch zusammengesetzt –
auch mit fehlenden Platten (RAID1/5: eine, RAID6: zwei – über P/Q-Parität); Mitglieder als Images mit `--member`.
**ZFS** (TrueNAS, Proxmox, FreeBSD): Einzelplatte, Spiegel, Stripe und **RAID-Z1/2/3** (auch mit fehlenden
Platten) ohne ZFS-Treiber, alle Datasets und
zvols, Snapshots und gelöschte Dateien aus älteren Transaktionsständen – jeder Block per Prüfsumme bestätigt.
Quellen lassen sich verschachteln, z. B.
`fpt undelete "crypt:raid:5,64K,ls:a.vhdx,b.vhdx,missing#2"` – BitLocker-Partition auf einem
degradierten RAID 5 aus VHDX-Dateien.

### Klonen, Partitionieren, Diagnose

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| 1:1-Klon | `fpt clone` | SHA‑256-Verifikation, Lesefehler überspringen |
| Images | `fpt image create/restore/verify` | **parallele gzip-Kompression**, **verschlüsselt (LUKS2, AES-256)**, Export als **VHD**, Konvertierung aus allen Containerformaten |
| Schreibschutz | `fpt writeblock GERÄT`, `--write-block` | Laufwerk im Betriebssystem auf „nur lesen“ (Linux, Windows); beim Aufheben signiertes Protokoll „Laufwerk unverändert“ |
| Forensische Sicherung | `fpt image create QUELLE beweis.E01 --case …` | **E01 (EnCase)** mit Fallangaben, MD5/SHA-1, Segmenten und vermerkten Lesefehlern; gegen libewf geprüft |
| Zeitachse | `fpt undelete QUELLE --all --timeline zeitachse.csv [--bodyfile body.txt]` | alle Zeitstempel (MACB) auch gelöschter Dateien; Bodyfile für mactime/Autopsy/Plaso |
| Fallakte | `fpt fall neu/beweis/uebergabe/pruefen/bericht/abschliessen`, `fpt --fall ORDNER …` | **Chain of Custody**: Protokoll als Hash-Kette, alle Befehle und Hashwerte automatisch vermerkt, signierter Abschluss, druckbarer Bericht |
| Hardware-Prüfung | `fpt hwtest GERÄT [--destructive]` | testet alle Laufwerksfunktionen mit Gegenprobe; Bericht per Klick einreichen ([Liste](docs/HARDWARE.md)) |
| Partitionieren | `fpt part …` | MBR/GPT selbst geschrieben, eigener FAT32-Formatierer, Sicherung/Wiederherstellung der Tabelle |
| **Partitionen umbauen** | `fpt part umbau GERÄT 3:size=200G 4:start=-200G,size=max`, `part ausdehnen` (C: vergrößern), `part platz` (Platz schaffen), `clone --extend` | verschieben, verkleinern, vergrößern samt Dateisystem (NTFS, ext2/3/4, btrfs, XFS nur größer, Swap); Prüfung vorab, Probelauf auf device-mapper-Snapshot, Journal gegen Stromausfall mit Fortsetzen; grafischer Editor in der Oberfläche |
| SMART | `fpt smart` | ATA und NVMe, Bewertung GUT/VORSICHT/SCHLECHT, Selbsttests; **Datenbank je Laufwerksmodell** (richtige Einheiten, bekannte Firmware-Fehler), NVMe-Fehlerprotokoll; auch **NVMe-SSDs in USB-Gehäusen** (JMicron, ASMedia, Realtek) |
| Oberflächentest | `fpt surface` | Latenz-Histogramm, Geschwindigkeitskurve, refresh/remap/write, Direktmodus |
| **Laufwerks-Check** | `fpt check` | Gesundheit, Lesestichprobe und Tempo in rund einer Minute, dann ein Urteil: in Ordnung, bald sichern oder tauschen; meldet den Verdacht auf gefälschte Kapazität; liest nur |
| Selbsttest mit Ergebnis | `fpt smart --test short --wait` | zeigt den Fortschritt, am Ende „bestanden“ oder „nicht bestanden“ |
| Benchmark | `fpt bench` | sequentiell, 4K zufällig, IOPS, Zugriffszeit; sagt dazu, ob das Tempo normal ist (und, wenn feststellbar, ob der Anschluss bremst) |
| Fälschungstest USB/SD | `fpt fakecheck` | Rohprobe in Sekunden oder voller Test; bei einem Fund ein PDF-Bericht für den Händler |
| **Boot- & Firmware-Sicherheit** | `fpt bootsec [GERÄT] [--keys]` | Secure Boot, Boot-Modus, BIOS-Version; EFI-Partition auf unbekannte Bootloader prüfen; Boot-Tasten je Hersteller |

### Wenn der Rechner nicht mehr startet

Vom fpt-Live-Stick aus untersucht `fpt sysrepair` ein installiertes Linux (Debian, Ubuntu,
Fedora, openSUSE, Arch, Alpine, Void und Verwandte, auf ARM Raspberry Pi OS und Ubuntu) und repariert es; bei Windows erneuert es
Startdateien und Startmenü. Zerstörte Windows-Systemdateien ersetzt der Reparatur-Stick aus deiner eigenen Windows-ISO
(`fpt usb windows ISO GERÄT --repair`). Zuerst wird nur gelesen, repariert erst nach einem Ja,
und die letzte Reparatur lässt sich zurücknehmen (nicht, was der Reparatur-Stick in Windows ändert). Grenzen:
Überschriebene eigene Dateien kommen nicht zurück, kein macOS, nach einem Virus ist das System nicht sauber, Systeme mit
schreibgeschütztem Kern bleiben unverändert. ARM, Alpine, Void und der
Windows-Reparatur-Stick kommen mit 2.18.0. Erprobt ist die Reparatur bisher nur in virtuellen Rechnern; ob ein zerstörtes Windows
nach der Reparatur wieder startet, ist noch nicht gezeigt.
[Schritt für Schritt](docs/ANLEITUNG.md#mein-rechner-startet-nicht-mehr)

### USB-Sticks, Live-System, Hersteller

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| **fpt-Live-Stick erstellen** | `fpt usb live GERÄT` | für Intel/AMD oder mit `--arch arm64` für ARM-PCs und Raspberry Pi; eigener Assistent in der Oberfläche („USB & Start → fpt-Live-Stick erstellen“): fragt „Für welchen Rechner?“, nimmt für Intel/AMD eine vorhandene `fpt-live.iso`, sonst lädt er die passende Datei (Prüfsumme wird geprüft); nur noch Stick wählen |
| **fpt-Live-Stick aktualisieren** | `fpt usb update [GERÄT]` | bringt einen vorhandenen fpt-Live-Stick auf die neueste Version, ohne ihn neu zu erstellen: erkennt Stick und Version, lädt die neueste `fpt-live.iso` (Prüfsumme wird geprüft), schreibt nur die Änderungen und prüft alles nach; geht auch im Live-System für den eigenen Startstick (neue Version ab dem nächsten Start) |
| **Linux-Stick** (PC + ARM) | `fpt usb linux NAME GERÄT` | Ubuntu, Kubuntu, Xubuntu, Mint, Debian, Fedora, openSUSE, Arch, Alpine, Kali für PCs; Raspberry Pi OS, Ubuntu für Pi, Fedora/Debian/openSUSE/Alpine/Kali für ARM – **aktuelle Version** von der offiziellen Seite, **SHA-256 geprüft**, Fortsetzen nach Abbruch, `.img.xz/.zst/.gz` beim Schreiben entpackt, alte GPT-Reste am Stick-Ende entfernt, vollständig verifiziert; auf Wunsch mit **Datenspeicher** (Ubuntu, Mint, Debian Live, Kali Live: `--persistence`) oder fertig eingerichtetem **Raspberry Pi** (Benutzer, WLAN, SSH) |
| Stick zurücksetzen | `fpt usb reset GERÄT` | nach Linux-/Installationssticks wieder ein normaler FAT32-Datenstick über die ganze Größe; wahlweise exFAT oder ext4 (`--fs`) |
| ISO/IMG auf Stick | `fpt usb write` | verifiziert; erkennt Windows-ISOs automatisch; auch `.img.xz`, `.zst`, `.bz2` |
| **Windows-Installationsstick** | `fpt usb windows ISO GERÄT` | eigener **UDF-Leser**; FAT32 → UEFI mit Secure Boot, BIOS über GRUB; `install.wim` > 4 GiB wird **verlustfrei in .swm-Teile geteilt**; **Voreinstellungen wie bei Rufus**: ohne TPM-Prüfung, lokales Konto, ohne Datenschutzfragen, Region |
| macOS-Installationsstick | `fpt usb macos GERÄT` | nur auf einem Mac, mit dem Programm von Apple |
| **Multiboot-Stick** (Ventoy-Ersatz) | `fpt usb multiboot GERÄT` | **mehrere Betriebssysteme auf einem Stick**: aus der Liste wählen (`--system ubuntu,debian`), eigene ISOs und ein Windows dazu (`--iso`), Auswahl beim Start; weitere ISOs in den Ordner `iso` kopieren; BIOS, UEFI, **Secure Boot** (nur Systeme mit passend signiertem Kernel) |
| Werkzeugstick | `fpt usb kit` | fpt für alle Systeme auf einem Stick |
| **Live-System** | `fpt-live.iso` | startet direkt ins fpt-Menü, keine Laufwerke werden eingehängt; SATA/NVMe/USB/RAID-Controller/Netzwerk-Treiber; **deutsche Tastatur** (umschaltbar); **per Handy fernbedienbar** (QR-Code, `fpt gui --remote`); sichert Zertifikate, Nachweise und Berichte von selbst auf den Stick (Bereich `FPT-DATEN`) |
| Hersteller & Firmware | `fpt vendor`, `fpt firmware` | Samsung, WD/SanDisk, Crucial, Kingston, Seagate, Kioxia, Intel/Solidigm, SK hynix …; NVMe/ATA-Firmware-Update mit Hersteller-Image |

---

## Bedienung

* **Kommandozeile** mit deutschen Befehlen und Aliasen (`fpt loeschen`, `fpt retten`, `fpt entsperren` …),
  JSON-Ausgabe für Skripte (`--json`), `--yes` für unbeaufsichtigte Abläufe.
* **Interaktives Menü** (`fpt` ohne Parameter) mit allen Funktionen.
* **Grafische Oberfläche** (`fpt gui`; per Doppelklick: Windows `fpt-gui-*.exe`/`fpt.exe`, macOS
  „Festplatten-Toolkit.app“, Linux aus dem Dateimanager bzw. Anwendungsmenü nach `fpt install-desktop`):
  eigenes Programmfenster (Edge, Chrome, Chromium oder Brave im App-Modus, sonst Standardbrowser) –
  Fenster schließen beendet fpt. Übersicht aller Laufwerke mit Partitionsgrafik und Gesundheit,
  Laufwerksansicht mit SMART-Details, Assistenten für alle Aufgaben (mit Anzeige des entsprechenden
  Befehls), Dateiauswahl, mehrere Aufträge gleichzeitig mit Fortschritt, Restzeit und Benachrichtigung,
  Ergebnisliste gelöschter Dateien mit Suche und Auswahl, Zertifikatsübersicht mit **PDF-Download**,
  **Update-Prüfung und Selbst-Aktualisierung** (Info & Hilfe), Hell/Dunkel-Modus,
  **7 Sprachen** umschaltbar: Deutsch, Englisch, Französisch, Italienisch, Spanisch, Niederländisch, Polnisch
  (Auswahl links unten; die Sprache des Systems wird erkannt; Befehlsausgaben mit `--lang fr` bzw. `FPT_LANG=fr`).
  Zertifikate und Berichte erscheinen in der gewählten Sprache (die signierten Daten bleiben gleich).
  Die Übersetzungen außer Englisch sind noch nicht muttersprachlich gegengelesen – Korrekturen willkommen.
  Virtuelle Laufwerke (Loop/Snap, eingehängte Abbilder) sind standardmäßig ausgeblendet; echte Laufwerke stehen
  immer zuerst (zuschaltbar: Kästchen „Virtuelle Laufwerke“, `fpt list --all`, `fpt config set show-virtual ja`).
  Die GUI fordert Administratorrechte selbst an (Windows: UAC, macOS: Administratordialog, Linux: polkit). Sicherheit: nur lokal erreichbar,
  Zugangsschlüssel, Schutz vor DNS-Rebinding; Kennwörter werden nie in Befehlszeilen übergeben.
* Geheimnisse für Skripte: `FPT_KEY` (Kennwort/Wiederherstellungsschlüssel), `FPT_KEYFILE` (.BEK),
  `FPT_TOKEN` (Netzwerkfreigabe), `FPT_OPAL_PASSWORD`.

Gerätenamen: Linux `/dev/sdb`, `/dev/nvme0n1`; Windows `\\.\PhysicalDrive1` oder kurz `1`;
macOS `disk2`. Überall sind auch Image-Dateien und die Quellen `raid:`, `crypt:`, `fpt://` erlaubt.

## Sicherheit

* **Systemlaufwerke sind gesperrt**: laufendes System, Boot-/EFI-/Swap-Partitionen und das Medium,
  von dem fpt läuft, werden nicht beschrieben (nur mit `--force-system`, z. B. vom Live-Stick).
* Zerstörerische Aktionen verlangen das Eintippen eines Bestätigungsworts (`LÖSCHEN`, `JA`; in den anderen Sprachen z. B. `ERASE`, `EFFACER`).
* Eingehängte Dateisysteme werden vor dem Schreiben ausgehängt bzw. (Windows) gesperrt;
  unter Linux exklusives Öffnen – benutzte LVM/RAID/LUKS-Geräte werden nicht überschrieben.
* Rettungsfunktionen arbeiten **nur lesend** auf der Quelle.
* Strg+C bricht geordnet ab; Löschen und Rettung lassen sich fortsetzen.
* Bei unerwarteten Fehlern schreibt fpt einen Absturzbericht, statt Daten zu gefährden.
* Updates werden nur angenommen, wenn sie mit dem Schlüssel des Herausgebers signiert sind.
* Sicherheitslücke gefunden? Bitte vertraulich melden – wie, steht in [SECURITY.md](SECURITY.md).

## Beispiele

```bash
sudo fpt list --smart                                    # Laufwerke mit Gesundheitszustand
sudo fpt wipe /dev/sdb --method nist-clear --remove-hpa --operator "M. Muster" --asset INV-0815
sudo fpt sanitize /dev/nvme0n1 --method nvme-sanitize-crypto
fpt cert verify zertifikate/fpt-zertifikat-*.json        # Echtheit eines Zertifikats prüfen

sudo fpt rescue /dev/sdc /mnt/backup/defekt.img --direct # sterbende Platte sichern
fpt undelete /mnt/backup/defekt.img --filter "*.docx" --out ~/gerettet
fpt carve /mnt/backup/defekt.img ~/carving --types bilder,office
sudo fpt part scan /dev/sdc --write gpt                  # verlorene Partitionen zurückholen

sudo fpt unlock /dev/sdb --part 3                        # BitLocker/LUKS/VeraCrypt/FileVault prüfen
FPT_KEY=… fpt undelete "crypt:/dev/sdb#3" --all --out ~/daten
fpt raid detect nas1.img nas2.img missing nas4.img       # NAS-RAID ohne Metadaten
fpt undelete "raid:md:nas1.img,nas2.img,missing,nas4.img" --all --out ~/nas
fpt undelete MacBook.dmg --all --out ~/mac               # Apple-Abbild direkt

sudo fpt usb windows Win11_24H2_German_x64.iso /dev/sdd  # Windows-Installationsstick
sudo fpt usb multiboot /dev/sdd --iso fpt-live.iso       # Multiboot-Stick
sudo fpt opal /dev/nvme0n1 --unlock                       # selbstverschlüsselnde SSD entsperren
```

---

## Qualität und Tests

* **Echte Fremddaten:** `scripts/realdata.sh` prüft fpt gegen Images echter Datenträger von Digital Corpora
  und CIRCL samt Musterlösung – NTFS (auch komprimiert und stark fragmentiert), Kamera-FAT und HFS+ Datei für
  Datei bitgenau. **Chaos-Tests** beschädigen echte Images gezielt (abgeschnitten, Nullsektoren, Bitfehler),
  **Abbruch-Tests** schießen fpt beim Abbild, Klonen, Löschen, Retten, Sichern und Verschlüsseln an zufälligen
  Stellen ab; danach muss dasselbe herauskommen wie ohne Abbruch. **Messungen** gegen dd, ddrescue,
  shred und PhotoRec: [docs/BENCHMARKS.md](docs/BENCHMARKS.md).

* `go test ./...` – Unit- und Integrationstests mit simulierten Laufwerken (defekte Sektoren, „lügende“
  Firmware, gefälschte Sticks, Abbruch/Fortsetzen, Zertifikatsmanipulation, simuliertes Opal-Laufwerk).
  Vor jedem Hochladen läuft `scripts/check.sh` (Format, `go vet` für 9 Zielsysteme, alle Tests auch als
  32-Bit-Programm, Kreuzkompilieren, GUI-Test mit echtem Browser, **alle Assistenten in allen 7 Sprachen**
  samt echter Aufträge per Klick, ein Test meldet jeden fehlenden übersetzten Text). GitHub prüft dasselbe
  noch einmal bei jeder Änderung; jede Woche laufen der **Volltest** auf Windows und macOS und das **Fuzzing**.
* **Gegen Referenzwerkzeuge geprüft** (jeweils bitgenau): Containerformate gegen qemu-img (13 Varianten),
  ewfacquire und dmg2img; Dateisysteme gegen mkfs.vfat/ntfs/exfat/ext4/xfs/btrfs, debugfs, xorriso;
  GPT/MBR gegen sgdisk/fdisk; FAT32-Schreiber gegen fsck.vfat; LZFSE/LZVN gegen den Referenz-Encoder,
  zstd gegen zstd (alle Stufen), xz/LZMA gegen xz-utils, Apple-DMG gegen **hdiutil** (zlib, bzip2, LZFSE,
  LZMA, HFS+ und APFS, auch mehrteilig per `hdiutil segment`; Workflow „Volltest“, `scripts/dmgcheck.sh`),
  LZO gegen lzop; WIM-Teilung von **wimlib** verifiziert und bitgleich entpackt; UDF gegen genisoimage.
* Krypto gegen Normvektoren (RFC 7693, RFC 6070, RFC 3394, IEEE 1619, Argon2-Referenz) sowie
  Referenzimages für LUKS (inkl. cryptsetup), BitLocker (12 Varianten) und APFS/FileVault; die
  **VeraCrypt-Systemverschlüsselung** gegen die echten System-Abbilder der cryptsetup-Testsammlung
  (MBR- und EFI-Start, `scripts/vc-system-refcheck.sh`, in `scripts/check.sh --voll`).
* **Mit echtem Linux-Kernel präpariert**: btrfs-Image im fpt-Live-System eingehängt, komprimiert (LZO,
  zlib) beschrieben, Dateien gelöscht und überschrieben – Rettung bitgenau inkl. alter Version.
* **Hardwarepfade in QEMU** mit emulierter SATA- und NVMe-Hardware: SMART, HPA, Direktlesen,
  NVMe Format, Überschreiben mit Verifikation und Zertifikat.
* **Startwege in QEMU**: Live-ISO per BIOS, UEFI und **UEFI mit erzwungenem Secure Boot** (Microsoft-
  Schlüssel); Multiboot-Stick startet das Live-ISO aus dem `iso`-Ordner (BIOS, UEFI, Secure Boot);
  Windows-Stick startet per UEFI und erreicht im BIOS-Modus den Windows-Bootmanager-Aufruf;
  **Flottenlöschung per Netzwerkstart mit erzwungenem Secure Boot** (shim → GRUB → Kernel über fpt-TFTP,
  Router-DHCP + dnsmasq-Proxy-DHCP): Platte gelöscht, Zertifikat gemeldet.
* **Fuzzing** aller Parser (Dateisysteme, Partitionstabellen, Container, UDF, WIM, LZFSE/LZVN/LZO,
  zstd, xz, BitLocker-Metadaten, Carving, Mapdateien, SMART) ohne Abstürze – 50 Fuzz-Ziele, jederzeit
  wiederholbar über den Workflow **„Fuzzing“** (Actions → Fuzzing → Run workflow, Dauer wählbar).

## Echtheit prüfen (reproduzierbare Builds)

Jede Ausgabe enthält `BUILDINFO.txt` (Quellcode-Commit, Go-Version, Bauoptionen, SHA-256 jeder Datei);
`fpt version` zeigt den Commit, aus dem das Programm gebaut wurde. Damit lässt sich ohne Vertrauen in
GitHub oder den Herausgeber prüfen, dass ein Programm genau aus diesem Quellcode stammt:

```
git clone https://github.com/FleXIT01/Festplatten.git && cd Festplatten
go run ./scripts/reproduce PFAD/ZUM/DOWNLOAD     # Ordner mit den geladenen Dateien und BUILDINFO.txt
```

Das Werkzeug checkt den Commit in einem eigenen Ordner aus, baut jede Datei mit derselben (offiziellen)
Go-Version neu – Go lädt sie bei Bedarf selbst – und vergleicht die Prüfsummen bitgenau. Hinweis:
Von Linux-Distributionen veränderte Go-Pakete erzeugen abweichende Dateien; die offizielle Go-Version
verwenden (Standard über `GOTOOLCHAIN`).

## Grenzen

Ehrlich aufgeführt, was nicht geht oder nicht an echter Hardware geprüft werden konnte:

* ATA Security Erase, ATA-/SCSI-Sanitize, DCO, TCG-Opal-Befehle und Firmware-Updates folgen der
  Spezifikation, konnten aber **nicht an echter Hardware** geprüft werden (QEMU emuliert sie nicht;
  Opal ist gegen ein simuliertes Laufwerk getestet). SMART, HPA, NVMe-Format und Direktlesen sind
  in der VM verifiziert. Alle Löschverfahren sind zusätzlich gegen ein simuliertes ATA-/NVMe-Laufwerk
  getestet – inklusive einer Firmware, die Erfolg meldet ohne zu löschen (wird erkannt).
  **Mithelfen:** `sudo fpt hwtest GERÄT [--destructive]` prüft ein echtes Laufwerk; danach reicht ein Klick
  auf *Auf GitHub einreichen* (fertig ausgefüllt, nur absenden). Alle Berichte: [Geprüfte Hardware](docs/HARDWARE.md).
* macOS sperrt direkte Laufwerksbefehle für normale Programme – dafür das Live-System nutzen.
* APFS: Hardware-Verschlüsselung (T2/Apple Silicon) lässt sich nur auf dem Gerät selbst entsperren.
* Ex01 (EWF2) ist nach Formatbeschreibung bzw. libewf-Quelltext umgesetzt und mit spezifikationsgetreu erzeugten
  Testdateien geprüft, aber nicht mit Originaldateien aus EnCase. Verschlüsselte Ex01 (EnCase-Verschlüsselung) werden
  nicht gelesen.
* Windows-Stick: Solid-komprimierte `install.esd` > 4 GiB lassen sich nicht ohne Neukomprimierung
  teilen (kommt bei offiziellen ISOs nicht vor). Der BIOS-Start nutzt GRUB `ntldr`; UEFI ist der
  empfohlene Weg.
* Unter Secure Boot starten vom Multiboot-Stick nur ISOs mit signiertem Kernel (wie bei Ventoy ohne
  eigene Schlüssel).
* **ZFS** wird gelesen (Einzelplatte, Spiegel, Stripe, RAID-Z1/2/3), **dRAID, RAID-Z-Erweiterung und
  verschlüsselte Datasets aber nicht** – fpt meldet das ausdrücklich.
* **Partitionen umbauen** (verschieben, verkleinern, vergrößern): FAT16/FAT32/exFAT und Verschieben überall;
  NTFS unter Linux, im Live-System und unter Windows; HFS+/APFS nur unter macOS; ext4, XFS (nur vergrößern),
  btrfs und Swap unter Linux bzw. im Live-System. Den Probelauf gibt es nur unter Linux. Verschlüsselte
  Partitionen und FAT12 werden nur verschoben; ReFS, dynamische Datenträger und Storage Spaces gehen nicht.
* **WLAN** im Live-System: verbinden über Menü 25 (WPA2/WPA3, gängige Intel-, Realtek-, MediaTek-, Atheros- und
  Broadcom-Karten). Ob eine bestimmte Karte geht, hängt von Treiber und Firmware ab und ließ sich nur in der VM
  prüfen – LAN/Ethernet ist der sichere Weg.
* Das Live-System enthält einen Ubuntu-Kernel, GRUB, shim und BusyBox (GPL/BSD); Quellen sind über die
  jeweiligen Projekte bzw. Ubuntu erhältlich, Hinweise liegen in `boot-assets/*-LIZENZ.txt`.

---

## Bauen und Mitarbeit

Fehler melden, Hardware-Berichte einreichen, übersetzen, Code beitragen: **[CONTRIBUTING.md](CONTRIBUTING.md)**.

```bash
scripts/check.sh                  # alle Prüfungen lokal (wie früher die CI) – vor jedem Push
scripts/check.sh --voll           # zusätzlich Fuzzing (64 und 32 Bit) und Live-ISO
go test ./...                     # nur Tests
./scripts/build.sh                # alle Programme nach dist/ (Legacy-Builds, wenn GO120 gesetzt ist)
scripts/programm.sh               # nur Windows, Linux und Mac-App nach Programm/ (bleibt lokal)
go run ./scripts/reproduce dist   # bitgleich nachbaubar?
sudo ./scripts/build-live.sh      # Live-ISO + Bootbausteine (Debian/Ubuntu, siehe Kopf des Skripts)
```

Releases: Ein Tag `vX.Y.Z` startet `.github/workflows/release.yml` – alle Programme, Live-ISO und
Prüfsummen landen automatisch in einem GitHub-Release.

**GitHub Actions:** „Test und Build“ läuft bei jeder Änderung und jedem Pull Request, „Volltest Windows und
macOS“ und „Fuzzing“ jede Woche. Ein Tag `vX.Y.Z` startet „Release“. Fertige Programme liegen
seit 2.11.0 nur noch bei den Releases, nicht mehr im Repository.
Der ganze Ablauf einer neuen Version: [Praxis-Leitfaden, Abschnitt 13](docs/PRAXIS.md#13-für-betreuer-neue-version-herausbringen).

Optionale Referenztests mit externen Daten: `FPT_APFS_DATA`, `FPT_FVE_DATA` (Testdaten des
dissect-Projekts, nicht im Repository). Tests mit Werkzeugen wie qemu-img, wimlib-imagex,
mkfs.btrfs, lzfse, lzop, genisoimage laufen automatisch, wenn diese installiert sind.

```
cmd/fpt/            Programmeinstieg
internal/app/       Kommandozeile, Menü, grafische Oberfläche (internal/app/web: HTML/CSS/JS, eingebettet)
internal/disk/      Rohzugriff & Laufwerkserkennung (Linux/Windows/macOS), Quellen-Schemata
internal/ata/       ATA-, NVMe-, SCSI-Befehle, Direktlesen, TCG Opal
internal/wipe/      Löschverfahren, Engine, Verifikation
internal/sanitize/  Hardware-Löschung, HPA/DCO
internal/cert/      signierte Zertifikate
internal/rescue/    Rettungs-Imaging mit Mapdatei
internal/imaging/   Klonen, Images
internal/carve/     File Carving
internal/datamap/   Datenkarte (Entropie, χ²)
internal/fsx/       Dateisysteme: NTFS, FAT, exFAT, ext, XFS, btrfs, ZFS, F2FS, HFS+, APFS; FAT32-Formatierer/-Schreiber
internal/part/      MBR/GPT, Suche, Reparatur
internal/vdisk/     VHD, VHDX, VMDK, QCOW2, VDI, E01, DMG
internal/raid/      RAID-Rekonstruktion und -Erkennung
internal/crypt/     Kryptografie (XTS, CBC/ESSIV, CCM, PBKDF2, Argon2, BLAKE2b)
internal/fde/       BitLocker, LUKS, VeraCrypt
internal/lzfse/     LZFSE-/LZVN-Decoder
internal/zstd/      zstd-Decoder (RFC 8878)
internal/xz/        xz-/LZMA2-/LZMA-Decoder
internal/udf/       UDF-Leser (Windows-ISOs)
internal/wim/       WIM-Teilung (.swm)
internal/netdisk/   Netzwerkfreigabe
internal/smart/     SMART-Auswertung
internal/diag/      Oberflächentest, Benchmark, Fälschungstest
internal/usb/       ISO-Schreiber, Windows-, Multiboot- und Werkzeugsticks
internal/vendor/    Hersteller, Firmware
scripts/            Build- und Live-ISO-Skripte
docs/               Anleitung, Praxis-Leitfaden, Funktionsreferenz (erzeugt), Handbuch, Vergleich · Guide (englisch)
```

---

## Code-Signatur und Datenschutz

Die Windows-Programme sind derzeit **nicht** mit einem Herausgeber-Zertifikat signiert. Windows SmartScreen
kann deshalb „Unbekannter Herausgeber“ melden (*Weitere Informationen → Trotzdem ausführen*), und **Smart App Control**
(Windows 11) kann fpt ganz blockieren, siehe [Anleitung](docs/ANLEITUNG.md#smart-app-control). Ob ein Download
echt ist, zeigen die Prüfsummen jeder Veröffentlichung ([So prüfst du den Download](docs/ANLEITUNG.md#download-prüfen));
die Liste ist mit Ed25519 signiert, siehe [SECURITY.md](SECURITY.md).

**Datenschutz:** fpt überträgt keine Daten an andere Rechner im Netz, außer der Benutzer verlangt es
ausdrücklich – z. B. „Nach Aktualisierung suchen“, Download eines Live-Systems oder einer Linux-ISO,
„Bericht einreichen“ beim Hardware-Test, „Auf GitHub melden“ nach einem Auftrag (den Text siehst du vorher) oder die Übertragung an eine selbst
eingerichtete fpt-Zentrale. Es gibt keine Telemetrie.

## Lizenz

Copyright 2026 FleXIT01 und Mitwirkende. Lizenziert unter der **Apache License 2.0** – siehe
[LICENSE](LICENSE) und [NOTICE](NOTICE). Nutzung, Weitergabe und Änderung (auch kommerziell) sind
erlaubt, solange Lizenz- und Copyright-Hinweise erhalten bleiben. Das Live-System enthält zusätzlich
Fremdprogramme (u. a. Linux, BusyBox, GRUB) unter eigenen Lizenzen; Liste und Lizenztexte stehen im
ISO unter `/LIZENZEN`.
