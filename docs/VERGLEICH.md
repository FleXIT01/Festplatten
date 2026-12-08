# fpt im Vergleich mit professioneller Software – Stand und was noch fehlt

Stand: 2. Dezember 2026. Verglichen wird je Bereich mit den bekannten kommerziellen und freien Werkzeugen.
Legende: ★★★ hoch · ★★ mittel · ★ gering · ✅ umgesetzt · 🧑 braucht dich (Hardware, Konto, Entscheidung)

## Kurzfazit

Bei den **Funktionen** ist fpt in allen Bereichen breit aufgestellt. Hinter Profi-Software lag es vor allem bei
der **Glaubwürdigkeit**: echte Fremddaten, Hardware-Nachweise, Fehlerbehandlung. Daran wurde im Dezember 2026
gearbeitet. Gegen echte Images von Digital Corpora und CIRCL geprüft, fanden sich fünf echte Fehler, alle
behoben (siehe unten). Offen sind vor allem Dinge, die echte Hardware oder deine Entscheidung brauchen.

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

## 1. Sicher löschen
Vergleich: Blancco Drive Eraser, KillDisk Industrial, WipeDrive, BitRaser, Certus

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| Zertifikate nach **NIST SP 800-88 Rev. 2** (seit 2025) und **IEEE 2883** benennen | Blancco | ★★ | ★ |
| Zentrale: Rollen, Mandanten, dokumentierte REST-API, Weiterleitung an ERP/ITAD | Blancco Management Console | ★★ | ★★ |
| Laufwerke hinter Hardware-RAID-Controllern direkt löschen | Blancco, KillDisk | ★★ | ★★★ (ohne Hardware nicht prüfbar) |
| NVMe in USB-Gehäusen mit JMicron/ASMedia/Realtek-Brücke (SATA-Adapter gehen schon) | smartmontools | ★★ | ★★ |
| 🧑 Zertifizierung (ADISA, Common Criteria) | Blancco | ★ | kostet Geld, braucht vorher Hardware-Nachweise |

## 2. Datenrettung
Vergleich: R-Studio, UFS Explorer, DMDE, ReclaiMe, Disk Drill, PhotoRec

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ NTFS-Kompression (LZNT1), Attributlisten, Prüfung „Inhalt überschrieben?“ | alle | – | – |
| ✅ Hashlisten-Filter (NSRL) beim Retten und Carving (`--known`) | X-Ways, Autopsy | – | – |
| **Fragmentierte Dateien** beim Carving zusammensetzen | ReclaiMe, R-Studio | ★★ | ★★★ |
| Video-Reparatur mit Referenzdatei (MP4/MOV) | Disk Drill, untrunc | ★★ | ★★ |
| Weitere Carving-Typen (heute 45, PhotoRec ~480) – nur nach Bedarf | PhotoRec | ★ | ★ je Typ |
| ✅ ZFS (Einzelplatte, Spiegel, Stripe; Snapshots, gelöschte Dateien aus älteren Transaktionen) – offen: RAID-Z, native Verschlüsselung | UFS Explorer, R-Studio, Klennet ZFS Recovery | – | – |
| ReFS → F2FS | UFS Explorer, R-Studio | ★★ | ★★★ je System |
| Windows Storage Spaces, Apple Fusion Drive | R-Studio, UFS Explorer | ★ | ★★★ |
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
| Partitionen verschieben/verkleinern samt Dateisystem | GParted, MiniTool | ★★ | ★★★ |
| Inkrementelle Sicherung, Zeitplan, einzelne Dateien aus der Sicherung | Macrium, Acronis | ★★ | ★★★ |
| Eigene Formatierer für NTFS/exFAT/ext4 (heute Systemwerkzeuge, FAT32 eigen) | MiniTool | ★ | ★★★ |

## 6. Diagnose
Vergleich: Hard Disk Sentinel, CrystalDiskInfo, smartmontools

| Fehlt in fpt | Profi-Software | Nutzen | Aufwand |
|---|---|---|---|
| ✅ Monitor mit Schwellwerten, Verlaufsvergleich und E-Mail | Hard Disk Sentinel | – | – |
| SMART-Datenbank je Modell, NVMe-Fehlerprotokoll | smartmontools | ★★ | ★★ |

## 7. Live-System
| Fehlt in fpt | Nutzen | Aufwand |
|---|---|---|
| ✅ Intel VMD (NVMe auf neueren Laptops sichtbar), USB-Tethering vom Handy und USB-Netzwerkadapter, DHCP für später angesteckte Geräte, Zertifikate auf Stick (Menü 24), Secure-Boot-Status | – | – |
| WLAN im Live-System | ★ | ★★★ (Firmware-Dateien, viel größer) |
| Live-System für ARM | ★ | ★★★ |

## 8. Veröffentlichung und Pakete
| Punkt | Stand |
|---|---|
| 🧑 Repository aufräumen: Absender der Commits, Programme in Releases statt im Repository | deine Entscheidung (siehe unten) |
| 🧑 Öffentlich machen – dann sind GitHub Actions kostenlos (auch macOS) und die reproduzierbaren Builds ein Argument | deine Entscheidung |
| Code-Signatur (SignPath für Open Source kostenlos), winget, `.deb`, Homebrew | erst mit Publikum |

## Empfohlene Reihenfolge ab jetzt

1. 🧑 `fpt hwtest --destructive` an echten Laufwerken, die ohnehin gelöscht werden – größter Gewinn an Glaubwürdigkeit.
2. 🧑 Schreibschutz unter Windows von Hand bestätigen (Schattenkopien und Journal: ✅).
3. 🧑 Repository aufräumen und veröffentlichen.
4. Zertifikate nach NIST 800-88 Rev. 2 / IEEE 2883 benennen (klein).
5. VeraCrypt: Serpent, Twofish, Kaskaden, Argon2id (wartet auf Testcontainer).
6. Groß: fragmentiertes Carving, ZFS-RAID-Z, Partitionen verschieben.
