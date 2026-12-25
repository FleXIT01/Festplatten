#!/usr/bin/env bash
# Vergleichsmessung fpt gegen die bekannten freien Werkzeuge – auf denselben Daten, nacheinander.
#   Sichern:  dd, GNU ddrescue      ↔ fpt image create, fpt rescue
#   Löschen:  dd (Nullen), shred    ↔ fpt wipe (zero/random, ohne und mit Verifikation)
#   Carving:  PhotoRec              ↔ fpt carve (Zeit UND Zahl gefundener Dateien)
#
#   scripts/benchmark.sh [GRÖSSE_MiB]      (Standard 2048; braucht ddrescue und photorec, Debian: gddrescue testdisk;
#                                          mit ffmpeg auch Carving mit großen Fotos)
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

# t misst die Laufzeit. Schlägt der Befehl fehl, liefert t nichts, und row bricht ab – sonst stünde eine unsinnige Zeit da.
t() {
  local s e; s=$(date +%s.%N)
  if ! "$@" >"$W/log" 2>&1 </dev/null; then echo "FEHLER: $*" >&2; tail -5 "$W/log" >&2; exit 1; fi
  e=$(date +%s.%N); echo "$e - $s" | bc
}
rate() { echo "scale=0; $MB / $1" | bc; }
row() { [ -n "$3" ] || exit 1; printf '| %s | %s | %.1f s | %s MiB/s |\n' "$1" "$2" "$3" "$(rate "$3")"; }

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

# Carving: Zufallsdaten mit eingestreuten Dateien. PhotoRec und fpt durchsuchen dasselbe Abbild nach allen Dateitypen.
carving() { # Bezeichnung, Höchstzahl, Dateien …
  local name="$1" max="$2" n s e; shift 2
  echo "Baue Carving-Testimage ($name) ..." >&2
  n=$(python3 - "$W/src.img" "$W/carve.img" "$max" "$@" <<'PY'
import sys, random
src, dst, most = sys.argv[1], sys.argv[2], int(sys.argv[3])
random.seed(7)
files = [open(p, 'rb').read() for p in sys.argv[4:]]
data = bytearray(open(src, 'rb').read())
n = 0; off = 1 << 20
while n < most:
    f = random.choice(files); off = (off + random.randint(1, 4 << 20) + 4095) // 4096 * 4096 # nie überlappend
    if off + len(f) > len(data): break
    data[off:off + len(f)] = f; n += 1; off += len(f)
open(dst, 'wb').write(data); print(n)
PY
)
  rm -rf "$W/pr" "$W/fc"; mkdir -p "$W/pr"
  # im Arbeitsordner: photorec.log landet nicht im Projekt
  s=$(date +%s.%N); (cd "$W/pr" && photorec /log /d "$W/pr/out" /cmd "$W/carve.img" partition_none,options,paranoid_no,fileopt,everything,enable,search >/dev/null 2>&1) || true; e=$(date +%s.%N)
  row "Carving: $n $name" "PhotoRec 7 – $(find "$W/pr" -mindepth 2 -type f ! -name report.xml | wc -l) Funde" "$(echo "$e - $s" | bc)"
  s=$(date +%s.%N); "$FPT" carve "$W/carve.img" "$W/fc" >/dev/null 2>&1 || true; e=$(date +%s.%N)
  row "Carving: $n $name" "fpt carve – $(find "$W/fc" -mindepth 2 -type f | wc -l) Funde" "$(echo "$e - $s" | bc)"
}
mapfile -d '' small < <(find internal -path '*/testdata/*' \( -name '*.jpg' -o -name '*.png' \) -print0
  find ~/.cache/fpt-realdata -type f \( -iname '*.jpg' -o -iname '*.pdf' \) -size -8M -print0 2>/dev/null || true)
carving "kleine Fotos und Dokumente" 400 "${small[@]}"
if command -v ffmpeg >/dev/null; then
  for i in 1 2 3 4 5 6; do
    ffmpeg -v error -f lavfi -i "mandelbrot=size=2400x1600:start_scale=$i" -vf "noise=alls=$((i * 6))" -frames:v 1 -q:v 2 "$W/gross$i.jpg"
  done
  carving "große Fotos" 1000000 "$W"/gross?.jpg
fi
echo
echo "Werkzeugversionen: $(dd --version | head -1); $(ddrescue --version | head -1); $(photorec /version 2>/dev/null | head -1); fpt $("$FPT" version 2>/dev/null | head -1)"
