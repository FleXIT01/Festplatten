# Plan für Version 2.9.0 und 2.10.0

> **Stand: vom Projektinhaber freigegeben (20.12.2026).** Aufgeteilt auf zwei Versionen:
> **2.9.0** = Punkte 1, 3, 5 und 7–10 · **2.10.0** = Punkte 2, 4 und 6. Kein Apple-Konto.

**Legende:** Nutzen und Aufwand von ★ (klein) bis ★★★ (groß) · 🧑 = dafür brauche ich dich
(Konto, Hardware, Entscheidung)

## Überblick

| # | Punkt | Art | Nutzen | Aufwand | 🧑 |
|---|---|---|---|---|---|
| 1 | **Sichern & Wiederherstellen** | Hauptthema | ★★★ | ★★★ | – |
| 2 | **Zentrale 2.0** (Benutzer, Rollen, Kunden, Schnittstelle) | groß | ★★ | ★★★ | – |
| 3 | **Hardware-Nachweise** und Protokoll des Schreibschutzes unter Windows | groß | ★★★ | ★★ | Laufwerke testen |
| 4 | **Weitere Dateisysteme und Speicher** (F2FS, ReFS, Storage Spaces, Fusion Drive, RAID-Controller) | groß, neu | ★★ | ★★★ | – |
| 5 | **Einfach installieren** (Pakete, Code-Signatur, Vervollständigung) | groß, neu | ★★ | ★★ | Anträge/Konten |
| 6 | **Mehr Sprachen** (Französisch, Italienisch, Spanisch, Niederländisch, Polnisch) | groß, neu | ★★ | ★★ | Gegenlesen (optional) |
| 7 | SMART-Datenbank je Modell und NVMe-Fehlerprotokoll | klein | ★★ | ★★ | – |
| 8 | NVMe in USB-Gehäusen (JMicron, ASMedia, Realtek) | klein | ★★ | ★★ | Gehäuse testen (optional) |
| 9 | Carving: rund 15 wichtige neue Dateitypen | klein | ★★ | ★ | – |
| 10 | ZFS RAID-Z lesen | klein | ★ | ★★ | – |

**Nicht dabei, auf deinen Wunsch:** Android-App mit Updates über den Browser statt Selbst-Installation.

---

## 1. Sichern & Wiederherstellen (Hauptthema)

Das ist die größte Lücke gegenüber Macrium Reflect und Acronis. Klonen und Images gibt es schon, eine
Sicherung, die regelmäßig von selbst läuft, fehlt noch.

**1.1 Sicherung, die nur Neues speichert**
- Die erste Sicherung ist vollständig, danach werden nur geänderte Teile gespeichert. Gleiche Daten liegen
  nur einmal im Sicherungsordner.
- Jeder Stand bleibt trotzdem eine vollständige Sicherung, die man einzeln zurückspielen kann.
- Gesichert werden nur belegte Bereiche, wie beim Klonen. Die Sicherung ist komprimiert und auf Wunsch mit
  Kennwort verschlüsselt (AES-256, Argon2id).
- Als Ziel geht jeder Ordner: externe Platte, zweite Platte oder eine eingebundene NAS-Freigabe.

**1.2 Laufendes Windows sichern**
- fpt legt vorher eine Schattenkopie an. So wird C: stimmig gesichert, während Windows läuft.
- Unter Linux und macOS empfiehlt fpt dafür das Live-System, statt eine halbe Sicherung zu machen.

**1.3 Zeitplan und Aufbewahrung**
- Täglich oder wöchentlich, über die Bordmittel: Windows-Aufgabenplanung, systemd-Timer unter Linux,
  launchd unter macOS.
- Aufbewahrung zum Beispiel „7 tägliche, 4 wöchentliche, 12 monatliche Stände“. Ältere Stände räumt fpt
  selbst weg.
- Schlägt eine Sicherung fehl, kommt eine E-Mail. Den Versand gibt es schon beim SMART-Monitor.

**1.4 Wiederherstellen**
- **Einzelne Dateien:** Stand wählen, im Dateibaum durchklicken und Dateien herausholen (NTFS, ext, APFS
  und alle anderen Dateisysteme, die fpt lesen kann).
