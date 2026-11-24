# Festplatten-Toolkit (`fpt`)

Ein **eigenständiges, neues Werkzeug** zum sicheren Löschen, Retten, Klonen, Partitionieren und
Diagnostizieren von Festplatten, SSDs, NVMe-Laufwerken, USB-Sticks und SD-Karten – als **eine
einzige Programmdatei** für Windows, Linux und macOS, ohne Installation und ohne Abhängigkeiten.

Alle Kernfunktionen sind **selbst implementiert** (keine Hüllen um hdparm, nvme-cli, ddrescue,
TestDisk, PhotoRec & Co.). Das Programm spricht direkt mit dem Betriebssystem-Kernel bzw. der
Laufwerks-Firmware (SG_IO, NVMe-Admin-ioctl, DeviceIoControl, ATA/SCSI-Pass-Through).

```
fpt                     # interaktives Menü
fpt gui                 # grafische Oberfläche im Browser
fpt help                # alle Befehle
```

---

## Warum Go?

| Anforderung | Lösung mit Go |
|---|---|
| Läuft auf Windows, Linux, macOS | Kreuzkompilierung aller Plattformen von einem Rechner, **statische Binaries ohne Laufzeitumgebung** |
| Alte *und* neue Systeme | Code ist Go‑1.20‑kompatibel → Legacy-Builds für **Windows 7/8**, **macOS 10.13+**, **Linux-Kernel 2.6.32+**; moderne Builds für aktuelle Systeme |
| Direkter Hardwarezugriff | Systemaufrufe/ioctls direkt aus Go (ohne C-Compiler, ohne cgo) |
| Geschwindigkeit | AES-Hardwarebeschleunigung für Zufallsdaten (GB/s), Doppelpufferung, parallele Kompression |
| Sicherheit/Zuverlässigkeit | Speichersicherheit, keine Fremdbibliotheken (nur Go-Standardbibliothek) |

## Plattformen und Dateien

| Datei | System |
|---|---|
| `fpt-windows-amd64.exe` / `-arm64.exe` / `-386.exe` | Windows 10/11, Server 2016+ |
| `fpt-windows-legacy-amd64.exe` / `-legacy-386.exe` | **Windows 7, 8, 8.1, Server 2008 R2/2012** (Build per CI mit Go 1.20) |
| `fpt-linux-amd64` / `-arm64` / `-386` / `-armv7` | Linux ab Kernel 3.2 (PC, Server, Raspberry Pi) |
| `fpt-linux-legacy-amd64` / `-legacy-386` | sehr alte Linux-Systeme ab Kernel 2.6.32 (z. B. CentOS 6) |
| `fpt-macos-arm64` / `fpt-macos-amd64` | macOS 11+ (Apple Silicon / Intel) |
| `fpt-macos-legacy-amd64` | macOS 10.13/10.15 |

Bauen: `./scripts/build.sh` (Ergebnis in `dist/`). Der GitHub-Workflow `.github/workflows/build.yml`
testet auf Windows, Linux und macOS und baut alle Varianten inkl. Legacy-Builds.

Laufwerkszugriff braucht **Administrator-** (Windows: „Als Administrator ausführen“) bzw.
**Root-Rechte** (`sudo`).

---

## Funktionsumfang – und was besser ist als bei den Vorbildern

