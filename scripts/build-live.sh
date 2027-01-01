#!/usr/bin/env bash
# Baut das bootfähige fpt-Live-System (BIOS + UEFI, Hybrid-ISO für CD und USB)
# sowie die Bootloader-Bausteine für Multiboot-Sticks (dist/boot-assets).
#
# Benötigt (Debian/Ubuntu): busybox-static isolinux syslinux-common grub-efi-amd64-bin
#   grub-pc-bin grub-common xorriso mtools zstd kbd console-data
#   (Kernel wird per apt-get download geholt)
# Aufruf: scripts/build-live.sh [KERNELVERSION]
#   ARCH=arm64 scripts/build-live.sh baut dist/fpt-live-arm64.iso für ARM-PCs und Raspberry Pi
#   (zusätzlich: binutils, ubuntu-keyring; Medium siehe scripts/live-arm64.sh)
set -euo pipefail
export PATH="$PATH:/sbin:/usr/sbin"
cd "$(dirname "$0")/.."
ROOT=$PWD
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
OUT=$ROOT/dist
mkdir -p "$OUT"
ARCH=${ARCH:-amd64}
case "$ARCH" in
  amd64) TRIPLE=x86_64-linux-gnu; LDSO=lib64 ;;
  arm64) TRIPLE=aarch64-linux-gnu; LDSO=lib; . "$ROOT/scripts/live-arm64.sh"; arm_apt ;;
  *) echo "ARCH=$ARCH: nur amd64 oder arm64" >&2; exit 1 ;;
esac
KV="${1:-$(apt-cache search --names-only '^linux-image-[0-9].*-generic$' | awk '{print $1}' | sed 's/linux-image-//' | sort -V | tail -1)}"
echo "Kernel: $KV ($ARCH)"

# 1) fpt statisch bauen
CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH go build -trimpath -ldflags "-s -w -X github.com/flexit01/festplatten.Version=${VERSION:-live}" -o "$WORK/fpt" ./cmd/fpt

