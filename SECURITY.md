# Sicherheit · Security

🇬🇧 English version: [below](#english)

fpt arbeitet mit Administratorrechten direkt auf Laufwerken – Fehler können Daten kosten oder
fremden Code einschleusen. Sicherheitsmeldungen haben deshalb Vorrang vor allem anderen.

## Unterstützte Versionen

| Version | Sicherheitskorrekturen |
|---|---|
| [neueste Version](https://github.com/FleXIT01/Festplatten/releases/latest) | ✅ |
| ältere Versionen | ❌ – bitte aktualisieren (*Info & Hilfe → Version & Aktualisierung* oder `fpt update --install`) |

Korrekturen erscheinen als neue Version; fpt aktualisiert sich auf Wunsch selbst.

## Schwachstelle melden

**Bitte keine öffentlichen Issues mit Einzelheiten zu Schwachstellen.**

1. Auf GitHub im Projekt **Security → Report a vulnerability** wählen
   ([direkt](https://github.com/FleXIT01/Festplatten/security/advisories/new)). Die Meldung ist nur für
   dich und den Herausgeber sichtbar.
2. Hilfreich sind: betroffene Version (`fpt --version`), Betriebssystem, Schritte zum Nachstellen,
   erwartete und tatsächliche Wirkung – bei Dateiformaten gern eine (verkleinerte) Beispieldatei.
3. Ist der Meldeweg nicht verfügbar, ein Issue **ohne Einzelheiten** öffnen („Bitte um Kontakt wegen
   Sicherheitsproblem“) – wir melden uns.

Was du erwarten kannst:

* Eingangsbestätigung in der Regel innerhalb von 7 Tagen.
* Eine erste Einschätzung (bestätigt / kein Problem / mehr Informationen nötig) innerhalb von 14 Tagen.
* Bestätigte Lücken werden so schnell wie möglich behoben; die Veröffentlichung der Einzelheiten
  stimmen wir mit dir ab. Auf Wunsch wirst du im CHANGELOG genannt.

fpt ist ein Freizeitprojekt ohne Bug-Bounty-Programm.

### Was zählt (Beispiele)

* Codeausführung, Pfad-Traversal oder Speicherfehler beim Einlesen fremder Images, Dateisysteme,
  Archive, Zertifikate oder Netzwerkantworten
* Schreiben auf ein Laufwerk ohne Bestätigung, oder auf ein anderes als das gewählte
* Umgehen des Schreibschutzes bei Rettung/Forensik
* Fälschbare Lösch-Zertifikate oder Signaturen
* Zugriff auf die Oberfläche bzw. Handy-Fernbedienung ohne Zugangsschlüssel
* Updates, die ohne gültige Signatur installiert werden

### Was nicht zählt

* Handlungen, die ein angemeldeter Administrator ohnehin ausführen darf (z. B. bewusst
  `--force-system` auf das eigene Systemlaufwerk)
* Fehlende Härtung ohne konkreten Angriffsweg
* Warnungen von Virenscannern oder Play Protect ohne nachgewiesenes Schadverhalten
  (bitte trotzdem als normales Issue melden)

## Echtheit von Downloads prüfen

Jede Veröffentlichung enthält `SHA256SUMS.txt` und die Signatur `SHA256SUMS.txt.sig` (Ed25519).
fpt prüft beides bei jedem Selbst-Update und installiert nichts ohne gültige Signatur.

Von Hand (Linux, macOS mit Homebrew-OpenSSL, Windows mit Git Bash/WSL – OpenSSL 3.0 oder neuer), im
Ordner mit den heruntergeladenen Dateien:

```bash
KEY=FS11unejaZUpoyE+N6Dq6EqUqmw/+OZ8THxWnU7UH3s=
{ printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; echo "$KEY" | base64 -d; } > fpt-pub.der
openssl pkey -pubin -inform DER -in fpt-pub.der -out fpt-pub.pem
{ printf 'fpt-sha256sums-v1\n'; cat SHA256SUMS.txt; } > signiert.txt
base64 -d SHA256SUMS.txt.sig > sig.bin
openssl pkeyutl -verify -pubin -inkey fpt-pub.pem -rawin -in signiert.txt -sigfile sig.bin
sha256sum -c --ignore-missing SHA256SUMS.txt
```

Erwartet: `Signature Verified Successfully` und `OK` bei jeder geladenen Datei. Der öffentliche
Schlüssel steht auch in [`internal/updsign/keys.txt`](internal/updsign/keys.txt) und ist in fpt eingebaut.

**Android-App** (`fpt-fernbedienung.apk`): Signaturzertifikat „CN=Festplatten-Toolkit Android“,
SHA-256-Fingerabdruck

```
61:FB:6C:CE:E4:9C:A2:0A:4B:6F:7C:E3:70:99:2D:A1:BC:9A:15:90:25:2A:DF:6B:33:9C:53:4F:66:EA:AA:F0
```

Prüfen mit `apksigner verify --print-certs fpt-fernbedienung.apk`.

**Nachbauen:** Die Programme jeder Veröffentlichung sind bitgleich nachbaubar: `BUILDINFO.txt` und die gewünschten
Dateien in einen Ordner laden, dann im Repository `go run ./scripts/reproduce ORDNER`.

## Sicherheitsmerkmale im Überblick

* **Keine Telemetrie.** fpt sendet keine Nutzungsdaten. Ins Internet geht es nur auf ausdrücklichen
  Wunsch: Update-Prüfung, Herunterladen von Live-/Linux-ISOs, optionaler RFC-3161-Zeitstempel,
  Zentrale bzw. Netzwerk-Rettung im eigenen Netz.
* **Updates:** nur über https, Prüfsumme plus Ed25519-Signatur, neue Fassung wird vor dem Austausch
  probeweise gestartet.
* **Oberfläche:** lauscht nur auf `127.0.0.1`, zufälliger Zugangsschlüssel je Start, Schutz vor
  DNS-Rebinding, Content-Security-Policy ohne Inline-Skripte.
* **Handy-Fernbedienung:** TLS mit eigenem Zertifikat, dessen Fingerabdruck im QR-Code steckt
  (Pinning); ohne Zugangsschlüssel kein Zugriff.
* **Laufwerke:** Systemlaufwerke gesperrt, Bestätigungswort vor zerstörerischen Aktionen,
  Laufwerksidentität wird vor dem ersten Schreiben erneut geprüft, Rettung nur lesend.
* **Fremde Daten:** alle Parser für Dateisysteme, Images, Archive und Netzwerkprotokolle werden
  laufend gefuzzt (auch als 32-Bit-Programm); Pfade aus fremden Daten werden auf den Zielordner begrenzt.
* **Zertifikate:** Lösch-Zertifikate sind Ed25519-signiert und per Hash-Kette verknüpft
  (`fpt cert verify`), optional mit RFC-3161-Zeitstempel.

---

<a id="english"></a>

## English

### Supported versions

Only the [latest release](https://github.com/FleXIT01/Festplatten/releases/latest) receives security fixes. Update via
*Info & Help → Version & Update* or `fpt update --install`.

### Reporting a vulnerability

**Please do not open public issues with vulnerability details.** Use **Security → Report a
vulnerability** on GitHub ([direct link](https://github.com/FleXIT01/Festplatten/security/advisories/new)).
Include the version (`fpt --version`), OS, steps to reproduce and impact – for file-format bugs a
(minimised) sample file helps. If that route is unavailable, open an issue **without details** asking
for contact.

You can expect an acknowledgement within about 7 days and a first assessment within 14 days. Fixes
ship as a new release; disclosure is coordinated with you, and you can be credited in the CHANGELOG.
This is a spare-time project without a bug bounty.

In scope: code execution, path traversal or memory errors when parsing untrusted images, file systems,
archives, certificates or network responses; writes without confirmation or to the wrong drive;
bypassing write protection during recovery/forensics; forgeable erasure certificates or signatures;
access to the web UI or phone remote control without the access token; updates installed without a
valid signature.

Out of scope: actions an administrator may perform anyway (e.g. deliberate `--force-system`),
missing hardening without a concrete attack path, antivirus/Play Protect warnings without proven
malicious behaviour (please still report those as a normal issue).

### Verifying downloads

Every release ships `SHA256SUMS.txt` and an Ed25519 signature `SHA256SUMS.txt.sig`; fpt checks both
on every self-update. To verify by hand (OpenSSL 3.0+), run the commands from the German section above
in the download folder – expected output: `Signature Verified Successfully` and `OK` for each file.
Public key: `FS11unejaZUpoyE+N6Dq6EqUqmw/+OZ8THxWnU7UH3s=` (also in
[`internal/updsign/keys.txt`](internal/updsign/keys.txt)).

Android app signing certificate SHA-256:
`61:FB:6C:CE:E4:9C:A2:0A:4B:6F:7C:E3:70:99:2D:A1:BC:9A:15:90:25:2A:DF:6B:33:9C:53:4F:66:EA:AA:F0`.

The binaries of every release are bit-for-bit reproducible: download `BUILDINFO.txt` and the files into a
folder, then run `go run ./scripts/reproduce FOLDER` in the repository.

### Security properties

No telemetry; network access only on explicit request (update check, ISO downloads, optional RFC 3161
timestamps, your own fleet server). Updates over https with checksum plus Ed25519 signature and a test
start before replacement. Web UI bound to `127.0.0.1` with a per-start random token, DNS-rebinding
protection and a CSP without inline scripts. Phone remote control uses TLS with certificate pinning via
the QR code. System drives are locked, destructive actions require a typed confirmation, drive identity
is re-checked before the first write, recovery is read-only. All parsers for untrusted data are fuzzed
continuously (including 32-bit builds). Erasure certificates are Ed25519-signed and hash-chained.