### 1. Sicher löschen

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| Überschreiben nach **25 Standards** (DoD 5220.22‑M E/ECE, NIST 800‑88 Clear, BSI VSITR, BSI-Grundschutz, Gutmann, Schneier, HMG IS5, RCMP TSSIT, CSEC ITSG‑06, AFSSI‑5020, AR 380‑19, NAVSO, NATO, GOST, Pfitzner, ISM, NZSIT …) + eigene Muster | `fpt wipe` | **Auch Zufallsdurchgänge sind zu 100 % verifizierbar** (positionsadressierbarer AES‑CTR‑Strom); Verifikation: letzter/alle Durchgänge/Stichprobe |
| Paralleles Löschen mehrerer Laufwerke | `fpt wipe A B C --parallel` | Sammel-Fortschrittsanzeige |
| **Fortsetzen nach Abbruch/Stromausfall** | automatisch | Statusdatei; Zufallsschlüssel bleiben gleich → Verifikation stimmt |
| Defekte Sektoren | automatisch | sektorweises Nachschreiben, Liste im Zertifikat |
| HPA/DCO (versteckte Bereiche) erkennen/entfernen | `fpt hpa`, `fpt wipe --remove-hpa` | eigene ATA-Befehle (READ NATIVE MAX, SET MAX, AMAC, DCO IDENTIFY/RESTORE) |
| **Hardware-Löschung (NIST 800‑88 Purge)** | `fpt sanitize` | ATA Security Erase (normal/enhanced), ATA Sanitize (Crypto/Block/Overwrite), NVMe Sanitize (Crypto/Block/Overwrite), NVMe Format (User-Data/Crypto Erase), SCSI/SAS Sanitize, TRIM; Fortschrittsanzeige; Frozen-Aufhebung per Standby (Linux); entfernt temporäres Passwort bei Fehlern automatisch |
| SSD: Sanitize **plus** Überschreiben **plus** Verifikation | `fpt wipe --sanitize-first` | |
| Nachkontrolle nach Sanitize | automatisch | Stichproben-Auswertung im Zertifikat |
| **Löschzertifikate** | automatisch (`--cert-dir`) | JSON + druckbares HTML (→ PDF) + TXT; **Ed25519-signiert und fälschungssicher prüfbar** mit `fpt cert verify` |
| Dateien/Ordner sicher löschen (inkl. Namen, Cluster-Slack) | `fpt shred` | |
| Freien Speicher überschreiben | `fpt wipe-free` | |
| Schnell-Löschen (nur Partitionstabellen/Signaturen) | `fpt wipe --quick` | |

### 2. Datenrettung

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| Image von sterbenden Laufwerken | `fpt rescue` | 5 Phasen (Kopieren mit Sprüngen → rückwärts → Trimmen → Scrapen → Wiederholen), **GNU-ddrescue-kompatible Mapdatei**, jederzeit fortsetzbar, Langsam-Bereiche überspringen (`--slow-ms`), defekte Sektoren markieren |
| **Gelöschte Dateien mit Namen und Ordnern** | `fpt undelete` | eigene Parser für **NTFS** (MFT inkl. Fragmentierung/Erweiterungsdatensätze, im MFT gespeicherte Kleindateien), **FAT12/16/32** (lange Namen), **exFAT**; Bewertung der Chance (gut / teilweise überschrieben / überschrieben) über die Belegungs-Bitmap; Originalzeitstempel |
| File Carving (ohne Dateisystem) | `fpt carve` | JPEG, PNG, GIF, BMP, TIFF/RAW, MP4/MOV/HEIC/3GP/CR3, MKV/WebM, AVI/WAV/WebP, MP3, Ogg, FLAC, PDF, ZIP/DOCX/XLSX/PPTX/ODT/EPUB/APK, DOC/XLS/PPT/MSG, SQLite, 7z, gzip, EXE/DLL – **exakte Dateilängen durch Formatanalyse** statt „bis zum nächsten Treffer“; Bild-Validierung gegen Fehlalarme; CSV-Bericht mit SHA‑256 |
| Verlorene Partitionen finden & Tabelle neu schreiben | `fpt part scan [--deep] [--write gpt\|mbr]` | erkennt NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, HFS+, APFS, LUKS, BitLocker, LVM, Swap, Linux-RAID, ISO9660 …; nutzt auch **Sicherungs-Bootsektoren/-Superblöcke**, wenn der Anfang zerstört ist; sichert alte Tabelle vorher |
| GPT reparieren | `fpt part fix` | primär aus Sicherung, Sicherung ans Laufwerksende (nach Klonen auf größere Platte) |
| Bootsektor reparieren | `fpt part bootfix` | NTFS (Sicherung am Partitionsende), FAT32 (Sektor 6), exFAT (Sektoren 12–23) |
| Hex-Ansicht/-Editor | `fpt hex` | mit Vorher/Nachher-Anzeige und Bestätigung beim Schreiben |

