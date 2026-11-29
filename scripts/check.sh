#!/usr/bin/env bash
# Lokale Prüfung – ersetzt die CI bei jedem Push (kostet keine GitHub-Actions-Minuten).
# Läuft auf jedem Linux-Rechner mit Go; optional Chrome/Chromium (GUI-Test),
# xorriso/QEMU (Live-System) und libewf/sleuthkit (Referenzvergleiche).
#
#   scripts/check.sh          schnell: Format, vet (alle Systeme), Tests, 32 Bit, Kreuzkompilieren, GUI
#                             (Rauchtest; mit Node.js + Playwright zusätzlich alle Assistenten auf DE/EN)
#   scripts/check.sh --voll   zusätzlich: Fuzzing (je 30 s), Live-ISO bauen
set -uo pipefail
cd "$(dirname "$0")/.."
VOLL=0; [ "${1:-}" = "--voll" ] && VOLL=1
FEHLER=0
schritt() { printf '\n\033[1m== %s\033[0m\n' "$1"; }
ok()      { printf '\033[32m✔ %s\033[0m\n' "$1"; }
fehler()  { printf '\033[31m✖ %s\033[0m\n' "$1"; FEHLER=$((FEHLER+1)); }
lauf()    { local name=$1; shift; if "$@" >/tmp/fpt-check.log 2>&1; then ok "$name"; else fehler "$name"; tail -30 /tmp/fpt-check.log; fi; }

schritt "Format (gofmt)"
f=$(gofmt -l . 2>/dev/null); [ -z "$f" ] && ok "gofmt" || { fehler "gofmt: $f"; }

schritt "go vet für alle Zielsysteme"
for t in linux/amd64 linux/386 linux/arm linux/arm64 windows/amd64 windows/386 windows/arm64 darwin/amd64 darwin/arm64; do
  lauf "vet $t" env GOOS=${t%/*} GOARCH=${t#*/} go vet ./...
done

schritt "Tests"
lauf "go test (64 Bit)" go test ./...
lauf "go test (32 Bit)" env GOARCH=386 go test ./...
# (Testdateien für Windows/macOS prüft „go vet“ oben mit)

schritt "Kreuzkompilieren (alle Programme)"
lauf "Programme bauen" bash -c 'for t in linux/amd64 linux/arm64 linux/386 linux/arm windows/amd64 windows/arm64 windows/386 darwin/amd64 darwin/arm64; do CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build -o /dev/null ./cmd/fpt || exit 1; done'

schritt "Oberfläche mit echtem Browser"
if command -v google-chrome >/dev/null || command -v chromium >/dev/null || command -v chromium-browser >/dev/null || [ -n "${FPT_BROWSER:-}" ]; then
  go build -o /tmp/fpt-check-bin ./cmd/fpt
  lauf "GUI-Rauchtest" go run ./scripts/guismoke /tmp/fpt-check-bin
  lauf "GUI-Rauchtest (Doppelklick)" env GUISMOKE_MODE=noargs DISPLAY=:99 go run ./scripts/guismoke /tmp/fpt-check-bin
  if command -v node >/dev/null && node -e "require('playwright')" 2>/dev/null; then
    lauf "Alle Assistenten (Deutsch + Englisch, Aufträge per Klick)" node scripts/guitest/guitest.js /tmp/fpt-check-bin
  else
    echo "– Assistenten-Test übersprungen (Node.js + Playwright fehlen)"
  fi
else
  echo "– übersprungen (kein Chrome/Chromium)"
fi

if [ $VOLL = 1 ]; then
  schritt "Fuzzing (je 30 s)"
  for t in $(grep -rho '^func Fuzz[A-Za-z0-9_]*' --include=*_test.go internal | sort -u | sed 's/func //'); do
    for pkg in $(grep -rl "^func $t(" --include=*_test.go internal | xargs -n1 dirname | sort -u); do
      lauf "fuzz $pkg $t" go test "./$pkg" -run '^$' -fuzz "^$t\$" -fuzztime 30s
    done
  done
  schritt "Live-ISO"
  if command -v xorriso >/dev/null && [ "$(id -u)" = 0 ]; then
    lauf "Live-ISO bauen" ./scripts/build-live.sh
  else
    echo "– übersprungen (braucht root und xorriso)"
  fi
fi

echo
if [ $FEHLER = 0 ]; then printf '\033[32;1mAlles in Ordnung.\033[0m\n'; else printf '\033[31;1m%d Prüfung(en) fehlgeschlagen.\033[0m\n' $FEHLER; exit 1; fi
