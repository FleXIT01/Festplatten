#!/usr/bin/env bash
# Baut fpt für alle Plattformen nach dist/.
#   Moderne Builds:  aktuelle Go-Version (Windows 10+, macOS 11+, Linux-Kernel 3.2+)
#   Legacy-Builds:   GO120=/pfad/zu/go1.20  → Windows 7/8/Server 2008 R2, macOS 10.13+, Linux 2.6.32+
#                    GO121=/pfad/zu/go1.21  → (falls kein Go 1.20) macOS 10.15+, Linux 2.6.32+
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
LDFLAGS="-s -w -X github.com/flexit01/festplatten.Version=${VERSION}"
OUT=dist
rm -rf "$OUT" && mkdir -p "$OUT"
export CGO_ENABLED=0

# Bauinformationen für reproduzierbare Builds (prüfbar mit: go run ./scripts/reproduce dist)
{
  echo "# Festplatten-Toolkit – Bauinformationen. Nachbauen und vergleichen: go run ./scripts/reproduce ORDNER"
  echo "version $VERSION"
  echo "commit $(git rev-parse HEAD 2>/dev/null || echo unbekannt)"
} > "$OUT/BUILDINFO.txt"

build() { # go-binary GOOS GOARCH ausgabename [GOARM] [zusätzliche ldflags]
  local gobin=$1 os=$2 arch=$3 name=$4 arm=${5:-} extra=${6:-}
  echo "  → $name"
  local ld="$LDFLAGS"; [ -n "$extra" ] && ld="$ld $extra" # exakt wie scripts/reproduce (steht im Programm)
  GOTOOLCHAIN=local GOOS=$os GOARCH=$arch GOARM=$arm "$gobin" build -trimpath -ldflags "$ld" -o "$OUT/$name" ./cmd/fpt
  echo "file $name $os $arch ${arm:--} $("$gobin" env GOVERSION) ${extra:--} $(sha256sum "$OUT/$name" | cut -d' ' -f1)" >> "$OUT/BUILDINFO.txt"
}
# Windows-GUI-Variante: ohne Konsolenfenster, startet direkt die grafische Oberfläche
buildgui() { build "$1" windows "$2" "$3" "" "-H=windowsgui"; }

echo "Moderne Builds (Go $(go env GOVERSION)):"
build go linux   amd64 fpt-linux-amd64
build go linux   arm64 fpt-linux-arm64
build go linux   386   fpt-linux-386
build go linux   arm   fpt-linux-armv7 7
build go windows amd64 fpt-windows-amd64.exe
build go windows arm64 fpt-windows-arm64.exe
build go windows 386   fpt-windows-386.exe
build go darwin  amd64 fpt-macos-amd64
build go darwin  arm64 fpt-macos-arm64
buildgui go amd64 fpt-gui-windows-amd64.exe
buildgui go arm64 fpt-gui-windows-arm64.exe

GO120="${GO120:-$(command -v go1.20.14 || true)}"
GO121="${GO121:-$( [ -x /usr/lib/go-1.21/bin/go ] && echo /usr/lib/go-1.21/bin/go || true)}"
if [ -n "$GO120" ]; then
  echo "Legacy-Builds mit Go 1.20 ($GO120):"
  build "$GO120" windows amd64 fpt-windows-legacy-amd64.exe
  build "$GO120" windows 386   fpt-windows-legacy-386.exe
  buildgui "$GO120" amd64 fpt-gui-windows-legacy-amd64.exe
  build "$GO120" darwin  amd64 fpt-macos-legacy-amd64
  build "$GO120" linux   amd64 fpt-linux-legacy-amd64
  build "$GO120" linux   386   fpt-linux-legacy-386
elif [ -n "$GO121" ]; then
  echo "Legacy-Builds mit Go 1.21 ($GO121) – Windows 7/8 benötigt Go 1.20 (GO120=...):"
  build "$GO121" darwin  amd64 fpt-macos-legacy-amd64
  build "$GO121" linux   amd64 fpt-linux-legacy-amd64
  build "$GO121" linux   386   fpt-linux-legacy-386
else
  echo "Hinweis: keine Legacy-Toolchain gefunden (GO120=… setzen) – Windows 7/8-Builds übersprungen."
fi
# macOS: Programmpaket „Festplatten-Toolkit.app“ (Universal: Intel + Apple Silicon)
echo "  → fpt-macos-app.zip, fpt-macos-universal"
GOTOOLCHAIN=local go run ./scripts/macapp "$OUT" "$VERSION" >/dev/null
cp README.md LICENSE NOTICE "$OUT/" 2>/dev/null || true
(cd "$OUT" && sha256sum fpt-* BUILDINFO.txt > SHA256SUMS.txt)
echo "Fertig:"; ls -la "$OUT"