### 3. Klonen, Partitionieren, Diagnose

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| 1:1-Klon | `fpt clone` | SHA‑256-Verifikation, Lesefehler überspringen, auf kleinere Ziele begrenzen |
| Images | `fpt image create/restore/verify` | **parallele gzip-Kompression über alle CPU-Kerne** (trotzdem normales `.gz`), Sparse-Images, Metadaten mit Prüfsumme |
| Partitionieren | `fpt part …` | MBR (inkl. logischer Partitionen) und GPT selbst geschrieben: anlegen, löschen, vergrößern, Typen, Namen; **eigener FAT32-Formatierer** (plattformneutral), andere Dateisysteme über die Systemformatierer; Tabellen sichern/wiederherstellen |
| SMART/Gesundheit | `fpt smart` | ATA-Attribute (deutsch benannt) + Schwellwerte, NVMe-Health-Log, Bewertung GUT/VORSICHT/SCHLECHT, Lebensdauer-%, Temperatur, Betriebsstunden, geschriebene Daten, Selbsttests starten/auswerten |
| Oberflächentest | `fpt surface` | Latenz-Histogramm (wie Victoria/HD Tune), Geschwindigkeitskurve, Modi: lesen, verify, **refresh**, **remap** (Neuzuweisung auslösen), Schreibtest |
| Benchmark | `fpt bench` | sequentiell, 4K zufällig, IOPS, Zugriffszeit; für Laufwerke oder Ordner |
| **Fälschungstest** USB/SD | `fpt fakecheck` | schnelle, datenerhaltende Rohprobe (erkennt Wrap-around-Fälschungen in Sekunden) oder vollständiger Schreib-/Lesetest |

### 4. USB-Sticks & Hersteller

| Funktion | Befehl | Besonderheiten |
|---|---|---|
| ISO/IMG bootfähig auf Stick schreiben | `fpt usb write` | erkennt Hybrid-/UEFI-Images, schreibt auch `.gz`, verifiziert per SHA‑256 |
| Portabler Werkzeug-Stick | `fpt usb kit` | partitioniert + formatiert (FAT32) und kopiert fpt für alle Systeme |
| Hersteller & Firmware | `fpt vendor` | erkennt Hersteller (Samsung, WD/SanDisk, Crucial/Micron, Kingston, Seagate, Kioxia/Toshiba, Intel/Solidigm, SK hynix, ADATA, Lexar …), Firmware-Slots, passende Hersteller-Tools |
| Firmware-Update | `fpt firmware --file` | NVMe (Download + Commit, Linux) und ATA DOWNLOAD MICROCODE – nur mit offiziellem Hersteller-Image |

### Bedienung

* **Kommandozeile** mit deutschen Befehlen und Aliasen (`fpt loeschen`, `fpt retten`, …), JSON-Ausgabe für Skripte.
* **Interaktives Menü** (`fpt` ohne Parameter).
* **Browser-Oberfläche** (`fpt gui`): nur lokal erreichbar, mit Zugangsschlüssel und Schutz vor DNS-Rebinding,
  Live-Ausgabe, Bestätigungsdialog bei zerstörerischen Aktionen, Hell/Dunkel-Modus.

---

## Sicherheit

* **Systemlaufwerke sind gesperrt**: das laufende System, Boot-/EFI-/Swap-Partitionen und das Medium, von dem
  fpt selbst läuft, werden erkannt und nicht beschrieben (nur mit `--force-system`, z. B. vom Live-Stick).
