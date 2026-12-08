#!/bin/bash
# Erzeugt ZFS-Testabbilder mit zfs-fuse (Pool-Version 23, ZPL 4, lzjb/gzip/zle)
set -euo pipefail
D=$(cd "$(dirname "$0")" && pwd)
# zfs-fuse (Paket zfs-fuse; mit zfsutils-linux nicht gleichzeitig installierbar → dpkg -x)
B=${ZFSFUSE_BIN:-/usr/sbin}
G="python3 -I $D/gen.py"
OUT=${OUT:-$D/out}; W=$(mktemp -d); cd $W; mkdir -p mnt; mkdir -p $OUT; ln -sfn $OUT out
pkill zfs-fuse || true; sleep 1; rm -f /var/run/zfs/zfs_socket
$B/zfs-fuse --no-daemon >$W/zf.log 2>&1 & ZPID=$!; sleep 2
truncate -s 64M out/alt.img
$B/zpool create -o version=23 -m $W/mnt/alt alt $OUT/alt.img
$B/zfs set compression=lzjb alt
M=$W/mnt/alt
$G text 140000 1 > $M/text.txt
$G rand 20000 2 > $M/rand.bin
$G text 5000 3 > $M/sparse.bin; dd if=<($G text 7000 4) of=$M/sparse.bin bs=1 seek=900000 conv=notrunc status=none
mkdir -p $M/dir/sub; $G text 777 5 > $M/dir/sub/deep.txt
ln -s dir/sub/deep.txt $M/link
$G text 1234 6 > "$M/dir/ein_sehr_langer_dateiname_der_mehr_als_fünfzig_zeichen_hat_und_fatzap_erzwingt.txt"
for i in $(seq 1 40); do $G text $((i*37)) $((100+i)) > $M/dir/datei_$i.txt; done
: > $M/empty.txt
$G text 4321 7 > "$M/Grüße äöü.txt"
$G text 9999 8 > $M/geloescht.txt
$B/zfs create -o compression=gzip-9 -o recordsize=4K alt/gz
$G text 600000 9 > $M/gz/big.txt
$B/zfs create -o compression=zle alt/zle
( head -c 100000 /dev/zero; $G text 3000 10; head -c 50000 /dev/zero ) > $M/zle/nullen.bin
sync; sleep 6
$B/zfs snapshot alt@snap1
rm $M/geloescht.txt
$G text 2222 11 > $M/neu_nach_snap.txt
sync; sleep 6
$G text 6666 12 > $M/spaeter_geloescht.txt
sync; sleep 6
rm $M/spaeter_geloescht.txt
sync; sleep 6
# Prüfliste (vor dem Export)
( cd $M && find . -type f -print0 | sort -z | xargs -0 sha256sum ) > out/alt.sha256
( cd $M/.zfs/snapshot/snap1 2>/dev/null && find . -type f -print0 | sort -z | xargs -0 sha256sum ) > out/alt-snap1.sha256 || true
$G text 6666 12 | sha256sum > out/alt-spaeter.sha256
$G text 9999 8 | sha256sum > out/alt-geloescht.sha256
$B/zpool export alt
# Spiegel
truncate -s 64M out/m1.img out/m2.img
$B/zpool create -o version=23 -m $W/mnt/sp spiegel mirror $OUT/m1.img $OUT/m2.img
$B/zfs set compression=lzjb spiegel
$G text 50000 20 > $W/mnt/sp/a.txt; $G rand 8000 21 > $W/mnt/sp/b.bin
sync; sleep 6
( cd $W/mnt/sp && find . -type f -print0 | sort -z | xargs -0 sha256sum ) > out/spiegel.sha256
$B/zpool export spiegel
kill $ZPID; sleep 1; rm -f /var/run/zfs/zfs_socket
ls -la out
