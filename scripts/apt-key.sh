#!/usr/bin/env bash
# Erzeugt einmalig den GPG-Schlüssel, mit dem die Paketquellen für apt (Ubuntu/Debian) und
# dnf/zypper (Fedora/openSUSE) signiert werden, und trägt ihn als GitHub-Secret APT_SIGNING_KEY ein.
#
#   bash scripts/apt-key.sh              (im Ordner Festplatten; braucht gpg, optional gh)
#
# Die Datei fpt-apt-key.asc gut aufheben (USB-Stick/Passwort-Manager), nie hochladen – ohne sie
# können Nutzer der Paketquelle später keine neuen Versionen mehr bekommen.
set -euo pipefail
OUT=${1:-fpt-apt-key.asc}
if [ -e "$OUT" ]; then echo "$OUT gibt es schon – nicht überschrieben."; exit 1; fi
command -v gpg >/dev/null || { echo "gpg fehlt – Ubuntu: sudo apt install gnupg · macOS: brew install gnupg"; exit 1; }
umask 077
G=$(mktemp -d "${TMPDIR:-/tmp}/fptg.XXXXXX")
trap 'gpgconf --homedir "$G" --kill all 2>/dev/null; rm -rf "$G"' EXIT
gpg --homedir "$G" --batch --passphrase '' --quick-gen-key "Festplatten-Toolkit Paketquelle" ed25519 sign never 2>/dev/null
FP=$(gpg --homedir "$G" --batch --with-colons --list-secret-keys | awk -F: '/^fpr/{print $10;exit}')
gpg --homedir "$G" --batch --armor --export-secret-keys "$FP" > "$OUT"
B64=$(base64 < "$OUT" | tr -d '\n')
echo
echo "Schlüssel erzeugt: $OUT  (gut aufheben, nie hochladen)"
echo "Fingerabdruck: $FP"
echo
echo "GitHub-Secret  Name: APT_SIGNING_KEY"
if command -v gh >/dev/null && gh auth status >/dev/null 2>&1; then
  read -r -p "   Jetzt mit gh eintragen? [j/N] " a
  if [ "${a:-n}" = j ] || [ "${a:-n}" = J ]; then
    printf '%s' "$B64" | gh secret set APT_SIGNING_KEY && echo "   eingetragen."
  else
    echo "   Wert: $B64"
  fi
else
  echo "   Wert: $B64"
  echo "   (auf github.com: Settings → Secrets and variables → Actions → New repository secret)"
fi
echo
echo "Außerdem einmalig: Settings → Pages → Source: „GitHub Actions“ auswählen."