* Zerstörerische Aktionen verlangen das Eintippen eines Bestätigungsworts (`LÖSCHEN`, `JA`, …).
* Eingehängte Dateisysteme werden vor dem Schreiben ausgehängt bzw. (Windows) gesperrt und abgemeldet;
  unter Linux exklusives Öffnen (`O_EXCL`) – benutzte LVM/RAID/LUKS-Geräte werden nicht überschrieben.
* Strg+C bricht geordnet ab; Löschen und Rettung lassen sich fortsetzen.

## Beispiele

```bash
sudo fpt list --smart                                   # Laufwerke mit Gesundheitszustand
sudo fpt wipe /dev/sdb --method nist-clear --remove-hpa --operator "M. Muster" --asset INV-0815
sudo fpt wipe /dev/sdb /dev/sdc /dev/sdd --parallel     # mehrere gleichzeitig
sudo fpt sanitize /dev/nvme0n1 --info                   # Hardware-Löschverfahren anzeigen
sudo fpt sanitize /dev/nvme0n1 --method nvme-sanitize-crypto
fpt cert verify zertifikate/fpt-zertifikat-*.json       # Echtheit eines Zertifikats prüfen
sudo fpt rescue /dev/sdc /mnt/backup/defekt.img --retries 3
fpt undelete /mnt/backup/defekt.img --filter "*.docx" --out ~/gerettet
fpt carve /mnt/backup/defekt.img ~/carving --types bilder,office
sudo fpt part scan /dev/sdc --write gpt                 # verlorene Partitionen zurückholen
sudo fpt image create /dev/sda /mnt/nas/sicherung.img.gz
sudo fpt fakecheck /dev/sdd                             # gefälschter USB-Stick?
```

Windows: Gerätenamen `\\.\PhysicalDrive1` oder kurz `1`; macOS: `disk2`.

---

## Getestet

* Unit-Tests (`go test ./...`) mit simulierten Laufwerken: defekte Sektoren, „lügende“ Firmware
  (verworfene Schreibzugriffe → Verifikation schlägt korrekt an), gefälschte Sticks (Wrap-around),
  Abbruch und Fortsetzen, Zertifikat-Manipulation, Mapdatei-Logik gegen Referenzimplementierung.
* End-to-End gegen **echte Dateisysteme**, erzeugt mit den offiziellen Linux-Werkzeugen
  (mkfs.vfat/ntfs/exfat/ext4, mtools, ntfscp): Undelete auf FAT32, NTFS (groß & im MFT gespeichert)
  und exFAT bytegenau; eigene GPT/MBR-Tabellen von `sgdisk -v` und `fdisk` als fehlerfrei bestätigt;
  eigener FAT32-Formatierer von `fsck.vfat` ohne Befund und mit mtools beschreibbar; Partitionssuche
  und Rekonstruktion nach Zerstörung beider GPT-Kopien.
* Strukturgrößen der Kernel-/Treiber-Schnittstellen (sg_io_hdr, nvme_passthru_cmd, ATA_PASS_THROUGH_EX,
  SCSI_PASS_THROUGH) werden zur Compile-Zeit gegen die C-Layouts geprüft.

## Neu: Erweiterte Rettung, Entschlüsselung, RAID, Live-System