# 2) Kernel und Module holen
mkdir -p "$WORK/deb" "$WORK/k"
(cd "$WORK/deb" && apt-get download "linux-image-$KV" "linux-modules-$KV" >/dev/null 2>&1)
for f in "$WORK"/deb/*.deb; do dpkg-deb -x "$f" "$WORK/k"; done
MODDIR="$WORK/k/lib/modules/$KV"
[ -d "$MODDIR" ] || MODDIR="$WORK/k/usr/lib/modules/$KV"
[ -f "$MODDIR/modules.dep" ] || depmod -b "$WORK/k" "$KV" 2>/dev/null || depmod -b "$WORK/k/usr" "$KV"

# Treiber für Laufwerke, Controller, USB, Dateisysteme und Netzwerk (sofort beim Start geladen)
CORE="ahci libahci ata_piix ata_generic pata_acpi sata_nv sata_sil sata_via nvme nvme_core usb_storage uas
 xhci_pci xhci_hcd ehci_pci ehci_hcd ohci_pci ohci_hcd uhci_hcd usbhid hid_generic hid
 virtio_scsi virtio_net sr_mod cdrom isofs vfat fat nls_cp437 nls_iso8859-1 nls_utf8 exfat ntfs3 ext4 xfs btrfs
 mmc_block sdhci_pci sdhci_acpi sdhci rtsx_pci rtsx_pci_sdmmc megaraid_sas mpt3sas aacraid hpsa smartpqi mptsas
 vmd sg loop
 e1000 e1000e e100 igb igc ixgbe i40e ice r8169 tg3 bnx2 bnx2x bnxt_en atlantic alx atl1c atl1e atl1 jme sky2 skge
 8139too 8139cp forcedeth b44 via-rhine via-velocity be2net
 realtek broadcom marvell micrel smsc at803x qcom-phy-lib motorcomm intel-xway ax88796b aquantia
 usbnet cdc_ether cdc_ncm cdc_mbim rndis_host ipheth r8152 ax88179_178a asix aqc111 lan78xx smsc95xx smsc75xx
 dm9601 sr9700 cdc_subset"
# Später im Hintergrund (das Menü erscheint vorher): Software-RAID/Verschlüsselung – raid456 misst beim
# Laden erst seine Rechenwege aus und hielte den Start auf – und WLAN samt Firmware.
LATE="dm_mod dm_crypt dm_snapshot md_mod raid0 raid1 raid456
 ccm cmac michael_mic libarc4 aesni_intel
 iwlwifi iwlmvm iwldvm ath9k ath9k_htc ath10k_pci ath11k_pci ath12k
 rtw88_8822be rtw88_8822ce rtw88_8821ce rtw88_8723de rtw88_8814ae rtw88_8822bu rtw88_8821cu rtw88_8723du
 rtw89_8852ae rtw89_8852be rtw89_8852ce rtw89_8851be rtw89_8922ae rtw89_8852bte
 rtl8xxxu rtl8192ce rtl8188ee rtl8723be rtl8821ae rtl8192ee
 mt7921e mt7921u mt7925e mt7925u mt76x2u mt76x0u mt7601u rt2800usb rt2800pci brcmfmac brcmsmac"
mkdir -p "$WORK/initrd"/{bin,dev,proc,sys,tmp,mnt,etc,root,lib/modules,lib/firmware,usr/share/udhcpc}
[ "$ARCH" = arm64 ] && CORE="$CORE $ARM_CORE"
declare -A DONE
ORDER=()
dep_of() { grep -E "(^|/)$1\.ko(\.zst|\.xz)?:" "$MODDIR/modules.dep" | head -1; }
add_mod() {
  local name=${1//-/_} line path deps d soft
  [ -n "${DONE[$name]:-}" ] && return
  line=$(dep_of "$1") || true
  [ -z "$line" ] && line=$(dep_of "$name") || true
  [ -z "$line" ] && line=$(dep_of "${1//_/-}") || true
  [ -z "$line" ] && return
  DONE[$name]=1
  path=${line%%:*}; deps=${line#*:}
  for d in $deps; do add_mod "$(basename "$d" | sed -E 's/\.ko(\.zst|\.xz)?$//')"; done
  # Weiche Abhängigkeiten (modinfo softdep): r8169 braucht z. B. den Realtek-PHY-Treiber „realtek“ –
  # ohne ihn verweigert der Kernel neuere Realtek-Netzwerkchips (RTL8125/8126: „no dedicated PHY driver“).
  soft=$(modinfo -F softdep "$MODDIR/$path" 2>/dev/null | tr ' ' '\n' | grep -v -E ':$|^$' || true)
  for d in $soft; do add_mod "$d"; done
  ORDER+=("$path")
}
put_mods() { # $1 = Liste, $2 = Reihenfolgedatei, $3 = Zielwurzel (initrd oder Nachladepaket)
  local root=$3
  ORDER=(); MODS=()
  mkdir -p "$root/lib/modules"
  for m in $1; do add_mod "$m"; done
  : > "$root/lib/modules/$2"
  for p in "${ORDER[@]}"; do
    dst="$root/lib/modules/$(basename "$p" | sed -E 's/\.(zst|xz)$//')"
    case "$p" in
      *.zst) zstd -q -d "$MODDIR/$p" -o "$dst" ;;
      *.xz) xz -d -c "$MODDIR/$p" > "$dst" ;;
      *) cp "$MODDIR/$p" "$dst" ;;
    esac
    basename "$dst" >> "$root/lib/modules/$2"
    MODS+=("$MODDIR/$p")
  done
  echo "Treiber ($2): ${#ORDER[@]} Module"
}
# Nachladepaket: WLAN-/RAID-Treiber und WLAN-Firmware (über 100 MB entpackt) liegen gepackt im initrd und
# werden erst nach dem Menü im Hintergrund entpackt – so bleibt der Start schnell und klappt auch mit 1 GB RAM.
# Treiber und Firmware des Kernels in $MODDIR nach $1 (Wurzel des initrd) legen. $2 = pi: Kernel des Raspberry Pi,
# der hat nicht alle Treiber für PC-Steckkarten.
add_drivers() {
local INITRD=$1 KIND=${2:-pc} r m f
LATEROOT="$WORK/late-$KIND"; DONE=()
put_mods "$CORE" order "$INITRD"; CORE_MODS=("${MODS[@]}")
put_mods "$LATE" order.late "$LATEROOT"; LATE_MODS=("${MODS[@]}")
[ "$KIND" = pi ] || grep -q '^realtek\.ko$' "$INITRD/lib/modules/order" || { echo "Realtek-PHY-Treiber fehlt" >&2; exit 1; }

python3 "$ROOT/scripts/fwselect.py" "$FWSRC" "$INITRD/lib/firmware" "${CORE_MODS[@]}"
python3 "$ROOT/scripts/fwselect.py" "$FWSRC" "$LATEROOT/lib/firmware" "${LATE_MODS[@]}"
# Funkfrequenzen je Land (sonst nur eingeschränkte „Welt“-Kanäle); WLAN-Verschlüsselung ccm/cmac steht in $LATE
for f in regulatory.db regulatory.db.p7s; do
  r=$(find "$WORK/fw/root" -name "$f" -type f | head -1); [ -n "$r" ] && cp "$r" "$LATEROOT/lib/firmware/"
done
[ -f "$LATEROOT/lib/firmware/regulatory.db" ] || { echo "regulatory.db (wireless-regdb) fehlt" >&2; exit 1; }
for m in ccm.ko cmac.ko; do grep -qx "$m" "$LATEROOT/lib/modules/order.late" || grep -q "/$m\$" "$MODDIR/modules.builtin" || { echo "WLAN-Verschlüsselung $m fehlt" >&2; exit 1; }; done
(cd "$INITRD/lib/firmware" && find . -type f) | while read -r f; do rm -f "$LATEROOT/lib/firmware/$f"; done
[ "$KIND" = pi ] || for f in rtl_nic/rtl8125b-2.fw tigon/tg3_tso5.bin; do # Ethernet-Firmware muss sofort da sein
  ls "$INITRD/lib/firmware/$f"* >/dev/null 2>&1 || { echo "Ethernet-Firmware $f fehlt im initrd" >&2; exit 1; }
done
(cd "$LATEROOT" && tar -c . | xz -T0 -6) > "$INITRD/lib/late.tar.xz"
echo "Nachladepaket: $(du -sh "$LATEROOT" | cut -f1) entpackt, $(du -h "$INITRD/lib/late.tar.xz" | cut -f1) gepackt"
}
# Firmware der gewählten Treiber (Netzwerkkarten, WLAN) aus den Ubuntu-Firmwarepaketen – nur, was die
# Treiber anfordern (scripts/fwselect.py), statt aller ~600 MB.
mkdir -p "$WORK/fw"
(cd "$WORK/fw" && for p in linux-firmware-intel-wireless linux-firmware-realtek linux-firmware-mediatek \
    linux-firmware-qualcomm-wireless linux-firmware-broadcom-wireless linux-firmware-misc wireless-regdb; do
  apt-get download "$p" >/dev/null 2>&1 || true; done
  ls ./*.deb >/dev/null 2>&1 || apt-get download linux-firmware >/dev/null 2>&1 || true)
for f in "$WORK"/fw/*.deb; do [ -e "$f" ] && dpkg-deb -x "$f" "$WORK/fw/root"; done
FWSRC="$WORK/fw/root/lib/firmware"; [ -d "$FWSRC" ] || FWSRC="$WORK/fw/root/usr/lib/firmware"
[ -d "$FWSRC" ] || { echo "Firmwarepakete nicht ladbar" >&2; exit 1; }
[ "$ARCH" = arm64 ] || add_drivers "$WORK/initrd"

if [ "$ARCH" = arm64 ]; then arm_busybox; else cp /bin/busybox "$WORK/initrd/bin/busybox"; fi
# libs_of PROGRAMM PAKETORDNER – alle Bibliotheken, die das Programm braucht
libs_of() {
  if [ "$ARCH" = arm64 ]; then arm_libs "$@"; return; fi
  LD_LIBRARY_PATH="$2/root/usr/lib/$TRIPLE:$2/root/lib/$TRIPLE" ldd "$1" | awk '/=>/ {print $3} /^\t\/lib/ {print $1}'
}
# Programme aus Ubuntu-Paketen samt ihrer Bibliotheken (und glibc) ins initrd übernehmen.
# add_prog PAKET PFAD… – liefert 1, wenn das Paket nicht ladbar ist.
add_prog() {
  local pkg=$1 dir="$WORK/pkg-$1" b lib d; shift
  mkdir -p "$dir"
  (cd "$dir" && for p in "$pkg" $(apt-cache depends --recurse --no-recommends --no-suggests --no-conflicts \
      --no-breaks --no-replaces --no-enhances "$pkg" 2>/dev/null | grep -E '^(lib|zlib)' | sort -u); do
    apt-get download "$p" >/dev/null 2>&1 || true; done)
  for f in "$dir"/*.deb; do [ -e "$f" ] && dpkg-deb -x "$f" "$dir/root"; done
  for b in "$@"; do
    src="$dir/root$b" # Pakete legen manches unter /sbin statt /usr/sbin ab (und umgekehrt)
    [ -x "$src" ] || src="$dir/root${b#/usr}"
    [ -x "$src" ] || src="$dir/root/usr$b"
    [ -x "$src" ] || return 1
    cp "$src" "$WORK/initrd/bin/"
    libs_of "$src" "$dir" | while read -r lib; do
      [ -f "$lib" ] || { echo "$b: Bibliothek fehlt: $lib" >&2; exit 1; }
      case "$lib" in */ld-linux*) d="$WORK/initrd/$LDSO" ;; *) d="$WORK/initrd/lib/$TRIPLE" ;; esac
      mkdir -p "$d"; cp -L "$lib" "$d/"
    done || return 1
  done
}
# iPhone per USB-Tethering: Der Treiber ipheth bekommt erst eine Netzwerkschnittstelle, wenn
# usbmuxd das iPhone gekoppelt hat („Diesem Computer vertrauen?“).
if add_prog usbmuxd /usr/sbin/usbmuxd; then
  mkdir -p "$WORK/initrd/var/lib/lockdown" "$WORK/initrd/var/run"
  echo "iPhone-Tethering: usbmuxd"
