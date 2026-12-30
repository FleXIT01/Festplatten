# Plan 2.17.0 und 2.18.0

Freigegeben am 30.12.2026. Vorgabe: Die Reparatur muss sauber sein, und fpt muss alles selbst können. Auch wenn ein
Programm den Kernel völlig zerstört hat, soll das System danach wieder starten.

## „System startet nicht“ (`fpt sysrepair`, Live-Stick)

**Grundsätze**

- Zuerst nur lesen und sagen, was kaputt ist. Geschrieben wird erst nach einem Ja.
- Zeigt das Laufwerk Lesefehler oder schlechte SMART-Werte: zuerst Daten retten, nicht reparieren.
- Jede geänderte Datei wird vorher gesichert (`/var/lib/fpt-reparatur/ZEIT/`), `--undo` spielt sie zurück.
- Ein Abbruch oder Stromausfall mittendrin darf es nie schlimmer machen: neue Dateien vollständig schreiben, dann umbenennen.
- Eigene Dateien, Programme und Einstellungen bleiben. Geänderte Dateien unter `/etc` werden nie überschrieben.
- Pakete nur mit gültiger Signatur der Distribution. Fehlt der Schlüssel oder passt sie nicht: nicht einbauen.
- Erfolg melden nur, wenn die Prüfung danach nichts mehr findet.

**Stufen (immer die sanfteste, die reicht)**

1. Heilen älteren Kernel als Standard eintragen.
2. Kernel mit den Werkzeugen des Systems neu installieren (chroot).
3. Kernel von außen: Paket selbst laden, Signatur prüfen, auspacken, Startdateien neu bauen.
4. Grundsystem: Pakete, deren Dateien fehlen oder nicht mehr stimmen, ebenso ersetzen (libc, Shell, systemd, Paketverwaltung).
   Danach geht das chroot wieder, und die Paketverwaltung bringt ihren Stand in Ordnung.

**Bausteine**

| Nr. | Baustein | Stand |
|---|---|---|
| A1 | Pakete lesen: deb, rpm, pacman (`internal/pkgfile`) | fertig |
| A2 | Signaturen der Distributionen prüfen (`internal/pgp`) | fertig |
| A3 | Paketquellen: apt, dnf/zypper, pacman, samt Archiv für alte Versionen | fertig, an echten Quellen geprüft |
| A4 | System einhängen: LUKS, LVM, btrfs-Subvolumes, `/boot`, EFI, laut fstab | fertig |
| A5 | Prüfen: Kernel, Module, initramfs, GRUB/systemd-boot, fstab, `/boot` voll, Paketdateien | fertig |
| A6 | Reparieren mit Sicherung und Zurücknehmen, Stufen 1–4 | fertig für apt, rpm und pacman |
| A7 | Zerstörungstest in der VM: Ubuntu, Debian, Fedora, Arch, openSUSE, alt und neu | Bewiesen (BIOS und UEFI): Ubuntu, Debian, Azure Linux, Arch, Manjaro, Mint, Rocky 9, Fedora 45 (auch mit SELinux) und openSUSE Leap 16, die beiden letzten auch auf btrfs; Amazon Linux mit SELinux nur BIOS. Auch mit ganz zerstörter Paketdatenbank: Arch, Manjaro, Fedora 45, Rocky 9, openSUSE Leap 16. Nur in der VM, nicht an echten Rechnern |
| A8 | Windows: Startdateien und Startmenü (BCD) ohne Windows neu bauen | fertig, echter Windows-Start offen |
| A9 | Oberfläche, 7 Sprachen, Anleitung, Bilder | offen |

**Zerstörungstest – muss danach wirklich starten:** Kernel gelöscht; Kernel mit Zufallsdaten überschrieben; `/boot`
leer; Module weg; initramfs beschädigt; GRUB weg; EFI-Partition neu formatiert; falsche fstab; `/boot` voll; libc und
Shell weg; Paketverwaltung kaputt; alles zusammen.

## Verschlüsselung

| Nr. | Punkt | Stand |
|---|---|---|
| B1 | An Ort und Stelle entschlüsseln (LUKS, VeraCrypt), mit Journal und Fortsetzen | Befehlszeile fertig, Oberfläche offen |
| B2 | Laufwerk weg: warten, dasselbe Laufwerk wiedererkennen, selbst weitermachen | fertig |
| B3 | Zweite Kopie des Zwischenstands; Test mit Ausfall an vielen Stellen | fertig |
| B4 | Nach dem Verschlüsseln Kopfsicherung und Notfallschlüssel anbieten | Befehlszeile fertig, Oberfläche offen |
| B5 | Lesen, Verschlüsseln und Schreiben gleichzeitig; vorher und nachher messen | fertig |

## 2.18.0

- ARM: Raspberry Pi und ARM-PCs, eigener ARM-Live-Stick.
- Alpine und Void (eigene Paketsysteme apk und xbps).
- Windows-Kernel über einen Reparatur-Stick aus der eigenen Windows-ISO, hängende Updates zurücknehmen.

## Grenzen, die fpt offen sagt

- Überschriebene eigene Dateien bringt die Reparatur nicht zurück.
- Nach einem Virus startet das System vielleicht wieder, sauber ist es damit nicht.
- Systeme mit schreibgeschütztem Kern (Silverblue, Bazzite, SteamOS, MicroOS) erkennt fpt und lässt sie unverändert.
- Gentoo, Slackware und NixOS kennt die Reparatur nicht. Dort bleibt die Datenrettung.
- macOS kann nur Apples eigene Wiederherstellung reparieren.
