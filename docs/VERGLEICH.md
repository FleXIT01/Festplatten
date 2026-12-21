# fpt im Vergleich mit professioneller Software – Stand und was noch fehlt

Stand: 13. Dezember 2026 (fpt 2.7.3 + Änderungen für 2.8.0). Verglichen wird je Bereich mit den bekannten kommerziellen und freien Werkzeugen.
Legende: ★★★ hoch · ★★ mittel · ★ gering · ✅ umgesetzt · 🧑 braucht dich (Hardware, Konto, Entscheidung)

## Kurzfazit

Bei den **Funktionen** ist fpt in allen Bereichen breit aufgestellt. Hinter Profi-Software lag es vor allem bei
der **Glaubwürdigkeit**: echte Fremddaten, Hardware-Nachweise, Fehlerbehandlung. Daran wurde im Dezember 2026
gearbeitet. Gegen echte Images von Digital Corpora und CIRCL geprüft, fanden sich fünf echte Fehler, alle
behoben (siehe unten). Seitdem dazugekommen: Zertifikate nach NIST SP 800-88 Rev. 2 / IEEE 2883, Fragmente
beim Carving zusammensetzen, Video-Reparatur, VeraCrypt vollständig, WLAN im Live-System, Bedienung per Handy
(eigene Ansicht, Web-App, Android-App), Diagnose zum Mitschicken und – für 2.8.0 – Partitionen umbauen samt
Dateisystem sowie signierte Veröffentlichungen. Offen sind vor allem Dinge, die echte
Hardware oder deine Entscheidung brauchen; was am echten Gerät zu prüfen ist, steht in der
[Prüfliste](PRUEFLISTE.md).

## Glaubwürdigkeit und Qualität

