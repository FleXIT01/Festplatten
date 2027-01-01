# fpt im Vergleich mit professioneller Software – Stand und was noch fehlt

Stand: 31. Dezember 2026 (fpt 2.17.0). Verglichen wird je Bereich mit den bekannten kommerziellen und freien Werkzeugen.
Legende: ★★★ hoch · ★★ mittel · ★ gering · ✅ umgesetzt · 🧑 braucht dich (Hardware, Konto, Entscheidung)

## Kurzfazit

Bei den **Funktionen** ist fpt in allen Bereichen breit aufgestellt. Hinter Profi-Software lag es vor allem bei
der **Glaubwürdigkeit**: echte Fremddaten, Hardware-Nachweise, Fehlerbehandlung. Daran wurde im Dezember 2026
gearbeitet. Gegen echte Images von Digital Corpora und CIRCL geprüft, fanden sich fünf echte Fehler, alle
behoben (siehe unten). Seitdem dazugekommen: Zertifikate nach NIST SP 800-88 Rev. 2 / IEEE 2883, Fragmente
beim Carving zusammensetzen, Video-Reparatur, VeraCrypt vollständig, WLAN im Live-System, Bedienung per Handy
(eigene Ansicht, Web-App, Android-App), Diagnose zum Mitschicken, Partitionen umbauen samt Dateisystem,
signierte Veröffentlichungen, inkrementelle Sicherung, Zentrale mit Rollen und Schnittstelle, Paketquellen
und sieben Sprachen. Offen sind vor allem Nachweise an echter Hardware und mehr Nutzer; was am echten Gerät
zu prüfen ist, steht in der [Prüfliste](PRUEFLISTE.md), was schon geprüft wurde, in [HARDWARE.md](HARDWARE.md).

## Glaubwürdigkeit und Qualität

