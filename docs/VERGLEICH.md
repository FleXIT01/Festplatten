# fpt im Vergleich mit professioneller Software – was fehlt noch?

Stand: 29.11.2026. Verglichen wird mit den bekannten kommerziellen und freien Werkzeugen je Bereich.
**Machbar** heißt: ohne Kauf, ohne Spezialhardware, selbst implementierbar und in VMs/mit Testdateien prüfbar.

Legende Nutzen/Aufwand: ★★★ hoch · ★★ mittel · ★ gering

**Umgesetzt (November 2026):** alle zehn Punkte der empfohlenen Reihenfolge am Ende dieser Seite – in den
Tabellen mit ✅ markiert. Einschränkung: Windows-Schattenkopien sind mit nachgebildeten Schattenkopien auf
echtem NTFS geprüft, noch nicht mit Schattenkopien eines echten Windows; Schreibschutz und Inventar unter
Windows sind nach Dokumentation umgesetzt, aber nicht auf einem echten Windows geprüft.

## 1. Sicher löschen
Vergleich: Blancco Drive Eraser, KillDisk Industrial, WipeDrive, BitRaser, Certus

| Fehlt in fpt | Profi-Software | Machbar | Nutzen | Aufwand |
|---|---|---|---|---|
| ✅ **Löschstation-Modus**: neu eingesteckte Laufwerke (Hot-Plug, Wechselrahmen) automatisch erkennen und löschen, Schachtzuordnung, viele gleichzeitig | Blancco, KillDisk Industrial | ja | ★★★ | ★★ |
| ✅ **Etiketten/Aufkleber** mit QR-Code je Laufwerk (Seriennummer, Ergebnis, Zertifikat-ID) zum Drucken | Blancco, BitRaser | ja | ★★ | ★ |
| ✅ **Rechner-Inventar** im Zertifikat (Hersteller, Modell und Seriennummer des Geräts per DMI/SMBIOS, CPU, RAM, Akku-Zustand) – wichtig für Wiederverkauf (ITAD) | Blancco, BitRaser | ja | ★★★ | ★ |
| ✅ **PDF-Zertifikat direkt** (heute HTML → Drucken als PDF), eigenes Firmenlogo/Vorlage | alle | ja | ★★ | ★★ |
| Zentrale: Rollen (nur melden / nur ansehen / verwalten), Mandanten, dokumentierte REST-API, Weiterleitung an ERP/ITAD-Systeme | Blancco Management Console | ja | ★★ | ★★ |
| Laufwerke **hinter Hardware-RAID-Controllern** direkt ansprechen (MegaRAID/HPE Smart Array Pass-Through) | Blancco, KillDisk | teilweise (ohne Hardware nicht prüfbar) | ★★ | ★★★ |
| Löschen von Smartphones/Tablets | Blancco Mobile | nein (eigenes Fachgebiet) | – | – |
| Zertifizierung (ADISA, Common Criteria, BSI) | Blancco | nein (kostet) | – | – |

## 2. Datenrettung
Vergleich: R-Studio, UFS Explorer, DMDE, ReclaiMe, Disk Drill, PhotoRec/TestDisk

| Fehlt in fpt | Profi-Software | Machbar | Nutzen | Aufwand |
|---|---|---|---|---|
| ✅ **LVM2** (Linux, und damit **Synology SHR**, viele QNAP/Netgear-NAS) – heute nur erkannt, nicht gelesen | R-Studio, UFS Explorer | ja | ★★★ | ★★ |
| ✅ **Windows-Schattenkopien (VSS)** lesen – frühere Versionen von Dateien auf NTFS | X-Ways, FTK, ShadowExplorer | ja | ★★★ | ★★ |
| ✅ **Vorschau** gefundener Dateien in der Oberfläche (Bilder, Text, PDF, Office) vor dem Wiederherstellen | alle | ja | ★★★ | ★ |
| Mehr Carving-Formate (heute ~20, PhotoRec ~480) und **eigene Signaturen** | PhotoRec, R-Studio | ja | ★★ | ★★ |
| Fragmentierte Dateien beim Carving, **Video-Reparatur** (MP4/MOV mit Referenzdatei), JPEG-Reparatur | ReclaiMe, Disk Drill, untrunc | teilweise | ★★ | ★★★ |
| Weitere Dateisysteme: **ReFS**, **ZFS** (TrueNAS), **F2FS** (Android), UFS (BSD), ReiserFS, JFS | UFS Explorer, R-Studio | ja, jeweils groß | ★★ | ★★★ |
| Windows **Storage Spaces**, Apple Fusion Drive | R-Studio, UFS Explorer | ja | ★ | ★★★ |
| Hex-Editor in der Oberfläche (heute nur Kommandozeile) | DMDE, R-Studio | ja | ★ | ★ |

