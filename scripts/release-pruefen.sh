#!/usr/bin/env bash
# Prüft ein veröffentlichtes Release: scripts/release-pruefen.sh 2.14.1 2.14.0
# Läuft unter Linux (amd64) und braucht curl und python3. Lädt alles in einen eigenen Ordner, ändert sonst nichts.
set -uo pipefail
[ $# -eq 2 ] || { echo "Aufruf: $0 NEUE.VERSION VORIGE.VERSION"; exit 2; }
NEU=$1 ALT=$2 REPO=FleXIT01/Festplatten ROT=0
D=$(mktemp -d "${TMPDIR:-/tmp}/fpt-release.XXXXXX"); trap 'rm -rf "$D"' EXIT; cd "$D" || exit 1
ok()   { printf '✔ %s\n' "$1"; }
rot()  { printf '✖ %s\n' "$1"; ROT=1; }
lade() { curl -sfL --retry 3 -m 180 -o "$3" "https://github.com/$REPO/releases/download/v$1/$2" || rot "nicht ladbar: $2 ($1)"; }

lade "$NEU" SHA256SUMS.txt SHA256SUMS.txt & lade "$ALT" SHA256SUMS.txt alt.txt &
lade "$ALT" fpt-linux-amd64 fpt-alt & lade "$ALT" fpt-fernbedienung.apk alt.apk &
DATEIEN="fpt-linux-amd64 fpt-windows-amd64.exe fpt-macos-universal fpt-fernbedienung.apk fpt_$NEU-1_amd64.deb"
for f in $DATEIEN; do lade "$NEU" "$f" "$f" & done; wait

namen() { sed 's/^[0-9a-f]* [ *]//' "$1" | sed "s/${2//./\\.}/V/" | sort; }
if [ -s SHA256SUMS.txt ] && diff <(namen alt.txt "$ALT") <(namen SHA256SUMS.txt "$NEU"); then
  ok "gleiche Dateiliste wie $ALT ($(wc -l < SHA256SUMS.txt) Einträge)"
else rot "Dateiliste anders als bei $ALT (gewollt?)"; fi

for f in $DATEIEN; do
  soll=$(awk -v f="$f" '{n=$2; sub(/^\*/,"",n)} n==f{print $1}' SHA256SUMS.txt)
  [ -n "$soll" ] && [ "$soll" = "$(sha256sum "$f" | cut -d' ' -f1)" ] && ok "Prüfsumme $f" || rot "Prüfsumme $f"
done

python3 -I - fpt-fernbedienung.apk alt.apk <<'PY' && ok "Android-App: gleicher Schlüssel wie $ALT" || rot "Android-App: anderer Schlüssel"
import hashlib, struct, sys
def schluessel(p):  # Zertifikate aus dem Signaturblock (v2/v3)
    b = open(p, 'rb').read()
    u = lambda x, o: struct.unpack('<I', x[o:o + 4])[0]
    cd = u(b, b.rfind(b'PK\x05\x06') + 16)
    assert b[cd - 16:cd] == b'APK Sig Block 42'
    q, ende, aus = cd - struct.unpack('<Q', b[cd - 24:cd - 16])[0], cd - 24, set()
    while q < ende:
        l, i = struct.unpack('<QI', b[q:q + 12])
        v = b[q + 12:q + 8 + l]
        q += 8 + l
        if i in (0x7109871a, 0xf05368c0):
            s = v[8:8 + u(v, 4)]
            sd = s[4:4 + u(s, 0)]
            r = sd[4 + u(sd, 0):]
            aus.add(hashlib.sha256(r[8:8 + u(r, 4)]).hexdigest())
    return aus
a, b = (schluessel(p) for p in sys.argv[1:3])
sys.exit(not (a and a == b))
PY

chmod +x fpt-alt; mkdir h
HOME=$D/h FPT_LANG=de timeout 170 ./fpt-alt --yes --no-color update --install > upd.txt 2>&1
grep -q "Signatur der Veröffentlichung geprüft" upd.txt && ok "Signatur (geprüft von $ALT)" || rot "Signatur nicht bestätigt"
if cmp -s fpt-alt fpt-linux-amd64; then ok "Aktualisieren $ALT → $NEU"; else rot "Aktualisieren"; tail -5 upd.txt; fi

apt=$(curl -s -m 30 "https://flexit01.github.io/Festplatten/apt/dists/stable/main/binary-amd64/Packages" | awk '/^Version:/{print $2}' | sort -uV | tail -1)
[ "$apt" = "$NEU-1" ] && ok "apt-Quelle liefert $NEU" || rot "apt-Quelle liefert ${apt:-nichts}"
[ $ROT = 0 ] && echo "Release $NEU ist in Ordnung." || echo "Release $NEU: bitte die ✖ ansehen."
exit $ROT
