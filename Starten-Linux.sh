#!/bin/sh
# Startet das Festplatten-Toolkit (Programmfenster, fragt nach dem Kennwort).
# Beim ersten Mal lädt es das Programm aus der neuesten Veröffentlichung nach Programm/Linux/ und prüft die
# Prüfsumme. Einmalig ins Anwendungsmenü eintragen:  ./Starten-Linux.sh install-desktop
d=$(cd "$(dirname "$0")" && pwd)
url=https://github.com/FleXIT01/Festplatten/releases/latest
melde() { echo "$1" >&2; if [ ! -t 2 ] && command -v notify-send >/dev/null 2>&1; then notify-send "Festplatten-Toolkit" "$1"; fi; }
case "$(uname -m)" in
  x86_64|amd64) datei=fpt-linux-amd64 p="$d/Programm/Linux/fpt" ;;
  aarch64|arm64) datei=fpt-linux-arm64 p="$d/Programm/Linux/fpt-arm64" ;;
  armv7*|armv8l) datei=fpt-linux-armv7 p="$d/Programm/Linux/fpt-armv7" ;;
  i?86) datei=fpt-linux-386 p="$d/Programm/Linux/fpt-386" ;;
  *) melde "Für $(uname -m) gibt es kein fertiges Programm. Siehe $url"; exit 1 ;;
esac
hole() { if command -v curl >/dev/null 2>&1; then curl -fL --retry 3 -o "$2" "$1"; else wget -O "$2" "$1"; fi; }
if [ ! -f "$p" ]; then
  melde "Lade fpt herunter (rund 17 MB) …"
  mkdir -p "$d/Programm/Linux" && t=$(mktemp -d "$d/Programm/Linux/.laden-XXXXXX") || { melde "Der Ordner $d ist nicht beschreibbar."; exit 1; }
  trap 'rm -rf "$t"' EXIT
  if ! hole "$url/download/$datei" "$t/$datei" || ! hole "$url/download/SHA256SUMS.txt" "$t/summen"; then
    melde "Herunterladen fehlgeschlagen. Internetverbindung prüfen oder von Hand laden: $url"; exit 1
  fi
  soll=$(awk -v f="$datei" '$2 == f || $2 == "*" f { print $1 }' "$t/summen")
  ist=$(sha256sum "$t/$datei" | cut -d' ' -f1)
  if [ -z "$soll" ] || [ "$soll" != "$ist" ]; then melde "Prüfsumme stimmt nicht – Datei verworfen. Bitte noch einmal versuchen."; exit 1; fi
  chmod +x "$t/$datei" && mv "$t/$datei" "$p" || exit 1
  rm -rf "$t"; trap - EXIT
fi
[ -n "$FPT_NUR_LADEN" ] && exit 0
chmod +x "$p" 2>/dev/null
if [ $# -eq 0 ]; then set -- gui; fi
exec "$p" "$@"
