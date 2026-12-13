#!/usr/bin/env bash
# Erzeugt einmalig den Signierschlüssel für fpt-Veröffentlichungen (Ed25519).
#
#   bash scripts/update-key.sh            (im Ordner Festplatten; braucht openssl)
#
# Danach:
#   1. Den geheimen Teil als GitHub-Secret FPT_UPDATE_KEY eintragen (das Skript bietet es mit „gh“ an).
#   2. Den öffentlichen Teil in internal/updsign/keys.txt eintragen (macht das Skript) und hochladen
#      – oder die Zeile an den Entwickler schicken.
#   3. fpt-update-key.pem gut aufheben (USB-Stick/Passwort-Manager), nie hochladen.
# Ab der nächsten Veröffentlichung signiert der Release-Bau SHA256SUMS.txt; fpt-Fassungen mit
# eingebautem Schlüssel aktualisieren nur noch signierte Veröffentlichungen.
set -euo pipefail
OUT=${1:-fpt-update-key.pem}
if [ -e "$OUT" ]; then echo "$OUT gibt es schon – nicht überschrieben."; exit 1; fi
if ! command -v openssl >/dev/null; then
  echo "openssl fehlt – Ubuntu: sudo apt install openssl · Termux: pkg install openssl-tool · macOS: vorhanden"; exit 1
fi
umask 077
openssl genpkey -algorithm ed25519 -out "$OUT" 2>/dev/null || { echo "openssl kann kein Ed25519 (zu alt?) – bitte openssl 1.1.1 oder neuer"; rm -f "$OUT"; exit 1; }
PUB=$(openssl pkey -in "$OUT" -pubout -outform DER | tail -c 32 | base64)
B64=$(base64 < "$OUT" | tr -d '\n')
echo
echo "Schlüssel erzeugt: $OUT  (gut aufheben, nie hochladen)"
echo
echo "1) GitHub-Secret  Name: FPT_UPDATE_KEY"
if command -v gh >/dev/null && gh auth status >/dev/null 2>&1; then
  read -r -p "   Jetzt mit gh eintragen? [j/N] " a
  if [ "${a:-n}" = j ] || [ "${a:-n}" = J ]; then
    printf '%s' "$B64" | gh secret set FPT_UPDATE_KEY && echo "   eingetragen."
  else
    echo "   Wert: $B64"
  fi
else
  echo "   Wert: $B64"
  echo "   (auf github.com: Settings → Secrets and variables → Actions → New repository secret)"
fi
echo
echo "2) Öffentlicher Schlüssel: $PUB"
if [ -f internal/updsign/keys.txt ]; then
  echo "$PUB" >> internal/updsign/keys.txt
  echo "   in internal/updsign/keys.txt eingetragen – hochladen mit:"
  echo "   git add internal/updsign/keys.txt && git commit -m 'Signierschlüssel für Veröffentlichungen' && git push"
else
  echo "   in internal/updsign/keys.txt eintragen (oder diese Zeile dem Entwickler schicken)"
fi
