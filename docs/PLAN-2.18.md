# Plan 2.18.0

Ziel: Die Systemreparatur gilt auch für ARM, Alpine und Void, und ein zerstörtes Windows lässt sich mit einem Stick aus der
eigenen Windows-ISO reparieren. Regeln wie in [PLAN-2.17.md](PLAN-2.17.md): zuerst nur lesen, alles sichern, alles lässt sich
zurücknehmen, Ersatz nur mit geprüfter Signatur, und als fertig gilt nur, was nach absichtlicher Zerstörung wieder startet.

## A. Systemreparatur auf ARM

| System | Stand |
|---|---|
| Prozessor des kaputten Systems erkennen, fremde ablehnen | gebaut |
| Raspberry Pi OS (Pi 3, 4, 5, Zero 2): Kernel, Startpartition, Firmware, `config.txt`, `cmdline.txt` | gebaut, Beweis in der Nachbildung läuft |
| Ubuntu, Debian, Fedora auf ARM-PCs mit UEFI | gebaut, Beweis offen |
| Ubuntu auf dem Raspberry Pi | offen |

Nicht dabei: 32-Bit-Systeme, Raspberry Pi OS vor Version 12, Arch Linux ARM.

## B. Live-Stick für ARM

Eine Datei `fpt-live-arm64.iso` für ARM-PCs und Raspberry Pi 3 bis 5 (`scripts/live-arm64.sh`), erstellen mit
`fpt usb live GERÄT --arch arm64`, aktualisieren wie bisher mit `fpt usb update`.

## C. Alpine und Void

Pakete lesen (apk, xbps), Signaturen prüfen, Kernel und Grundsystem ersetzen, Start einrichten.

## D. Windows mit Reparatur-Stick

Stick aus der eigenen Windows-ISO. Darauf laufen Microsofts Werkzeuge (`dism`, `sfc`), fpt steuert sie. Hängende Updates
zurücknehmen.

## E. Tests schneller

`internal/fde` braucht als 32-Bit-Programm auf langsamen Rechnern fast 30 Minuten. Die Zeit geht in die Tests, die an
jeder Abbruchstelle den Strom ausfallen lassen. Die bleiben vollständig; auf GitHub läuft `fde` jetzt neben den anderen Paketen in
einem eigenen Teil.