else
  echo "Warnung: usbmuxd nicht verfügbar – iPhone-Tethering im Live-System nicht möglich"
fi
# WLAN: wpa_supplicant/wpa_cli (WPA2/WPA3-Anmeldung, „fpt netz wlan“) und iw
if add_prog wpasupplicant /usr/sbin/wpa_supplicant /usr/sbin/wpa_cli && add_prog iw /usr/sbin/iw; then
  echo "WLAN: wpa_supplicant, wpa_cli, iw ($(ls "$WORK/initrd/lib/$TRIPLE" | wc -l) Bibliotheken insgesamt)"
else
  echo "WLAN-Programme nicht ladbar" >&2; exit 1
fi
# Partitionen umbauen (fpt part umbau/ausdehnen/platz, Oberfläche „Partitionen bearbeiten“): Werkzeuge der
# Dateisysteme zum Verkleinern/Vergrößern/Prüfen und dmsetup für den Probelauf auf einer Kopie (dm-snapshot).
for spec in "e2fsprogs /usr/sbin/resize2fs /usr/sbin/e2fsck /usr/sbin/dumpe2fs" "ntfs-3g /usr/sbin/ntfsresize" \
    "xfsprogs /usr/sbin/xfs_growfs /usr/sbin/xfs_repair" "btrfs-progs /usr/bin/btrfs" "dosfstools /usr/sbin/fsck.fat" \
    "exfatprogs /usr/sbin/fsck.exfat" "util-linux /usr/sbin/mkswap" "dmsetup /usr/sbin/dmsetup"; do
  # shellcheck disable=SC2086
  add_prog $spec || { echo "Werkzeug für Partitionsumbau nicht ladbar: $spec" >&2; exit 1; }
