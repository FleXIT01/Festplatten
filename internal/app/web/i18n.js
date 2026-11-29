'use strict';
// Sprachumschaltung der Oberfläche (Deutsch/Englisch) ohne Eingriff in die Darstellung:
// angezeigte Texte werden beim Einfügen ins Dokument anhand des Wörterbuchs ersetzt.
// Ausgaben der Befehle (Protokoll eines Auftrags) bleiben deutsch.
const LANG = localStorage.getItem('fptLang') || 'de'; // Standard: Deutsch (Österreich), Englisch nur auf Wunsch
document.documentElement.lang = LANG;

const EN = {
  // Navigation, Rubriken
  'Übersicht': 'Overview', 'Aufgaben': 'Tasks', 'Verlauf': 'History', 'Aufträge': 'Jobs', 'Zertifikate': 'Certificates', 'Info & Hilfe': 'Info & help',
  'Sicher löschen': 'Secure erase', 'Datenrettung': 'Data recovery', 'Verschlüsselung': 'Encryption', 'Fallakte': 'Case file', 'RAID & NAS': 'RAID & NAS',
  'Klonen & Images': 'Clone & images', 'Partitionen': 'Partitions', 'USB & Start': 'USB & boot', 'Diagnose': 'Diagnostics', 'Netzwerk': 'Network',
  'Hersteller & Firmware': 'Vendor & firmware', '◐ Darstellung': '◐ Theme', 'Hell/Dunkel': 'Light/dark', 'fpt beenden': 'Quit fpt', 'Sprache / Language': 'Language / Sprache', '⏻ Beenden': '⏻ Quit', 'Darstellung': 'Theme', 'Beenden': 'Quit',
  // Übersicht / Laufwerk
  'Alle angeschlossenen Laufwerke. Klicken für Details und Aktionen.': 'All connected drives. Click for details and actions.',
  'Laufwerke werden gelesen …': 'Reading drives …', 'Laufwerk wird gelesen …': 'Reading drive …', 'Aktualisieren': 'Refresh',
  'Laufwerke': 'Drives', 'Gesamtkapazität': 'Total capacity', 'Gesundheit': 'Health', 'Laufende Aufträge': 'Running jobs', 'alles gut': 'all good',
  'Mit einer Image-Datei arbeiten': 'Work with an image file', 'SYSTEM · gesperrt': 'SYSTEM · locked', 'Wechseldatenträger': 'Removable',
  'Systemlaufwerk – gesperrt': 'System drive – locked', 'Keine Partitionstabelle.': 'No partition table.', 'Start': 'Start', 'Größe': 'Size',
  'Name': 'Name', 'Dateisystem': 'File system', 'Typ': 'Type', 'Dateien retten': 'Recover files', '→ reparieren': '→ repair', 'Aktionen': 'Actions',
  'Daten retten': 'Recover data', 'Sichern': 'Back up', 'Gelöschte Dateien': 'Deleted files', 'Carving': 'Carving', 'Defekte Platte sichern': 'Image failing drive',
  'Partitionen suchen': 'Find partitions', 'Image erstellen': 'Create image', 'Klonen': 'Clone', 'Tabelle sichern': 'Back up table',
  'SMART / Selbsttest': 'SMART / self-test', 'Oberflächentest': 'Surface scan', 'Benchmark': 'Benchmark', 'Firmware': 'Firmware', 'Erkennen': 'Detect',
  'Entschlüsseln': 'Decrypt', 'Opal-Status': 'Opal status', 'Löschen': 'Erase', 'Hardware-Löschung': 'Hardware erase', 'Schnell-Löschen': 'Quick erase',
  'Partitionieren': 'Partition', 'Anlegen': 'Create', 'Formatieren': 'Format', 'Neue Tabelle': 'New table', 'Fälschungstest': 'Fake-capacity test',
  'SMART wird gelesen …': 'Reading SMART …', 'Temperatur': 'Temperature', 'Betriebsstunden': 'Power-on hours', 'Einschaltvorgänge': 'Power cycles',
  'Geschrieben': 'Written', 'Neu zugewiesen': 'Reallocated', 'Schwebend': 'Pending', 'Unkorrigierbar': 'Uncorrectable', 'Attribut': 'Attribute',
  'Wert': 'Value', 'Schlechtester': 'Worst', 'Schwelle': 'Threshold', 'Rohwert': 'Raw', 'nicht verfügbar': 'not available', 'Lebensdauer': 'Life left',
  'GUT': 'GOOD', 'VORSICHT': 'WARNING', 'SCHLECHT': 'BAD', 'UNBEKANNT': 'UNKNOWN',
  // Assistent
  'Aufgabe wählen – ein Assistent führt durch die Einstellungen.': 'Choose a task – a wizard guides you through the settings.',
  'Unbekannte Aufgabe': 'Unknown task', 'Zusammenfassung': 'Summary', 'Ausführen …': 'Run …', 'Ausführen': 'Run', 'Abbrechen': 'Cancel',
  'Achtung: Diese Aktion verändert bzw. löscht Daten unwiderruflich.': 'Warning: this action changes or erases data irreversibly.',
  '(optional)': '(optional)', '– bitte wählen –': '– please choose –', '+ Laufwerk hinzufügen': '+ Add drive', 'Datei hinzufügen…': 'Add file…',
  'Auswählen…': 'Browse…', 'Datei…': 'File…', 'Alle Daten auf dem Ziel gehen unwiderruflich verloren.': 'All data on the target will be lost irreversibly.',
  'Ziel': 'Target', 'Modell': 'Model', 'Seriennummer': 'Serial number', 'Zum Bestätigen': 'To confirm, type', 'eintippen:': ':',
  'Noch keine Mitglieder – in der richtigen Reihenfolge hinzufügen, falls bekannt.': 'No members yet – add them in the correct order if known.',
  // Dateiauswahl
  'Datei öffnen': 'Open file', 'Ordner wählen': 'Choose folder', 'Datei oder Ordner wählen': 'Choose file or folder', 'Speichern unter': 'Save as',
  'Auswählen': 'Select', 'Diesen Ordner wählen': 'Choose this folder', 'Speichern': 'Save', '↑ Übergeordnet': '↑ Up', 'leer': 'empty', 'Dateiname': 'File name',
  'Ordner wählen …': 'Choose folder …',
  // Aufträge
  'Laufende und abgeschlossene Vorgänge dieser Sitzung.': 'Running and finished jobs of this session.', 'Noch keine Aufträge.': 'No jobs yet.',
  'läuft': 'running', 'läuft …': 'running …', 'fertig': 'done', 'Fehler': 'Error', '✔ abgeschlossen': '✔ finished', '✖ Fehler': '✖ Error',
  'abgeschlossen': 'finished', 'beendet mit Fehler': 'ended with error', '← Aufträge': '← Jobs', 'Aus Liste entfernen': 'Remove from list', 'Ausgabe': 'Output',
  'Vorgang abbrechen? Löschen und Rettung lassen sich später fortsetzen.': 'Cancel the job? Erasing and recovery can be resumed later.',
  'Gefundene Dateien': 'Files found', 'gelöscht': 'deleted', 'nur gelöschte': 'deleted only', 'gelöscht, gute Chance': 'deleted, good chance',
  'nur vorhandene': 'existing only', 'alle': 'all', 'Alle sichtbaren wählen': 'Select all visible', 'Auswahl leeren': 'Clear selection',
  'Wiederherstellen …': 'Recover …', 'Pfad': 'Path', 'Geändert': 'Modified', 'Chance': 'Chance', 'Keine Treffer': 'No matches', 'gut': 'good',
  'teilweise überschrieben': 'partly overwritten', 'unbekannt': 'unknown', 'vorhanden': 'existing', 'Suchen (Pfad oder Name) …': 'Search (path or name) …',
  'Bitte einen Zielordner auf einem anderen Laufwerk wählen.': 'Please choose a target folder on a different drive.',
  // Zertifikate
  'Keine Zertifikate in diesem Ordner. Sie entstehen beim sicheren Löschen.': 'No certificates in this folder. They are created by secure erasing.',
  'Datum': 'Date', 'Gerät': 'Device', 'Verfahren': 'Method', 'Ergebnis': 'Result', 'Signatur': 'Signature', 'Anzeigen / Drucken': 'View / print',
  'gültig': 'valid', 'ungültig': 'invalid', 'ERFOLGREICH': 'SUCCESSFUL', 'FEHLGESCHLAGEN': 'FAILED',
  // Info
  'Diese Sitzung': 'This session', 'Rechner': 'Computer', 'System': 'System', 'Rechte': 'Privileges', 'Administrator/Root': 'Administrator/root',
  'eingeschränkt': 'limited', 'Rettungsziel': 'Recovery target', 'Bootbausteine': 'Boot components', 'Sicherheit': 'Security',
  'Das Systemlaufwerk ist gegen Schreiben gesperrt.': 'The system drive is write-protected.',
  'Zerstörerische Aktionen verlangen das Eintippen von „LÖSCHEN“.': 'Destructive actions require typing “LÖSCHEN” (erase).',
  'Rettungsfunktionen lesen nur von der Quelle.': 'Recovery functions only read from the source.',
  'Kennwörter werden nicht in Befehlszeilen übergeben.': 'Passwords are never passed on command lines.',
  'Die Oberfläche ist nur von diesem Rechner aus erreichbar.': 'The interface is only reachable from this computer.',
  'Tipps': 'Tips', 'Gelöschte Dateien nie auf dasselbe Laufwerk retten.': 'Never recover deleted files onto the same drive.',
  'Defekte Platten zuerst als Image sichern („Defektes Laufwerk sichern“), dann am Image arbeiten.': 'Image failing drives first (“Image failing drive”), then work on the image.',
  'SSDs: Hardware-Löschung (Sanitize) ist schneller und gründlicher als Überschreiben.': 'SSDs: hardware erase (sanitize) is faster and more thorough than overwriting.',
  'Schritt-für-Schritt-Anleitung und Handbuch: siehe „Erste Schritte“.': 'Step-by-step guide and manual: see “Getting started”.',
  'Kommandozeile': 'Command line', 'Jeder Assistent zeigt den entsprechenden Befehl – für Skripte und Wiederholung. Alle Befehle:': 'Every wizard shows the matching command – for scripts and repetition. All commands:',
  'Erste Schritte': 'Getting started', 'Aufgabe wählen': 'Choose a task', 'Assistent ausfüllen': 'Fill in the wizard', 'Fortschritt': 'Progress',
  ': alle Laufwerke mit Größe und Gesundheit – ein Klick zeigt Details und Aktionen.': ': all drives with size and health – a click shows details and actions.',
  '(links), z. B. „Sicher löschen“ oder „Datenrettung“.': '(left), e.g. “Secure erase” or “Data recovery”.',
  '– rechts steht, was passieren wird; „Ausführen“ startet.': '– the right side shows what will happen; “Run” starts it.',
  'unter „Aufträge“; fpt meldet, wenn etwas fertig ist.': 'under “Jobs”; fpt notifies you when something is done.',
  'Anleitung öffnen': 'Open guide', 'Handbuch': 'Manual', 'Einrichten': 'Set up', 'Schließen': 'Close', 'Sprache': 'Language',
  'Verknüpfung im Startmenü und auf dem Desktop anlegen': 'Create Start menu and desktop shortcuts',
  'Eintrag „Festplatten-Toolkit“ im Anwendungsmenü anlegen': 'Add “Festplatten-Toolkit” to the application menu',
  '– danach startet fpt per Klick, ohne Terminal.': '– then fpt starts with a click, without a terminal.',
  '„Festplatten-Toolkit.app“ in den Ordner „Programme“ ziehen – dann startet fpt per Klick aus dem Launchpad.': 'Drag “Festplatten-Toolkit.app” into the Applications folder – then fpt starts from Launchpad with a click.',
  '– sicher löschen, retten, entschlüsseln, klonen, diagnostizieren. Freie Software unter der Apache-Lizenz 2.0.': '– secure erase, recover, decrypt, clone, diagnose. Free software under the Apache License 2.0.',
  'fpt wurde beendet. Dieses Fenster kann geschlossen werden.': 'fpt has quit. You can close this window.', 'Seite nicht gefunden': 'Page not found',
  'fpt läuft ohne Administrator-/Root-Rechte – Laufwerke können nicht gelesen oder geschrieben werden. Unter Windows „Als Administrator ausführen“, sonst mit': 'fpt runs without administrator/root privileges – drives cannot be read or written. On Windows use “Run as administrator”, otherwise start with',
  'starten.': '.', 'Aktive Fallakte:': 'Active case file:', '– alle Aufträge werden dort protokolliert.': '– all jobs are logged there.',
  'Systemlaufwerk – aus Sicherheitsgründen gesperrt.': 'System drive – locked for safety.',
  'Keine Fallakte aktiv – zuerst „Fallakte anlegen“ oder „Fallakte öffnen“.': 'No case file active – first “Create case file” or “Open case file”.',
  // Felder (allgemein)
  'Bearbeiter': 'Examiner', 'Kunde / Auftrag': 'Customer / order', 'Inventarnummer': 'Asset tag', 'Laufwerk': 'Drive', 'Verifikation': 'Verification',
  'Zertifikatsordner': 'Certificate folder', 'Quelle': 'Source', 'Zielordner': 'Target folder', 'Datei': 'File', 'Modus': 'Mode', 'Benutzer': 'User',
  'Beschreibung': 'Description', 'Notizen': 'Notes', 'Titel': 'Title', 'Organisation': 'Organization', 'Zustand': 'Condition', 'Text': 'Text',
  'Anlass': 'Reason', 'Medienart': 'Media type', 'Selbsttest': 'Self-test', 'Partitionsnummer': 'Partition number', 'Wiederholungen': 'Retries',
  'ja': 'yes', 'nein': 'no', 'keine': 'none', 'letzter Durchgang': 'last pass', 'alle Durchgänge': 'all passes', 'Stichprobe 10 %': 'sample 10 %',
  // Aufgaben: Sicher löschen
  'Laufwerk sicher löschen': 'Securely erase drive', 'Überschreiben nach Standard, Verifikation und signiertes Zertifikat.': 'Overwrite per standard, verification and signed certificate.',
  'Versteckte Bereiche (HPA) vorher entfernen': 'Remove hidden areas (HPA) first', 'Bei SSD zuerst Hardware-Löschung (Sanitize)': 'For SSDs, hardware erase (sanitize) first',
  'Hardware-Löschung (SSD/NVMe)': 'Hardware erase (SSD/NVMe)', 'Sanitize, Secure Erase, Crypto Erase per Laufwerks-Firmware.': 'Sanitize, Secure Erase, Crypto Erase via drive firmware.',
  '„Frozen“-Zustand aufheben (Linux)': 'Lift “frozen” state (Linux)', 'automatisch (bestes verfügbares)': 'automatic (best available)', 'TRIM (nur Freigabe)': 'TRIM (release only)',
  'Physische Vernichtung dokumentieren': 'Document physical destruction',
  'Signiertes Zertifikat nach DIN 66399 für Schreddern, Degaussen, Bohren – mit Fotos und Zeugen.': 'Signed DIN 66399 certificate for shredding, degaussing, drilling – with photos and witnesses.',
  'Datenträger (falls noch angeschlossen – sonst leer lassen)': 'Medium (if still connected – otherwise leave empty)', 'DIN 66399 Sicherheitsstufe': 'DIN 66399 security level',
  'Erreichte Partikelgröße': 'Particle size achieved', 'Vernichtungsgerät': 'Destruction device', 'Dienstleister': 'Service provider', 'Zeuge (Vier-Augen-Prinzip)': 'Witness (four-eyes principle)',
  'Foto der Vernichtung': 'Photo of destruction', 'Vorheriges Löschzertifikat (.json)': 'Previous erase certificate (.json)', 'keine Angabe': 'not specified',
  'Festplatte (HDD)': 'Hard disk (HDD)', 'SSD / NVMe': 'SSD / NVMe', 'USB-Stick': 'USB stick', 'Speicherkarte': 'Memory card', 'Band / Diskette': 'Tape / floppy', 'CD/DVD/Blu-ray': 'CD/DVD/Blu-ray',
  'Zerkleinern (Schreddern)': 'Shredding', 'Entmagnetisieren (nur HDD/Band)': 'Degaussing (HDD/tape only)', 'Verformen/Lochen': 'Crushing/punching', 'Durchbohren': 'Drilling', 'Verbrennen/Einschmelzen': 'Incineration/melting',
  'Löschfähigkeiten anzeigen': 'Show erase capabilities', 'Welche Hardware-Löschverfahren das Laufwerk kann.': 'Which hardware erase methods the drive supports.',
  'Nur Partitionstabellen und Dateisystem-Signaturen entfernen.': 'Only remove partition tables and file system signatures.', 'Versteckte Bereiche (HPA/DCO)': 'Hidden areas (HPA/DCO)',
  'Prüfen und optional entfernen.': 'Check and optionally remove.', 'HPA entfernen': 'Remove HPA', 'Dateien/Ordner sicher löschen': 'Securely delete files/folders',
  'Inhalt, Namen und Reste überschreiben.': 'Overwrite content, names and remnants.', 'Datei oder Ordner': 'File or folder', 'Verifizieren': 'Verify',
  'Freien Speicher überschreiben': 'Overwrite free space', 'Reste bereits gelöschter Dateien beseitigen.': 'Remove remnants of already deleted files.',
  'Laufwerk/Ordner': 'Drive/folder', 'Zufallsdaten statt Nullen': 'Random data instead of zeros',
  // Datenrettung
  'Gelöschte Dateien suchen': 'Find deleted files', 'NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, HFS+, APFS – Ergebnisse auswählen und retten.': 'NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, HFS+, APFS – select and recover results.',
  'Laufwerk, Partition oder Image': 'Drive, partition or image', 'Auch vorhandene Dateien anzeigen (komplette Kopie möglich)': 'Also show existing files (full copy possible)',
  'Namensfilter': 'Name filter', 'z. B. *.jpg': 'e.g. *.jpg', 'Kennwort (nur bei FileVault/BitLocker/LUKS)': 'Password (FileVault/BitLocker/LUKS only)',
  'Weitere Mitglieder (btrfs-RAID, optional)': 'Further members (btrfs RAID, optional)', 'Dateien per Signatur suchen': 'Find files by signature',
  'Fotos, Videos, Dokumente ohne Dateisystem finden (Carving).': 'Find photos, videos, documents without a file system (carving).', 'Dateitypen': 'File types',
  'Bilder': 'Images', 'Videos': 'Videos', 'Audio': 'Audio', 'Dokumente': 'Documents', 'Office': 'Office', 'Kamera-RAW': 'Camera RAW',
  'Defektes Laufwerk sichern': 'Image failing drive', 'Schonendes Image mit Fehlerumgehung, fortsetzbar (Mapdatei).': 'Gentle imaging that skips errors, resumable (map file).',
  'Defektes Laufwerk': 'Failing drive', 'Ziel-Image': 'Target image', 'Direktmodus (ATA/NVMe, kurze Timeouts) – empfohlen für sterbende Platten': 'Direct mode (ATA/NVMe, short timeouts) – recommended for dying drives',
  'Langsame Bereiche zunächst überspringen (ms, 0 = aus)': 'Skip slow areas at first (ms, 0 = off)', 'Hängt das Laufwerk: automatisch wiederbeleben': 'If the drive hangs: revive automatically',
  'USB-Port am Hub aus-/einschalten (Linux)': 'Power-cycle the USB hub port (Linux)', 'abmelden und neu erkennen (Linux)': 'detach and re-detect (Linux)',
  'eigener Befehl (Relais, smarte Steckdose)': 'custom command (relay, smart plug)', 'Befehl ({state} = off/on)': 'Command ({state} = off/on)',
  'Verlorene Partitionen suchen': 'Find lost partitions', 'Auch über Sicherungs-Bootsektoren; optional neue Tabelle schreiben.': 'Also via backup boot sectors; optionally write a new table.',
  'Tiefensuche (ganzes Laufwerk)': 'Deep scan (whole drive)', 'Gefundene Partitionen schreiben': 'Write found partitions', 'nein, nur anzeigen': 'no, only show',
  'als GPT': 'as GPT', 'als MBR': 'as MBR', 'GPT reparieren': 'Repair GPT', 'Aus der Sicherungskopie; Sicherung ans Laufwerksende (nach Klonen).': 'From the backup copy; move backup to the drive end (after cloning).',
  'Bootsektor reparieren': 'Repair boot sector', 'NTFS/FAT32/exFAT aus der Sicherung.': 'NTFS/FAT32/exFAT from the backup.',
  // Verschlüsselung
  'Verschlüsselung erkennen': 'Detect encryption', 'BitLocker, LUKS, FileVault: Art und Schutzarten.': 'BitLocker, LUKS, FileVault: type and protectors.',
  'Laufwerk oder Image': 'Drive or image', 'Entschlüsseln (BitLocker/LUKS/FileVault)': 'Decrypt (BitLocker/LUKS/FileVault)',
  'Kennwort oder Wiederherstellungsschlüssel prüfen, optional entschlüsseltes Image.': 'Check password or recovery key, optionally write a decrypted image.',
  'Kennwort / Wiederherstellungsschlüssel': 'Password / recovery key', 'oder .BEK-Schlüsseldatei': 'or .BEK key file', 'Partition (leer = automatisch)': 'Partition (empty = automatic)',
  'Entschlüsseltes Image (leer = nur prüfen)': 'Decrypted image (empty = check only)', 'Selbstverschlüsselnde SSD (Opal)': 'Self-encrypting SSD (Opal)',
  'Status: gesperrt? Shadow-MBR? Profil.': 'Status: locked? Shadow MBR? Profile.', 'Opal-SSD entsperren': 'Unlock Opal SSD',
  'Mit Kennwort bis zum nächsten Ausschalten entsperren.': 'Unlock with password until next power-off.', 'Opal-Kennwort': 'Opal password', 'Sperrbereiche': 'Locking ranges',
  'Opal-Werksreset (PSID)': 'Opal factory reset (PSID)', 'Gesperrtes Laufwerk ohne Kennwort: alle Daten werden kryptografisch gelöscht.': 'Locked drive without password: all data is cryptographically erased.',
  'PSID vom Etikett (32 Zeichen)': 'PSID from the label (32 characters)',
  // RAID, Klonen, Images
  'RAID-Parameter ermitteln': 'Determine RAID parameters', 'Ebene, Chunk, Layout, Reihenfolge – auch ohne Metadaten und mit fehlender Platte.': 'Level, chunk, layout, order – even without metadata and with a missing disk.',
  'Mitglieder (Laufwerke oder Images)': 'Members (drives or images)', 'Nur Ebenen': 'Levels only', 'RAID als Image zusammensetzen': 'Assemble RAID as image',
  'Zusammengesetzten Verbund als Image speichern (danach normal retten).': 'Save the assembled array as an image (then recover as usual).', 'RAID-Angabe': 'RAID specification',
  'Laufwerk klonen': 'Clone drive', '1:1-Kopie mit SHA-256-Verifikation.': '1:1 copy with SHA-256 verification.', 'Ziel (wird überschrieben)': 'Target (will be overwritten)',
  'Lesefehler überspringen': 'Skip read errors', 'Image erstellen / konvertieren': 'Create / convert image', 'Komprimiert (.img.gz), roh (.img) oder als VHD für Windows/Hyper-V.': 'Compressed (.img.gz), raw (.img) or as VHD for Windows/Hyper-V.',
  'Quelle (auch VHDX, VMDK, QCOW2, E01, Ex01, DMG …)': 'Source (also VHDX, VMDK, QCOW2, E01, Ex01, DMG …)', 'Ziel-Datei': 'Target file', 'VHD mit fester Größe': 'Fixed-size VHD',
  'Forensische Sicherung (E01)': 'Forensic acquisition (E01)', 'EnCase-kompatibles Abbild mit Fallangaben, MD5 und SHA-1 – lesbar in EnCase, X-Ways, FTK, Autopsy.': 'EnCase-compatible image with case details, MD5 and SHA-1 – readable in EnCase, X-Ways, FTK, Autopsy.',
  'Beweismittel (Laufwerk oder Image)': 'Evidence (drive or image)', 'Ziel (.E01, auf einem ANDEREN Laufwerk)': 'Target (.E01, on a DIFFERENT drive)', 'Aktenzeichen / Fallnummer': 'Case number',
  'Beweismittelnummer': 'Evidence number', 'z. B. USB-Stick, blau, 32 GB': 'e.g. USB stick, blue, 32 GB', 'Segmentgröße': 'Segment size', '1,4 GiB (Standard)': '1.4 GiB (default)',
  'eine Datei': 'single file', 'Lesefehler überspringen (unlesbare Bereiche werden im Abbild vermerkt)': 'Skip read errors (unreadable areas are recorded in the image)',
  'Image zurückspielen': 'Restore image', 'Image auf ein Laufwerk schreiben, mit Verifikation.': 'Write an image to a drive, with verification.', 'Image-Datei': 'Image file', 'Ziel-Laufwerk': 'Target drive',
  'Image prüfen': 'Verify image', 'Prüfsumme gegen die Metadaten bzw. die im E01 gespeicherten Hashwerte kontrollieren.': 'Check the checksum against the metadata or the hashes stored in the E01.',
  // Fallakte
  'Fallakte anlegen': 'Create case file', 'Ordner mit fälschungssicherem Protokoll (Hash-Kette) – danach werden alle Aufträge darin vermerkt.': 'Folder with a tamper-evident log (hash chain) – all jobs are then recorded in it.',
  'Ordner der Fallakte': 'Case file folder', 'Fallakte öffnen': 'Open case file', 'Vorhandene Fallakte prüfen und aktivieren.': 'Verify and activate an existing case file.',
  'Beweismittel erfassen': 'Register evidence', 'Nummer, Beschreibung, Seriennummer, Zustand.': 'Number, description, serial number, condition.', 'USB-Stick, blau, 32 GB': 'USB stick, blue, 32 GB',
  'versiegelt, unbeschädigt': 'sealed, undamaged', 'Übergabe protokollieren': 'Log handover', 'Wer hat das Beweismittel wann an wen gegeben (Chain of Custody).': 'Who handed the evidence to whom and when (chain of custody).',
  'Übergeben von': 'Handed over by', 'Übergeben an': 'Handed over to', 'Vermerk': 'Note', 'Freier Eintrag ins Protokoll.': 'Free-text log entry.',
  'Prüfen und Bericht': 'Verify and report', 'Hash-Kette prüfen und druckbaren Bericht (bericht.html) erzeugen.': 'Verify the hash chain and create a printable report (bericht.html).',
  'Zeitachse erstellen': 'Create timeline', 'Alle Zeitstempel (geändert, Zugriff, Metadaten, erstellt) als CSV und Bodyfile für mactime/Autopsy/Plaso.': 'All timestamps (modified, accessed, changed, born) as CSV and bodyfile for mactime/Autopsy/Plaso.',
  'Fallakte abschließen': 'Close case file', 'Letzter Eintrag und digitale Signatur – danach unveränderlich.': 'Final entry and digital signature – immutable afterwards.',
  // Partitionen, USB
  'Neue Partitionstabelle': 'New partition table', 'GPT oder MBR – vorhandene Partitionen gehen verloren.': 'GPT or MBR – existing partitions are lost.', 'GPT (empfohlen)': 'GPT (recommended)',
  'MBR (alt, max. 2 TB)': 'MBR (legacy, max. 2 TB)', 'Partition anlegen': 'Create partition', 'Im freien Bereich, optional gleich formatieren.': 'In free space, optionally format right away.',
  'Größe (leer = gesamter freier Platz)': 'Size (empty = all free space)', 'nicht formatieren': 'do not format', 'Partition löschen': 'Delete partition', 'Partition formatieren': 'Format partition',
  'Partitionstabelle sichern': 'Back up partition table', 'Partitionstabelle wiederherstellen': 'Restore partition table', 'Sicherung (.json)': 'Backup (.json)',
  'Windows-Installationsstick': 'Windows install stick', 'Aus einem Windows-ISO: UEFI (Secure Boot) und BIOS, große install.wim wird geteilt.': 'From a Windows ISO: UEFI (Secure Boot) and BIOS, large install.wim is split.',
  'Windows-ISO': 'Windows ISO', 'ISO/Image auf Stick schreiben': 'Write ISO/image to stick', 'Linux-ISOs, fpt-Live usw. – verifiziert.': 'Linux ISOs, fpt live etc. – verified.', 'ISO/IMG-Datei': 'ISO/IMG file',
  'Multiboot-Stick': 'Multiboot stick', 'Viele ISOs auf einem Stick, Menü automatisch (BIOS, UEFI, Secure Boot).': 'Many ISOs on one stick, automatic menu (BIOS, UEFI, Secure Boot).',
  'ISO-Dateien gleich mitkopieren': 'Copy ISO files right away', 'fpt-Werkzeugstick': 'fpt tool stick', 'Stick formatieren und fpt für alle Systeme draufkopieren.': 'Format the stick and copy fpt for all systems onto it.',
  // Diagnose, Netz, Hersteller
  'Gesundheit / SMART': 'Health / SMART', 'Zustand, Werte, Selbsttest starten.': 'Status, values, start a self-test.', 'keiner – nur anzeigen': 'none – only show', 'kurz (ca. 2 min)': 'short (about 2 min)',
  'lang (Stunden)': 'long (hours)', 'laufenden Test abbrechen': 'abort running test', 'Latenzen, defekte Bereiche, Auffrischen.': 'Latencies, bad areas, refreshing.', 'Lesen (sicher)': 'Read (safe)',
  'Verify (Firmware)': 'Verify (firmware)', 'Auffrischen (liest und schreibt gleiche Daten)': 'Refresh (reads and rewrites the same data)', 'Defekte Sektoren neu zuweisen lassen': 'Have bad sectors reallocated',
  'Schreibtest (LÖSCHT ALLES)': 'Write test (ERASES EVERYTHING)', 'Direktmodus (ATA/NVMe)': 'Direct mode (ATA/NVMe)', 'Geschwindigkeit messen': 'Measure speed',
  'Sequentiell, 4K zufällig, IOPS, Zugriffszeit.': 'Sequential, 4K random, IOPS, access time.', 'Laufwerk oder Ordner': 'Drive or folder', 'Hardware-Prüfung (Protokoll)': 'Hardware check (report)',
  'Alle Laufwerksfunktionen testen und Prüfprotokoll schreiben – hilft, fpt auf weiterer Hardware zu bestätigen.': 'Test all drive functions and write a report – helps confirm fpt on more hardware.',
  'Auch schreibende Tests (LÖSCHT das Laufwerk: Schreiben, HPA, Hardware-Löschung)': 'Also write tests (ERASES the drive: writing, HPA, hardware erase)',
  'Mit schreibenden Tests: jedes Hardware-Löschverfahren prüfen': 'With write tests: check every hardware erase method', 'Ordner für das Protokoll': 'Report folder',
  'Fälschungstest USB/SD': 'Fake-capacity test USB/SD', 'Echte Kapazität prüfen (schnell und datenerhaltend).': 'Check real capacity (fast, keeps data).', 'Stick/Karte': 'Stick/card',
  'Laufwerksdetails': 'Drive details', 'Identify, HPA/DCO, Löschfähigkeiten, Partitionen.': 'Identify, HPA/DCO, erase capabilities, partitions.',
  'Laufwerke im Netz freigeben': 'Share drives on the network', 'Nur lesend, TLS-verschlüsselt – Rettung von einem anderen Rechner. Läuft bis „Abbrechen“.': 'Read-only, TLS-encrypted – recovery from another computer. Runs until “Cancel”.',
  'Laufwerk (leer = alle)': 'Drive (empty = all)', 'Adresse:Port': 'Address:port', 'Entferntes Laufwerk sichern': 'Image a remote drive',
  'Freigabe eines anderen Rechners als Image retten.': 'Save another computer’s shared drive as an image.', 'Adresse aus „fpt serve“': 'Address from “fpt serve”', 'Zugangsschlüssel (Token)': 'Access key (token)',
  'Firmware-Stand, Slots, passende Hersteller-Werkzeuge.': 'Firmware version, slots, matching vendor tools.', 'Firmware-Update': 'Firmware update',
  'Nur mit offiziellem Image des Herstellers!': 'Only with the vendor’s official image!', 'Firmware-Datei': 'Firmware file', 'Sofort aktivieren': 'Activate immediately',
  'Einrichten (Startmenü/Verknüpfung)': 'Set up (Start menu/shortcut)',
  'Zentrale für Flottenlöschung': 'Central server for fleet erasure', 'Sammelt Löschzertifikate vieler Rechner (geprüft, Übersicht mit Filtern, CSV, Sammelbericht je Kunde) und startet Rechner per Netzwerk zum automatischen Löschen – auch mit Secure Boot.': 'Collects erase certificates from many computers (verified, overview with filters, CSV, collective report per customer) and network-boots computers for automatic erasure – also with Secure Boot.',
  'MBR ↔ GPT umwandeln': 'Convert MBR ↔ GPT', 'Tabellenart wechseln, ohne Daten zu verlieren (z. B. GPT für Windows 11/UEFI). Vorher wird die alte Tabelle gesichert.': 'Change the table type without losing data (e.g. GPT for Windows 11/UEFI). The old table is backed up first.',
  'Umwandeln in': 'Convert to', 'GPT (UEFI, über 2 TB)': 'GPT (UEFI, over 2 TB)', 'MBR (BIOS, ältere Systeme)': 'MBR (BIOS, older systems)', 'Nur prüfen (nichts schreiben)': 'Check only (write nothing)',
  'Rechnerdaten ins Zertifikat (Laufwerk ist in diesem Rechner eingebaut)': 'Computer details in the certificate (drive is built into this computer)', 'Etikett mit QR-Code erzeugen': 'Create a label with QR code',
  'Rechner-Inventar': 'Computer inventory', 'Hersteller, Modell, Seriennummer, Prozessor, Arbeitsspeicher und Akku-Zustand dieses Rechners.': 'Vendor, model, serial number, processor, memory and battery health of this computer.',
  'Etiketten drucken': 'Print labels', 'Etiketten mit QR-Code für gelöschte Laufwerke – aus den Löschzertifikaten (A4-Bogen oder Etikettendrucker).': 'Labels with QR code for erased drives – from the erase certificates (A4 sheet or label printer).',
  'Löschzertifikate (.json)': 'Erase certificates (.json)', 'Format': 'Format', 'A4-Bogen, 3 × 8 Etiketten 70 × 37 mm': 'A4 sheet, 3 × 8 labels 70 × 37 mm', 'Etikettendrucker 62 × 29 mm': 'Label printer 62 × 29 mm', 'Etikettendatei': 'Label file',
  'Vorschau': 'Preview', 'Vorschau wird geladen …': 'Loading preview …', 'Vorschau nicht möglich': 'Preview not possible', 'Schließen': 'Close',
  'Keine Bild-, Text- oder Medienvorschau möglich – Anfang der Datei (Hex):': 'No image, text or media preview possible – start of the file (hex):',
  'LVM-Volumes anzeigen (Synology SHR, QNAP, Linux)': 'Show LVM volumes (Synology SHR, QNAP, Linux)', 'Logische Volumes aus allen PVs der Gruppe zusammensetzen. Danach als Quelle „lvm:PV1+PV2#VOLUME“ in jedem Assistenten verwenden (Feld „Datei…“ bzw. eintippen).': 'Assemble logical volumes from all PVs of the group. Then use “lvm:PV1+PV2#VOLUME” as the source in any wizard (type it in).',
  'Physische Volumes (Partitionen, Images oder raid:…-Angabe)': 'Physical volumes (partitions, images or raid:… spec)',
  'Zuerst Dateisystem-Metadaten und belegte Daten retten (empfohlen)': 'Rescue file system metadata and used data first (recommended)',
  'Nur belegte Bereiche (viel schneller; NTFS, ext, FAT, exFAT)': 'Used areas only (much faster; NTFS, ext, FAT, exFAT)',
  'Löschstation': 'Erase station', 'Jedes neu angeschlossene Laufwerk (Wechselrahmen, Dock, USB) wird automatisch gelöscht – mit Zertifikat und Etikett. Vorhandene Laufwerke bleiben unberührt; läuft, bis der Auftrag abgebrochen wird.': 'Every newly connected drive (hot-swap bay, dock, USB) is erased automatically – with certificate and label. Existing drives are left alone; runs until the job is cancelled.',
  'Wartezeit nach dem Anschließen (s) – entfernen bricht ab': 'Wait after connecting (s) – removing cancels',
  'Frühere Versionen (Schattenkopien)': 'Previous versions (shadow copies)', 'Windows-Schattenkopien eines NTFS-Laufwerks auflisten. Danach als Quelle „vss:LAUFWERK#Nr“ in „Gelöschte Dateien suchen“ verwenden (Feld „Datei…“ bzw. eintippen).': 'List the Windows shadow copies of an NTFS drive. Then use “vss:DRIVE#No” as the source in “Find deleted files” (type it in).',
  'NTFS-Laufwerk, Partition oder Image': 'NTFS drive, partition or image',
  'Laufende und abgeschlossene Vorgänge – frühere Aufträge bleiben im Verlauf (letzte 200).': 'Running and finished operations – earlier jobs stay in the history (last 200).', 'aus einer früheren Sitzung': 'from an earlier session',
  'Laufwerk vorher schreibschützen (forensisch)': 'Write-protect the drive first (forensic)',
  'Komprimiert (.img.gz), roh (.img), verschlüsselt (.luks) oder als VHD für Windows/Hyper-V.': 'Compressed (.img.gz), raw (.img), encrypted (.luks) or as VHD for Windows/Hyper-V.',
  'Verschlüsseln (LUKS2, AES-256 – unter Linux auch mit cryptsetup lesbar)': 'Encrypt (LUKS2, AES-256 – also readable with cryptsetup on Linux)',
  'Kennwort für das Image (mindestens 8 Zeichen – ohne Kennwort keine Wiederherstellung!)': 'Password for the image (at least 8 characters – without it there is no way to restore!)',
  'Kennwort (nur bei verschlüsselten Images)': 'Password (encrypted images only)',
  'Schreibschutz': 'Write protection',
  'Laufwerk per Software schreibschützen, bevor es untersucht oder gesichert wird (Linux, Windows) – ersetzt keinen Hardware-Writeblocker.': 'Write-protect a drive in software before examining or imaging it (Linux, Windows) – no substitute for a hardware write blocker.',
  'Aktion': 'Action', 'Schreibschutz setzen': 'Enable write protection', 'Schreibschutz aufheben': 'Remove write protection', 'Status anzeigen': 'Show status',
  'Mehrfachdurchgänge auch auf SSD/USB-Stick (bringt keinen Gewinn, verschleißt den Flash-Speicher)': 'Multiple passes on SSD/USB stick too (no benefit, wears out the flash memory)',
  'Krypto-Löschung (LUKS, BitLocker)': 'Crypto erase (LUKS, BitLocker)',
  'Verschlüsselte Laufwerke in Sekunden löschen: Die Schlüsselbereiche werden vernichtet, der Rest ist danach nur noch Zufall – auch mit Kennwort oder Wiederherstellungsschlüssel.': 'Erase encrypted drives in seconds: the key areas are destroyed, the rest is only noise afterwards – even with the password or recovery key.',
  'Partition (Nummer, leer = ganzes Laufwerk)': 'Partition (number, empty = whole drive)', 'z. B. 3': 'e.g. 3',
  'Automatisch – passend zur Laufwerksart (empfohlen)': 'Automatic – suited to the drive type (recommended)',
  'Festplatte: überschreiben. SSD, NVMe, Hybridplatte: Firmware-Löschung inkl. Reservebereiche mit Markerkontrolle, sonst einmal überschreiben + TRIM. USB-Stick/Speicherkarte: einmal überschreiben, vollständig prüfen, TRIM.': 'Hard disk: overwrite. SSD, NVMe, hybrid disk: firmware erase including spare areas with marker check, otherwise overwrite once + TRIM. USB stick/memory card: overwrite once, verify fully, TRIM.',
  'Tiefensuche: formatierte/verlorene Dateisysteme im ganzen Laufwerk finden (langsam)': 'Deep scan: find formatted/lost file systems across the whole drive (slow)',
  'Bilder/Videos reparieren': 'Repair images/videos',
  'Abgeschnittene oder beschädigte Aufnahmen wieder öffenbar machen (JPEG, PNG, MP4) – häufig nach Datenrettung.': 'Make truncated or damaged media openable again (JPEG, PNG, MP4) – common after data recovery.',
  'Datei oder Ordner mit geretteten Medien': 'File or folder with recovered media',
  'Zielordner für reparierte Dateien': 'Target folder for repaired files',
  'Gute Chance wählen': 'Select good chance', 'Miniaturen': 'Thumbnails', 'Liste': 'List', 'alle Typen': 'all types', 'jede Größe': 'any size',
  'ab 10 KB': 'from 10 KB', 'ab 100 KB': 'from 100 KB', 'ab 1 MB': 'from 1 MB', 'ab 10 MB': 'from 10 MB',
  'Bilder': 'Images', 'Video': 'Video', 'Audio': 'Audio', 'Dokumente': 'Documents', 'Archive': 'Archives', 'Sonstige': 'Other',
  'Keine Bilder unter den Treffern': 'No images among the results',
  'unverändert': 'unchanged', 'repariert': 'repaired',
  'Smartphone: Infos': 'Smartphone: info', 'Angeschlossene Handys erkennen (Android per USB-Debugging, iPhone per „Vertrauen“) und Gerätedaten anzeigen.': 'Detect connected phones (Android via USB debugging, iPhone via “Trust”) and show device data.',
  'Geräte-ID (leer = einziges Gerät)': 'Device ID (empty = the only device)', 'Smartphone sichern': 'Back up smartphone',
  'Fotos, Videos und Dokumente vom Handy auf den Rechner holen (Dateiebene).': 'Copy photos, videos and documents from the phone to the computer (file level).',
  'Smartphone löschen (Werksreset)': 'Erase smartphone (factory reset)',
  'Android/iPhone zurücksetzen – bei verschlüsselten Geräten (heute die Regel) eine Krypto-Löschung – mit Zertifikat. Vorher aus Google-/Apple-Konto abmelden!': 'Reset Android/iPhone – on encrypted devices (today the norm) a crypto erase – with certificate. Sign out of the Google/Apple account first!',
  'Stichwortsuche im Laufwerk': 'Keyword search in the drive',
  'Nach Text oder einer Bytefolge in den Rohdaten suchen (auch in freiem Speicher) – forensische Suche.': 'Search the raw data for text or a byte sequence (including free space) – forensic search.',
  'Suchbegriff oder Hex-Folge': 'Search term or hex sequence', 'Als Hex-Folge (z. B. 504b0304)': 'As a hex sequence (e.g. 504b0304)',
  'Groß-/Kleinschreibung ignorieren': 'Ignore case', 'Auch als Windows-Text (UTF-16)': 'Also as Windows text (UTF-16)',
  'Dauerüberwachung': 'Continuous monitoring',
  'Temperatur, defekte Sektoren und Zustand fortlaufend überwachen, mit Verlauf und Warnung. Läuft bis „Abbrechen“.': 'Continuously monitor temperature, bad sectors and health, with history and warnings. Runs until “Cancel”.',
  'Laufwerk (leer = alle)': 'Drive (empty = all)', 'Messabstand (Sekunden)': 'Measurement interval (seconds)', 'Warnung ab Temperatur (°C)': 'Warn from temperature (°C)',
  'Fotos nach Datum sortieren': 'Sort photos by date', 'Gerettete Fotos nach Aufnahmedatum (EXIF) in Jahr/Monat-Ordner einsortieren, Duplikate überspringen.': 'Sort recovered photos by capture date (EXIF) into year/month folders, skipping duplicates.',
  'Quellordner (gerettete Fotos)': 'Source folder (recovered photos)', 'Zielordner': 'Target folder', 'Verschieben statt kopieren': 'Move instead of copy',
  'Doppelte Dateien finden': 'Find duplicate files', 'Inhaltsgleiche Dateien in einem Ordner finden und auf Wunsch löschen (je Gruppe eine behalten).': 'Find files with identical content in a folder and optionally delete them (keep one per group).',
  'Ordner': 'Folder', 'Duplikate löschen (je Gruppe die erste behalten)': 'Delete duplicates (keep the first of each group)',
  'Partition verkleinern': 'Shrink partition', 'Dateisystem und Partition verkleinern (ext4, NTFS) – Vorstufe zum Klonen auf eine kleinere SSD. Vorher sichern! (Linux)': 'Shrink file system and partition (ext4, NTFS) – a step before cloning to a smaller SSD. Back up first! (Linux)',
  'Partitionsnummer': 'Partition number', 'Neue Größe': 'New size', 'z. B. 200G': 'e.g. 200G',
  'Windows-Startreparatur': 'Windows boot repair', 'EFI-Bootdateien wiederherstellen (z. B. nach Klonen oder MBR→GPT). Zuerst nur prüfen, dann mit „anwenden“.': 'Restore EFI boot files (e.g. after cloning or MBR→GPT). Check first, then “apply”.',
  'Tatsächlich anwenden (Linux, root)': 'Actually apply (Linux, root)',
  'Nur diese Partition löschen (leer = ganzes Laufwerk)': 'Erase only this partition (empty = whole drive)',
  'Gegenprobe: danach Carving, um die Löschung zu beweisen': 'Cross-check: carving afterwards to prove the erase',
  'Sammel-Löschbericht (PDF)': 'Combined erase report (PDF)', 'Viele Zertifikate aus einem Ordner zu einem PDF-Nachweis zusammenfassen – mit Firmenlogo (fpt config logo).': 'Combine many certificates from a folder into one PDF record – with company logo (fpt config logo).',
  'Ziel-PDF': 'Target PDF',
  'Eigene Signaturen (Datei, optional)': 'Custom signatures (file, optional)',
  'RAID/NAS automatisch zusammensetzen': 'Assemble RAID/NAS automatically', 'Mitglieder anhand ihrer Metadaten (md/Synology/QNAP) gruppieren, Reihenfolge und fehlende Platten bestimmen.': 'Group members by their metadata (md/Synology/QNAP), determine order and missing disks.',
  'Mitglieder (Partitionen/Images)': 'Members (partitions/images)',
  'Datenbank retten (SQLite)': 'Recover database (SQLite)', 'Datensätze aus einer beschädigten SQLite-Datenbank auslesen, die ein normales Programm ablehnt (z. B. Chrome/Firefox-Verlauf, Handy-Apps).': 'Read records from a damaged SQLite database that a normal program rejects (e.g. Chrome/Firefox history, phone apps).',
  'SQLite-Datei': 'SQLite file', 'Ergebnis als CSV': 'Result as CSV',
  'Starten': 'Start', 'Laufwerke neu einlesen': 'Rescan drives',
  'Zugänge der Zentrale': 'Central server accesses', 'Eigener Zugangsschlüssel je Mitarbeiter oder Standort – gilt sofort, einzeln widerrufbar. Ohne Namen: alle Zugänge anzeigen. Sammelbericht je Kunde: in der Übersicht der Zentrale.': 'Own access token per employee or site – effective immediately, revocable individually. Without a name: list all accesses. Collective report per customer: in the central server overview.',
  'Name des Zugangs (leer = alle anzeigen)': 'Access name (empty = list all)', 'z. B. Lager Wien': 'e.g. Vienna warehouse', 'Zugang widerrufen': 'Revoke access', 'IP-Adresse der Zentrale (leer = automatisch)': 'IP address of the central server (empty = automatic)',
  'Ordner der Zentrale': 'Central server folder', 'fpt-live.iso für den Netzwerkstart (leer = nur Zertifikate sammeln)': 'fpt-live.iso for network boot (empty = only collect certificates)',
  'Verfahren der automatisch löschenden Rechner': 'Method for automatically erasing computers', 'Countdown vor dem Löschen (s)': 'Countdown before erasing (s)',
  'Rechner danach ausschalten': 'Power off afterwards', 'An Zentrale melden': 'Report to central server', 'fpts://… (aus „Zentrale für Flottenlöschung“)': 'fpts://… (from “Central server for fleet erasure”)',
};

