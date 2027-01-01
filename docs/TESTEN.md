# Tester gesucht 🧪

🇬🇧 [English version](TESTING.md)

fpt wird automatisch geprüft, in virtuellen Maschinen und mit nachgebauten Laufwerken. Was fehlt, sind **echte
Laufwerke**: Jedes Modell verhält sich ein wenig anders. Genau dabei kannst du helfen, und zwar in ein paar Minuten
und ohne Vorkenntnisse.

## Der schnelle Test: 2 Minuten, es wird nichts gelöscht

1. **fpt herunterladen und starten:** [Windows](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) ·
   [Mac](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip) ·
   [Linux](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64). Eine Datei, keine Installation.
   Meldet sich Windows oder macOS mit einer Warnung: [so geht es weiter](ANLEITUNG.md).
2. Links **Diagnose** öffnen, dann **Hardware-Prüfung (Protokoll)**.
3. Dein Laufwerk auswählen. Den Haken bei **„Auch schreibende Tests“ nicht setzen.**
4. **Starten** klicken und warten, bis „abgeschlossen“ dasteht.
5. Ergebnis schicken:
   * **mit GitHub-Konto** (kostenlos): **Auf GitHub einreichen** klicken. Das Formular ist fertig ausgefüllt, nur noch absenden.
   * **ohne GitHub-Konto:** **Bericht kopieren** klicken und den Text dort einfügen, wo du von fpt gelesen hast.

**Was dabei passiert:** fpt liest Modell, Firmware, Gesundheitswerte (SMART) und die angebotenen Löschverfahren aus, dazu
den ersten und den letzten Sektor. Geschrieben wird nur das Protokoll in den Ordner, den du im Fenster siehst.

**Was im Bericht steht:** Modell, Firmware, Größe, Anschluss, Betriebssystem und die Testergebnisse. Die Seriennummer ist
gekürzt. Dateien, Dateinamen und dein Name sind nicht dabei. Du siehst den Text, bevor du ihn abschickst.

Am meisten hilft: **USB-Gehäuse und Adapter, NVMe-SSDs, ältere Festplatten, SAS-Platten** und alles, was noch nicht auf der
Liste [Geprüfte Hardware](HARDWARE.md) steht. Auch „hat nicht funktioniert“ ist ein wertvolles Ergebnis.

## Der volle Test: nur für leere Laufwerke

> ⚠️ **Dieser Test löscht das ganze Laufwerk, und zwar endgültig.** Nimm nur ein Laufwerk, das leer werden darf. Zieh alle
> anderen Laufwerke vorher ab, die du nicht brauchst.

Das ist der wichtigste fehlende Nachweis: Das **Löschen über die Firmware** (ATA Secure Erase, Sanitize, NVMe Format) ist
bisher nur mit nachgebauten Laufwerken geprüft. Hast du eine alte Platte oder SSD übrig, geht es so:

1. Wie oben, aber den Haken bei **„Auch schreibende Tests“** setzen. Mit dem zweiten Haken prüft fpt jedes Löschverfahren.
2. Zur Bestätigung tippst du das angezeigte Wort ein.
3. fpt schreibt Testfotos auf das Laufwerk, löscht es und sucht danach nach den Fotos. Findet es noch eines, war das Löschen
   unwirksam, und das steht dann auch im Bericht.

Am besten das Laufwerk **direkt per SATA oder M.2** anschließen: Viele USB-Adapter lassen die Löschbefehle nicht durch.
Während des Tests nicht ausschalten und nicht abziehen. Es kann vorkommen, dass ein Laufwerk nach so einem Test nicht mehr
nutzbar ist. Nimm deshalb nur eines, auf das du verzichten kannst.

## Systemreparatur testen

Hast du einen alten Rechner oder eine virtuelle Maschine, auf der ein Linux oder Windows **nicht mehr startet**? Starte den
fpt-Live-Stick und wähle **System startet nicht** (Textmenü: Punkt 29). Untersuchen liest nur. Nach der Reparatur:

1. **Auf GitHub einreichen** klicken, im Textmenü Punkt 29 → 3. Der Bericht ist fertig ausgefüllt.
2. Rechner neu starten.
3. Auf GitHub im Bericht **„startet wieder“** oder **„startet nicht“** antippen. Das Ergebnis steht dann in der
   [Liste der reparierten Systeme](HARDWARE.md#reparierte-systeme--repaired-systems).

Im Bericht stehen System, Rechnermodell, gefundene Fehler und was fpt gemacht hat. Namen, eigene Dateien und Seriennummern nicht.

## Was du sonst noch ausprobieren kannst

* **Gelöschte Fotos zurückholen:** Ein paar unwichtige Fotos auf einen USB-Stick kopieren, löschen und mit
  *Daten retten* wieder suchen. fpt liest den Stick nur, gerettet wird auf ein anderes Laufwerk.
* **Live-Stick starten:** Bootet er auf deinem Rechner, gehen WLAN und Tastatur? Alle Punkte dazu: [Prüfliste](PRUEFLISTE.md).
* **Deine Sprache lesen:** Französisch, Italienisch, Spanisch, Niederländisch und Polnisch hat noch niemand mit dieser
  Muttersprache gegengelesen.

## Etwas geht nicht?

In fpt unter **Info & Hilfe → Problem melden** steht der Bericht schon bereit, oder du schreibst ein
[Issue](https://github.com/FleXIT01/Festplatten/issues/new/choose). Ein Foto vom Bildschirm reicht oft. Sicherheitslücken bitte
[vertraulich melden](../SECURITY.md).

Danke! Jeder Bericht macht fpt für alle anderen verlässlicher.
