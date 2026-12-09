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
keytool -genkeypair -keystore "$KS" -storetype PKCS12 -storepass "$PASS" -keypass "$PASS" -alias fpt \
  -keyalg EC -groupname secp256r1 -validity 36500 -dname "CN=Festplatten-Toolkit Android" >/dev/null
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
