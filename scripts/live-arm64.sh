# shellcheck shell=bash
# ARM-Teil von build-live.sh (ARCH=arm64): Ein Medium für ARM-PCs (UEFI) und Raspberry Pi 3, 4 und 5.
#
# dist/fpt-live-arm64.iso hat eine FAT32-Partition mit allem, was zum Starten nötig ist: EFI/BOOT mit dem Ubuntu-Kernel
# für PCs und daneben Firmware, Kernel und Gerätebeschreibungen des Raspberry Pi. Im ISO-Teil stehen nur die Kennung und
# die Lizenzen, damit fpt den Stick wie den für Intel/AMD erkennt und aktualisieren kann.

# Netzwerk, Speicher und Strom auf ARM-Rechnern (was ein Kernel fest eingebaut hat, fehlt hier einfach)
ARM_CORE="bcmgenet macb rp1 pcie_brcmstb pcie_bcm2712 sdhci_iproc sdhci_brcmstb bcm2835 bcm2835_mmc broadcom bcm7xxx
 hns3 hns_enet_drv hisi_sas_v3_hw xgene_enet thunderx_nicvf nicpf mvneta mvpp2 dwmac_generic stmmac_platform
 dw_mmc_rockchip sdhci_of_dwcmshc sdhci_msm phy_rockchip_pcie nvme_apple ahci_platform ahci_xgene xhci_plat_hcd
 dwc3 dwc3_of_simple virtio_mmio virtio_pci virtio_blk gpio_keys"

# arm_apt richtet eine eigene Paketliste für arm64 ein, ohne das System zu ändern: Ubuntu, dazu vom Raspberry Pi nur
# Kernel und Firmware. Ab hier laden alle apt-Befehle ARM-Pakete; die Signaturen prüft apt wie immer.
arm_apt() {
  local a="$WORK/apt" k=/usr/share/keyrings/ubuntu-archive-keyring.gpg v=${UBUNTU:-noble} s
  [ -f "$k" ] || { echo "$k fehlt (Paket ubuntu-keyring)" >&2; exit 1; }
  mkdir -p "$a"/etc/{apt.conf.d,preferences.d,sources.list.d} "$a/state/lists/partial" "$a/cache/archives/partial"
  : > "$a/state/status"
  cp "$ROOT/internal/pkgrepo/keys/raspberrypi.gpg" "$a/pi.gpg"
  for s in "$v" "$v-updates" "$v-security"; do
    echo "deb [arch=arm64 signed-by=$k] http://ports.ubuntu.com/ubuntu-ports $s main restricted universe"
  done > "$a/etc/sources.list"
  echo "deb [arch=arm64 signed-by=$a/pi.gpg] http://archive.raspberrypi.com/debian trixie main" >> "$a/etc/sources.list"
  printf 'Package: *\nPin: origin archive.raspberrypi.com\nPin-Priority: 1\n\nPackage: linux-image-*rpi* raspi-firmware firmware-brcm80211\nPin: origin archive.raspberrypi.com\nPin-Priority: 900\n' > "$a/etc/preferences"
  cat > "$a/apt.conf" <<EOF
APT::Architecture "arm64"; APT::Architectures { "arm64"; }; APT::Sandbox::User "root";
Dir::Etc "$a/etc"; Dir::State "$a/state"; Dir::State::status "$a/state/status"; Dir::Cache "$a/cache";
EOF
  export APT_CONFIG="$a/apt.conf" FPT_ARM=1
  apt-get update -qq || { echo "ARM-Paketlisten nicht ladbar" >&2; exit 1; }
}