// Texte mit eingesetzten Werten
const EN_RE = [
  [/^(\d+) ausgewählt · (.+)$/, '$1 selected · $2'], [/^Alle (\d+) Attribute$/, 'All $1 attributes'], [/^(\d+) gelöscht$/, '$1 deleted'],
  [/^(\d+) auffällig$/, '$1 suspicious'], [/^Lebensdauer (\d+) %$/, '$1 % life left'], [/^Fehler (\d+)$/, 'Error $1'],
  [/^([\d.,]+ \S*B) von ([\d.,]+ \S*B)(.*)$/, (m, a, b, c) => `${a} of ${b}${c.includes(' · noch ') ? c.replace(' · noch ', ' · ') + ' left' : c}`],
  [/^← (.+)$/, (m, a) => '← ' + (EN[a] || a)],
  [/^Festplatten-Toolkit (\S+) – sicher löschen, retten, entschlüsseln, klonen, diagnostizieren\. Freie Software unter der Apache-Lizenz 2\.0\.$/, 'Festplatten-Toolkit $1 – secure erase, recover, decrypt, clone, diagnose. Free software under the Apache License 2.0.'],
  [/^Eintrag „Festplatten-Toolkit“ im Anwendungsmenü anlegen – danach startet fpt per Klick, ohne Terminal\.$/, 'Add “Festplatten-Toolkit” to the application menu – then fpt starts with a click, without a terminal.'],
  [/^Verknüpfung im Startmenü und auf dem Desktop anlegen – danach startet fpt per Klick, ohne Terminal\.$/, 'Create Start menu and desktop shortcuts – then fpt starts with a click, without a terminal.'],
  [/^Bitte „(.+)“ angeben\.$/, 'Please enter “$1”.'], [/^Start fehlgeschlagen: (.*)$/, 'Start failed: $1'], [/^Sektor (\d+) B$/, 'Sector $1 B'],
  [/^Es laufen noch (\d+) Aufträge – sie werden abgebrochen\. Beenden\?$/, '$1 jobs are still running – they will be cancelled. Quit?'], [/^fpt beenden\?$/, 'Quit fpt?'],
];

