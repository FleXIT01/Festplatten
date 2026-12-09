#!/usr/bin/env bash
# Erzeugt EINMALIG den Signierschlüssel der Android-App und zeigt, was in GitHub einzutragen ist.
# Android installiert ein Update nur, wenn es mit demselben Schlüssel signiert ist wie die installierte
# App – der Schlüssel muss also gut aufbewahrt werden (Datei sichern!) und darf nicht verloren gehen.
#
#   scripts/android-key.sh            → fpt-android.jks im aktuellen Ordner
set -euo pipefail
KS=${1:-fpt-android.jks}
[ -e "$KS" ] && { echo "$KS gibt es schon – nicht überschreiben (sonst können Nutzer nicht mehr aktualisieren)." >&2; exit 1; }
PASS=$(head -c 24 /dev/urandom | base64 | tr -d '/+=' | head -c 32)
# 1. keytool aus dem JDK selbst (in Termux zeigt „keytool“ im PATH teils auf ein Android-Programm, das abstürzt)
kt=""
if command -v java >/dev/null 2>&1; then
  jh=$(dirname "$(dirname "$(readlink -f "$(command -v java)")")")
  [ -x "$jh/bin/keytool" ] && kt="$jh/bin/keytool"
fi
[ -z "$kt" ] && command -v keytool >/dev/null 2>&1 && kt=keytool
made=""
if [ -n "$kt" ] && ( "$kt" -genkeypair -keystore "$KS" -storetype PKCS12 -storepass "$PASS" -keypass "$PASS" -alias fpt \
  -keyalg EC -groupname secp256r1 -validity 36500 -dname "CN=Festplatten-Toolkit Android"; exit $? ) >/dev/null 2>&1 && [ -s "$KS" ]; then
  made=keytool
else
  rm -f "$KS"
  # 2. ohne funktionierendes keytool: gleiches Format mit openssl (Termux: pkg install openssl-tool)
  command -v openssl >/dev/null 2>&1 || { echo "keytool geht hier nicht und openssl fehlt – in Termux: pkg install openssl-tool, dann nochmal." >&2; exit 1; }
  tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
  openssl ecparam -name prime256v1 -genkey -noout -out "$tmp/k.pem"
  openssl req -new -x509 -key "$tmp/k.pem" -sha256 -days 36500 -subj "/CN=Festplatten-Toolkit Android" -out "$tmp/c.pem"
  openssl pkcs12 -export -inkey "$tmp/k.pem" -in "$tmp/c.pem" -name fpt -out "$KS" -passout "pass:$PASS"
  made=openssl
fi
echo "Schlüssel erzeugt: $KS  (bitte sicher aufbewahren, z. B. im Passwortmanager oder auf einem Stick)"
echo
echo "In GitHub: Repository → Settings → Secrets and variables → Actions → New repository secret"
echo
echo "1) Name: ANDROID_KEYSTORE_PASS"
echo "   Wert: $PASS"
echo
echo "2) Name: ANDROID_KEYSTORE_B64"
echo "   Wert: (die ganze folgende Zeile)"
base64 -w0 "$KS"; echo
