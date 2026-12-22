#!/bin/sh
# Prüft fpt gegen echte Apple-DMG-Dateien (nur macOS, braucht hdiutil):
# alle Kompressionsarten (zlib, bzip2, LZFSE, LZMA) sowie mehrteilige DMG
# (hdiutil segment → .dmg + .002.dmgpart …). fpt muss jeweils bitgenau dasselbe
# Rohabbild liefern wie hdiutil selbst, und gelöschte/vorhandene Dateien finden.
# Aufruf: scripts/dmgcheck.sh PFAD/ZU/fpt
set -eu
FPT=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
mkdir -p "$W/inhalt/Fotos"
for i in 1 2 3 4 5 6; do head -c 1500000 /dev/urandom > "$W/inhalt/Fotos/IMG_000$i.JPG"; done
echo "Hallo von fpt" > "$W/inhalt/liesmich.txt"
fail=0
# hdiutil scheitert auf ausgelasteten Rechnern gelegentlich („Resource busy“): bis zu dreimal versuchen und
# den Grund zeigen. fpt selbst wird nie wiederholt – scheitert es, ist die Prüfung rot.
hdi() {
  for versuch in 1 2 3; do
    if hdiutil "$@" >"$W/hdiutil.log" 2>&1; then return 0; fi
    echo "– hdiutil $1 fehlgeschlagen (Versuch $versuch):"; tail -n 3 "$W/hdiutil.log"; sleep 5
  done
  echo "✖ hdiutil $1 dreimal fehlgeschlagen"; return 1
}
fpt_image() { "$FPT" image create "$1" "$2" --no-color --yes >/dev/null || { echo "✖ fpt image create $(basename "$1") fehlgeschlagen"; return 1; }; }
for fmt in UDZO UDBZ ULFO ULMO; do
  for fs in HFS+ APFS; do
    n="$fmt-$(echo $fs | tr -d +)"
    if ! hdiutil create -quiet -srcfolder "$W/inhalt" -fs "$fs" -volname FPTTEST -format "$fmt" -o "$W/$n.dmg"; then
      echo "– $n: hdiutil kann dieses Format hier nicht erzeugen, übersprungen"; continue
    fi
    hdi convert "$W/$n.dmg" -format UDTO -ov -o "$W/$n-ref" # Rohabbild als Referenz (.cdr)
    ref=$(shasum -a 256 "$W/$n-ref.cdr" | cut -d' ' -f1)
    fpt_image "$W/$n.dmg" "$W/$n-fpt.img"
    got=$(shasum -a 256 "$W/$n-fpt.img" | cut -d' ' -f1)
    if [ "$ref" = "$got" ]; then echo "✔ $n: bitgenau wie hdiutil"; else echo "✖ $n: weicht ab"; fail=1; fi
    # mehrteilig: in 2-MB-Segmente teilen
    hdi segment -segmentSize 2m -ov -o "$W/$n-teil" "$W/$n.dmg"
    parts=$(ls "$W" | grep -c "^$n-teil")
    fpt_image "$W/$n-teil.dmg" "$W/$n-teil.img"
    got=$(shasum -a 256 "$W/$n-teil.img" | cut -d' ' -f1)
    if [ "$ref" = "$got" ]; then echo "✔ $n mehrteilig ($parts Dateien): bitgenau"; else echo "✖ $n mehrteilig: weicht ab"; fail=1; fi
    if "$FPT" undelete "$W/$n-teil.dmg" --all --no-color 2>&1 | grep -q "IMG_0006.JPG"; then
      echo "✔ $n: Dateien im Dateisystem gefunden"
    else
      echo "✖ $n: Dateien nicht gefunden"; fail=1
    fi
    rm -f "$W"/*.img "$W"/*.cdr
  done
done
exit $fail