done
echo "Partitionsumbau: resize2fs, e2fsck, ntfsresize, xfs_growfs, xfs_repair, btrfs, fsck.fat, fsck.exfat, mkswap, dmsetup"
# Tastaturbelegungen (binär für busybox loadkmap): de (Standard), at, ch, fr, it, es, nl, pl, uk, us
mkdir -p "$WORK/initrd/usr/share/kmap"
for km in de:de-latin1-nodeadkeys at:de-latin1-nodeadkeys ch:sg-latin1 fr:fr-latin1 it:it es:es nl:nl pl:pl uk:uk us:us; do
  src=$(find /usr/share/keymaps /usr/share/kbd/keymaps \( -name "${km#*:}.kmap.gz" -o -name "${km#*:}.map.gz" \) 2>/dev/null | head -1 || true)
  if [ -n "$src" ]; then loadkeys -b "$src" > "$WORK/initrd/usr/share/kmap/${km%%:*}.bmap" 2>/dev/null || true
  else echo "Warnung: Tastaturbelegung ${km#*:} nicht gefunden (Paket console-data?)"; fi
done
cat > "$WORK/initrd/bin/tastatur" <<'KBD'
#!/bin/sh
# Tastaturbelegung wechseln: tastatur de|at|ch|fr|it|es|nl|pl|uk|us
if [ -z "$1" ] || [ ! -f "/usr/share/kmap/$1.bmap" ]; then
  echo "Aufruf: tastatur $(ls /usr/share/kmap | sed 's/.bmap//' | tr '\n' ' ')"; exit 1
fi
loadkmap < "/usr/share/kmap/$1.bmap" && echo "Tastatur: $1"
KBD
chmod +x "$WORK/initrd/bin/tastatur"
cp "$WORK/fpt" "$WORK/initrd/bin/fpt"
cat > "$WORK/initrd/usr/share/udhcpc/default.script" <<'EOF'
#!/bin/sh
case "$1" in
  bound|renew)
    ip addr flush dev "$interface"; ip addr add "$ip/${mask:-24}" dev "$interface"
    [ -n "$router" ] && ip route add default via "${router%% *}" dev "$interface"
    : > /etc/resolv.conf; for d in $dns; do echo "nameserver $d" >> /etc/resolv.conf; done ;;
esac
EOF
chmod +x "$WORK/initrd/usr/share/udhcpc/default.script"
cat > "$WORK/initrd/init" <<'EOF'
#!/bin/busybox sh
/bin/busybox --install -s /bin
export PATH=/bin
# reboot/poweroff/halt ohne -f schicken nur ein Signal an dieses Startskript – das wartet aber auf das Menü
# und reagiert nicht. Deshalb immer sofort (nach sync) ausführen.
for c in reboot poweroff halt; do rm -f /bin/$c; printf '#!/bin/busybox sh\nsync\nexec /bin/busybox %s -f\n' $c > /bin/$c; chmod +x /bin/$c; done
# Die Busybox-Shell ruft eingebaute Befehle direkt auf und umgeht /bin/reboot – Aliase erzwingen die Skripte oben
mkdir -p /etc; echo 'alias reboot=/bin/reboot poweroff=/bin/poweroff halt=/bin/halt' > /etc/shrc; export ENV=/etc/shrc
mkdir -p /run
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev
# UEFI-Variablen nur lesend (Secure-Boot-Status für „fpt bootsec“); schreibend könnte ein Fehler Firmware beschädigen
[ -d /sys/firmware/efi/efivars ] && mount -t efivarfs -o ro efivarfs /sys/firmware/efi/efivars 2>/dev/null
mkdir -p /dev/pts; mount -t devpts devpts /dev/pts; mount -t tmpfs tmp /tmp
echo 0 > /proc/sys/kernel/printk
KBD=de
for a in $(cat /proc/cmdline); do case "$a" in kbd=*) KBD=${a#kbd=} ;; fpt.lang=*) export FPT_LANG=${a#fpt.lang=} ;; esac; done
[ -f "/usr/share/kmap/$KBD.bmap" ] && loadkmap < "/usr/share/kmap/$KBD.bmap"
for m in $(cat /lib/modules/order); do insmod /lib/modules/$m 2>/dev/null; done
# Software-RAID, Verschlüsselung und WLAN (mit Firmware) im Hintergrund – das Menü wartet nicht darauf
# Nachladepaket (WLAN-/RAID-Treiber, WLAN-Firmware) in ein eigenes RAM-Dateisystem: das Wurzel-Dateisystem
# ist beim Start auf die Hälfte des damals freien Speichers festgelegt und dafür zu klein.
( mkdir -p /late && mount -t tmpfs -o size=75% late /late && cd /late &&
  if xz -dc /lib/late.tar.xz | tar -x 2>/tmp/late.err; then rm -f /lib/late.tar.xz
    printf /late/lib/firmware > /sys/module/firmware_class/parameters/path
  else echo "Hinweis: zu wenig Arbeitsspeicher für WLAN- und RAID-Treiber – Kabel oder USB-Tethering verwenden."; fi
  for m in $(cat /late/lib/modules/order.late 2>/dev/null); do insmod /late/lib/modules/$m 2>/dev/null; done
  : > /tmp/.module-fertig ) &
# iPhone: usbmuxd koppelt angesteckte iPhones (am iPhone „Vertrauen“ tippen), erst dann gibt es
# die Tethering-Schnittstelle; ohne iPhone wartet er nur auf USB-Ereignisse. Im Vordergrund und mit &
# gestartet: Als Daemon (Standard) blieb er in der VM beim Abkoppeln hängen und hielt den Start auf.
[ -x /bin/usbmuxd ] && { usbmuxd -f -v </dev/null >/tmp/usbmuxd.log 2>&1 & }
# Netzwerk per DHCP – auch für später angesteckte Geräte (Handy per USB-Tethering, USB-Netzwerkadapter)
( while :; do for i in /sys/class/net/*; do n=${i##*/}; [ "$n" = lo ] && continue; [ -e "/tmp/.dhcp-$n" ] && continue
    : > "/tmp/.dhcp-$n"; ip link set "$n" up
    # -A 3: ohne Antwort nach 3 s erneut fragen (Standard 20 s – ein später angestecktes Kabel wartete so lange)
    udhcpc -b -q -A 3 -i "$n" -s /usr/share/udhcpc/default.script >/dev/null 2>&1 &
  done; sleep 3; done ) &