## 3. Defekte Laufwerke (Hardware-nahe Rettung)
Vergleich: DeepSpar Disk Imager, PC-3000, HDDSuperClone, ddrescue

| Fehlt in fpt | Profi-Software | Machbar | Nutzen | Aufwand |
|---|---|---|---|---|
| ✅ **Dateisystem-gesteuertes Retten**: zuerst Metadaten (MFT, Inodes), dann ausgewählte Dateien/Ordner, Rest zuletzt – rettet das Wichtige, bevor die Platte ganz ausfällt | DeepSpar, HDDSuperClone | ja | ★★★ | ★★ |
| **Kopf-Abbild** (defekten Lesekopf auslassen), Hersteller-Befehle, Service-Bereich | PC-3000, DeepSpar | nein (Spezialhardware, Herstellerwissen) | – | – |
| NVMe-in-USB-Gehäuse: SMART/Löschen über **JMicron-, ASMedia-, Realtek-Brücken** | smartmontools | ja, aber ohne Hardware nur nach Spezifikation | ★★ | ★★ |

## 4. Forensik
Vergleich: FTK Imager, X-Ways Forensics, EnCase, Autopsy, Guymager

| Fehlt in fpt | Profi-Software | Machbar | Nutzen | Aufwand |
|---|---|---|---|---|
| ✅ **Software-Schreibschutz** (Laufwerk vor dem Sichern im Kernel auf „nur lesen“ setzen, im Protokoll vermerken) | Guymager, Paladin | ja | ★★ | ★ |
| **Stichwortsuche** und **Hash-Listen** (bekannte Dateien ausblenden/finden) in Images | X-Ways, Autopsy | ja | ★★ | ★★ |
| NTFS-Änderungsjournal ($UsnJrnl, $LogFile) in der Zeitachse | X-Ways, Plaso | ja | ★★ | ★★ |
| Logische Sicherung (L01/AD1, nur ausgewählte Dateien), AFF4 | FTK, EnCase | ja | ★ | ★★ |
| Auswertung (Registry, Browserverlauf, E-Mail, Chats) | X-Ways, Autopsy, Axiom | eigenes Großprojekt | ★ | ★★★ |

## 5. Klonen und Sichern
Vergleich: Acronis True Image, Macrium Reflect, Clonezilla, R-Drive Image

| Fehlt in fpt | Profi-Software | Machbar | Nutzen | Aufwand |
|---|---|---|---|---|
| ✅ **Nur belegte Bereiche** klonen/sichern (schneller, kleinere Images) | Clonezilla, Macrium, Acronis | ja (NTFS, ext, FAT, XFS, APFS-Bitmaps) | ★★★ | ★★ |
| **Auf kleinere SSD klonen** (Partitionen verkleinern/verschieben) | Macrium, Acronis | ja, aber NTFS-Verkleinern ist anspruchsvoll | ★★★ | ★★★ |
| Inkrementelle/differenzielle Sicherung, Zeitplan, einzelne Dateien aus der Sicherung holen | Macrium, Acronis, Veeam | ja | ★★ | ★★★ |
| ✅ Verschlüsselte Images (AES, LUKS2); offen: zstd-Kompression beim Erstellen | Macrium, Acronis | ja | ★★ | ★ |

## 6. Partitionieren
Vergleich: GParted, MiniTool Partition Wizard, AOMEI

