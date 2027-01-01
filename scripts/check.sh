#!/usr/bin/env bash
# Lokale Prüfung vor jedem Push – dasselbe prüft GitHub danach noch einmal („Test und Build“).
# Läuft auf jedem Linux-Rechner mit Go; optional Chrome/Chromium (GUI-Test),
# xorriso/QEMU (Live-System) und libewf/sleuthkit (Referenzvergleiche).
#
#   scripts/check.sh          schnell: Format, vet (alle Systeme), Tests, 32 Bit, Kreuzkompilieren, GUI
#                             (Rauchtest; mit Node.js + Playwright zusätzlich alle Assistenten auf DE/EN)
#   scripts/check.sh --voll   zusätzlich: Fuzzing (je 30 s, als 32-Bit-Programm je 15 s), Referenzabbilder
#                             (VeraCrypt-Systemverschlüsselung, braucht Netz), Live-ISO bauen
set -uo pipefail
cd "$(dirname "$0")/.."
VOLL=0; [ "${1:-}" = "--voll" ] && VOLL=1
FEHLER=0
schritt() { printf '\n\033[1m== %s\033[0m\n' "$1"; }
ok()      { printf '\033[32m✔ %s\033[0m\n' "$1"; }
fehler()  { printf '\033[31m✖ %s\033[0m\n' "$1"; FEHLER=$((FEHLER+1)); }
# lauf NAME BEFEHL…: Ausgabe in ein eigenes Protokoll; bei Fehlern das Wesentliche zeigen –
# bei Go-Tests die fehlgeschlagenen Pakete und Tests, Panics und Zeitüberschreitungen samt Umgebung
# (ein bloßes „tail“ schnitt früher genau den Paketnamen ab).
LOGS=$(mktemp -d /tmp/fpt-check.XXXXXX)
lauf() {
  local name=$1; shift
  local log; log="$LOGS/$(printf '%s' "$name" | tr -c 'A-Za-z0-9._-' '_').log"
  if "$@" >"$log" 2>&1; then ok "$name"; return; fi
  fehler "$name"
  if grep -qE '^(--- FAIL|panic:|FAIL)' "$log"; then
    grep -E -A15 '^--- FAIL|^panic:' "$log" | head -60
    echo "Fehlgeschlagene Pakete:"
    grep -E '^FAIL[[:space:]]' "$log" || echo "  (keine Paketzeile – siehe Protokoll)"
  else
    tail -30 "$log"
  fi
  echo "Vollständiges Protokoll: $log"
}

schritt "Format (gofmt)"
f=$(gofmt -l . 2>/dev/null); [ -z "$f" ] && ok "gofmt" || { fehler "gofmt: $f"; }

schritt "go vet für alle Zielsysteme"
for t in linux/amd64 linux/386 linux/arm linux/arm64 windows/amd64 windows/386 windows/arm64 darwin/amd64 darwin/arm64; do
  lauf "vet $t" env GOOS=${t%/*} GOARCH=${t#*/} go vet ./...
done

schritt "Tests"
lauf "go test (64 Bit)" go test -timeout 30m ./...
# 32 Bit: Die VeraCrypt-Referenztests leiten Schlüssel mit den echten Rundenzahlen ab (bis 500 000 je
# Verfahren); ohne 64-Bit-Register dauert das im Paket fde rund 8–9 Minuten. Unter Last überschritt es
# Gos Standardlimit von 10 Minuten je Paket – daher ein ausdrückliches, großzügiges Limit.
lauf "go test (32 Bit)" env GOARCH=386 go test -timeout 60m ./...
# (Testdateien für Windows/macOS prüft „go vet“ oben mit)

schritt "Kreuzkompilieren (alle Programme)"
lauf "Programme bauen" bash -c 'for t in linux/amd64 linux/arm64 linux/386 linux/arm windows/amd64 windows/arm64 windows/386 darwin/amd64 darwin/arm64; do CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build -o /dev/null ./cmd/fpt || exit 1; done'

schritt "Harte Abbrüche (fpt mittendrin abschießen, dann fortsetzen)"
if command -v python3 >/dev/null; then
  go build -o "$LOGS/fpt" ./cmd/fpt
  lauf "Abbruchtest" python3 -I scripts/abbruchtest.py "$LOGS/fpt" --mb 200 --runden 1
