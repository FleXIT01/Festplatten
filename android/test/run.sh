#!/usr/bin/env bash
# App-Logik (Link, Schlüssel-Kennwort, Versionen) auf dem PC gegen eine echte fpt-Fernbedienung prüfen.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
W=$(mktemp -d)
trap 'kill $PID 2>/dev/null || true; rm -rf "$W"' EXIT
go build -o "$W/fpt" "$ROOT/cmd/fpt"
FPT_NO_ELEVATE=1 FPT_SIM=1 HOME="$W" XDG_CONFIG_HOME="$W/.c" "$W/fpt" gui --remote --listen 127.0.0.1:0 --no-window --no-color > "$W/out" 2>&1 &
PID=$!
for _ in $(seq 100); do grep -q 'k=' "$W/out" && break; sleep 0.1; done
URL=$(grep -o 'https://127.0.0.1:[0-9]*/?t=[0-9a-f]*&k=[A-Za-z0-9_-]*' "$W/out" | head -1)
[ -n "$URL" ] || { cat "$W/out"; echo "keine Adresse mit k=" >&2; exit 1; }
S="$ROOT/android/src/io/github/flexit01/fpt"
javac -nowarn -encoding UTF-8 -d "$W/c" "$S/Pin.java" "$S/Link.java" "$S/Versions.java" "$ROOT/android/test/JvmTest.java"
java -Dstdout.encoding=UTF-8 -cp "$W/c" io.github.flexit01.fpt.JvmTest "$URL"
