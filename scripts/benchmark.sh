#!/usr/bin/env bash
# Vergleichsmessung fpt gegen die bekannten freien Werkzeuge – auf denselben Daten, nacheinander.
#   Sichern:  dd, GNU ddrescue      ↔ fpt image create, fpt rescue
#   Löschen:  dd (Nullen), shred    ↔ fpt wipe (zero/random, ohne und mit Verifikation)
#   Carving:  PhotoRec              ↔ fpt carve (Zeit UND Zahl gefundener Dateien)
#
#   scripts/benchmark.sh [GRÖSSE_MiB]      (Standard 2048; braucht ddrescue und photorec, Debian: gddrescue testdisk)
#
# Ergebnis als Markdown-Tabelle auf der Standardausgabe. Gemessen wird Datei→Datei; die Zahlen hängen
# stark vom Rechner ab – aussagekräftig ist der Vergleich der Werkzeuge untereinander auf derselben Maschine.
set -euo pipefail
cd "$(dirname "$0")/.."
MB="${1:-2048}"
W=$(mktemp -d "${TMPDIR:-/tmp}/fpt-bench.XXXXXX")
trap 'rm -rf "$W"' EXIT
go build -o "$W/fpt" ./cmd/fpt
FPT="$W/fpt"
need() { command -v "$1" >/dev/null || { echo "fehlt: $1" >&2; exit 1; }; }
need ddrescue; need photorec; need dd; need shred

# t misst die Laufzeit; schlägt der Befehl fehl, bricht die Messung ab (sonst stünde eine unsinnig kurze Zeit da)
t() {
  local s e; s=$(date +%s.%N)
  if ! "$@" >"$W/log" 2>&1 </dev/null; then echo "FEHLER: $*" >&2; tail -5 "$W/log" >&2; exit 1; fi
  e=$(date +%s.%N); echo "$e - $s" | bc
}
rate() { echo "scale=0; $MB / $1" | bc; }
row() { printf '| %s | %s | %.1f s | %s MiB/s |\n' "$1" "$2" "$3" "$(rate "$3")"; }

echo "Erzeuge Testdaten ($MB MiB) ..." >&2
head -c "$((MB << 20))" /dev/urandom > "$W/src.img"
cat "$W/src.img" > /dev/null # in den Cache holen, damit alle Werkzeuge gleich starten

echo "## Messung $(date +%F) – $(nproc) Kerne, $(uname -m), $MB MiB, Datei → Datei"
echo
echo "| Aufgabe | Werkzeug | Zeit | Durchsatz |"
echo "|---|---|---|---|"
row "Abbild erstellen" "dd bs=1M" "$(t dd if="$W/src.img" of="$W/a.img" bs=1M conv=fsync)"; rm -f "$W/a.img"
row "Abbild erstellen" "fpt image create" "$(t "$FPT" image create "$W/src.img" "$W/b.img" --yes)"; rm -f "$W/b.img" "$W/b.img.json"
row "Abbild erstellen (mit Prüfsumme)" "fpt image create --verify" "$(t "$FPT" image create "$W/src.img" "$W/b.img" --verify --yes)"; rm -f "$W/b.img" "$W/b.img.json"
# Fairer Vergleich: fpt rescue liest die Quelle absichtlich am Cache vorbei (schont sterbende Platten) und
# schreibt das Abbild am Ende per fsync auf die Platte – ddrescue tut beides nur mit -d bzw. einem sync danach.
ddr() { ddrescue -d -f "$@" && sync -d "$2"; }
row "Rettungsabbild (fehlerfrei)" "GNU ddrescue -d + fsync" "$(t ddr "$W/src.img" "$W/c.img" "$W/c.map")"; rm -f "$W/c.img" "$W/c.map"
row "Rettungsabbild (fehlerfrei)" "fpt rescue" "$(t "$FPT" rescue "$W/src.img" "$W/d.img" --yes)"; rm -f "$W/d.img" "$W/d.img.map"
cp "$W/src.img" "$W/w.img"
row "Löschen 1× Nullen" "dd if=/dev/zero" "$(t dd if=/dev/zero of="$W/w.img" bs=1M count="$MB" conv=fsync,notrunc)"
row "Löschen 1× Nullen" "fpt wipe (ohne Verifikation)" "$(t "$FPT" wipe "$W/w.img" --method zero --verify none --cert-dir "" --yes)"
row "Löschen 1× Nullen + Verifikation" "fpt wipe --verify last" "$(t "$FPT" wipe "$W/w.img" --method zero --verify last --cert-dir "" --yes)"
row "Löschen 1× Zufall" "shred -n1" "$(t shred -n 1 "$W/w.img")"
row "Löschen 1× Zufall + Verifikation" "fpt wipe random --verify last" "$(t "$FPT" wipe "$W/w.img" --method random --verify last --cert-dir "" --yes)"
rm -f "$W/w.img"

# Carving: Zufallsdaten mit eingestreuten echten Dateien (JPEG/PDF/ZIP/PNG aus dem Repository oder der Echtdaten-Sammlung)
echo "Baue Carving-Testimage ..." >&2
python3 - "$W/src.img" "$W/carve.img" "$W/truth.txt" <<'PY'
import sys, os, glob, random
src, dst, truth = sys.argv[1:4]
random.seed(7)
cands = [p for p in glob.glob(os.path.expanduser('~/.cache/fpt-realdata/**/*'), recursive=True)
         if p.lower().endswith(('.jpg', '.pdf')) and os.path.getsize(p) < 8 << 20]
cands += glob.glob('internal/**/testdata/**/*.jpg', recursive=True) + glob.glob('internal/**/testdata/**/*.png', recursive=True)
files = [open(p, 'rb').read() for p in cands] or [b'\xff\xd8\xff\xe0' + os.urandom(50000) + b'\xff\xd9']
data = bytearray(open(src, 'rb').read())
n = 0; off = 1 << 20
while off < len(data) - (16 << 20) and n < 400:
    f = random.choice(files); off = (off + random.randint(1, 4 << 20)) // 4096 * 4096
    data[off:off + len(f)] = f; n += 1; off += len(f)
open(dst, 'wb').write(data); open(truth, 'w').write(str(n))
PY
N=$(cat "$W/truth.txt")
mkdir -p "$W/pr"
s=$(date +%s.%N); (cd "$W/pr" && photorec /log /d "$W/pr/out" /cmd "$W/carve.img" partition_none,options,paranoid_no,fileopt,everything,disable,jpg,enable,pdf,enable,png,enable,search >/dev/null 2>&1) || true; e=$(date +%s.%N) # im Arbeitsordner: photorec.log landet nicht im Projekt
PR=$(find "$W/pr" -type f \( -name '*.jpg' -o -name '*.pdf' -o -name '*.png' \) | wc -l)
row "Carving JPEG/PDF/PNG ($N eingestreut)" "PhotoRec 7 – $PR Funde" "$(echo "$e - $s" | bc)"
s=$(date +%s.%N); "$FPT" carve "$W/carve.img" "$W/fc" --types jpg,pdf,png >/dev/null 2>&1 || true; e=$(date +%s.%N)
FC=$(find "$W/fc" -type f \( -name '*.jpg' -o -name '*.pdf' -o -name '*.png' \) | wc -l)
row "Carving JPEG/PDF/PNG ($N eingestreut)" "fpt carve – $FC Funde" "$(echo "$e - $s" | bc)"
echo
echo "Werkzeugversionen: $(dd --version | head -1); $(ddrescue --version | head -1); $(photorec /version 2>/dev/null | head -1); fpt $("$FPT" version 2>/dev/null | head -1)"
