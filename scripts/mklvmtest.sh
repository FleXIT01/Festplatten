#!/usr/bin/env bash
# Erzeugt die LVM2-Testdaten in internal/lvm/testdata mit echtem lvm2 (braucht root, losetup,
# lvm2, e2fsprogs, dosfstools, mtools; KEIN Device-Mapper nötig: vgcfgrestore schreibt die
# Metadaten im Originalformat, „lvs“ bestätigt die Lage der Volumes).
#   eins: linear, zwei Segmente auf zwei PVs (ext4 mit Dateien)
#   zwei: gestreift über beide PVs, 64 KiB (FAT mit Dateien)
set -euo pipefail
OUT=$(cd "$(dirname "$0")/.." && pwd)/internal/lvm/testdata
W=$(mktemp -d); trap 'losetup -D 2>/dev/null; vgremove -f fptlvmtest >/dev/null 2>&1 || true; rm -rf "$W"' EXIT
cd "$W"
truncate -s 48M pv1.img pv2.img
L1=$(losetup -f --show pv1.img); L2=$(losetup -f --show pv2.img)
pvcreate -ff -y "$L1" "$L2" >/dev/null
vgcreate -s 1M fptlvmtest "$L1" "$L2" >/dev/null
vgcfgbackup -f vg.txt fptlvmtest >/dev/null
python3 - <<'PY'
s = open('vg.txt').read()
lvs = '''
	logical_volumes {

		eins {
			id = "Eins01-AAAA-BBBB-CCCC-DDDD-EEEE-FFFFFF"
			status = ["READ", "WRITE", "VISIBLE"]
			flags = []
			segment_count = 2

			segment1 {
				start_extent = 0
				extent_count = 6
				type = "striped"
				stripe_count = 1
				stripes = [
					"pv0", 0
				]
			}
			segment2 {
				start_extent = 6
				extent_count = 6
				type = "striped"
				stripe_count = 1
				stripes = [
					"pv1", 0
				]
			}
		}

		zwei {
			id = "Zwei02-AAAA-BBBB-CCCC-DDDD-EEEE-FFFFFF"
			status = ["READ", "WRITE", "VISIBLE"]
			flags = []
			segment_count = 1

			segment1 {
				start_extent = 0
				extent_count = 8
				type = "striped"
				stripe_count = 2
				stripe_size = 128
				stripes = [
					"pv0", 6,
					"pv1", 6
				]
			}
		}
	}
'''
i = s.rindex('}')
open('vg.txt', 'w').write(s[:i] + lvs + '\n' + s[i:])
PY
vgcfgrestore -f vg.txt fptlvmtest >/dev/null
lvs --segments -o lv_name,seg_start_pe,seg_size_pe,segtype,stripes,stripe_size,seg_pe_ranges --units b --noheadings fptlvmtest > lvs.txt
cat lvs.txt
pe_start=$(pvs -o pe_start --units b --noheadings "$L1" | tr -dc 0-9)
losetup -d "$L1" "$L2"
# Dateisysteme als LV-Inhalt
mkdir -p d1/Briefe d2
echo "Sehr geehrte Damen und Herren, LVM-Test" > d1/Briefe/brief.txt
head -c 300000 /dev/urandom > d1/zufall.bin
mkfs.ext4 -q -F -L EINS -d d1 eins.raw 12M
truncate -s 8M zwei.raw; mkfs.vfat -n ZWEI zwei.raw >/dev/null
echo "Gestreiftes Volume" > notiz.txt; mcopy -i zwei.raw notiz.txt ::notiz.txt
# in die PVs schreiben – Lage laut lvs (Extent 1 MiB, pe_start aus pvs)
python3 - "$pe_start" <<'PY'
import sys
pe = int(sys.argv[1]); E = 1 << 20
pv = [bytearray(open('pv1.img','rb').read()), bytearray(open('pv2.img','rb').read())]
eins = open('eins.raw','rb').read(); zwei = open('zwei.raw','rb').read()
pv[0][pe:pe+6*E] = eins[:6*E]; pv[1][pe:pe+6*E] = eins[6*E:12*E]   # linear: pv0 0-5, pv1 0-5
C = 64 << 10
for k in range(len(zwei)//C):                                         # gestreift: pv0 6-9, pv1 6-9
    st = k % 2; pos = pe + 6*E + (k//2)*C
    pv[st][pos:pos+C] = zwei[k*C:(k+1)*C]
open('pv1.img','wb').write(pv[0]); open('pv2.img','wb').write(pv[1])
PY
mkdir -p "$OUT"
for f in pv1.img pv2.img eins.raw zwei.raw; do gzip -9 -c "$f" > "$OUT/$f.gz"; done
cp lvs.txt "$OUT/lvs.txt"
echo "Testdaten in $OUT"