- **Ganzes Laufwerk oder einzelne Partition**, auch auf ein größeres oder etwas kleineres Ziel.
- **Ohne funktionierendes System:** vom fpt-Live-Stick aus zurückspielen.
- **Als VHDX ausgeben:** Windows kann den Stand dann mit Doppelklick einbinden.

**1.5 Sicherheit und Robustheit**
- Sicherungen prüfen: Jeder Teil hat eine Prüfsumme, beschädigte Stellen werden gemeldet.
- Bei Abbruch oder Stromausfall macht fpt beim nächsten Lauf weiter. Die Sicherung bleibt dabei unbeschädigt.
- In denselben Ordner läuft nie eine zweite Sicherung gleichzeitig.

**1.6 Oberfläche**
- Neue Kategorie **„Sichern“** mit dem Assistenten „Sicherung einrichten“: was, wohin, wann, wie lange
  aufheben, Kennwort.
- Eine Zeitachse der Stände, dazu „Dateien wiederherstellen“ und „Laufwerk zurückspielen“.
- Alles auch in der Handy-Ansicht und im Menü des Live-Systems.

**Geprüft wird so:**
- Hin-und-zurück-Tests mit echten Dateisystemen.
- Abbruch-Tests an zufälligen Stellen und absichtlich beschädigte Sicherungen.
- Eine echte Windows-Sicherung über Schattenkopie auf einem GitHub-Windows-Rechner.
- Ein Vergleich von Tempo und Größe mit restic oder borg.

**Was nicht geht:**
- Cloud-Ziele wie S3 oder OneDrive, außer als eingebundener Ordner.
- Ein laufendes macOS sichert Time Machine besser.
- BitLocker-Laufwerke werden verschlüsselt gesichert. Einzelne Dateien bekommt man dann nur mit dem
  Schlüssel heraus.

---

## 2. Zentrale 2.0

Für Firmen und Recycler, die viele Geräte löschen. Maßstab ist die Blancco Management Console.

- **Benutzerkonten mit Rollen:** Verwaltung, Techniker, nur lesen. Anmeldung mit Kennwort, auf Wunsch mit
  zweitem Faktor (Code-App, TOTP).
- **Kunden getrennt (Mandanten):** Jeder Kunde sieht nur seine eigenen Zertifikate und Geräte.
- **Protokoll**, wer was wann gemacht hat, fälschungssicher wie die Fallakte.
- **Dokumentierte Schnittstelle (REST-API mit OpenAPI-Beschreibung):** Zertifikate abfragen und Aufträge
  anlegen. Bei jedem fertigen Gerät kann eine Meldung an Warenwirtschaft oder ITAD-System gehen (Webhook).
- **Suchen und Filtern** nach Seriennummer, Inventarnummer, Kunde und Zeitraum. Dazu ein Sammel-PDF je
  Auftrag oder Kunde und Export als CSV oder JSON.
- **Live-Ansicht:** Welche Löschungen gerade laufen, an welcher Station, mit Fortschritt.
- Bestehende Zentralen und Melde-Adressen funktionieren weiter. Die Daten werden beim ersten Start
  übernommen.

**Geprüft wird so:** Tests der Schnittstelle mit allen Rollen, auch mit Zugriffsversuchen auf fremde
Kunden. Dazu Browser-Tests der Oberfläche und Fuzz-Tests der neuen Eingaben.

---

## 3. Hardware-Nachweise und Protokoll des Schreibschutzes

Das Wichtigste für die Glaubwürdigkeit. Die Hardware-Löschbefehle sind bisher nur nach Spezifikation und in
Simulation geprüft.

- **`fpt hwtest` ausbauen:** Ein einheitlicher Bericht (JSON und lesbar) mit Modell, Firmware, Befehl und
  Ergebnis. Dazu kommt eine **Gegenprobe**: Nach Secure Erase oder Sanitize liest fpt Stichproben und
  prüft, ob wirklich gelöscht wurde.