# arm_deb ORDNER PAKET… lädt Pakete und packt sie nach ORDNER/root aus.
arm_deb() {
  local d=$1 f; shift
  mkdir -p "$d/root"
  (cd "$d" && apt-get download "$@" >/dev/null) || { echo "Pakete nicht ladbar: $*" >&2; exit 1; }
  for f in "$d"/*.deb; do dpkg-deb -x "$f" "$d/root"; done
}

arm_busybox() {
  local b
  arm_deb "$WORK/busybox" busybox-static
  b=$(find "$WORK/busybox/root" -type f -name busybox | head -1)
  cp "$b" "$WORK/initrd/bin/busybox"
}

# arm_libs PROGRAMM PAKETORDNER – wie ldd, aber ohne das Programm auszuführen (es ist für ARM): alle Bibliotheken samt
# deren eigenen, gesucht nur in den geladenen Paketen.
arm_libs() {
  local todo=("$1") f n p
  declare -A seen=()
  while [ ${#todo[@]} -gt 0 ]; do
    f=${todo[0]}; todo=("${todo[@]:1}")
    for n in $(readelf -d "$f" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p') ld-linux-aarch64.so.1; do
      [ -n "${seen[$n]:-}" ] && continue
      seen[$n]=1
      p=$(find "$2/root" -name "$n" ! -type d | head -1)
      echo "${p:-$n}" # fehlt sie, meldet das der Aufrufer
      [ -e "$p" ] && todo+=("$p")
    done
  done
  return 0
}

# arm_pi legt alles für den Raspberry Pi nach $1. Ein Kernel (rpi-v8) startet auf Pi 3, 4, 5 und Zero 2.
arm_pi() {
  local fat=$1 kp kv fw f
  kp=$(apt-cache depends linux-image-rpi-v8 | sed -n 's/.*Depends: \(linux-image-[0-9].*\)/\1/p' | head -1)
  [ -n "$kp" ] || { echo "Kernel des Raspberry Pi nicht gefunden" >&2; exit 1; }
  arm_deb "$WORK/kpi" "$kp"; arm_deb "$WORK/pifw" raspi-firmware firmware-brcm80211
  kv=${kp#linux-image-}
  MODDIR=$(find "$WORK/kpi/root" -type d -path "*/modules/$kv" | head -1)
  depmod -b "${MODDIR%/lib/modules/*}" "$kv"
  # WLAN des Raspberry Pi: seine eigene Firmware geht vor
  cp -a "$FWSRC" "$WORK/pifirmware"; FWSRC="$WORK/pifirmware"
  fw=$(find "$WORK/pifw/root" -type d -path "*/lib/firmware" | head -1); cp -a "$fw/." "$FWSRC/"
  # diese Verknüpfung legt sonst erst die Installation des Pakets an (WLAN von Pi 3B+, 4 und 5)
  ln -sf cyfmac43455-sdio-standard.bin "$FWSRC/cypress/cyfmac43455-sdio.bin"
  cp -a "$WORK/initrd" "$WORK/initrd-pi"
  add_drivers "$WORK/initrd-pi" pi
  pack_initrd "$WORK/initrd-pi" "$fat/initramfs8"
  cp "$(find "$WORK/kpi/root/boot" -name "vmlinuz-$kv")" "$fat/kernel8.img"
  fw=$WORK/pifw/root/usr/lib/raspi-firmware
  cp "$fw"/bootcode.bin "$fw"/start*.elf "$fw"/fixup*.dat "$fat/"
  cp "$fw"/LICENCE* "$fat/" 2>/dev/null || cp "$WORK/pifw/root/usr/share/doc/raspi-firmware/copyright" "$fat/LICENCE.broadcom"
  f=$(find "$WORK/kpi/root" -type f -name bcm2711-rpi-4-b.dtb | head -1); cp "$(dirname "$f")"/bcm27*.dtb "$fat/"
  cp -r "$(find "$WORK/kpi/root" -type d -name overlays | head -1)" "$fat/overlays"
  cat > "$fat/config.txt" <<'EOF'
# fpt-Live-Stick für Raspberry Pi 3, 4, 5 und Zero 2
arm_64bit=1
kernel=kernel8.img
initramfs initramfs8 followkernel
disable_overscan=1
EOF
  echo "quiet console=serial0,115200 console=tty1 initramfs_options=size=90%" > "$fat/cmdline.txt"
  for f in kernel8.img initramfs8 start4.elf bcm2710-rpi-3-b.dtb bcm2711-rpi-4-b.dtb bcm2712-rpi-5-b.dtb overlays/vc4-kms-v3d.dtbo; do
    [ -s "$fat/$f" ] || { echo "Raspberry Pi: $f fehlt" >&2; exit 1; }
  done
}

# arm_pc legt alles für PCs mit UEFI nach $1, mit Secure Boot wie beim Stick für Intel/AMD.
arm_pc() {
  local fat=$1 x f shim
  mkdir -p "$fat"/{EFI/BOOT,boot/grub,.disk}
  cp -a "$WORK/initrd" "$WORK/initrd-pc"
  add_drivers "$WORK/initrd-pc"
  pack_initrd "$WORK/initrd-pc" "$fat/boot/initrd.img"
  cp "$WORK/k/boot/vmlinuz-$KV" "$fat/boot/vmlinuz"
  live_id > "$fat/boot/fpt-live.id"
  echo "Festplatten-Toolkit Live" > "$fat/.disk/info"
  CMDLINE="quiet console=ttyAMA0,115200 console=tty0 initramfs_options=size=90%"
  { printf 'set timeout=3\nset default=0\n'; grub_entries; } > "$fat/boot/grub/grub.cfg"
  arm_deb "$WORK/sb" shim-signed grub-efi-arm64-signed; x="$WORK/sb/root/usr/lib"
  for f in previous latest; do [ -f "$x/shim/shimaa64.efi.signed.$f" ] && { shim="$x/shim/shimaa64.efi.signed.$f"; break; }; done
  cp "${shim:?signierter shim fehlt}" "$fat/EFI/BOOT/BOOTAA64.EFI"
  cp "$x/grub/arm64-efi-signed/gcdaa64.efi.signed" "$fat/EFI/BOOT/grubaa64.efi"
  cp "$x/shim/mmaa64.efi" "$fat/EFI/BOOT/"
}

