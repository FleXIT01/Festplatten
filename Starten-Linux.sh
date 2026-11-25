#!/bin/sh
# Startet das Festplatten-Toolkit (Programmfenster, fragt nach dem Kennwort).
# Einmalig ins Anwendungsmenü eintragen:  ./Starten-Linux.sh install-desktop
d=$(cd "$(dirname "$0")" && pwd)
case "$(uname -m)" in
  x86_64|amd64) p="$d/Programm/Linux/fpt" ;;
  aarch64|arm64) p="$d/Programm/Linux/fpt-arm64" ;;
  *) echo "Für $(uname -m) bitte die passende Datei von der Release-Seite laden."; exit 1 ;;
esac
if [ ! -f "$p" ]; then echo "Programm fehlt: $p"; exit 1; fi
chmod +x "$p" 2>/dev/null
if [ $# -eq 0 ]; then set -- gui; fi
exec "$p" "$@"