- **Bericht direkt aus fpt einreichen – ohne GitHub-Kenntnisse:** Nach dem Test zeigt fpt (Oberfläche, Menü,
  Live-System) „Bericht einreichen“. Der Bericht wird vorher angezeigt; Seriennummern werden gekürzt, keine
  Dateiinhalte, keine Namen. Ein Klick öffnet das fertig ausgefüllte Formular auf GitHub, man muss nur noch
  auf „Absenden“ drücken (dafür ist ein kostenloses GitHub-Konto nötig). Ist der Bericht zu lang für den
  Link, wird er in die Zwischenablage gelegt und als Datei gespeichert, mit kurzer Anleitung. Im Live-System
  ohne Browser: QR-Code fürs Handy bzw. Speichern auf einen zweiten Stick.
  Ganz ohne Konto ginge es nur über einen kleinen Weiterleitungsdienst (z. B. kostenloser Cloudflare
  Worker mit eigenem Schlüssel) – optional, 🧑 nur wenn du das einrichten willst.
- **Öffentliche Liste geprüfter Laufwerke** (`docs/HARDWARE.md`), automatisch aus den Berichten erzeugt.
  Dazu eine Vorlage, mit der andere ihre Berichte als Issue einreichen.
- **Schreibschutz unter Windows gerichtsfest protokollieren:**
  - Zustand vorher und nachher, Prüfsummen des Laufwerks vor und nach der Untersuchung und eine signierte
    Uhrzeit.
  - Das alles landet in der Fallakte. So steht nicht nur „nichts geschrieben“ da, sondern es ist belegt.
- **RAID-Controller erkennen** (siehe Punkt 4): fpt löscht nicht halb hinter einem Controller, sondern sagt
  klar, was zu tun ist.
- 🧑 **Dein Teil:** `fpt hwtest --destructive` an Laufwerken laufen lassen, die ohnehin gelöscht werden, und
  die Berichte schicken. Jedes Modell zählt.

---

## 4. Weitere Dateisysteme und Speicher (neu)

- **F2FS lesen und gelöschte Dateien finden:** Android-Handys und manche SD-Karten. Geprüft mit echten
  Images aus `mkfs.f2fs`.
- **ReFS lesen** (Windows Server, Storage Spaces): Dateien und Ordner, Version 3.x. Gelöschte Dateien
  zunächst nicht. Geprüft mit echten ReFS-Laufwerken auf einem GitHub-Windows-Server.
- **Windows Storage Spaces zusammensetzen** (einfach, Spiegel, Parität): Die Platten eines Speicherpools
  wieder lesen, auch in einem anderen Rechner. Geprüft auf einem GitHub-Windows-Server.
- **Apple Fusion Drive zusammensetzen** (SSD und Festplatte als ein APFS-Laufwerk). Ob ich das in der CI
  echt nachbauen kann, ist offen. Sonst nur nach Spezifikation.
- **Hardware-RAID-Controller erkennen** (MegaRAID/PERC, HPE Smart Array, Adaptec): Anzeige mit klarer
  Anleitung, also Platten auf JBOD/HBA umstellen. Wo es geht, wird SMART der einzelnen Platten
  durchgereicht.

**Was nicht geht:** EFS-verschlüsselte Dateien ohne Schlüssel und ReFS-Undelete in dieser Runde.

---

## 5. Einfach installieren (neu)

- **Windows-Code-Signatur über SignPath:** Für Open Source ist das kostenlos. Danach warnt Windows
  SmartScreen nicht mehr bei jedem Download. 🧑 Den Antrag bei SignPath stellst du, den Rest baue ich
  in den Release-Bau ein.
- **winget:** `winget install FleXIT01.Festplatten-Toolkit` unter Windows. Das Manifest bereite ich vor, 🧑 eingereicht wird es von
  dir bei Microsoft.
- **Linux-Pakete:** `.deb` und `.rpm` mit Menüeintrag und Handbuchseite (man page) bei jedem Release.
- **Homebrew (macOS und Linux):** `brew install flexit01/fpt/fpt`. 🧑 Dafür legst du einmal ein zweites
  Repository an.
