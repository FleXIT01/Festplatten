#!/bin/bash
# Erzeugt ein OpenZFS-2.2-Testabbild (Ubuntu-Kernel mit zfs.ko in qemu, ohne KVM möglich):
# GPT-Platte, Pool „neu“ auf Partition 1 (ashift=12): lz4, zstd, gzip-1 mit 1M-Records,
# dnodesize=auto + xattr=sa, verschlüsseltes Dataset, Snapshot, gelöschte Dateien.
# Voraussetzungen: zfsutils-linux, busybox-static, attr, qemu-system-x86, gdisk, zstd.
set -euo pipefail
D=$(cd "$(dirname "$0")" && pwd)
OUT=${OUT:-$D/out}; mkdir -p $OUT
W=$(mktemp -d); cd $W
KV=$(apt-cache depends linux-image-generic | awk '/Depends: linux-image-[0-9]/{sub("linux-image-","",$2);print $2}')
apt-get download linux-image-unsigned-$KV linux-modules-$KV >/dev/null
mkdir k; for f in *.deb; do dpkg -x $f k; done
G="python3 -I $D/gen.py"
mkdir -p root/{bin,sbin,lib,lib64,proc,sys,dev,mnt,tmp,payload}; cd root
cp /usr/bin/busybox bin/; for a in sh mount insmod sleep cp mkdir ln rm sync poweroff echo dd head; do ln -sf busybox bin/$a; done
cp /usr/sbin/zpool /usr/sbin/zfs sbin/; cp $(command -v setfattr) bin/
for l in $( (ldd /usr/sbin/zpool; ldd /usr/sbin/zfs; ldd $(command -v setfattr)) | awk '{print $3}' | grep / | sort -u); do cp -L $l lib/; done
cp -L /lib64/ld-linux-x86-64.so.2 lib64/
zstd -qdc ../k/lib/modules/*/kernel/zfs/spl.ko.zst > spl.ko; zstd -qdc ../k/lib/modules/*/kernel/zfs/zfs.ko.zst > zfs.ko
P=payload; $G text 140000 1 > $P/text.txt; $G rand 20000 2 > $P/rand.bin; printf 'Kleine Datei, eingebettet im Blockzeiger.\n' > $P/klein.txt
$G text 5000 3 > $P/sparse.bin; $G text 7000 4 > $P/sparse2.bin; $G text 777 5 > $P/deep.txt; $G text 1234 6 > $P/lang.txt; $G text 4321 7 > $P/gruesse.txt
$G text 9999 8 > $P/geloescht.txt; $G text 100000 9 > $P/zstd.txt; ( $G text 60000 10; head -c 1000000 /dev/zero ) > $P/gross.bin
$G text 3333 11 > $P/krypt.txt; $G text 2222 12 > $P/neu.txt; $G text 6666 13 > $P/spaeter.txt; $G text 5555 14 > $P/xattr.txt
cat > init <<'INIT'
#!/bin/sh
mount -t proc p /proc; mount -t sysfs s /sys; mount -t devtmpfs d /dev
insmod /spl.ko; insmod /zfs.ko; sleep 1
P=/payload
set -x
zpool create -f -o ashift=12 -O compression=on -m /mnt/neu neu /dev/vda1
M=/mnt/neu
cp $P/text.txt $P/rand.bin $P/klein.txt $M/
cp $P/sparse.bin $M/sparse.bin; dd if=$P/sparse2.bin of=$M/sparse.bin bs=1000 seek=900 conv=notrunc
mkdir -p $M/dir/sub; cp $P/deep.txt $M/dir/sub/deep.txt; ln -s dir/sub/deep.txt $M/link
cp $P/lang.txt "$M/dir/ein_sehr_langer_dateiname_der_mehr_als_fünfzig_zeichen_hat_und_fatzap_erzwingt.txt"
cp $P/gruesse.txt "$M/Grüße äöü.txt"; cp $P/geloescht.txt $M/geloescht.txt
zfs create -o compression=zstd neu/zstd; cp $P/zstd.txt $M/zstd/
zfs create -o compression=gzip-1 -o recordsize=1M neu/gross; cp $P/gross.bin $M/gross/
zfs create -o dnodesize=auto -o xattr=sa neu/sa; cp $P/xattr.txt $M/sa/; setfattr -n user.notiz -v "Hallo ZFS" $M/sa/xattr.txt
echo passwort123 | zfs create -o encryption=on -o keyformat=passphrase neu/krypt; cp $P/krypt.txt $M/krypt/
sync; sleep 6
zfs snapshot neu@snap1
rm $M/geloescht.txt; cp $P/neu.txt $M/neu_nach_snap.txt
sync; sleep 6
cp $P/spaeter.txt $M/spaeter_geloescht.txt; sync; sleep 6
rm $M/spaeter_geloescht.txt; sync; sleep 6
zfs get -r -H -o name,property,value compression,dnodesize,recordsize,encryption neu
zpool export neu
echo FERTIG-OK
sync; poweroff -f
INIT
chmod +x init; find . | cpio -o -H newc 2>/dev/null | gzip -1 > ../initrd.gz; cd ..
truncate -s 128M neu.img; sgdisk -n1:2048:0 -t1:BF01 -c1:zfs-neu neu.img >/dev/null
timeout 1200 qemu-system-x86_64 -m 2048 -smp 2 -kernel k/boot/vmlinuz-* -initrd initrd.gz -append "console=ttyS0 quiet panic=-1" \
	-drive file=neu.img,format=raw,if=virtio -nographic -no-reboot > vm.log 2>&1 || true
grep -q FERTIG-OK vm.log || { tail -40 vm.log; exit 1; }
mv neu.img $OUT/neu.img; rm -rf $W; ls -la $OUT/neu.img