| Fehlt in fpt | Profi-Software | Machbar | Nutzen | Aufwand |
|---|---|---|---|---|
| ✅ **MBR ↔ GPT ohne Datenverlust** umwandeln (z. B. für Windows 11/UEFI) | MiniTool, AOMEI, mbr2gpt | ja | ★★★ | ★ |
| Partitionen **verschieben und verkleinern** samt Dateisystem (NTFS, ext4, FAT32) | GParted, MiniTool | ja, groß | ★★ | ★★★ |
| Windows-Startreparatur (BCD neu aufbauen), GRUB-Reparatur | AOMEI, Boot-Repair | ja | ★★ | ★★ |
| Eigene Formatierer für NTFS/exFAT/ext4 (heute Systemwerkzeuge außer FAT32) | MiniTool | ja | ★ | ★★★ |

## 7. Diagnose und Überwachung
Vergleich: CrystalDiskInfo, Hard Disk Sentinel, Victoria, smartmontools

| Fehlt in fpt | Profi-Software | Machbar | Nutzen | Aufwand |
|---|---|---|---|---|
| **Dauerüberwachung** mit Verlauf (Temperatur, defekte Sektoren) und Warnung (Benachrichtigung, E-Mail) | Hard Disk Sentinel, CrystalDiskInfo | ja | ★★ | ★★ |
| SMART-Datenbank je Modell (herstellerspezifische Attribute), SAS-Fehlerlisten (Grown Defect List), NVMe-Fehlerprotokoll | smartmontools | ja | ★★ | ★★ |
| Laufwerkseinstellungen: Schreibcache, Standby-Zeit, APM/AAM | hdparm, CrystalDiskInfo | ja | ★ | ★ |

## 8. Produkt allgemein

| Fehlt in fpt | Machbar | Nutzen | Aufwand |
|---|---|---|---|
| ✅ **Live-System fernbedienen**: das Live-System startet die Oberfläche im Netz, ein QR-Code am Bildschirm öffnet sie am Handy/Laptop (statt Textmenü) | ja | ★★★ | ★★ |
| Grafisches Live-System (eigener Desktop) | ja, ISO wird ~10× größer | ★ | ★★★ |
| ✅ **Auftragsverlauf** dauerhaft (heute nur bis zum Beenden), Gesamtprotokoll aller Vorgänge | ja | ★★ | ★ |
| Weitere Sprachen (Französisch, Italienisch, Spanisch, Polnisch …) über die vorhandene Übersetzungsschicht | ja | ★ | ★ je Sprache |
| Barrierefreiheit (Bildschirmleser, reine Tastaturbedienung) prüfen | ja | ★ | ★ |
| Code-Signatur, Notarisierung, automatische Updates, Installationspakete (MSI, Homebrew, winget, .deb) | nur mit Kosten bzw. öffentlichem Repository | ★★ | – |
| Live-System für ARM | ja | ★ | ★★★ |

## Empfohlene Reihenfolge (größter Nutzen je Aufwand) – alle zehn umgesetzt

1. **MBR ↔ GPT ohne Datenverlust** – klein, häufig gebraucht (Windows 11).
2. **Rechner-Inventar im Zertifikat** + **Etiketten mit QR-Code** – klein, wichtig für Wiederverkauf.
3. **Dateivorschau** in der Oberfläche – klein, großer Komfortgewinn beim Retten.
4. **LVM2 (Synology SHR, QNAP)** – mittel, schließt eine echte Lücke bei NAS-Rettung.
5. **Dateisystem-gesteuertes Retten** defekter Platten – mittel, Profi-Merkmal.
6. **Nur belegte Bereiche klonen/sichern** – mittel, deutlich schneller.
7. **Löschstation-Modus** (Hot-Plug, viele Laufwerke) – mittel, für Löschbetriebe.
8. **Windows-Schattenkopien** – mittel, frühere Dateiversionen.
9. **Live-System per Handy fernbedienen** – mittel, macht das Live-System so bequem wie die Oberfläche.
10. Software-Schreibschutz, PDF-Zertifikate, Auftragsverlauf, verschlüsselte Images – jeweils klein.

Danach die großen Brocken nach Bedarf: auf kleinere SSD klonen, Partitionen verschieben/verkleinern,
ReFS/ZFS/F2FS, Video-Reparatur, Dauerüberwachung, ARM-Live-System.