// Teilersetzungen für Texte, die vom Programm kommen (z. B. Namen der Löschverfahren)
const EN_PART = [[/(\d+) Durchgänge/g, '$1 passes'], [/(\d+) Durchgang\b/g, '$1 pass'], [/empfohlen für/g, 'recommended for'], [/vollständige Verifikation/g, 'full verification'],
  [/\bZufall\b/g, 'random'], [/\bNullen\b/g, 'zeros'], [/\bEinsen\b/g, 'ones'], [/\bMuster\b/g, 'pattern'], [/ \+ Verifikation/g, ' + verification'], [/\boder\b/g, 'or']];

function tr(s) {
  if (LANG !== 'en' || !s) return s;
  const k = s.trim();
  if (!k) return s;
  if (EN[k] !== undefined) return s.replace(k, EN[k]);
  for (const [re, rep] of EN_RE) if (re.test(k)) return s.replace(k, k.replace(re, rep));
  let x = k;
  for (const [re, rep] of EN_PART) x = x.replace(re, rep);
  return x === k ? s : s.replace(k, x);
}

function trNode(n) {
  if (n.nodeType === 3) { const t = tr(n.nodeValue); if (t !== n.nodeValue) n.nodeValue = t; return; }
  if (n.nodeType !== 1 || n.tagName === 'SCRIPT' || n.tagName === 'STYLE' || n.classList.contains('mono') || n.classList.contains('log') || n.classList.contains('cmd')) return;
  for (const a of ['placeholder', 'title', 'aria-label']) if (n.hasAttribute(a)) { const v = tr(n.getAttribute(a)); if (v !== n.getAttribute(a)) n.setAttribute(a, v); }
  for (const c of n.childNodes) trNode(c);
}

if (LANG === 'en') {
  const nativeConfirm = window.confirm.bind(window);
  window.confirm = msg => nativeConfirm(tr(msg));
  new MutationObserver(ms => {
    for (const m of ms) {
      if (m.type === 'characterData') { const p = m.target.parentElement; if (!p || !p.closest('.log,.mono,.cmd')) trNode(m.target); }
      else for (const n of m.addedNodes) trNode(n);
    }
  }).observe(document.documentElement, { childList: true, subtree: true, characterData: true });
  document.addEventListener('DOMContentLoaded', () => trNode(document.body));
}
document.addEventListener('DOMContentLoaded', () => { const b = document.getElementById('langBtn'); if (b) b.textContent = LANG === 'de' ? 'EN' : 'DE'; });

function setLang(l) { localStorage.setItem('fptLang', l); location.reload(); }