# Ein Raspberry Pi hat meist keine eigene Uhr und stünde auf 1970: Sobald das Netz da ist, die Zeit eines Servers nehmen.
# Eine glaubhafte Uhr bleibt unberührt. Unverschlüsselt, denn mit falscher Uhr klappt nichts anderes.
( while [ "$(date +%Y)" -lt 2026 ]; do
    for s in deb.debian.org ports.ubuntu.com archive.raspberrypi.com; do
      d=$(timeout 15 wget -S -O /dev/null "http://$s/" 2>&1 | sed -n 's/^ *[Dd]ate: [A-Za-z]*, \(.*\) GMT.*/\1/p' | head -1)
      [ -n "$d" ] && date -u -D "%d %b %Y %T" -s "$d" >/dev/null 2>&1 && break
    done; sleep 5; done ) &
ip link set lo up
hostname fpt-live
export FPT_OPERATOR=""
export FPT_LIVE=1   # fpt schützt damit den Live-Stick vor dem Überschreiben
clear
case "${FPT_LANG:-}" in
en*)
cat <<'BANNER'
 __________________________________________________________________
|                                                                  |
|   Festplatten-Toolkit (fpt) – live system                        |
|   Drives of this computer are NOT mounted.                       |
|   Quit menu: 0   ·   shell: Ctrl+D or 'exit'                     |
|   Network share for recovery from outside: fpt serve             |
|   Keyboard (shell): tastatur de|at|ch|fr|it|es|nl|pl|uk|us       |
|__________________________________________________________________|
BANNER
;;
fr*)
cat <<'BANNER'
 __________________________________________________________________
|                                                                  |
|   Festplatten-Toolkit (fpt) – système live                       |
|   Les disques de cet ordinateur ne sont PAS montés.              |
|   Quitter le menu : 0   ·   shell : Ctrl+D ou 'exit'             |
|   Partage réseau pour récupérer à distance : fpt serve           |
|   Clavier (shell) : tastatur fr|de|at|ch|it|es|nl|pl|uk|us       |
|__________________________________________________________________|
BANNER
;;
it*)
cat <<'BANNER'
 __________________________________________________________________
|                                                                  |
|   Festplatten-Toolkit (fpt) – sistema live                       |
|   I dischi di questo computer NON sono montati.                  |
|   Uscire dal menu: 0   ·   shell: Ctrl+D o 'exit'                |
|   Condivisione di rete per il recupero: fpt serve                |
|   Tastiera (shell): tastatur it|de|at|ch|fr|es|nl|pl|uk|us       |
|__________________________________________________________________|
BANNER
;;
es*)
cat <<'BANNER'
 __________________________________________________________________
|                                                                  |
|   Festplatten-Toolkit (fpt) – sistema live                       |
|   Las unidades de este equipo NO están montadas.                 |
|   Salir del menú: 0   ·   shell: Ctrl+D o 'exit'                 |
|   Recurso de red para recuperar desde fuera: fpt serve           |
|   Teclado (shell): tastatur es|de|at|ch|fr|it|nl|pl|uk|us        |
|__________________________________________________________________|
BANNER
;;
nl*)
cat <<'BANNER'
 __________________________________________________________________
|                                                                  |
|   Festplatten-Toolkit (fpt) – livesysteem                        |
|   De schijven van deze computer zijn NIET gekoppeld.             |
|   Menu afsluiten: 0   ·   shell: Ctrl+D of 'exit'                |
|   Netwerkshare voor herstel van buitenaf: fpt serve              |
|   Toetsenbord (shell): tastatur nl|us|de|at|ch|fr|it|es|pl|uk    |
|__________________________________________________________________|
BANNER
;;
pl*)
cat <<'BANNER'
 __________________________________________________________________
|                                                                  |
|   Festplatten-Toolkit (fpt) – system live                        |
|   Dyski tego komputera NIE są zamontowane.                       |
|   Wyjście z menu: 0   ·   powłoka: Ctrl+D lub 'exit'             |
|   Udział sieciowy do odzysku z zewnątrz: fpt serve               |
|   Klawiatura (powłoka): tastatur pl|de|at|ch|fr|it|es|nl|uk|us   |
|__________________________________________________________________|
BANNER
;;
*)
cat <<'BANNER'
 __________________________________________________________________
