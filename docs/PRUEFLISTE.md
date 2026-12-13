# Prüfliste für echte Geräte

Vieles an fpt wird automatisch geprüft, in virtuellen Maschinen, im Android-Emulator und mit nachgebauten
Laufwerken. Einiges geht aber nur an echter Hardware: echte Netzwerk- und WLAN-Karten, echte Handys, echte
Firmware. Diese Liste kann man der Reihe nach durchgehen, z. B. an einem neuen Rechner oder nach einer neuen
Version. Pro Punkt reichen meist ein, zwei Minuten.

**Klappt ein Punkt nicht:** Diagnose speichern und mitschicken.
- Im Live-System: Menüpunkt **26**, auf einen zweiten USB-Stick.
- In der Oberfläche: **Info & Hilfe → Problem melden → Diagnose speichern** (am Handy: herunterladen).
- In der Kommandozeile: `fpt support`.

Die ZIP-Datei enthält keine Kennwörter, Schlüssel oder Dateiinhalte. Dazu bitte: Rechner- bzw. Handymodell,
welcher Punkt, was stattdessen passiert ist (ein Foto vom Bildschirm hilft).

Zum Abhaken: `[ ]` durch `[x]` ersetzen, oder ausdrucken.

---

## A. Live-Stick

| ✓ | Prüfen | So geht's | Erwartet |
|---|--------|-----------|----------|
| [ ] | **Start per UEFI** | Stick anstecken, Boot-Menü (F12, F11, F8, Esc – siehe `fpt bootsec --keys`), Eintrag „UEFI: …“ wählen | Startmenü „Festplatten-Toolkit (fpt) Live“, nach etwa 10–30 Sekunden das fpt-Menü |
| [ ] | **Start mit Secure Boot EIN** | Im BIOS Secure Boot einschalten, dann wie oben | Startet genauso; Menüpunkt 23 zeigt „Secure Boot: EIN“ |
| [ ] | **Start per BIOS/Legacy** (ältere Rechner) | Im Boot-Menü den Eintrag ohne „UEFI“ wählen | Textmenü `boot:`, nach Enter das fpt-Menü |
| [ ] | **Tastatur** | Im Menü `ä ö ü z y` tippen (z. B. bei einer Frage) | Deutsche Belegung, z und y nicht vertauscht |
| [ ] | **Laufwerke erkannt** | Menüpunkt 1 | Alle eingebauten Platten/SSDs/NVMe mit Modell und Größe |
| [ ] | **Neustart / Ausschalten** | Im Menü `n` bzw. `a` | Rechner startet neu bzw. geht aus, ohne Hängen |

## B. Netzwerk im Live-System

| ✓ | Prüfen | So geht's | Erwartet |
|---|--------|-----------|----------|
| [ ] | **Netzwerkkabel** | Kabel zum Router stecken, Menüpunkt 25 | „OK … verbunden, Adresse 192.168.…“ |
| [ ] | **Kabel erst später anstecken** | Ohne Kabel starten, dann anstecken, nach 10 s Menüpunkt 25 | Adresse kommt von selbst |
| [ ] | **WLAN mit Passwort** (WPA2/WPA3) | Menüpunkt 25 → „Mit einem WLAN verbinden?“ → Netz wählen, Passwort | „Verbunden“, danach eine Adresse |
| [ ] | **WLAN, falsches Passwort** | Wie oben, absichtlich falsch | Meldung „Passwort falsch?“, kein Hängen |
| [ ] | **Android: USB-Tethering** | Handy per USB, am Handy *Hotspot & Tethering → USB-Tethering* | Menüpunkt 25 zeigt „Handy (USB-Tethering)“ mit Adresse |
| [ ] | **iPhone: Persönlicher Hotspot** | iPhone per USB, *Persönlicher Hotspot* ein, „Vertrauen“ tippen | Menüpunkt 25 zeigt das iPhone mit Adresse (Treiber `ipheth`) |
| [ ] | **Fehlender Treiber wird gemeldet** | Nur wenn eine Karte nicht geht: Menüpunkt 25 | Zeile „FEHLT … kein passender Treiber“ mit Kennung → Diagnose (26) mitschicken |

## C. Handy-Fernbedienung