| Punkt | Stand |
|---|---|
| ✅ **Echtdaten-Tests** (Digital Corpora NPS 2009, CIRCL 2023) | `scripts/realdata.sh`: NTFS 19/19, Kamera-FAT 34/34, HFS+ 7/7 bitgenau gegen die Musterlösung (DFXML), ext3 389 Dateien, CIRCL-„gelöschte Platte“ wie in der Lösung erkannt. **Gefunden und behoben:** NTFS-komprimierte Dateien (LZNT1) nur roh, stark fragmentierte NTFS-Dateien mit 0 Byte, ext-Verknüpfungen brachen ab, überschriebene gelöschte Dateien galten als „gut“ |
| ✅ **Chaos-Tests** | je Dateisystem 118 gezielte Beschädigungen (abgeschnitten, Nullsektoren, Bit-/Zufallsfehler), dazu echte Images und 35 beschädigte E01 – mit Zeitlimit und Speichergrenze. **Gefunden und behoben:** Absturz bei abgeschnittenem HFS+ |
| ✅ **Fehlerbehandlung** | rund 15 kritische verschluckte Fehler behoben: fehlgeschlagenes Sync macht eine Löschung jetzt zu „fehlgeschlagen“ (vorher Zertifikat „erfolgreich“); Klonen/Fälschungstest verifizieren nicht mehr aus dem Cache; Rettung, Prüfkette, Fortsetzungsstand melden Fehler; Einschränkungen kommen ins Zertifikat |
| ✅ **Fortsetzen nach Abbruch** | Abbruch-Tests: Löschen (3 Verfahren, bis 22 Unterbrechungen, simulierter Stromausfall) und Retten (bis 17 Unterbrechungen) – Ergebnis jedes Mal bitgenau. Keine Fehler gefunden; ein Umbau ist nicht nötig |
| ✅ **Benchmarks** | `scripts/benchmark.sh`, Ergebnis in [BENCHMARKS.md](BENCHMARKS.md): Rettung gleichauf mit ddrescue, Löschen so schnell wie dd/shred, Carving ~45 % schneller als PhotoRec bei gleicher Trefferzahl |
| 🧑 **Hardware-Validierung** ★★★ | ATA Secure Erase, Sanitize, DCO, Opal und Firmware-Update sind nur nach Spezifikation bzw. simuliert geprüft. Das ist die größte Lücke gegenüber Blancco/KillDisk. Abhilfe: `fpt hwtest` auf jedem Laufwerk, das vorbeikommt |
| ✅ **Windows 11 echt** (Issue #2) | Schattenkopien eines echten Windows 11 gelesen (umbenannte, gelöschte und geänderte Datei im alten Stand vorhanden, 123 178 Dateien ohne Fehler wiederhergestellt), NTFS-Änderungsjournal in der Zeitachse |
| 🧑 **Schreibschutz unter Windows** ★★ | nur teilweise bestätigt (auf den Stick wurde nichts geschrieben, der Aufruf selbst ist aber nicht protokolliert) |
| ✅/🧑 **Hardware** (Issue #1) | 9 Laufwerke ohne Löschen geprüft: Erkennung, SMART, HPA/DCO, Direktlesen in Ordnung. Offen: Löschbefehle mit `--destructive` an echten Laufwerken |
| ✅ **Fuzzing und Sicherheits-Review** | alle Parser für fremde Daten (Dateisysteme, Images, Netzwerk-Rettung, Zentrale, Zeitstempel, SQLite, Tresor) laufend gefuzzt, auch als 32-Bit-Programm; externes Review vom Dezember 2026 vollständig nachgestellt und behoben (Pfad-Traversal, Überläufe, Rechteprüfung, Melde-Schlüssel) |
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
| ✅ Fragmentierte Dateien beim Carving zusammensetzen: MP4/MOV (über die Chunk-Tabelle), ZIP/Office (über das Inhaltsverzeichnis), JPEG mehrteilig, zweiteilige Dateien allgemein (`--bifragment`) | ReclaiMe, R-Studio | – | – |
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
| Inkrementelle Sicherung, Zeitplan, einzelne Dateien aus der Sicherung | Macrium, Acronis | ★★ | ★★★ |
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
| WLAN mit Benutzername (WPA-Enterprise) | ★ | ★★ |
| Live-System selbst für ARM (Linux-Installationssticks für ARM gehen schon) | ★ | ★★★ |

## 8. Veröffentlichung und Pakete
| Punkt | Stand |
|---|---|
| 🧑 Repository aufräumen: Absender der Commits, Programme in Releases statt im Repository | deine Entscheidung (siehe unten) |
| ✅ Öffentlich, Releases mit reproduzierbaren Builds, Prüfsummen und Herkunftsnachweis; Selbst-Aktualisierung (Programm, Live-Stick, Android-App) | – |
| ✅ Signierte Veröffentlichungen (Ed25519 über `SHA256SUMS.txt`, geprüft bei Selbst-Aktualisierung und ISO-Download) | 🧑 einmalig `scripts/update-key.sh` |
| Code-Signatur (SignPath für Open Source kostenlos), winget, `.deb`, Homebrew | erst mit Publikum |

## Empfohlene Reihenfolge ab jetzt

1. 🧑 `fpt hwtest --destructive` an echten Laufwerken, die ohnehin gelöscht werden – größter Gewinn an Glaubwürdigkeit.
2. 🧑 [Prüfliste](PRUEFLISTE.md) an echten Rechnern und Handys durchgehen; bei Problemen die Diagnose mitschicken.
3. 🧑 Schreibschutz unter Windows von Hand bestätigen (Schattenkopien und Journal: ✅).
4. Android-App ohne Selbst-Installation (Updates über den Browser), danach Fehlalarm bei Google melden.
5. Live-Stick-Aktualisierung kleiner machen (nur den fpt-Teil tauschen) und die Go-Version im Release festlegen.
6. ✅ Groß (2.8.0): Partitionen umbauen samt Dateisystem, mit Stromausfall-Schutz, Probelauf und grafischem
   Editor; signierte Veröffentlichungen (🧑 Schlüssel einmalig einrichten).
7. ✅ 2.9.0: ZFS-RAID-Z, SMART-Datenbank je Modell, NVMe-USB-Brücken, inkrementelle Sicherung.
