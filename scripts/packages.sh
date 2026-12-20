#!/usr/bin/env bash
# Linux-Pakete aus den fertigen Programmen in dist/: deb, rpm, Arch (pkg.tar.zst), Alpine (apk) für
# amd64, arm64, 386 und armv7 – mit man-Seite, Tab-Vervollständigung (bash, zsh, fish) und Menüeintrag.
# Aufruf: VERSION=2.9.0 scripts/packages.sh [dist]
set -euo pipefail
cd "$(dirname "$0")/.."
DIST=${1:-dist}
VERSION=${VERSION:?VERSION fehlt}
NFPM="go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2"
# gleiche Zeitstempel bei jedem Bau (bitgleiche Pakete)
export SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}
STAGE=$(mktemp -d)
trap 'rm -rf "$STAGE"' EXIT

# Begleitdateien mit dem Programm dieses Rechners erzeugen (gleicher Inhalt für alle Architekturen)
host="$DIST/fpt-linux-amd64"
case "$(uname -m)" in aarch64|arm64) host="$DIST/fpt-linux-arm64" ;; esac
chmod +x "$host"
FPT_LANG=de "$host" man | gzip -9n > "$STAGE/fpt.1.gz"
"$host" completion bash > "$STAGE/fpt.bash"
"$host" completion zsh > "$STAGE/_fpt"
"$host" completion fish > "$STAGE/fpt.fish"
cp packaging/festplatten-toolkit.desktop "$STAGE/"
cp internal/app/web/icon.png "$STAGE/festplatten-toolkit.png"
cp LICENSE "$STAGE/"
for p in deb rpm archlinux apk; do echo "$p" > "$STAGE/paket-$p"; done
touch -d "@$SOURCE_DATE_EPOCH" "$STAGE"/*

mkdir -p "$DIST/pakete"
for a in amd64:fpt-linux-amd64 arm64:fpt-linux-arm64 386:fpt-linux-386 arm7:fpt-linux-armv7; do
  arch=${a%%:*}; bin=${a#*:}
  [ -f "$DIST/$bin" ] || { echo "fehlt: $DIST/$bin" >&2; exit 1; }
  install -m 0755 "$DIST/$bin" "$STAGE/fpt"
  touch -d "@$SOURCE_DATE_EPOCH" "$STAGE/fpt"
  for p in deb rpm archlinux apk; do
    [ "$p" = archlinux ] && [ "$arch" = 386 ] && continue # Arch Linux gibt es nur noch für 64 Bit
    sed -e "s|\${PKG_ARCH}|$arch|g" -e "s|\${STAGE}|$STAGE|g" -e "s|\${VERSION}|$VERSION|g" packaging/nfpm.yaml > "$STAGE/nfpm.yaml"
    $NFPM package -f "$STAGE/nfpm.yaml" -p "$p" -t "$DIST/pakete/" >/dev/null
  done
done
ls -l "$DIST/pakete"
