#!/bin/bash
# Erzeugt echte F2FS-Testlaufwerke: mkfs.f2fs (f2fs-tools) formatiert, ein echter Linux-Kernel (f2fs.ko in
# qemu, ohne KVM möglich) schreibt und löscht Dateien. Zwei Varianten:
#   f2fs-plain.img    Standard-mkfs (ohne Zusatzattribute)
#   f2fs-android.img  wie auf Android-Handys: extra_attr, inode_checksum, flexible_inline_xattr, inode_crtime,
#                     sb_checksum, compression (Funktion an, Dateien unkomprimiert)
# Inhalt je Laufwerk: Text, Zufallsdaten über direkte/indirekte Knoten (16 MB), Inline-Datei, leere Datei,
# Ordner mit 300 Einträgen (mehrere Verzeichnisblöcke), Unterordner, Symlink; danach werden einige Dateien
# gelöscht (groß, klein, inline, in Unterordner). Ausgabe: $OUT/f2fs-*.img, f2fs-sha256.txt
# Voraussetzungen: f2fs-tools, busybox-static, qemu-system-x86, zstd.
set -euo pipefail
D=$(cd "$(dirname "$0")" && pwd)
OUT=${OUT:-$D/out}; mkdir -p $OUT
W=$(mktemp -d); cd $W
if [ -n "${KDIR:-}" ]; then K=$KDIR; else
	KV=$(apt-cache depends linux-image-generic | awk '/Depends: linux-image-[0-9]/{sub("linux-image-","",$2);print $2}')
	apt-get download linux-image-unsigned-$KV linux-modules-$KV >/dev/null
	mkdir k; for f in *.deb; do dpkg -x $f k; done; K=$W/k
fi
G="python3 -I $D/../zfstest/gen.py"
mkdir -p root/{bin,proc,sys,dev,mnt,payload}; cd root
cp /usr/bin/busybox bin/; for a in sh mount umount insmod sleep cp mkdir ln rm sync poweroff echo dd ls; do ln -sf busybox bin/$a; done
M=$(ls -d $K/lib/modules/*)
for m in lib/lz4/lz4_compress lib/lz4/lz4hc_compress fs/f2fs/f2fs; do
	f=$(ls $M/kernel/$m.ko* 2>/dev/null | head -1); [ -n "$f" ] || continue
	case $f in *.zst) zstd -qdc $f > $(basename $m).ko ;; *) cp $f $(basename $m).ko ;; esac
done
P=payload
$G text 200000 31 > $P/text.txt; $G text 14000000 32 > $P/gross.bin; $G text 120 33 > $P/inline.txt
$G rand 9000 34 > $P/klein.bin; $G text 6000000 35 > $P/geloescht-gross.txt; $G rand 50000 36 > $P/geloescht-klein.bin
$G text 60000 37 > $P/mittel.txt
{ $G text 20000 38; head -c 50000 /dev/zero; $G text 20000 39; } > $P/gemischt.bin
cat > init <<'INIT'
#!/bin/sh
mount -t proc p /proc; mount -t sysfs s /sys; mount -t devtmpfs d /dev
for m in lz4_compress lz4hc_compress f2fs; do [ -f /$m.ko ] && insmod /$m.ko; done
P=/payload
set -x
fill() {
	M=$1
	cp $P/text.txt $P/gross.bin $P/inline.txt $P/klein.bin $P/geloescht-gross.txt $P/geloescht-klein.bin $M/
	: > $M/leer.txt
	mkdir -p $M/ordner/unter $M/viele
	cp $P/mittel.txt $M/ordner/unter/; cp $P/inline.txt $M/ordner/kurz.txt; cp $P/geloescht-klein.bin $M/ordner/weg.bin
	i=0; while [ $i -lt 300 ]; do echo "Datei $i" > $M/viele/datei-mit-langem-namen-$i.txt; i=$((i+1)); done
	ln -s ordner/unter/mittel.txt $M/link
	cp $P/text.txt $M/komprimiert.cmp; cp $P/mittel.txt $M/geloescht-komprimiert.cmp
	sync
	rm $M/geloescht-gross.txt $M/geloescht-klein.bin $M/ordner/weg.bin $M/geloescht-komprimiert.cmp
	sync
}
mkdir -p /mnt/a /mnt/b
mount -t f2fs /dev/vda /mnt/a || exit 1; fill /mnt/a; umount /mnt/a || exit 1
mount -t f2fs -o compress_algorithm=lz4,compress_extension=cmp /dev/vdb /mnt/b || exit 1; fill /mnt/b; umount /mnt/b || exit 1
for a in zstd lzo lzo-rle; do
	mount -t f2fs -o compress_algorithm=$a,compress_extension=cmp /dev/vdb /mnt/b || exit 1
	cp $P/text.txt /mnt/b/komprimiert-$a.cmp; cp $P/gemischt.bin /mnt/b/nullen-$a.cmp; sync; umount /mnt/b || exit 1
done
echo FERTIG-OK
lsattr /mnt/b 2>/dev/null; sync; poweroff -f
INIT
chmod +x init; find . | cpio -o -H newc 2>/dev/null | gzip -1 > ../initrd.gz; cd ..
truncate -s 96M f2fs-plain.img; mkfs.f2fs -q -l plain f2fs-plain.img
truncate -s 96M f2fs-android.img
mkfs.f2fs -q -l android -O extra_attr,inode_checksum,flexible_inline_xattr,inode_crtime,sb_checksum,compression f2fs-android.img
timeout 1800 qemu-system-x86_64 -m 1024 -smp 2 -kernel $K/boot/vmlinuz-* -initrd initrd.gz -append "console=ttyS0 quiet panic=-1" \
	-drive file=f2fs-plain.img,format=raw,if=virtio -drive file=f2fs-android.img,format=raw,if=virtio -nographic -no-reboot > vm.log 2>&1 || true
grep -q FERTIG-OK vm.log || { tail -60 vm.log; exit 1; }
fsck.f2fs f2fs-plain.img >/dev/null && fsck.f2fs f2fs-android.img >/dev/null
mv f2fs-*.img $OUT/; cp vm.log $OUT/f2fs-vm.log; (cd root/payload && sha256sum *) > $OUT/f2fs-sha256.txt; rm -rf $W; ls -la $OUT
