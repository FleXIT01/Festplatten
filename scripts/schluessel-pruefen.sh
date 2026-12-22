#!/usr/bin/env bash
# Prüft, ob die gesicherten Signierschlüssel vollständig sind und zu den veröffentlichten Versionen passen.
# Liest nur, schickt nichts ins Netz. Die Vergleichswerte unten sind öffentlich (stecken in jeder Version).
#
#   bash scripts/schluessel-pruefen.sh [ORDNER]      (ohne Angabe: ~/fpt-schluessel)
set -uo pipefail
APK_CERT=61fb6ccee49ca20a4b6f7ce370992da1bc9a1590252adf6b339c534f66eaaaf0
APT_FP=45AC995E3972394DCF932623CDB1260FFFC66653
ROOT=$(cd "$(dirname "$0")/.." && pwd)
DIR=${1:-$HOME/fpt-schluessel}
bad=0
ok()   { echo "✔ $1"; }
fail() { echo "✘ $1"; bad=1; }
for c in openssl gpg; do command -v $c >/dev/null || { echo "$c fehlt – Ubuntu: sudo apt install openssl gnupg"; exit 2; }; done

f=$DIR/fpt-update-key.pem
if [ ! -f "$f" ]; then fail "Update-Schlüssel: $f fehlt"
else
  pub=$(openssl pkey -in "$f" -pubout -outform DER 2>/dev/null | tail -c 32 | base64)
  if [ -n "$pub" ] && grep -qxF "$pub" "$ROOT/internal/updsign/keys.txt"; then ok "Update-Schlüssel passt"
  else fail "Update-Schlüssel ist beschädigt oder ein anderer"; fi
fi

f=$DIR/fpt-apt-key.asc
if [ ! -f "$f" ]; then fail "Paketquellen-Schlüssel: $f fehlt"
else
  G=$(mktemp -d "${TMPDIR:-/tmp}/fptg.XXXXXX")
  trap 'gpgconf --homedir "$G" --kill all 2>/dev/null; rm -rf "$G"' EXIT
  gpg --homedir "$G" --batch --import "$f" 2>/dev/null
  if echo test | gpg --homedir "$G" --batch --local-user "$APT_FP" --detach-sign >/dev/null 2>&1; then ok "Paketquellen-Schlüssel passt"
  else fail "Paketquellen-Schlüssel ist beschädigt oder ein anderer"; fi
fi

f=$DIR/fpt-android.jks
if [ ! -f "$f" ]; then fail "Android-Schlüssel: $f fehlt"
else
  read -r -s -p "Passwort zur fpt-android.jks (wird nicht angezeigt): " FPT_KS_PASS; echo
  export FPT_KS_PASS
  if ! openssl pkcs12 -in "$f" -passin env:FPT_KS_PASS -noout 2>/dev/null; then fail "Android-Schlüssel: Passwort falsch oder Datei beschädigt"
  else
    cert=$(openssl pkcs12 -in "$f" -passin env:FPT_KS_PASS -nokeys 2>/dev/null | openssl x509 -outform DER 2>/dev/null | openssl dgst -sha256 -r | cut -d' ' -f1)
    a=$(openssl pkcs12 -in "$f" -passin env:FPT_KS_PASS -nokeys 2>/dev/null | openssl x509 -noout -pubkey 2>/dev/null)
    b=$(openssl pkcs12 -in "$f" -passin env:FPT_KS_PASS -nocerts -nodes 2>/dev/null | openssl pkey -pubout 2>/dev/null)
    if [ "$cert" = "$APK_CERT" ] && [ -n "$b" ] && [ "$a" = "$b" ]; then ok "Android-Schlüssel und Passwort passen"
    else fail "Android-Schlüssel: Passwort stimmt, es ist aber ein anderer Schlüssel als in der veröffentlichten App"; fi
  fi
fi
echo
if [ $bad = 0 ]; then echo "Alles in Ordnung."; else echo "Mindestens ein Schlüssel passt nicht."; fi
exit $bad