| Bereich | Befehl / Pfad | Was es kann |
|---|---|---|
| **Virtuelle & forensische Datenträger** | jede Datei | VHD (fest/dynamisch/differenzierend), VHDX (inkl. differenzierend), VMDK (sparse, streamOptimized, flat, mehrteilig, Snapshots), QCOW2 (v2/v3, komprimiert, Basis-Images), VDI, EnCase **E01** (mehrteilig) – werden automatisch erkannt; alle Befehle arbeiten direkt darauf. Export als VHD: `fpt image create QUELLE ziel.vhd` |
| **RAID-Rekonstruktion** | `fpt raid detect …`, Pfade `raid:…` | RAID 0/1/4/5/6/10/JBOD, alle Linux-md-Layouts, **fehlende Platten** (RAID 5: eine, RAID 6: zwei per Reed-Solomon), md-Metadaten (mdadm, Synology, QNAP), **automatische Parametersuche ohne Metadaten** (Ebene, Chunk, Layout, Reihenfolge, Offset) für Hardware-RAIDs/NAS |
| **Entschlüsselung** | `fpt unlock`, Pfade `crypt:GERÄT#PART` | **BitLocker** Vista–Windows 11 (Kennwort, 48-stelliger Wiederherstellungsschlüssel, .BEK-Datei, angehaltener Schutz; AES-CBC, Elephant-Diffuser, AES-XTS) und **LUKS1/LUKS2** (PBKDF2, Argon2i/id, AES-XTS/CBC/ESSIV/ECB) – Kryptografie vollständig selbst implementiert |
| **Undelete weiterer Dateisysteme** | `fpt undelete` | zusätzlich **ext2/3/4** (inkl. Rettung über das Journal, wenn der Kernel die Blockliste gelöscht hat), **XFS** (erhaltene Extents, Namen aus Verzeichnis-Freiräumen), **HFS+** (Katalog-Spuren), **APFS** (gelöschte Dateien **und alle früheren Versionen** aus Copy-on-Write-Knoten) |
| **Netzwerk-Rettung** | `fpt serve`, Pfade `fpt://…` | Laufwerke eines (z. B. per Live-Stick gestarteten) Rechners TLS-verschlüsselt mit Zertifikats-Pinning und Zugangsschlüssel nur lesend freigeben; Rettung, Undelete, Carving vom anderen Rechner aus, defekte Sektoren werden durchgereicht |
| **Direkter Lesemodus** | `fpt rescue --direct`, `fpt surface --direct` | ATA READ DMA EXT / NVMe Read mit „Limited Retry“ / SCSI READ(16) per Pass-Through mit eigenen kurzen Timeouts und Geräte-Reset – ohne die minutenlangen Wiederholungen des Betriebssystems |
| **Selbstverschlüsselnde Laufwerke** | `fpt opal` | TCG Opal/Pyrite/Enterprise: Status, Sperre, **PSID-Werksreset** (gesperrte Laufwerke mit vergessenem Passwort wieder nutzbar) |
| **Live-System** | `scripts/build-live.sh` → `fpt-live.iso` | eigenes bootfähiges Rettungssystem (BIOS + UEFI, CD und USB): Linux-Kernel mit SATA/NVMe/USB/RAID-Controller/Netzwerk-Treibern, startet direkt ins fpt-Menü, keine Laufwerke werden eingehängt |
| **Multiboot-Stick** | `fpt usb multiboot GERÄT` | Ventoy-Ersatz: Stick vorbereiten, ISOs einfach in den Ordner `iso` kopieren – erscheinen automatisch im Startmenü (BIOS + UEFI, Start per Loopback); fpt schreibt FAT32 selbst, auch unter Windows/macOS ohne Einhängen |

Verschachtelung funktioniert: z. B. `fpt undelete "crypt:raid:5,64K,ls:a.vhdx,b.vhdx,missing#2"` – BitLocker-Partition auf einem degradierten RAID 5 aus VHDX-Dateien.

## Getestet (zusätzlich)

