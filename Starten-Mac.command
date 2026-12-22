#!/bin/sh
# Startet das Festplatten-Toolkit (Programmfenster, fragt nach dem Administratorkennwort).
# Beim ersten Mal lädt es das Programm aus der neuesten Veröffentlichung nach Programm/Mac/ und prüft die Prüfsumme.
d=$(cd "$(dirname "$0")" && pwd)
url=https://github.com/FleXIT01/Festplatten/releases/latest
app="$d/Programm/Mac/Festplatten-Toolkit.app"
if [ ! -d "$app" ]; then
  echo "Lade fpt herunter (rund 15 MB) …"
  mkdir -p "$d/Programm/Mac" && t=$(mktemp -d "$d/Programm/Mac/.laden-XXXXXX") || { echo "Der Ordner $d ist nicht beschreibbar."; exit 1; }
  trap 'rm -rf "$t"' EXIT
  if ! curl -fL --retry 3 -o "$t/fpt-macos-app.zip" "$url/download/fpt-macos-app.zip" || ! curl -fsSL --retry 3 -o "$t/summen" "$url/download/SHA256SUMS.txt"; then
    echo "Herunterladen fehlgeschlagen. Internetverbindung prüfen oder von Hand laden: $url"; exit 1
  fi
  soll=$(awk '$2 == "fpt-macos-app.zip" || $2 == "*fpt-macos-app.zip" { print $1 }' "$t/summen")
  ist=$(shasum -a 256 "$t/fpt-macos-app.zip" | cut -d' ' -f1)
  if [ -z "$soll" ] || [ "$soll" != "$ist" ]; then echo "Prüfsumme stimmt nicht – Datei verworfen. Bitte noch einmal versuchen."; exit 1; fi
  ditto -xk "$t/fpt-macos-app.zip" "$t/aus" && mv "$t/aus/Festplatten-Toolkit.app" "$app" || exit 1
  rm -rf "$t"; trap - EXIT
fi
[ -n "$FPT_NUR_LADEN" ] && exit 0
open "$app"