- **Vervollständigung mit der Tab-Taste** in bash, zsh, fish und PowerShell (Befehle, Optionen, Laufwerke).
- **Eigene APT-Quelle für Ubuntu/Debian:** einmal einrichten, dann kommt fpt mit `sudo apt update && sudo apt
  upgrade` wie jedes andere Programm (signiert, gehostet kostenlos über GitHub Pages). Dazu, wo es ohne
  Kosten geht: **Snap** bzw. **Flatpak** prüfen, **AUR** (Arch Linux), **Scoop** und **Chocolatey** (Windows).
- **macOS-Notarisierung: nicht dabei** (Apple-Konto kostet Geld).

---

## 6. Mehr Sprachen (neu)

Damit fpt mehr Leute erreicht.

- **Französisch, Italienisch, Spanisch, Niederländisch, Polnisch**, jeweils für Oberfläche,
  Programmausgaben, Zertifikate und Berichte sowie eine Kurzanleitung.
- Sprachwahl in der Oberfläche, im Menü und beim Start des Live-Systems. Die Sprache des Systems wird
  automatisch erkannt.
- Ein automatischer Test meldet wie beim Englischen jeden Text, dem eine Übersetzung fehlt.
- **Ehrlich:** Die Übersetzungen kommen von mir. Für Zertifikate in Firmen sollte sie jemand mit der
  Muttersprache gegenlesen. 🧑 Das ist optional, kann aber jemand aus der Community übernehmen.

---

## 7.–10. Kleinere Punkte

- **7. SMART-Datenbank je Laufwerksmodell und NVMe-Fehlerprotokoll:** Werte werden je Modell richtig gedeutet
  (manche Hersteller zählen anders). Das gibt genauere Warnungen, weniger Fehlalarme und das
  Fehlerprotokoll von NVMe-SSDs.
- **8. NVMe in USB-Gehäusen:** SMART, Identifikation und, wo die Brücke es erlaubt, Löschen über die Chips
  von JMicron, ASMedia und Realtek. Ohne die echten Gehäuse baue ich nur nach Spezifikation. 🧑 Hast du
  so ein Gehäuse, teste ich es mit dir.
- **9. Carving:** rund 15 neue Typen, vor allem Canon CR2, Nikon NEF, Sony ARW, DNG, alte Office-Dateien
  (doc, xls, ppt) und Outlook-PST, jeweils mit exakter Dateilänge.
- **10. ZFS RAID-Z lesen** (RAID-Z1/2/3), auch mit einer fehlenden Platte. Geprüft mit echten Pools aus
  OpenZFS.

---

## Stand der Paketquellen (nach 2.11.1)

