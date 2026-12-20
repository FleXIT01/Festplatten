#!/bin/bash
# Erzeugt echte RAID-Z-Testpools mit OpenZFS (Ubuntu-Kernel mit zfs.ko in qemu, ohne KVM möglich):
#   rz1: RAID-Z1 aus 3 Platten, ashift=9,  lz4
#   rz2: RAID-Z2 aus 4 Platten, ashift=12, lz4, Dataset ohne Kompression
#   rz3: RAID-Z3 aus 5 Platten, ashift=9,  Kompression aus
# Inhalt je Pool: Text, Zufallsdaten (volle Streifen, Blöcke über 1-MiB-Grenzen), kleine Dateien
# (kurze Streifen) und eine 1,5-MB-Datei (überschreitet die 1-MiB-Grenze, an der RAID-Z1 Spalten tauscht). Ausgabe: $OUT/rz{1,2,3}-{0..n}.img
# Jede Platte hat eine GPT mit einer ZFS-Partition ab 1 MiB.
# Voraussetzungen: zfsutils-linux, busybox-static, qemu-system-x86, gdisk, zstd.
set -euo pipefail
D=$(cd "$(dirname "$0")" && pwd)
OUT=${OUT:-$D/out}; mkdir -p $OUT
W=$(mktemp -d); cd $W
KV=$(apt-cache depends linux-image-generic | awk '/Depends: linux-image-[0-9]/{sub("linux-image-","",$2);print $2}')
apt-get download linux-image-unsigned-$KV linux-modules-$KV >/dev/null
mkdir k; for f in *.deb; do dpkg -x $f k; done
G="python3 -I $D/gen.py"
mkdir -p root/{bin,sbin,lib,lib64,proc,sys,dev,mnt,tmp,payload}; cd root
cp /usr/bin/busybox bin/; for a in sh mount insmod sleep cp mkdir ln rm sync poweroff echo dd head ls; do ln -sf busybox bin/$a; done
cp /usr/sbin/zpool /usr/sbin/zfs sbin/
for l in $( (ldd /usr/sbin/zpool; ldd /usr/sbin/zfs) | awk '{print $3}' | grep / | sort -u); do cp -L $l lib/; done
cp -L /lib64/ld-linux-x86-64.so.2 lib64/
zstd -qdc ../k/lib/modules/*/kernel/zfs/spl.ko.zst > spl.ko; zstd -qdc ../k/lib/modules/*/kernel/zfs/zfs.ko.zst > zfs.ko
P=payload
$G text 200000 21 > $P/text.txt; $G rand 100000 22 > $P/rand.bin; $G text 1500000 23 > $P/gross.bin
$G text 700 24 > $P/klein1.txt; $G rand 1500 25 > $P/klein2.bin; $G rand 5000 26 > $P/klein3.bin; $G text 40000 27 > $P/mittel.txt
cat > init <<'INIT'
#!/bin/sh
mount -t proc p /proc; mount -t sysfs s /sys; mount -t devtmpfs d /dev
insmod /spl.ko; insmod /zfs.ko; sleep 1
P=/payload
set -x
fill() {
	M=$1
	cp $P/text.txt $P/rand.bin $P/klein1.txt $P/klein2.bin $P/klein3.bin $M/
	mkdir -p $M/ordner/unter; cp $P/mittel.txt $M/ordner/unter/; cp $P/gross.bin $M/ordner/
}
zpool create -f -o ashift=9 -O compression=lz4 -m /mnt/rz1 rz1 raidz1 /dev/vda1 /dev/vdb1 /dev/vdc1 || exit 1
fill /mnt/rz1
zpool create -f -o ashift=12 -O compression=lz4 -m /mnt/rz2 rz2 raidz2 /dev/vdd1 /dev/vde1 /dev/vdf1 /dev/vdg1 || exit 1
zfs create -o compression=off rz2/roh || exit 1
fill /mnt/rz2; cp $P/rand.bin /mnt/rz2/roh/
zpool create -f -o ashift=9 -O compression=off -m /mnt/rz3 rz3 raidz3 /dev/vdh1 /dev/vdi1 /dev/vdj1 /dev/vdk1 /dev/vdl1 || exit 1
fill /mnt/rz3
sync; sleep 6
zpool status
zpool export rz1; zpool export rz2; zpool export rz3
echo FERTIG-OK
sync; poweroff -f
INIT
chmod +x init; find . | cpio -o -H newc 2>/dev/null | gzip -1 > ../initrd.gz; cd ..
DR=""
for n in rz1-0 rz1-1 rz1-2 rz2-0 rz2-1 rz2-2 rz2-3 rz3-0 rz3-1 rz3-2 rz3-3 rz3-4; do
	truncate -s 72M $n.img; sgdisk -n1:2048:0 -t1:BF01 $n.img >/dev/null; DR="$DR -drive file=$n.img,format=raw,if=virtio"
done
timeout 1800 qemu-system-x86_64 -m 2048 -smp 2 -kernel k/boot/vmlinuz-* -initrd initrd.gz -append "console=ttyS0 quiet panic=-1" \
	$DR -nographic -no-reboot > vm.log 2>&1 || true
grep -q FERTIG-OK vm.log || { tail -60 vm.log; exit 1; }
grep -A30 "pool: rz" vm.log | head -60 || true
mv rz*.img $OUT/; cp vm.log $OUT/vm.log; (cd root/payload && sha256sum *) > $OUT/raidz-sha256.txt; rm -rf $W; ls -la $OUT