* Containerformate bytegenau gegen **qemu-img** (13 Varianten inkl. Snapshot-Ketten) und **ewfacquire** (E01, komprimiert und mehrteilig); VHD-Export von `qemu-img compare` bestätigt.
* RAID: alle Ebenen und Layouts, jede Kombination fehlender Platten bis zur Redundanzgrenze, Lesefehler-Ausgleich; automatische Erkennung bei verwürfelter Plattenreihenfolge; ein echtes Multi-Dateisystem-Image als degradiertes RAID 5 **bytegenau rekonstruiert**.
* Krypto: BLAKE2b (RFC 7693), PBKDF2 (RFC 6070), XTS (IEEE 1619), Argon2i/id/d gegen die Referenzbibliothek; LUKS gegen 9 Referenzimages und 5 mit **cryptsetup** erzeugte Container (Volume-Key identisch); BitLocker gegen 12 Referenzimages (alle Verfahren und Schutzarten, Vista bis Win11).
* Undelete: ext3/ext4 mit debugfs inkl. Journal-Fall; XFS mit mkfs.xfs-Protodateien; HFS+ mit xorriso; APFS gegen Referenzimages (512 Snapshot-Versionen einzeln wiederhergestellt).
* **Hardwarepfade in einer VM mit emulierter SATA- und NVMe-Hardware** (fpt-Live-System in QEMU): SMART über SG_IO und NVMe-Admin, HPA-Prüfung (READ NATIVE MAX), Direkt-Lesemodus (ATA und NVMe), **NVMe Format NVM** (Löschung auf dem Host nachgeprüft), Überschreiben eines echten Blockgeräts mit Verifikation und Zertifikat.
* Live-ISO bootet in QEMU per BIOS und UEFI; Multiboot-Stick-Image bootet als USB-Stick und startet ein ISO aus dem `iso`-Ordner.
* Fuzzing aller Parser (Dateisysteme, Partitionstabellen, Containerformate, BitLocker-Metadaten, Carving, Mapdateien, Plist, SMART) ohne Abstürze.

## Grenzen (ehrlich)

* ATA Security Erase, ATA-/SCSI-Sanitize, DCO, TCG-Opal-Befehle und Firmware-Updates folgen der Spezifikation, konnten aber **nicht an echter Hardware** geprüft werden (die VM-Emulation unterstützt sie nicht). SMART, HPA, NVMe-Format und Direktlesen sind in der VM verifiziert.
* macOS sperrt direkte Laufwerksbefehle für normale Programme – dafür das Live-System nutzen.
* APFS: verschlüsselte (FileVault-)Volumes und komprimierte Dateien (decmpfs) werden erkannt, aber noch nicht entschlüsselt/entpackt. HFS+: Erweiterungs-Extents gelöschter, stark fragmentierter Dateien sind verloren.
* Windows 7/8-Builds entstehen im CI mit Go 1.20 (in dieser Umgebung war der Download gesperrt).
* Das Live-System nutzt einen Ubuntu-Kernel und GRUB/ISOLINUX (GPL); fpt selbst bettet diese nicht ein, sondern verwendet die beim Build erzeugten Bootbausteine.

## Projektstruktur

```
cmd/fpt/            Programmeinstieg
internal/disk/      Rohzugriff & Laufwerkserkennung (Linux/Windows/macOS)
internal/ata/       ATA-, NVMe-, SCSI-Befehle (SG_IO, Pass-Through, Storage-IOCTLs)
internal/wipe/      Löschverfahren, Engine, Verifikation, Datei-/Freispeicher-Löschen
internal/sanitize/  Hardware-Löschung, HPA/DCO
internal/cert/      signierte Zertifikate
internal/rescue/    Rettungs-Imaging mit Mapdatei
internal/imaging/   Klonen, Images
internal/carve/     File Carving
internal/fsx/       Dateisystemerkennung, NTFS/FAT/exFAT-Undelete, FAT32-Formatierer
internal/part/      MBR/GPT, Suche, Reparatur, Sicherung
internal/smart/     SMART-Auswertung
internal/diag/      Oberflächentest, Benchmark, Fälschungstest
internal/usb/       ISO-Schreiber, Werkzeug-Stick
internal/vendor/    Hersteller, Firmware
internal/app/       Kommandozeile, Menü, Browser-Oberfläche
```