arm_licenses() {
  local lz=$1 d c n
  mkdir -p "$lz"
  cp LICENSE "$lz/fpt-LICENSE.txt"; cp NOTICE "$lz/fpt-NOTICE.txt"
  {
    echo "Enthaltene Fremdprogramme. Quelltexte: Ubuntu https://launchpad.net/ubuntu/+source/PAKET,"
    echo "Raspberry Pi (Version mit rpt) https://archive.raspberrypi.com/debian/pool/ und https://github.com/raspberrypi;"
    echo "auf Anfrage auch über die Issues des Projekts."
    echo
    find "$WORK" -name '*.deb' -not -path "*/apt/*" | while read -r d; do dpkg-deb -f "$d" Package Version | sed 's/^[A-Za-z]*: //' | paste -sd' '; done | sort -u
  } > "$lz/PAKETE.txt"
  find "$WORK"/{busybox,sb,kpi,pifw}/root "$WORK"/k "$WORK"/pkg-*/root -path '*/share/doc/*' -name copyright 2>/dev/null | while read -r c; do
    n=$(basename "$(dirname "$c")"); [ -f "$lz/$n.txt" ] || cp -L "$c" "$lz/$n.txt" 2>/dev/null || true
  done
}

CD_MARK=@PARTITION@

# arm_cd_offset ersetzt den Platzhalter durch Anfang+Länge der Partition 1, ohne die Länge der Datei zu ändern.
arm_cd_offset() {
  python3 -I - "$1" "$CD_MARK" <<'EOF'
import struct, sys
mark = sys.argv[2].ljust(24).encode()
with open(sys.argv[1], "r+b") as f:
    start, size = struct.unpack("<II", f.read(512)[454:462])
    f.seek(0)
    head = f.read(start * 512)
    if head.count(mark) != 1:
        sys.exit("Platzhalter für den Start von CD nicht gefunden")
    f.seek(head.index(mark))
    f.write(("%d+%d" % (start, size)).ljust(24).encode())
EOF
}

# arm_medium setzt das Medium zusammen.
arm_medium() {
  local fat="$WORK/fat" iso="$WORK/iso" img="$WORK/fat.img" mb f
  mkdir -p "$fat" "$iso/boot"
  arm_pc "$fat"
  arm_pi "$fat"
  live_id > "$iso/boot/fpt-live.id"
  arm_licenses "$iso/LIZENZEN"
  mb=$(du -sm "$fat" | cut -f1); mb=$((mb + mb / 20 + 24))
  truncate -s "${mb}M" "$img"
  mkfs.vfat -F 32 -s 4 -n FPT_LIVE "$img" >/dev/null # 2 KiB je Block: genug Blöcke für FAT32, das manche Firmware verlangt
  live_id > "$fat/boot/fpt-live-arm.id"
  for f in "$fat"/* "$fat"/.disk; do mcopy -s -o -i "$img" "$f" ::/; done
  # Manche Firmware liest auch auf einem USB-Stick zuerst den Startkatalog einer CD, und dort passt die große Partition
  # nicht hinein (höchstens 32 MB). Also liegt im Katalog nur das Startprogramm, das auf die Partition weiterleitet. So
  # startet das Abbild auch als CD in einer virtuellen Maschine.
  mkdir -p "$WORK/efi/boot/grub"
  cp -a "$fat/EFI" "$WORK/efi/"
  printf 'search --no-floppy --set=root --file /boot/fpt-live-arm.id\nset prefix=($root)/boot/grub\nconfigfile /boot/grub/grub.cfg\n' > "$WORK/efi/boot/grub/grub.cfg"
  # Von einer CD gestartet, sucht GRUB seine Einstellungen im Dateisystem der CD. Die Partition findet es dort nicht, weil es
  # mit Blöcken zu 2048 Byte rechnet. Wo sie liegt, trägt arm_cd_offset nachher ein.
  mkdir -p "$iso/boot/grub"
  printf 'loopback fpt ($root)%-24s\nset root=fpt\nset prefix=($root)/boot/grub\nconfigfile /boot/grub/grub.cfg\n' "$CD_MARK" > "$iso/boot/grub/grub.cfg"
  truncate -s 16M "$iso/boot/efi.img"
  mkfs.vfat "$iso/boot/efi.img" >/dev/null
  mcopy -s -i "$iso/boot/efi.img" "$WORK/efi/EFI" "$WORK/efi/boot" ::/
  # Partition 1 der Tabelle (MBR, FAT32) ist die Startpartition: Dort sucht der Raspberry Pi, und UEFI findet EFI/BOOT.
  xorriso -as mkisofs -quiet -iso-level 3 -V FPT_ARM64 -o "$OUT/fpt-live-arm64.iso" \
    -append_partition 1 0x0c "$img" -c boot/boot.cat -e boot/efi.img -no-emul-boot "$iso"
  arm_cd_offset "$OUT/fpt-live-arm64.iso"
  if [ -n "${SUDO_UID:-}" ] && [ -n "${SUDO_GID:-}" ]; then chown -R "$SUDO_UID:$SUDO_GID" "$OUT"; fi
  echo "Fertig: $OUT/fpt-live-arm64.iso ($(du -h "$OUT/fpt-live-arm64.iso" | cut -f1))"
}