| Paketquelle | Stand | Was noch fehlt |
|---|---|---|
| apt/dnf (GitHub Pages) | ✅ 2.11.1 veröffentlicht (Index geprüft); Signatur und Paket-Download zuletzt mit 2.10.0 geprüft | am echten Ubuntu/Fedora einmal installieren |
| winget | ⏳ Vorschläge eingereicht: 2.9.0 (microsoft/winget-pkgs#512614), 2.10.0 (#513632) | Stand 25. 12.: automatische Prüfung bestanden, CLA bestätigt, beide noch offen; nur ein Prüfer von Microsoft fehlt. Bis dahin findet `winget install` nichts |
| Chocolatey | ⏳ `festplatten-toolkit` 2.11.2: alle automatischen Prüfungen durch (23. 12.). Der Prüfer hat die Programme bestätigt und nur eine andere Adresse für das Symbol verlangt (24. 12.); ist geändert, 2.11.2 muss noch einmal eingereicht werden. 1–5 Virenscanner schlagen an, das verhindert die Freigabe nicht. 2.12.0 wurde deshalb noch nicht angenommen (403) | nach der Freigabe die neueste Version nachreichen: *Actions → Verteilen → Run workflow*, Tag, „chocolatey“ |
| Homebrew, Scoop | ✅ brauchen keine Zugangsdaten | – |
| Snap | ⏳ Konto bei Snapcraft wird von Hand freigeschaltet | danach `snapcraft login`, Name „fpt“ reservieren, „classic“ im Forum beantragen, Secret `SNAPCRAFT_STORE_CREDENTIALS`; dann Workflow „Verteilen“ mit dem Tag erneut starten |
| AUR (fpt-bin) | ⏸ AUR nimmt gerade keine neuen Konten an | Konto anlegen, Schlüssel `~/.ssh/aur-fpt.pub` hinterlegen, Secret `AUR_SSH_PRIVATE_KEY` |
| SignPath (Windows-Signatur) | ✖ Antrag im Dezember 2026 abgelehnt: Projekt noch zu wenig bekannt (Sterne, Artikel, Diskussionen) | später mit mehr Bekanntheit neu beantragen; nach Zusage Projekt `Festplatten` + Richtlinie `release-signing`, Secret `SIGNPATH_API_TOKEN`, Variable `SIGNPATH_ORGANIZATION_ID` |
| Smart App Control (Windows 11) | ✖ blockiert fpt ohne Signatur ganz (am echten PC gesehen, 25. 12.). Verlangt eine RSA-Signatur einer Stelle, der Microsoft vertraut | Möglichkeiten: SignPath neu beantragen; Certum „Open Source Code Signing in the Cloud“ (rund 49 €, der echte Name steht im Zertifikat, Ausweisprüfung); Microsoft Store als MSIX (Signatur gratis, ob fpt mit Administratorrechten zugelassen wird, ist offen). Azure Artifact Signing geht für Privatpersonen nur in den USA und Kanada |
| Flatpak | ✖ bewusst nicht | Sandbox kann keine Laufwerke öffnen |

## 2.11.0 – einfacher und stabiler

| Punkt | Stand |
|---|---|
| Neue Übersicht mit Schnellaktionen, Suche, Empfehlungen, SMART-Verlauf | ✅ |
| Laufwerke beim An- und Abstecken von selbst erkennen | ✅ |
| Warnung, wenn ein Laufwerk schlechter wird | ✅ |
| Neue Laufwerksseite, „Wie geht’s weiter?“ nach einem Auftrag | ✅ |
| Bedienung nur mit Tastatur und mit Screenreader | ✅ |
| `Programm/` entfernt, Download-Knöpfe, Starter laden selbst | ✅ |
| Windows 7/8: Hinweis, Fernbedienung gesperrt | ✅ |
| Mehr Tests für Laufwerkszugriffe, große Funktionen aufgeteilt | ✅ |
| Neue Bilder und Videos (`scripts/demo/`) | ✅ |

Noch nicht an echter Hardware geprüft: An-/Abstecken und Belegung unter Windows und macOS, Hinweis unter Windows 7/8.

## 3.0.0

Erst, wenn das Löschen an echter Hardware nachgewiesen ist (`docs/HARDWARE.md`) und fpt Nutzer hat.

## Entscheidungen

- Aufteilen: **2.9.0** = 1, 3, 5, 7–10 · **2.10.0** = 2, 4, 6.
- Kein Apple-Konto. SignPath, winget, Homebrew ja; dazu APT und weitere kostenlose Paketquellen.
- Hardware-Berichte direkt aus fpt einreichen, für jeden Benutzer einfach.
- **README (Deutsch und Englisch) bei jeder Version mit aktualisieren.**

## Umfang und Reihenfolge – ursprüngliche Einschätzung

Alles zusammen ist mehr als jede bisherige Version, ungefähr doppelt so viel wie 2.8.0. Zwei Möglichkeiten:

- **A) Alles in 2.9.0.** Das dauert entsprechend, und dazwischen gibt es nur Korrekturversionen (2.8.x).
- **B) Aufteilen (meine Empfehlung):**
  - **2.9.0:** Sichern & Wiederherstellen (1), Hardware-Nachweise (3), Einfach installieren (5) und die
    kleineren Punkte (7–10).
  - **2.10.0:** Zentrale 2.0 (2), Dateisysteme und Speicher (4), Sprachen (6).
  - Bei 3 und 5 hängt ein Teil an dir (Laufwerke, Anträge). Deshalb sollten sie früh starten.

In beiden Fällen gilt wie bisher: Jeder Punkt kommt einzeln auf `main`, mit Tests und Gesamtprüfung, und
die Version stelle ich erst um, wenn du es sagst.

## Was du entscheiden musst

1. Variante A oder B?
2. Willst du etwas streichen oder dazunehmen?
3. Für Punkt 5: SignPath-Antrag, winget und Homebrew-Repository ja oder nein? Apple-Konto ja oder nein?
