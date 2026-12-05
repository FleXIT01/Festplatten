#!/bin/sh
# Prüft das Entschlüsseln der VeraCrypt-Systemverschlüsselung gegen Abbilder echter, mit VeraCrypt
# systemverschlüsselter Laufwerke aus der Testsammlung von cryptsetup (GPL – deshalb nicht im
# fpt-Repository): BIOS/MBR mit SHA-256 (nur Systempartition bzw. ganzes Laufwerk) und EFI/GPT
# mit SHA-512. Erwartung wie in cryptsetups eigenem Test: Dateisystemkennung DEAD-BABE.
# Braucht Netzzugang zu gitlab.com, curl und xz.  Aufruf: scripts/vc-system-refcheck.sh
set -eu
cd "$(dirname "$0")/.."
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
URL=https://gitlab.com/cryptsetup/cryptsetup/-/raw/main/tests/tcrypt-images.tar.xz
if ! curl -sSfL -o "$W/img.tar.xz" "$URL"; then
  echo "– übersprungen: $URL nicht erreichbar"; exit 0
fi
tar xJf "$W/img.tar.xz" -C "$W" --wildcards '*/sys_vc_*'
DIR=$(dirname "$(find "$W" -name 'sys_vc_*' | head -1)")
FPT_TCRYPT_IMAGES="$DIR" go test -count=1 -run 'TestVeraCryptSystemReference' -v ./internal/fde