|                                                                  |
|   Festplatten-Toolkit (fpt) – Live-System                        |
|   Laufwerke dieses Rechners sind NICHT eingehängt.               |
|   Menü beenden: 0   ·   Shell: Strg+D bzw. 'exit'                |
|   Netzwerkfreigabe für Rettung von außen: fpt serve              |
|   Tastatur (Shell): tastatur de|at|ch|fr|it|es|nl|pl|uk|us       |
|__________________________________________________________________|
BANNER
;;
esac
cd /root
# Flottenlöschung: fpt.auto=wipe (z. B. per Netzwerkstart von „fpt fleet server“) löscht nach einem
# Countdown alle Laufwerke außer dem Startmedium und meldet die Zertifikate an die Zentrale
AUTO=; REPORT=; METHOD=auto; COUNT=60; POFF=; OP=; CUST=
for a in $(cat /proc/cmdline); do case "$a" in
  fpt.auto=*) AUTO=${a#fpt.auto=} ;; fpt.report=*) REPORT=${a#fpt.report=} ;; fpt.method=*) METHOD=${a#fpt.method=} ;;
  fpt.countdown=*) COUNT=${a#fpt.countdown=} ;; fpt.poweroff=1) POFF=--poweroff ;;
  fpt.operator=*) OP=${a#fpt.operator=} ;; fpt.customer=*) CUST=${a#fpt.customer=} ;;
esac; done
if [ "$AUTO" = wipe ]; then
  echo "Warte auf Netzwerk ..."
  i=0; while [ $i -lt 30 ] && ! ip route | grep -q default; do sleep 1; i=$((i+1)); done
  setsid cttyhack /bin/fpt fleet agent ${REPORT:+--report "$REPORT"} --method "$METHOD" --countdown "$COUNT" $POFF ${OP:+--operator "$OP"} ${CUST:+--customer "$CUST"}
  echo; echo "Automatisches Löschen beendet – weiter mit dem Menü."
fi
# Fernbedienung: fpt.remote=1 startet die Oberfläche im Netz (QR-Code für Handy/Laptop)
# (ohne Warten aufs Netz: der QR-Code erscheint von selbst, sobald eine Adresse da ist)
if grep -q "fpt.remote=1" /proc/cmdline; then
  setsid cttyhack /bin/fpt gui --remote
fi
while true; do
  setsid cttyhack /bin/fpt menu
  echo; echo "Shell (zurück zum Menü mit 'exit'; neu starten mit 'reboot', ausschalten mit 'poweroff')"
  setsid cttyhack sh
done
EOF
chmod +x "$WORK/initrd/init"
# zstd statt gzip: entpackt beim Start deutlich schneller (Kernel kann es seit 5.9)
pack_initrd() { (cd "$1" && find . | cpio -o -H newc --quiet | zstd -19 -T0 -q) > "$2"; }
# Einträge des GRUB-Startmenüs mit den Startparametern aus $CMDLINE
grub_entries() { cat <<EOF
menuentry "Festplatten-Toolkit (fpt) Live" {
  linux /boot/vmlinuz $CMDLINE
  initrd /boot/initrd.img
}
menuentry "Festplatten-Toolkit (fpt) Live - English, US keyboard" {
  linux /boot/vmlinuz $CMDLINE kbd=us fpt.lang=en
  initrd /boot/initrd.img
}
menuentry "Festplatten-Toolkit (fpt) Live - Fernbedienung per Handy/Laptop (QR-Code)" {
  linux /boot/vmlinuz $CMDLINE fpt.remote=1
  initrd /boot/initrd.img
}
submenu "Weitere Sprachen / Other languages (Français, Italiano, Español, Nederlands, Polski)" {
  menuentry "Festplatten-Toolkit (fpt) Live - Français, clavier français" {
    linux /boot/vmlinuz $CMDLINE kbd=fr fpt.lang=fr
    initrd /boot/initrd.img
  }
  menuentry "Festplatten-Toolkit (fpt) Live - Italiano, tastiera italiana" {
    linux /boot/vmlinuz $CMDLINE kbd=it fpt.lang=it
    initrd /boot/initrd.img
  }
  menuentry "Festplatten-Toolkit (fpt) Live - Español, teclado español" {
    linux /boot/vmlinuz $CMDLINE kbd=es fpt.lang=es
    initrd /boot/initrd.img
  }
  menuentry "Festplatten-Toolkit (fpt) Live - Nederlands, US-toetsenbord" {
    linux /boot/vmlinuz $CMDLINE kbd=us fpt.lang=nl
    initrd /boot/initrd.img
  }
  menuentry "Festplatten-Toolkit (fpt) Live - Polski, klawiatura polska" {
    linux /boot/vmlinuz $CMDLINE kbd=pl fpt.lang=pl
    initrd /boot/initrd.img
  }
}
EOF
}
# Kennung des Live-Mediums (GRUB sucht danach) samt Version – fpt usb update liest sie vom Stick
live_id() { printf 'fpt-live\nversion=%s\narch=%s\n' "${VERSION:-live}" "$ARCH"; }
if [ "$ARCH" = arm64 ]; then arm_medium; exit 0; fi
pack_initrd "$WORK/initrd" "$WORK/initrd.img"

# 3) ISO-Struktur
ISO="$WORK/iso"
mkdir -p "$ISO"/{boot/grub,isolinux,EFI/BOOT}
cp "$WORK/k/boot/vmlinuz-$KV" "$ISO/boot/vmlinuz"
cp "$WORK/initrd.img" "$ISO/boot/initrd.img"
live_id > "$ISO/boot/fpt-live.id"
# Bildschirm (tty0) als LETZTE Konsole: Linux macht den letzten console=-Eintrag zur
# Hauptkonsole (/dev/console), und darauf startet das fpt-Menü. Stand ttyS0 zuletzt, lief
# das Menü auf der seriellen Schnittstelle – auf Laptops ohne solche blieb der Schirm leer.
# Kernel-Meldungen gehen weiterhin auch an die serielle Schnittstelle (für VMs/Server).
# initramfs_options: Neuere Kernel (ab 7.0, Wurzel auf nullfs) begrenzen das RAM-Dateisystem des initrd sonst so
# knapp, dass es nicht vollständig entpackt wird („Initramfs unpacking failed: write error“) – dann fehlen Dateien.
CMDLINE="quiet console=ttyS0,115200 console=tty0 initramfs_options=size=90%"
cp /usr/lib/ISOLINUX/isolinux.bin "$ISO/isolinux/"
cp /usr/lib/syslinux/modules/bios/ldlinux.c32 "$ISO/isolinux/"
cat > "$ISO/isolinux/isolinux.cfg" <<EOF
SERIAL 0 115200
DEFAULT fpt
PROMPT 1
TIMEOUT 30
SAY Festplatten-Toolkit Live – Start in 3 Sekunden ...
LABEL fpt
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE
LABEL us
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE kbd=us fpt.lang=en
LABEL remote
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE fpt.remote=1
LABEL fr
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE kbd=fr fpt.lang=fr
LABEL it
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE kbd=it fpt.lang=it
LABEL es
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE kbd=es fpt.lang=es
LABEL nl
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE kbd=us fpt.lang=nl
LABEL pl
  KERNEL /boot/vmlinuz
  APPEND initrd=/boot/initrd.img $CMDLINE kbd=pl fpt.lang=pl
EOF
{ cat <<'EOF'
set timeout=3
if serial --unit=0 --speed=115200; then
  terminal_input console serial
  terminal_output console serial
fi
EOF
  grub_entries; } > "$ISO/boot/grub/grub.cfg"
# loopback.cfg: Start des ISO direkt aus einer Datei (Multiboot-Sticks, GRUB-Loopback)
{ printf 'set timeout=3\nset default=0\n'; grub_entries; } > "$ISO/boot/grub/loopback.cfg"
cat > "$WORK/efi-embed.cfg" <<'EOF'
search --no-floppy --file /boot/fpt-live.id --set=root
set prefix=($root)/boot/grub
configfile ($root)/boot/grub/grub.cfg
EOF
grub-mkstandalone -O x86_64-efi -o "$ISO/EFI/BOOT/BOOTX64.EFI" --modules="part_gpt part_msdos fat iso9660 search search_fs_file configfile linux normal serial" \
  "boot/grub/grub.cfg=$WORK/efi-embed.cfg" >/dev/null
# Secure Boot: von Microsoft signierter shim + von Canonical signierter GRUB (lädt den
# ebenfalls signierten Ubuntu-Kernel). Ohne diese Pakete bleibt der unsignierte GRUB.
SB=0
mkdir -p "$WORK/sb/x"
if (cd "$WORK/sb" && apt-get download shim-signed grub-efi-amd64-signed >/dev/null 2>&1); then
  for f in "$WORK"/sb/*.deb; do dpkg-deb -x "$f" "$WORK/sb/x"; done
  SHIM=""
  for c in shimx64.efi.signed.previous shimx64.efi.signed.latest shimx64.efi.signed; do
    [ -f "$WORK/sb/x/usr/lib/shim/$c" ] && { SHIM="$WORK/sb/x/usr/lib/shim/$c"; break; }
  done
  GCD="$WORK/sb/x/usr/lib/grub/x86_64-efi-signed/gcdx64.efi.signed"
  MM="$WORK/sb/x/usr/lib/shim/mmx64.efi"
  if [ -n "$SHIM" ] && [ -f "$GCD" ]; then SB=1; fi
fi
if [ "$SB" = 1 ]; then
  echo "Secure Boot: signierter shim + GRUB"
  cp "$ISO/EFI/BOOT/BOOTX64.EFI" "$WORK/grub-unsigned.efi"
  cp "$SHIM" "$ISO/EFI/BOOT/BOOTX64.EFI"
  cp "$GCD" "$ISO/EFI/BOOT/grubx64.efi"
  [ -f "$MM" ] && cp "$MM" "$ISO/EFI/BOOT/mmx64.efi"
  mkdir -p "$ISO/.disk" && echo "Festplatten-Toolkit Live" > "$ISO/.disk/info"
  # Netzwerkstart mit Secure Boot: shim + signierter Netz-GRUB (liefert „fpt fleet server --iso“ per TFTP/HTTP)
  NET="$WORK/sb/x/usr/lib/grub/x86_64-efi-signed/grubnetx64.efi.signed"
  if [ -f "$NET" ]; then
    mkdir -p "$ISO/boot/net"
    cp "$SHIM" "$ISO/boot/net/bootx64.efi"
    cp "$NET" "$ISO/boot/net/grubx64.efi"
    [ -f "$MM" ] && cp "$MM" "$ISO/boot/net/mmx64.efi"
  fi
else
  echo "Warnung: shim-signed/grub-efi-amd64-signed nicht verfügbar – ISO startet nur ohne Secure Boot"
fi
EFIIMG="$ISO/boot/efiboot.img"
dd if=/dev/zero of="$EFIIMG" bs=1M count=8 status=none
mkfs.vfat -n FPT_EFI "$EFIIMG" >/dev/null 2>&1 || mformat -i "$EFIIMG" ::
mmd -i "$EFIIMG" ::/EFI ::/EFI/BOOT
for f in "$ISO"/EFI/BOOT/*; do mcopy -o -i "$EFIIMG" "$f" ::/EFI/BOOT/; done
# Bootloader-Bausteine für 'fpt usb multiboot' ins ISO legen (nutzbar vom Live-System aus)
ASSETS="$OUT/boot-assets"
rm -rf "$ASSETS"; mkdir -p "$ASSETS/i386-pc" "$ASSETS/x86_64-efi"
cp /usr/lib/grub/i386-pc/boot.img "$ASSETS/"
grub-mkimage -O i386-pc -o "$ASSETS/core.img" -p '(hd0,msdos1)/boot/grub' \
  biosdisk part_msdos part_gpt fat exfat ntfs iso9660 loopback normal search search_fs_file search_label regexp configfile linux echo test ls cat chain reboot halt serial
cat > "$WORK/mb-embed.cfg" <<'EOF'
search --no-floppy --file /boot/fpt-multiboot.id --set=root
set prefix=($root)/boot/grub
configfile ($root)/boot/grub/grub.cfg
EOF
grub-mkstandalone -O x86_64-efi -o "$ASSETS/BOOTX64.EFI" --modules="part_gpt part_msdos fat exfat ntfs iso9660 loopback search search_fs_file regexp configfile linux normal serial chain test echo probe halt reboot ls cat sleep" \
  "boot/grub/grub.cfg=$WORK/mb-embed.cfg" >/dev/null
if [ "$SB" = 1 ]; then
  mv "$ASSETS/BOOTX64.EFI" "$ASSETS/grub-unsigned.efi"
  cp "$SHIM" "$ASSETS/BOOTX64.EFI"
  cp "$GCD" "$ASSETS/grubx64.efi"
  [ -f "$MM" ] && cp "$MM" "$ASSETS/mmx64.efi"
  echo "shim: $(basename "$SHIM") aus shim-signed (Ubuntu) – Quellcode: https://github.com/rhboot/shim (BSD)" > "$ASSETS/SHIM-LIZENZ.txt"
fi
cp /usr/lib/grub/i386-pc/*.mod /usr/lib/grub/i386-pc/*.lst "$ASSETS/i386-pc/"
cp /usr/lib/grub/x86_64-efi/*.mod /usr/lib/grub/x86_64-efi/*.lst "$ASSETS/x86_64-efi/"
echo "GRUB $(grub-mkimage --version | awk '{print $NF}') – Quellcode: https://www.gnu.org/software/grub/ (GPLv3)" > "$ASSETS/GRUB-LIZENZ.txt"
mkdir -p "$ISO/fpt-assets" && cp -r "$ASSETS"/* "$ISO/fpt-assets/"

# Lizenzen: fpt (Apache-2.0) und alle enthaltenen Fremdprogramme mit genauer Paketversion
LZ="$ISO/LIZENZEN"; mkdir -p "$LZ"
cp LICENSE "$LZ/fpt-LICENSE.txt"; cp NOTICE "$LZ/fpt-NOTICE.txt"
{
  echo "Enthaltene Fremdprogramme (Ubuntu-Pakete). Quelltexte: https://launchpad.net/ubuntu/+source/PAKET"
  echo "bzw. 'apt-get source PAKET=VERSION'; auf Anfrage auch über die Issues des Projekts."
  echo
  for p in busybox-static isolinux syslinux-common grub-pc-bin grub-efi-amd64-bin grub-common kbd console-data; do
    v=$(dpkg-query -W -f='${Version}' "$p" 2>/dev/null) || continue
    echo "$p $v"
    [ -f "/usr/share/doc/$p/copyright" ] && cp "/usr/share/doc/$p/copyright" "$LZ/$p.txt"
  done
  for d in "$WORK"/deb/*.deb "$WORK"/sb/*.deb; do
    [ -f "$d" ] && dpkg-deb -f "$d" Package Version | paste -sd' '
  done
} > "$LZ/PAKETE.txt"
for c in "$WORK"/k/usr/share/doc/linux-image-*/copyright "$WORK"/k/usr/share/doc/linux-modules-*/copyright; do
  [ -f "$c" ] && cp "$c" "$LZ/linux-kernel.txt" && break
done
[ -f "$LZ/linux-kernel.txt" ] || cp /usr/share/common-licenses/GPL-2 "$LZ/linux-kernel-GPL-2.txt"

xorriso -as mkisofs -quiet -iso-level 3 -V FPT_LIVE -o "$OUT/fpt-live.iso" \
  -isohybrid-mbr /usr/lib/ISOLINUX/isohdpfx.bin \
  -c isolinux/boot.cat -b isolinux/isolinux.bin -no-emul-boot -boot-load-size 4 -boot-info-table \
  -eltorito-alt-boot -e boot/efiboot.img -no-emul-boot -isohybrid-gpt-basdat \
  "$ISO"
# Über sudo gestartet: dist/ dem aufrufenden Benutzer zurückgeben – sonst kann er (bzw. der
# nächste Schritt im Release-Workflow) dort nichts mehr anlegen, etwa das boot-assets-Archiv.
if [ -n "${SUDO_UID:-}" ] && [ -n "${SUDO_GID:-}" ]; then
  chown -R "$SUDO_UID:$SUDO_GID" "$OUT"
fi
echo "Fertig: $OUT/fpt-live.iso ($(du -h "$OUT/fpt-live.iso" | cut -f1)), Bootbausteine: $ASSETS"