| Punkt | Stand |
|---|---|
| ✅ **Echtdaten-Tests** (Digital Corpora NPS 2009, CIRCL 2023) | `scripts/realdata.sh`: NTFS 19/19, Kamera-FAT 34/34, HFS+ 7/7 bitgenau gegen die Musterlösung (DFXML), ext3 389 Dateien, CIRCL-„gelöschte Platte“ wie in der Lösung erkannt. **Gefunden und behoben:** NTFS-komprimierte Dateien (LZNT1) nur roh, stark fragmentierte NTFS-Dateien mit 0 Byte, ext-Verknüpfungen brachen ab, überschriebene gelöschte Dateien galten als „gut“ |
| ✅ **Chaos-Tests** | je Dateisystem 118 gezielte Beschädigungen (abgeschnitten, Nullsektoren, Bit-/Zufallsfehler), dazu echte Images und 35 beschädigte E01 – mit Zeitlimit und Speichergrenze. **Gefunden und behoben:** Absturz bei abgeschnittenem HFS+ |
| ✅ **Fehlerbehandlung** | rund 15 kritische verschluckte Fehler behoben: fehlgeschlagenes Sync macht eine Löschung jetzt zu „fehlgeschlagen“ (vorher Zertifikat „erfolgreich“); Klonen/Fälschungstest verifizieren nicht mehr aus dem Cache; Rettung, Prüfkette, Fortsetzungsstand melden Fehler; Einschränkungen kommen ins Zertifikat |
| ✅ **Fortsetzen nach Abbruch** | Abbruch-Tests: Löschen (3 Verfahren, bis 22 Unterbrechungen, simulierter Stromausfall) und Retten (bis 17 Unterbrechungen) – Ergebnis jedes Mal bitgenau. Keine Fehler gefunden; ein Umbau ist nicht nötig |
| ✅ **Benchmarks** | `scripts/benchmark.sh`, Ergebnis in [BENCHMARKS.md](BENCHMARKS.md): Rettung schneller als ddrescue, Löschen so schnell wie dd und schneller als shred, Carving bei kleinen Dateien schneller als PhotoRec, bei großen Fotos rund ein Fünftel langsamer (fpt prüft jedes vollständig), Trefferzahl gleich |
| 🧑 **Hardware-Validierung** ★★★ | ATA Secure Erase, Sanitize, DCO, Opal und Firmware-Update sind nur nach Spezifikation bzw. simuliert geprüft. Das ist die größte Lücke gegenüber Blancco/KillDisk. Abhilfe: `fpt hwtest` auf jedem Laufwerk, das vorbeikommt |
| ✅ **Windows 11 echt** (Issue #2) | Schattenkopien eines echten Windows 11 gelesen (umbenannte, gelöschte und geänderte Datei im alten Stand vorhanden, 123 178 Dateien ohne Fehler wiederhergestellt), NTFS-Änderungsjournal in der Zeitachse |
| 🧑 **Schreibschutz unter Windows** ★★ | nur teilweise bestätigt (auf den Stick wurde nichts geschrieben, der Aufruf selbst ist aber nicht protokolliert) |
| ✅/🧑 **Hardware** (Issue #1) | 9 Laufwerke ohne Löschen geprüft: Erkennung, SMART, HPA/DCO, Direktlesen in Ordnung. Offen: Löschbefehle mit `--destructive` an echten Laufwerken |
| ✅ **Fuzzing und Sicherheits-Review** | alle Parser für fremde Daten (Dateisysteme, Images, Netzwerk-Rettung, Zentrale, Zeitstempel, SQLite, Tresor) jede Woche automatisch gefuzzt, auch als 32-Bit-Programm; externes Review vom Dezember 2026 vollständig nachgestellt und behoben (Pfad-Traversal, Überläufe, Rechteprüfung, Melde-Schlüssel) |
| 🧑 **Netzwerk, WLAN und Handys an echten Geräten** ★★ | in VMs und im Android-Emulator geprüft, an echter Hardware nur teilweise. Abhilfe: [Prüfliste](PRUEFLISTE.md) durchgehen, bei Problemen die Diagnose (Menü 26) mitschicken |

## 1. Sicher löschen
Vergleich: Blancco Drive Eraser, KillDisk Industrial, WipeDrive, BitRaser, Certus

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ Zertifikate nach **NIST SP 800-88 Rev. 2** und **IEEE 2883**, auf Wunsch mit RFC-3161-Zeitstempel | Blancco | – | – |
| ✅ Zentrale: Rollen, Mandanten, dokumentierte REST-API (OpenAPI), Webhooks zur Weiterleitung an ERP/ITAD – offen: fertige Anbindungen an bestimmte ERP-Systeme | Blancco Management Console | – | – |
| ✅ Hardware-RAID-Controller erkennen (PERC/MegaRAID, Smart Array, Adaptec, Areca, 3ware, Intel RST): ehrlicher Löschplan für das Volume, JBOD/HBA-Anleitung, SMART-Hinweis | – | – | – |
| Laufwerke hinter Hardware-RAID-Controllern direkt löschen (Controller-Durchgriff ohne JBOD) | Blancco, KillDisk | ★★ | ★★★ (ohne Hardware nicht prüfbar) |
| ✅ NVMe in USB-Gehäusen mit JMicron/ASMedia/Realtek-Brücke (SMART, Fehlerprotokoll; Linux/Live) | smartmontools | – | – |
| 🧑 Zertifizierung (ADISA, Common Criteria) | Blancco | ★ | kostet Geld, braucht vorher Hardware-Nachweise |

## 2. Datenrettung
Vergleich: R-Studio, UFS Explorer, DMDE, ReclaiMe, Disk Drill, PhotoRec

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ NTFS-Kompression (LZNT1), Attributlisten, Prüfung „Inhalt überschrieben?“ | alle | – | – |
| ✅ Hashlisten-Filter (NSRL) beim Retten und Carving (`--known`) | X-Ways, Autopsy | – | – |
| ✅ Fragmentierte Dateien beim Carving zusammensetzen: MP4/MOV (über die Chunk-Tabelle), ZIP/Office (über das Inhaltsverzeichnis), JPEG mehrteilig, Musik (MP3, AAC, AC-3, FLAC, Ogg, Opus, M4A), zweiteilige Dateien allgemein (`--bifragment`) | ReclaiMe, R-Studio | – | – |
| Fragmente für weitere Formate (PDF, RAW-Fotos, Datenbanken) | ReclaiMe | ★ | ★★★ |
| ✅ Video-Reparatur mit Referenzdatei (MP4/MOV), Teilrettung beschädigter Dateien (PNG/ZIP/gzip, JPEG) | Disk Drill, untrunc | – | – |
| ✅ Kamera-RAW je Hersteller (CR2, NEF, ARW, DNG, PEF, SRW, ORF, RW2, IIQ …), Visio, Publisher, MSI, MIDI | PhotoRec | – | – |
| Weitere Carving-Typen (heute über 60, PhotoRec ~480) – nur nach Bedarf, eigene Signaturen gehen schon (`--custom`) | PhotoRec | ★ | ★ je Typ |
| ✅ ZFS (Einzelplatte, Spiegel, Stripe, RAID-Z1/2/3 auch mit fehlenden Platten; Snapshots, gelöschte Dateien aus älteren Transaktionen) – offen: dRAID, native Verschlüsselung | UFS Explorer, R-Studio, Klennet ZFS Recovery | – | – |
| ✅ F2FS (Android, SD-Karten): vorhandene und gelöschte Dateien, Kompression LZ4/Zstd/LZO – offen: fscrypt entschlüsseln | UFS Explorer, R-Studio | – | – |
| ✅ ReFS 3.x lesen – offen: gelöschte Dateien (nur über Carving), ReFS 1.x/2.x | UFS Explorer, R-Studio | – | – |
| ✅ Windows Storage Spaces (einfach, Spiegel, Parität) und Apple Fusion Drive – offen: doppelte Parität, Schreib-Cache | R-Studio, UFS Explorer | – | – |
| EFS-verschlüsselte NTFS-Dateien entschlüsseln (mit Schlüssel) | EnCase, Passware | ★ | ★★ |

## 3. Defekte Laufwerke
Vergleich: DeepSpar Disk Imager, PC-3000, HDDSuperClone, ddrescue

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ Paralleles Lesen/Schreiben beim Retten | HDDSuperClone | – | – |
| Kopf-Abbild, Hersteller-Befehle, Service-Bereich | PC-3000, DeepSpar | – | nicht machbar (Spezialhardware) |

## 4. Forensik
Vergleich: FTK Imager, X-Ways Forensics, EnCase, Autopsy

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ NTFS-Änderungsjournal (`$UsnJrnl`) in der Zeitachse | X-Ways, Plaso | – | – |
| ✅ Hashlisten (NSRL) | X-Ways, Autopsy | – | – |
| `$LogFile` (NTFS-Transaktionsprotokoll) | X-Ways | ★ | ★★★ |
| Logische Sicherung (L01/AD1, AFF4) | FTK, EnCase | ★ | ★★ |
| Auswertung von Registry, Browserverlauf, E-Mail, Chats | X-Ways, Autopsy, Axiom | ★ | eigenes Großprojekt – nicht sinnvoll |

## 5. Klonen, Sichern, Partitionieren
Vergleich: Acronis, Macrium Reflect, Clonezilla, GParted, MiniTool

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ Partitionen verschieben/verkleinern/vergrößern samt Dateisystem (NTFS, ext2/3/4, btrfs, XFS größer, Swap), Probelauf auf Snapshot, Journal gegen Stromausfall, grafischer Editor, Assistenten „C: vergrößern“/„Platz schaffen“; geprüft mit Windows-`chkdsk` | GParted, MiniTool | – | – |
| ✅ FAT16/FAT32/exFAT selbst verkleinern/vergrößern; Umbau direkt unter Windows (NTFS über Windows) und macOS (HFS+/APFS über diskutil); geprüft mit `chkdsk` bzw. `verifyVolume` | GParted, MiniTool | – | – |
| Probelauf auf einer Zwischenschicht auch unter Windows/macOS (heute nur Linux) | – | ★ | ★★ |
| ✅ Inkrementelle Sicherung (komprimiert, verschlüsselt, Zeitplan, einzelne Dateien zurückholen; Windows mit Schattenkopie) | Macrium, Acronis | – | – |
| Eigene Formatierer für NTFS/exFAT/ext4 (heute Systemwerkzeuge, FAT32 eigen) | MiniTool | ★ | ★★★ |

## 6. Diagnose
Vergleich: Hard Disk Sentinel, CrystalDiskInfo, smartmontools

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ Monitor mit Schwellwerten, Verlaufsvergleich und E-Mail | Hard Disk Sentinel | – | – |
| ✅ SMART-Datenbank je Modell, NVMe-Fehlerprotokoll | smartmontools | – | – |

## 7. Live-System
| Fehlt in fpt | Nutzen | Aufwand |
|---|---|---|
| ✅ Intel VMD (NVMe auf neueren Laptops sichtbar), USB-Tethering vom Handy (Android und iPhone) und USB-Netzwerkadapter, DHCP für später angesteckte Geräte, Zertifikate auf Stick (Menü 24), Secure-Boot-Status | – | – |
| ✅ WLAN (WPA2/WPA3; Intel, Realtek, MediaTek, Qualcomm/Atheros, Broadcom), Neustart/Ausschalten, schneller Start, Stick aktualisieren statt neu erstellen, Diagnose auf Stick (Menü 26) | – | – |
| ✅ Bedienung per Handy: eigene Ansicht, Web-App, Android-App mit Zertifikat-Pinning | – | – |
| 🧑 Android-App wird von Google Play Protect als „schädlich“ gemeldet (Fehlalarm; Selbst-Installation und eigenes Zertifikat) | ★★ | ★ (Updates über den Browser) bzw. Play Store (Konto nötig) |
| ✅ Live-System für ARM (ARM-PCs mit UEFI, Raspberry Pi 3, 4, 5 und Zero 2; ab 2.18.0) | – | – |
| WLAN mit Benutzername (WPA-Enterprise) | ★ | ★★ |

## 8. USB-Sticks und Verschlüsselung
Vergleich: Rufus, Raspberry Pi Imager, VeraCrypt, cryptsetup

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ Windows-Stick einrichten (ohne TPM/Secure Boot, lokales Konto, Datenschutzfragen, Sprache, MBR/GPT), Linux-Stick mit Datenspeicher, Raspberry Pi mit Benutzer/WLAN/SSH, Datenstick | Rufus, Raspberry Pi Imager | – | – |
| 🧑 Windows- und macOS-Stick an echten Rechnern prüfen (Vorgaben fürs Windows-Setup, Apple-Programm auf dem Mac) | Rufus | ★★ | braucht Hardware |
| Windows To Go (Windows direkt vom Stick) | Rufus | ★ | ★★★ |
| ✅ Kennwort ändern (LUKS, VeraCrypt), Kopf sichern und zurückspielen (LUKS, VeraCrypt, BitLocker) | VeraCrypt, cryptsetup | – | – |

## 9. Veröffentlichung und Pakete
| Punkt | Stand |
|---|---|
| ✅ Fertige Programme nur noch bei den Releases, nicht mehr im Repository (ab 2.11.0) | – |
| ✅ Öffentlich, Releases mit reproduzierbaren Builds, Prüfsummen und Herkunftsnachweis; Selbst-Aktualisierung (Programm, Live-Stick, Android-App) | – |
| ✅ Signierte Veröffentlichungen (Ed25519 über `SHA256SUMS.txt`, geprüft bei Selbst-Aktualisierung und ISO-Download) | – |
| ✅ Paketquellen: apt, dnf/zypper, Homebrew, Scoop, Chocolatey; winget wartet auf Microsoft; Snap und AUR brauchen noch Konten | Stand: [PLAN-2.9.md](PLAN-2.9.md) |
| Code-Signatur für Windows: ohne sie blockiert „Smart App Control“ in Windows 11 fpt ganz | SignPath (kostenlos) im Dezember 2026 abgelehnt, weil das Projekt noch zu unbekannt ist; Möglichkeiten: [PLAN-2.9.md](PLAN-2.9.md) |
| ✅ Automatische Tests bei jeder Änderung, wöchentlich Volltest auf Windows/macOS und Fuzzing | – |

## Empfohlene Reihenfolge ab jetzt

1. 🧑 `fpt hwtest --destructive` an echten Laufwerken, die ohnehin gelöscht werden – größter Gewinn an Glaubwürdigkeit.
2. 🧑 [Prüfliste](PRUEFLISTE.md) an echten Rechnern und Handys durchgehen; bei Problemen die Diagnose mitschicken.
3. 🧑 Bekannter werden (Reddit, Hacker News): bringt Rückmeldungen und ist Voraussetzung für SignPath.
4. Einfacher Einstieg: Startseite „Was willst du tun?“ mit wenigen großen Knöpfen, der Rest unter „Mehr“.
5. Barrierefreiheit der Oberfläche (Screenreader, Bedienung nur mit der Tastatur).
6. Mehr Tests für die direkten Laufwerkszugriffe, die größten Funktionen im Code aufteilen.
