#!/usr/bin/env bash
# Lädt echte Test-Images von Digital Corpora (gemeinfrei, NPS-Testkorpus 2009) samt Musterlösung (DFXML)
# und prüft fpt dagegen: jede Datei nach Name, Größe und MD5 – auch komprimierte und fragmentierte.
#
#   scripts/realdata.sh            # laden (ca. 110 MB) und Test ausführen
#   FPT_REALDATA=ORDNER go test ./internal/app -run TestRealData -v
set -euo pipefail
cd "$(dirname "$0")/.."
DIR="${FPT_REALDATA:-$HOME/.cache/fpt-realdata}"
B=https://digitalcorpora.s3.amazonaws.com/corpora/drives
for f in nps-2009-ntfs1/ntfs1-gen2.E01 nps-2009-ntfs1/ntfs1-gen2.xml \
         nps-2009-canon2/nps-2009-canon2-gen6.E01 nps-2009-canon2/report.xml \
         nps-2009-hfsjtest1/image.gen1.dmg nps-2009-hfsjtest1/image.gen1.dmg.xml \
         nps-2009-casper-rw/ubnist1.casper-rw.gen1.E01; do
  [ -s "$DIR/$f" ] && continue
  mkdir -p "$DIR/$(dirname "$f")"
  echo "lade $f"
  curl -fsS --retry 3 -o "$DIR/$f.part" "$B/$f" && mv "$DIR/$f.part" "$DIR/$f"
done
FPT_REALDATA="$DIR" go test ./internal/app -run TestRealData -count=1 -v