else
  echo "– übersprungen (python3 fehlt)"
fi

schritt "Oberfläche mit echtem Browser"
if command -v google-chrome >/dev/null || command -v chromium >/dev/null || command -v chromium-browser >/dev/null || [ -n "${FPT_BROWSER:-}" ]; then
  # Testbau mit dem Testschlüssel für signierte Veröffentlichungen (scripts/guitest/testkey.json)
  go build -ldflags "-X github.com/flexit01/festplatten/internal/updsign.testKey=$(sed -n 's/.*"public":"\([^"]*\)".*/\1/p' scripts/guitest/testkey.json)" -o /tmp/fpt-check-bin ./cmd/fpt
  lauf "GUI-Rauchtest" go run ./scripts/guismoke /tmp/fpt-check-bin
  lauf "GUI-Rauchtest (Doppelklick)" env GUISMOKE_MODE=noargs DISPLAY=:99 go run ./scripts/guismoke /tmp/fpt-check-bin
  if command -v node >/dev/null && node -e "require('playwright')" 2>/dev/null; then
    lauf "Alle Assistenten (alle 7 Sprachen, Aufträge per Klick)" node scripts/guitest/guitest.js /tmp/fpt-check-bin
  else
    echo "– Assistenten-Test übersprungen (Node.js + Playwright fehlen)"
  fi
else
  echo "– übersprungen (kein Chrome/Chromium)"
fi

if [ $VOLL = 1 ]; then
  ZIELE=$(for t in $(grep -rho '^func Fuzz[A-Za-z0-9_]*' --include=*_test.go internal | sort -u | sed 's/func //'); do
    for pkg in $(grep -rl "^func $t(" --include=*_test.go internal | xargs -n1 dirname | sort -u); do echo "$pkg:$t"; done
  done)
  schritt "Fuzzing (je 30 s)"
  for z in $ZIELE; do
    lauf "fuzz ${z%%:*} ${z#*:}" go test "./${z%%:*}" -run '^$' -fuzz "^${z#*:}\$" -fuzztime 30s
  done
  # Als 32-Bit-Programm: Nur hier werden 32-Bit-Werte aus Dateiköpfen beim Umwandeln in int negativ –
  # solche Abstürze kann das 64-Bit-Fuzzing grundsätzlich nicht finden (ohne Abdeckungsführung, daher kürzer).
  schritt "Fuzzing als 32-Bit-Programm (je 15 s)"
  for z in $ZIELE; do
    lauf "fuzz 386 ${z%%:*} ${z#*:}" env GOARCH=386 go test "./${z%%:*}" -run '^$' -fuzz "^${z#*:}\$" -fuzztime 15s
  done
  schritt "Referenz: echte VeraCrypt-Systemverschlüsselung"
  lauf "VeraCrypt-System gegen cryptsetup-Testabbilder" scripts/vc-system-refcheck.sh
  schritt "Live-ISO"
  if command -v xorriso >/dev/null && [ "$(id -u)" = 0 ]; then
    lauf "Live-ISO bauen" ./scripts/build-live.sh
    if command -v qemu-system-x86_64 >/dev/null; then
      lauf "Live-System in der VM: Fernbedienung mit spätem Netz, iPhone-Dienst" python3 scripts/livetest.py dist/fpt-live.iso
    else
      echo "– VM-Test übersprungen (braucht qemu-system-x86_64)"
    fi
    lauf "Live-ISO für ARM bauen" env ARCH=arm64 ./scripts/build-live.sh
    if command -v qemu-system-aarch64 >/dev/null; then
      lauf "ARM-Live-System in der VM: Raspberry Pi und ARM-PC" python3 scripts/livetest-arm.py dist/fpt-live-arm64.iso
    else
      echo "– VM-Test für ARM übersprungen (braucht qemu-system-aarch64)"
    fi
  else
    echo "– übersprungen (braucht root und xorriso)"
  fi
fi

echo
if [ $FEHLER = 0 ]; then rm -rf "$LOGS"; printf '\033[32;1mAlles in Ordnung.\033[0m\n'; else printf '\033[31;1m%d Prüfung(en) fehlgeschlagen.\033[0m\n' $FEHLER; exit 1; fi
