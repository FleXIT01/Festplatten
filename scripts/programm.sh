#!/usr/bin/env bash
# Baut die startfertigen Programme in Programm/ – lokal, ohne GitHub Actions (kostenlos).
# Macht genau dasselbe wie der Workflow „Programme im Repository“.
#
#   scripts/programm.sh            # Version aus version.go
#   GOTOOLCHAIN=go1.26.8 scripts/programm.sh   # bestimmte offizielle Go-Version (Go lädt sie selbst)
#
# Danach prüfen und hochladen:
#   go run ./scripts/reproduce Programm      # bitgleich nachbaubar? (muss „5/5“ melden)
#   git add Programm && git commit -m "Programme: fpt X.Y.Z" && git push
#
# Wichtig: Vor dem Aufruf alle Änderungen committen. Go vermerkt im Programm, ob der Arbeitsbaum
# geändert war (vcs.modified); dann ist das Programm nicht mehr bitgleich nachbaubar.
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0

# Auch nicht erfasste Dateien zählen: Go vermerkt dann ebenfalls „geändert“ im Programm.
if [ -n "$(git status --porcelain)" ]; then
  git status --short >&2
  echo "Achtung: Es gibt nicht committete oder nicht erfasste Dateien – bitte committen oder entfernen (sonst nicht nachbaubar)." >&2
  exit 1
fi

v=$(sed -n 's/^var Version = "\(.*\)"/\1/p' version.go)
[ -n "$v" ] || { echo "Versionsnummer in version.go nicht gefunden" >&2; exit 1; }
gv=$(go env GOVERSION)
echo "Baue fpt $v mit $gv …"
L="-s -w -X github.com/flexit01/festplatten.Version=$v"

# Zuerst nach tmp/ (steht in .gitignore), erst danach nach Programm/ kopieren.
rm -rf tmp && mkdir -p tmp
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$L -H=windowsgui" -o tmp/Festplatten-Toolkit.exe ./cmd/fpt
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$L" -o tmp/fpt-linux-amd64 ./cmd/fpt
GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$L" -o tmp/fpt-linux-arm64 ./cmd/fpt
for a in amd64 arm64; do GOOS=darwin GOARCH=$a go build -trimpath -ldflags "$L" -o tmp/fpt-macos-$a ./cmd/fpt; done
go run ./scripts/macapp tmp "$v"

mkdir -p Programm/Windows Programm/Linux
cp tmp/Festplatten-Toolkit.exe Programm/Windows/Festplatten-Toolkit.exe
cp tmp/fpt-linux-amd64 Programm/Linux/fpt
cp tmp/fpt-linux-arm64 Programm/Linux/fpt-arm64
rm -rf Programm/Mac && mkdir -p Programm/Mac
(cd Programm/Mac && unzip -q ../../tmp/fpt-macos-app.zip 'Festplatten-Toolkit.app/*')
chmod +x Programm/Linux/fpt Programm/Linux/fpt-arm64 Programm/Mac/Festplatten-Toolkit.app/Contents/MacOS/fpt
echo "$v" > Programm/VERSION

sha() { sha256sum "$1" | cut -d' ' -f1; }
{
  echo "# Festplatten-Toolkit – Bauinformationen. Nachbauen und vergleichen: go run ./scripts/reproduce Programm"
  echo "version $v"
  echo "commit $(git rev-parse HEAD)"
  echo "file Windows/Festplatten-Toolkit.exe windows amd64 - $gv -H=windowsgui $(sha Programm/Windows/Festplatten-Toolkit.exe)"
  echo "file Linux/fpt linux amd64 - $gv - $(sha Programm/Linux/fpt)"
  echo "file Linux/fpt-arm64 linux arm64 - $gv - $(sha Programm/Linux/fpt-arm64)"
  echo "# Mac-App (Universal aus beiden Teilen; der Apple-Silicon-Teil ist von Go ad hoc signiert): Teile vor dem Zusammenfügen"
  echo "file tmp/fpt-macos-amd64 darwin amd64 - $gv - $(sha tmp/fpt-macos-amd64)"
  echo "file tmp/fpt-macos-arm64 darwin arm64 - $gv - $(sha tmp/fpt-macos-arm64)"
} > Programm/BUILDINFO.txt
echo "Fertig: Programm/ ist auf Version $v. Jetzt: go run ./scripts/reproduce Programm"