| ✓ | Prüfen | So geht's | Erwartet |
|---|--------|-----------|----------|
| [ ] | **QR-Code** | Menüpunkt 20 (Netz wie in B vorhanden) | QR-Code mit `https://192.168.…:8444/…` – **nicht** 127.0.0.1 |
| [ ] | **Ohne Netz starten** | Menüpunkt 20 ohne Kabel/WLAN, dann Netz herstellen | Erst Hinweis „Netzwerkkabel anstecken …“, dann erscheint der QR-Code von selbst |
| [ ] | **Im Handy-Browser** | QR-Code mit der Kamera scannen, Warnung einmal bestätigen | Handy-Ansicht: Tabs unten, Menü hinter ☰, Laufwerke sichtbar |
| [ ] | **Web-App** | Im Browsermenü „Zum Startbildschirm hinzufügen“ (iPhone: Teilen → „Zum Home-Bildschirm“) | Symbol am Startbildschirm, öffnet im Vollbild |
| [ ] | **Diagnose am Handy** | *Mehr → Info & Hilfe → Problem melden → Diagnose herunterladen* | ZIP-Datei im Download-Ordner des Handys |

## D. Android-App „fpt Fernbedienung“

| ✓ | Prüfen | So geht's | Erwartet |
|---|--------|-----------|----------|
| [ ] | **Installieren** | `fpt-fernbedienung.apk` von der Release-Seite antippen, Installieren erlauben | App installiert. *Hinweis:* Google Play Protect meldet die App derzeit eventuell als „schädlich“ (Fehlalarm, siehe unten) |
| [ ] | **Verbinden** | In der App „QR-Code scannen“ | Oberfläche öffnet sich **ohne** Zertifikatswarnung |
| [ ] | **Zuletzt verbunden** | App schließen und neu öffnen | Rechner steht auf der Startseite |
| [ ] | **Zertifikat herunterladen** | Zertifikate → PDF | Datei in *Downloads/fpt* |
| [ ] | **Aktualisieren** | Ältere Version installiert lassen, „Nach Aktualisierung suchen“ | Neue Version gefunden, „Jetzt aktualisieren“ installiert sie |

*Play Protect:* Die App installiert sich selbst nach und akzeptiert das eigene Zertifikat von fpt. Das
stuft Googles automatische Prüfung als verdächtig ein. Ob „Trotzdem installieren“ angezeigt wird und was
genau erscheint, bitte notieren.

## E. Am PC (Windows, macOS, Linux)

| ✓ | Prüfen | So geht's | Erwartet |
|---|--------|-----------|----------|
| [ ] | **Start per Doppelklick** | Programm starten, Rechteabfrage bestätigen | Eigenes Fenster mit der Oberfläche, Laufwerke sichtbar |
| [ ] | **Darstellung** | Unten links: Darstellung, EN | Hell/Dunkel und Englisch wechseln; nach Neustart noch so eingestellt |
| [ ] | **Aktualisieren** | *Info & Hilfe → Auf neue Version prüfen* | „fpt ist aktuell“ bzw. „Jetzt aktualisieren“ funktioniert |
| [ ] | **Diagnose speichern** | *Info & Hilfe → Problem melden → Diagnose speichern* | Hinweis „gespeichert in Downloads“, Datei `fpt-diagnose-….zip` dort vorhanden |
| [ ] | **Live-Stick erstellen** | *USB & Start → fpt-Live-Stick erstellen* | Stick startet (siehe A) |
| [ ] | **Live-Stick aktualisieren** | Alten fpt-Live-Stick anstecken, *USB & Start → fpt-Live-Stick aktualisieren* | Version erkannt („älter“), danach startet die neue Version |

## F. Laufwerke (zerstörungsfrei)

| ✓ | Prüfen | So geht's | Erwartet |
|---|--------|-----------|----------|
| [ ] | **SMART** | Menüpunkt 11 bzw. *Diagnose → SMART* | Werte und Gesamtzustand, bei NVMe auch Verschleiß |
| [ ] | **Hardware-Prüfung** | `fpt hwtest GERÄT` (ohne `--destructive`) | Protokoll ohne Fehler; welche Löschverfahren das Laufwerk kann |
| [ ] | **Zertifikate sichern** | Im Live-System Menüpunkt 24, zweiter Stick | Ordner `fpt-Zertifikate` auf dem Stick, Stick danach abziehbar |
| [ ] | **Partitionen umbauen** (nur an einem Laufwerk, dessen Inhalt gesichert ist oder egal ist) | Im Live-System *Partitionen → C: vergrößern* bzw. Menü 10 → `c`, Journal auf zweiten Stick | „Probelauf erfolgreich“, „Umbau abgeschlossen“; danach startet Windows, `chkdsk C:` meldet nichts, C: ist größer |

Wer Laufwerke übrig hat, die gelöscht werden dürfen: `fpt hwtest GERÄT --destructive` prüft zusätzlich
Secure Erase, Sanitize und das Überschreiben und hilft am meisten
([Issue #1](https://github.com/FleXIT01/Festplatten/issues/1)).
