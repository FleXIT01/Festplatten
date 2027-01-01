# Festplatten-Toolkit (`fpt`)

[![Release](https://img.shields.io/github/v/release/FleXIT01/Festplatten)](https://github.com/FleXIT01/Festplatten/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/FleXIT01/Festplatten/total)](https://github.com/FleXIT01/Festplatten/releases)
[![Test and build](https://github.com/FleXIT01/Festplatten/actions/workflows/build.yml/badge.svg)](https://github.com/FleXIT01/Festplatten/actions/workflows/build.yml)
[![License](https://img.shields.io/github/license/FleXIT01/Festplatten)](LICENSE)
[![Platforms](https://img.shields.io/badge/Windows%20%C2%B7%20Linux%20%C2%B7%20macOS-one%20file-blue)](#download-and-platforms)

**Securely wipe, recover data, resize partitions – one program file for Windows, Linux and macOS.**
No installation, no dependencies, open source.

🇦🇹 **Deutsch: [README.md](README.md)** · 🇫🇷 [Français](docs/KURZANLEITUNG-fr.md) · 🇮🇹 [Italiano](docs/KURZANLEITUNG-it.md) · 🇪🇸 [Español](docs/KURZANLEITUNG-es.md) · 🇳🇱 [Nederlands](docs/KURZANLEITUNG-nl.md) · 🇵🇱 [Polski](docs/KURZANLEITUNG-pl.md)

fpt speaks **7 languages** from 2.10.0: German (default, Austrian spelling), English, French, Italian,
Spanish, Dutch and Polish. Pick one at the bottom left of the window (the system language is detected), or
use `--lang fr` / `FPT_LANG=fr` on the command line. Certificates and reports appear in the chosen language.
The translations other than English have not yet been reviewed by native speakers – corrections welcome.

<p align="center">
  <img src="docs/bilder/fpt-demo-en.gif" width="880" alt="fpt in action: drive overview, securely wiping a USB stick with a certificate, recovering deleted photos from a memory card">
  <br><sub>Uncut: a real wipe with certificate and a real recovery of deleted photos (45 seconds).</sub>
</p>

<p align="center">
  <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe"><img src="https://img.shields.io/badge/Download-Windows-0078D4?style=for-the-badge" alt="Download Windows" height="42"></a>
  <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip"><img src="https://img.shields.io/badge/Download-Mac-333333?style=for-the-badge&logo=apple&logoColor=white" alt="Download Mac" height="42"></a>
  <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64"><img src="https://img.shields.io/badge/Download-Linux-E95420?style=for-the-badge&logo=linux&logoColor=white" alt="Download Linux" height="42"></a>
  <br><sub>More: <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-live.iso">live stick (ISO)</a> · <a href="https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-fernbedienung.apk">phone app (Android)</a> · <a href="https://github.com/FleXIT01/Festplatten/releases/latest">all files, including ARM, 32-bit and Windows 7/8</a></sub>
</p>

> 🧪 **Testers wanted!** Show fpt your drive: 2 minutes, nothing gets erased, no prior knowledge needed.
> **[Here is how →](docs/TESTING.md)** · Already tested: [list of drives](docs/HARDWARE.md)

## Why fpt?

* **One file instead of ten tools.** Wipe, recover, decrypt, clone, partition, live USB – all implemented
  from scratch, no wrappers around hdparm, ddrescue, TestDisk, PhotoRec, GParted or Ventoy.
* **Provably erased.** Erase plan per drive type (HDD, SSD, NVMe, stick) following NIST 800-88 / IEEE 2883,
  verification and a tamper-proof signed PDF certificate.
* **Recovery without risk.** The source is only read; preview before restoring; also from BitLocker, LUKS,
  VeraCrypt, RAID, ZFS and failing drives.
* **Resize partitions with a safety net.** Move, shrink and grow including the file system – with a dry
  run and a journal that survives a power cut.
* **Works everywhere.** GUI in its own window, command line, bootable live stick and remote control from
  your phone.
* **Trustworthy.** Open source (Apache-2.0), reproducible builds, signed releases, no telemetry. Please
  report vulnerabilities privately: [SECURITY.md](SECURITY.md).

```
fpt --lang en                 # interactive menu (in English)
fpt --lang en gui             # graphical interface in its own window
fpt --lang en help            # all commands;  fpt --lang en <command> --help for details
```

## Quick start

1. **Download the program:** [Windows](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) · [Mac](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip) ·
   [Linux](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) – a single file, nothing to install.
2. **Start it:**
   * **Windows:** double-click. Windows shows "Unknown publisher" because fpt does not have a paid signature yet. The
     source code is open, and GitHub builds the program from it. Only download fpt from this official page
     ([How to check your download](docs/GUIDE.md#check-your-download)). If SmartScreen appears:
     *More info → Run anyway*.
   * **Mac:** extract the ZIP, open "Festplatten-Toolkit.app" (macOS asks the first time: [how to](docs/GUIDE.md#macos)).
   * **Linux:** `chmod +x fpt-linux-amd64 && ./fpt-linux-amd64 gui`
3. Confirm the administrator password – the program window opens. Switch the language with the
   language list at the bottom left. fpt then updates itself at the click of a button.

Prefer a package manager (`apt`, `dnf`, `winget`, `brew` …)? See [Install with a package manager](#install-with-a-package-manager-from-290).
If you downloaded the whole project (*Code → Download ZIP*), run `Starten-Windows.cmd`, `Starten-Mac.command` or
`Starten-Linux.sh`: the first run fetches the right program and verifies its checksum.

🚀 **New here? → [Guide: install and use](docs/GUIDE.md)** · Full details (German): [Handbuch](docs/HANDBUCH.md) · Changes: [CHANGELOG.md](CHANGELOG.md)

---

## Download and platforms

All downloads are on the [Releases page](https://github.com/FleXIT01/Festplatten/releases/latest). About the Windows warning see [Code signing and privacy](#code-signing-and-privacy).

| System | Download | Start |
|---|---|---|
| **Windows** | `fpt-gui-windows-amd64.exe` (ARM: `-arm64`, Windows 7/8: `-legacy-amd64`) | double-click → Windows asks for administrator rights (UAC) → program window |
| **macOS** | `fpt-macos-app.zip` (Intel and Apple Silicon) | extract, drag "Festplatten-Toolkit.app" into Applications, double-click → password prompt → window |
| **Linux** | `fpt-linux-amd64` (or `-arm64`, …) | make executable and start, e.g. double-click or `./fpt-linux-amd64 gui` → password prompt (polkit) → window |

Permanent setup (Start menu, desktop or application menu, with icon): in the interface under
**Info → Set up** or with `fpt install-desktop` (Linux for all users: `sudo fpt install-desktop --system`).

Good to know:

* **Updating:** from 2.6.0 on fpt updates itself (*Info & help → Version & updates → Update now* or
  `fpt update --install`, with checksum verification). From 2.5.x or older, download once by hand.
* **Rights:** fpt asks for the administrator password itself using the system's dialog. If refused, it
  keeps running with limited functions (images and files still work). In a terminal `sudo fpt gui` works.
* **Window:** fpt opens its own app window with Edge, Chrome, Chromium or Brave (Edge always exists on
  Windows); otherwise the default browser opens. Closing the window quits fpt.
* **macOS, first start:** the app is not notarised by Apple. macOS 15+: *System Settings → Privacy &
  Security → "Open Anyway"*; macOS 11–14: right-click the app → *Open*.
* **"Smart App Control blocked an app" (Windows 11):** this stricter check does not allow unknown programs without a
  publisher certificate and offers no "Run anyway". What you can do: [Guide](docs/GUIDE.md#smart-app-control).

| File | System |
|---|---|
| `fpt-windows-amd64.exe` / `-arm64.exe` / `-386.exe` | Windows 10/11, Server 2016+ (double-click opens the GUI) |
| `fpt-gui-windows-amd64.exe` / `-arm64.exe` / `-legacy-amd64.exe` | as above, pure window application without console |
| `fpt-windows-legacy-amd64.exe` / `-legacy-386.exe` | **Windows 7, 8, 8.1, Server 2008 R2/2012** (built with Go 1.20) |
| `fpt-linux-amd64` / `-arm64` / `-386` / `-armv7` | Linux from kernel 3.2 (PC, server, Raspberry Pi) |
| `fpt-linux-legacy-amd64` / `-legacy-386` | very old Linux systems from kernel 2.6.32 |
| `fpt-macos-app.zip` | **macOS app** (Intel + Apple Silicon) |
| `fpt-macos-universal` / `-arm64` / `-amd64` / `-legacy-amd64` | macOS for the terminal (11+, legacy: 10.13–10.15) |
| `fpt-live.iso` | **bootable rescue system** (CD/DVD/USB, BIOS + UEFI + Secure Boot, network boot) |
| `fpt-live-arm64.iso` | from 2.18.0: the same for **ARM PCs with UEFI** and **Raspberry Pi 3, 4, 5 and Zero 2** |
| `fpt-fernbedienung.apk` | **Android app “fpt Remote”**: scan the QR code, use the interface without a certificate warning, updates itself with one tap (iPhone: web app via “Add to Home Screen”) |

Drive access needs **administrator** or **root** rights. Files and images can be processed without them.
Only the Go standard library is used; the code stays Go 1.20 compatible for Windows 7 and old Linux systems.

### Install with a package manager (from 2.9.0)

If you install fpt through your usual package manager, you also get updates from there. fpt detects this
and points `fpt update` to the right command.

| System | Set up once and install | Update |
|---|---|---|
| **Ubuntu, Debian, Mint** | `curl -fsSL https://flexit01.github.io/Festplatten/fpt.gpg \| sudo tee /usr/share/keyrings/fpt.gpg >/dev/null`<br>`echo "deb [signed-by=/usr/share/keyrings/fpt.gpg] https://flexit01.github.io/Festplatten/apt stable main" \| sudo tee /etc/apt/sources.list.d/fpt.list`<br>`sudo apt update && sudo apt install fpt` | `sudo apt update && sudo apt upgrade` |
| **Fedora, RHEL** | `sudo curl -fsSL -o /etc/yum.repos.d/fpt.repo https://flexit01.github.io/Festplatten/rpm/fpt.repo`<br>`sudo dnf install fpt` | `sudo dnf upgrade` |
| **openSUSE** | `sudo zypper addrepo https://flexit01.github.io/Festplatten/rpm/fpt.repo`<br>`sudo zypper install fpt` | `sudo zypper update` |
| **Arch, Manjaro** *(coming soon)* | `yay -S fpt-bin` (AUR) | `yay -Syu` |
| **Snap** *(coming soon)* | `sudo snap install fpt --classic` | automatic |
| **macOS, Linux (Homebrew)** | `brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten`<br>`brew install fpt` | `brew upgrade fpt` |
| **Windows (winget)** *(once approved by Microsoft)* | `winget install FleXIT01.Festplatten-Toolkit` | `winget upgrade FleXIT01.Festplatten-Toolkit` |
| **Windows (Scoop)** | `scoop bucket add festplatten https://github.com/FleXIT01/Festplatten`<br>`scoop install fpt` | `scoop update fpt` |
| **Windows (Chocolatey)** | `choco install festplatten-toolkit` | `choco upgrade festplatten-toolkit` |
| **Single packages** | `.deb`, `.rpm`, `.pkg.tar.zst` (Arch) and `.apk` (Alpine) are attached to every release | – |

The packages contain the program, a man page (`man fpt`), tab completion for bash, zsh and fish and the
application menu entry. Without a package, `fpt completion bash|zsh|fish|powershell` sets up completion
(see `fpt completion --help`).

Package repositories and packages are signed (apt/dnf with a dedicated GPG key). Chocolatey reviews every new
version and can therefore lag a few days behind. winget, AUR and Snap are updated automatically with every version once their operators have approved fpt; until then use the
other ways. **There is deliberately no Flatpak:** Flatpak apps run sandboxed and may not open drives
directly – which is exactly what fpt has to do.

⚠️ **On Chocolatey the package is called `festplatten-toolkit`, not `fpt`:** `choco install fpt` installs a completely
different program (Flexera Policy Tool).

---

## Features

### Secure wipe

| Function | Command | Notes |
|---|---|---|
| Overwrite per **25 standards** (DoD 5220.22-M, NIST 800-88 Clear, BSI VSITR, Gutmann, Schneier, HMG IS5, …) | `fpt wipe` | **random passes are 100 % verifiable** too (position-addressable AES-CTR stream) |
| Several drives at once, resume after interruption | `fpt wipe A B C --parallel` | state file; verification stays valid |
| HPA/DCO (hidden areas) | `fpt hpa`, `fpt wipe --remove-hpa` | own ATA commands |
| **Hardware erase** (NIST 800-88 Purge) | `fpt sanitize` | ATA Security Erase, ATA/NVMe/SCSI Sanitize, NVMe Format, TRIM; **detects firmware that reports success without erasing** |
| **Self-encrypting drives** | `fpt opal` | TCG Opal/Pyrite/Enterprise: status, **unlock/lock with password**, **PSID factory reset** |
| **Erase per drive type** | `fpt wipe DEVICE` | HDD overwrite, SSD/NVMe **firmware erase with marker check**, stick/card once + TRIM; honest certificate (NIST Clear/Purge) |
| **Servers with hardware RAID** (PERC/MegaRAID, Smart Array, Adaptec …) | `fpt info`, `fpt wipe` | detects logical RAID drives, erases the volume with verification and states honestly what is not covered; gives the command for JBOD/HBA mode |
| **Crypto erase** | `fpt crypto-erase DEVICE#N` | LUKS, BitLocker and VeraCrypt (`--veracrypt`, system encryption with `--veracrypt --system`) in seconds – destroy the key areas |
| **Clean an infected disk** | `fpt clean DEVICE [--fs fat32\|ntfs\|exfat\|ext4] [--proof]` | nothing is mounted or executed; overwrite the whole drive incl. boot sectors, EFI partition and HPA, recovery check, then a fresh partition + file system; certificate. Inside a laptop without removing the disk: boot the live stick, menu item 22 |
| **Wipe certificates** | automatic | JSON + **PDF** + HTML + TXT, **Ed25519-signed**, verifiable with `fpt cert verify` or in the interface; statistical confidence, SMART before/after, **proof chain** across all runs (`fpt cert chain`), save to a USB stick (`fpt cert save`) |
| **Reports and work records** | `report` | after every job a report without personal data, to submit on GitHub now or later; plus a signed work record as PDF, even if nothing was erased |
| Files/folders, free space, quick wipe | `fpt shred`, `fpt wipe-free`, `fpt wipe --quick` | including names and cluster slack |
| **Fleet wipe** | `fpt fleet server --iso fpt-live.iso` | central server collects and verifies certificates; computers boot over the network – **also with Secure Boot** (signed shim + GRUB via fpt's own TFTP) – and wipe automatically |
| **Erase station** | `fpt station --confirm-station` | erase newly connected drives automatically and in parallel, with certificate and label (QR code) |
| Document physical destruction | `fpt destroy [DEVICE] --method shred --din H-5 …` | signed certificate per DIN 66399 with photos, witness and link to the wipe certificate |

### Back up & restore

| Feature | Command | Details |
|---|---|---|
| **Back up a drive** | `fpt backup run SOURCE FOLDER` | every snapshot is complete, only new blocks are stored (deduplication, compression, used areas only); on Windows while running via a shadow copy; safe against interruption |
| **Encrypted** | `--encrypt` on the first run | AES-256-GCM, key derived from the password with Argon2id; file and block names protected too |
| **Schedule** | `fpt backup schedule add NAME SOURCE FOLDER --every daily` | as a system service (Task Scheduler, systemd/cron, launchd), retention rule (daily/weekly/monthly/yearly), result by email |
| **Restore** | `fpt backup files`, `fpt backup restore`, `fpt backup export` | individual files (also deleted ones), whole drive (also to a slightly smaller target), snapshot as VHDX/IMG/E01; every snapshot usable as source `sicherung:FOLDER@SNAPSHOT` |
| **Verify & clean up** | `fpt backup check --full`, `fpt backup prune --keep-…` | every block against its checksum; remove old snapshots and free the space |

### Data recovery

| Function | Command | Notes |
|---|---|---|
| Image dying drives | `fpt rescue` | 5 phases, **ddrescue-compatible map file**, resumable; **direct mode** with own short timeouts; **power-cycles hanging drives** (USB hub port, relay) and continues |
| **Deleted files with names** | `fpt undelete` | **NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, ZFS, F2FS, HFS+, APFS** – all files from **CDs/ISO images** (ISO9660) and **SquashFS** – for btrfs, ZFS and APFS also **earlier file versions** (ZFS: snapshots and older transactions, confirmed by checksum) |
| File carving | `fpt carve` | more than 70 file types (photos, **camera RAW from all major brands** with the right extension, video including camcorders and DVDs, audio, DjVu, DICOM, old and new Office, Visio, MSI, PDF, archives, SQLite, Outlook PST, …) with **exact file lengths**, about 1 s per GiB; `--unaligned` also finds files that start mid-sector; **resumable** after an interruption (`--resume`) |
| File slack | `fpt slack` | remnants of overwritten files behind the end of existing files (NTFS, FAT, exFAT, ext): text incl. UTF-16, file starts as fragments |
| Data map | `fpt datamap` | what lies where – text, photos/videos, encrypted, empty, read errors – without a file system, via entropy and χ² test; HTML map, `--quick`: 1 TB in about 10 s |
| **Thumbnails** | `fpt thumbs` | Windows (thumbcache Vista to 11) and Linux (GNOME/KDE/XFCE, **with the name of the original**), also from **deleted remnants** across the whole drive – shows photos whose original was overwritten long ago |
| Lost partitions, repair | `fpt part scan`, `fpt part fix`, `fpt part bootfix` | backup boot sectors/superblocks, GPT backup |
| **Decryption** | `fpt unlock`, source `crypt:DEVICE#PART` | **BitLocker** Vista–Windows 11, **LUKS1/2** (PBKDF2, Argon2), **VeraCrypt/TrueCrypt** (AES-256-XTS, SHA-512/SHA-256, PIM, hidden volumes, backup header; **system encryption** of the Windows boot drive (header in sector 62)), **APFS FileVault**; view files, copy them out or open the drive in the file manager |
| **Encryption** | `fpt encrypt` | drive, stick, partition or container file with **VeraCrypt** (all systems), **LUKS2** (Linux), **BitLocker** (on any system) or **APFS** (Mac); **files can be kept** (`--keep`: FAT32, exFAT, on Linux also NTFS and ext4; can be resumed after a power cut), choice of cipher (AES, Serpent, Twofish, Camellia, cascades), formatted and ready to use; files and folders as **AES-256 ZIP** |
| **Passwords and header backup** | `fpt password` | change the password (LUKS, VeraCrypt) without re-encrypting, add or remove LUKS passwords, back up and restore the header (LUKS, VeraCrypt, BitLocker) |
| **RAID reconstruction** | `fpt raid detect`, source `raid:…` | RAID 0/1/4/5/6/10/JBOD, md metadata (mdadm, Synology, QNAP), **missing disks**, **parameter search without metadata** |
| **Windows shadow copies** | `fpt vss list`, source `vss:SOURCE#N` | earlier file states ("previous versions"), e.g. after ransomware |
| **LVM2** (Synology SHR, QNAP) | `fpt lvm show`, source `lvm:PV1+PV2#VOLUME` | linear, striped and mirrored volumes across several PVs, also on RAID; checked against real lvm2 |
| **Network recovery** | `fpt serve`, source `fpt://…` | share drives read-only, TLS with certificate pinning |
| Hex editor | `fpt hex` | before/after view, confirmation on write |

**Virtual and forensic disks** are detected automatically everywhere: VHD, VHDX, VMDK, QCOW2, VDI,
EnCase **E01** and **Ex01**, **Apple DMG**. Sources can be nested, e.g.
`fpt undelete "crypt:raid:5,64K,ls:a.vhdx,b.vhdx,missing#2"` – a BitLocker partition on a degraded
RAID 5 made of VHDX files.

### Clone, image, forensics, diagnostics

| Function | Command | Notes |
|---|---|---|
| 1:1 clone | `fpt clone` | SHA-256 verification |
| Images | `fpt image create/restore/verify` | parallel gzip, **encrypted (LUKS2, AES-256)**, VHD export, conversion from all container formats |
| Write protection | `fpt writeblock DEVICE`, `--write-block` | set a drive read-only in the operating system (Linux, Windows); on release a signed “drive unchanged” protocol |
| Forensic image | `fpt image create SOURCE evidence.E01 --case …` | **E01 (EnCase)** with case data, MD5/SHA-1, segments; verified against libewf |
| Timeline | `fpt undelete SOURCE --all --timeline timeline.csv [--bodyfile body.txt]` | all MACB timestamps, bodyfile for mactime/Autopsy/Plaso |
| Case file | `fpt fall …`, `fpt --fall FOLDER …` | **chain of custody** as a hash chain, signed closing, printable report |
| Hardware test | `fpt hwtest DEVICE [--destructive]` | tests all drive functions with a counter-check; submit the report in one click ([list](docs/HARDWARE.md)) |
| Partitioning | `fpt part …` | MBR/GPT, own FAT32 formatter, table backup/restore |
| **Rebuild partitions** | `fpt part umbau DEVICE 3:size=200G 4:start=-200G,size=max`, `part ausdehnen` (extend C:), `part platz` (make space), `clone --extend` | move, shrink, grow incl. file system (NTFS, FAT16/FAT32/exFAT, ext2/3/4, btrfs, XFS grow, swap; HFS+/APFS on macOS; also directly on Windows and macOS); checks first, dry run on a device-mapper snapshot, power-loss journal with resume; graphical editor in the GUI |
| **Drive check** | `fpt check` | health, read sample and speed in about a minute, then a verdict: OK, back up soon or replace; flags suspected fake capacity; read-only |
| Self-test with result, benchmark with rating | `fpt smart --test short --wait`, `fpt bench` | progress and a clear “passed” or “not passed”; tells you whether the speed is normal (and, if it can tell, whether the port is the bottleneck) |
| SMART, surface test, benchmark, fake check | `fpt smart`, `fpt surface`, `fpt bench`, `fpt fakecheck` | ATA and NVMe; **per-model drive database** (correct units, known firmware bugs), NVMe error log; also **NVMe SSDs in USB enclosures** (JMicron, ASMedia, Realtek) |
| **Boot & firmware security** | `fpt bootsec [DEVICE] [--keys]` | Secure Boot, boot mode, BIOS version; check the EFI partition for unknown boot loaders; boot-menu keys per vendor |

### When the computer no longer boots

From the fpt live stick, `fpt sysrepair` examines an installed Linux (Debian, Ubuntu, Fedora, openSUSE, Arch, Alpine,
Void and relatives, on ARM Raspberry Pi OS and Ubuntu) and repairs it; for Windows it renews the boot files and the boot menu.
Destroyed Windows system files are replaced by the repair stick made from your own Windows ISO
(`fpt usb windows ISO DEVICE --repair`). It reads first, repairs only after a yes, and the last repair can
be undone (not what the repair stick changes inside Windows).
Limits: your own overwritten files do not come back, no macOS, after a virus the system is not clean, systems with a read-only core are left unchanged. ARM, Alpine, Void and the
Windows repair stick arrive with 2.18.0. So far the repair has only been tested in virtual machines; that a destroyed Windows
boots again after the repair has not been shown yet.
[Step by step](docs/GUIDE.md#my-computer-no-longer-boots)

### USB sticks, live system

| Function | Command | Notes |
|---|---|---|
| **Create fpt live stick** | `fpt usb live DEVICE` | for Intel/AMD, or with `--arch arm64` for ARM PCs and Raspberry Pi; dedicated wizard in the GUI (“USB & boot → Create fpt live stick”): asks which computer the stick is for, uses a `fpt-live.iso` already at hand for Intel/AMD, otherwise downloads the matching file (checksum verified), then just pick the stick |
| **Update fpt live stick** | `fpt usb update [DEVICE]` | brings an existing fpt live stick to the latest version without recreating it: detects the stick and its version, downloads the latest `fpt-live.iso` (checksum verified), writes only the changed parts and verifies everything; also works inside the live system for its own boot stick (the new version applies from the next start) |
| **Linux stick** (PC + ARM) | `fpt usb linux NAME DEVICE` | Ubuntu, Kubuntu, Xubuntu, Mint, Debian, Fedora, openSUSE, Arch, Alpine, Kali for PCs; Raspberry Pi OS, Ubuntu for Pi, Fedora/Debian/openSUSE/Alpine/Kali for ARM – **current version** from the official site, **SHA-256 verified**, resumes after interruption, `.img.xz/.zst/.gz` decompressed while writing, old GPT remnants at the end of the stick removed, fully verified; optionally with **data storage** (Ubuntu, Mint, Debian Live, Kali Live: `--persistence`) or a **Raspberry Pi** set up in advance (user, Wi-Fi, SSH) |
| Reset stick | `fpt usb reset DEVICE` | after Linux/installer sticks: a normal FAT32 data stick over the full size again; optionally exFAT or ext4 (`--fs`) |
| ISO/IMG to stick | `fpt usb write` | verified; detects Windows ISOs; also `.img.xz`, `.zst`, `.bz2` |
| **Windows installation stick** | `fpt usb windows ISO DEVICE` | own **UDF reader**; UEFI with Secure Boot, BIOS via GRUB; `install.wim` > 4 GiB is split losslessly; **presets like in Rufus**: no TPM check, local account, no privacy questions, region |
| macOS installation stick | `fpt usb macos DEVICE` | only on a Mac, using Apple’s own program |
| **Multiboot stick** | `fpt usb multiboot DEVICE` | **several operating systems on one stick**: pick from the list (`--system ubuntu,debian`), add your own ISOs and one Windows (`--iso`), choose at startup; copy more ISOs into the `iso` folder; BIOS, UEFI, **Secure Boot** (only systems with a suitably signed kernel) |
| **Live system** | `fpt-live.iso` | boots straight into fpt, mounts nothing; German keyboard (switchable: `kbd=us`); **remote control from a phone** (QR code, `fpt gui --remote`). It runs from RAM and saves certificates, work records and reports to the stick by itself (area `FPT-DATEN`); a second stick works too (menu item 24, `fpt cert save /dev/sdX`). Every menu item, wizard and command: German [function reference](docs/FUNKTIONEN.md) |

---

## Safety

* **System drives are locked**: the running system, boot/EFI/swap partitions and the medium fpt runs from
  are never written (only with `--force-system`, e.g. from the live stick).
* Destructive actions require typing a confirmation word.
* Mounted file systems are unmounted or (Windows) locked before writing; recovery is **read-only** on the source.
* Ctrl+C cancels cleanly; wiping and rescue can be resumed.
* Updates are only accepted when signed with the publisher's key.
* Found a vulnerability? Please report it privately – see [SECURITY.md](SECURITY.md).

## Examples

```bash
sudo fpt --lang en list --smart
sudo fpt --lang en wipe /dev/sdb --method nist-clear --remove-hpa --operator "J. Doe" --asset INV-0815
sudo fpt --lang en sanitize /dev/nvme0n1 --method nvme-sanitize-crypto
fpt --lang en cert verify zertifikate/fpt-zertifikat-*.json

sudo fpt --lang en rescue /dev/sdc /mnt/backup/failing.img --direct
fpt --lang en undelete /mnt/backup/failing.img --filter "*.docx" --out ~/recovered
FPT_KEY=… fpt --lang en undelete "crypt:/dev/sdb#3" --all --out ~/data
fpt --lang en raid detect nas1.img nas2.img missing nas4.img
```

> **Careful with `FPT_KEY`:** an environment variable is not a secret store. `FPT_KEY='…' fpt …` ends up
> in your shell history, and while fpt runs, administrators can read it in `/proc/<PID>/environ`.
> Safest is the hidden prompt (leave `FPT_KEY` out). In scripts read it from a `0600` file and `unset` it afterwards.

## Quality and tests

* `go test ./...` – unit and integration tests with simulated drives (bad sectors, lying firmware, fake
  sticks, interrupt/resume, certificate tampering). **Crash tests** kill fpt at random points while imaging, cloning,
  wiping, rescuing, backing up and encrypting; the result must match an undisturbed run. **Measurements** against dd,
  ddrescue, shred and PhotoRec: [docs/BENCHMARKS.md](docs/BENCHMARKS.md) (German). `scripts/check.sh` runs format, `go vet` for 9 targets,
  tests also as 32-bit, cross-compilation and a GUI test with a real browser.
* **Checked bit-exactly against reference tools**: qemu-img, ewfacquire/ewfverify, dmg2img, hdiutil,
  mkfs.*, sgdisk, fsck.vfat, zstd, xz, lzop, wimlib, The Sleuth Kit and more.
* **Boot paths in QEMU**: live ISO via BIOS, UEFI and **UEFI with enforced Secure Boot**; multiboot and
  Windows sticks; **fleet wipe via network boot with enforced Secure Boot** (shim → GRUB → kernel via
  fpt's TFTP, router DHCP + dnsmasq proxy DHCP).
* **Fuzzing** of all parsers (50 fuzz targets) without crashes.
* **Reproducible builds**: `BUILDINFO.txt` + `go run ./scripts/reproduce FOLDER` rebuilds and compares bit by bit.

## Limitations

* ATA Security Erase, ATA/SCSI sanitize, DCO, TCG Opal and firmware updates follow the specification but
  **could not be tested on real hardware** yet (they are tested against a simulated drive, including
  firmware that lies). Please help: run `sudo fpt hwtest DEVICE [--destructive]`, then click *Submit on GitHub* (pre-filled, just
  send it). All reports: [tested hardware](docs/HARDWARE.md).
* macOS blocks direct drive commands for normal programs – use the live system.
* APFS hardware encryption (T2/Apple Silicon) can only be unlocked on the device itself.
* **ZFS** is read (single disk, mirror, stripe, RAID-Z1/2/3), but **not dRAID, RAID-Z expansion or
  encrypted datasets** – fpt reports this explicitly.
* **Rebuilding partitions** (move, shrink, grow): FAT16/FAT32/exFAT and moving work everywhere; NTFS on Linux,
  in the live system and on Windows; HFS+/APFS on macOS only; ext4, XFS (grow only), btrfs and swap on Linux or
  in the live system. The dry run exists on Linux only. Encrypted partitions and FAT12 are only moved; ReFS,
  dynamic disks and Storage Spaces are not supported.
* **Wi-Fi** in the live system: connect via menu item 25 (WPA2/WPA3, common Intel, Realtek, MediaTek, Atheros and
  Broadcom cards). Whether a particular card works depends on driver and firmware and could only be checked in
  the VM – wired LAN/Ethernet is the safe choice.
* Case files (`fpt fall`) and their reports are in German only. Certificates appear in the chosen language.

## Building

Report bugs, submit hardware reports, translate or contribute code: **[CONTRIBUTING.md](CONTRIBUTING.md#english)**.

```bash
scripts/check.sh                  # all checks locally – before every push
go test ./...
./scripts/build.sh                # all programs to dist/
sudo ./scripts/build-live.sh      # live ISO + boot components (Debian/Ubuntu)
```

Translations live in `internal/ui/en.go` (key = German text exactly as in the code) and
`internal/ui/lang_xx.go` (key = English text); the web interface uses `internal/app/web/i18n.js` and
`i18n-xx.js`. `TestEnglishHelpComplete`, `TestOtherLanguagesComplete` and `TestGUILanguagesComplete`
report every missing or outdated translation.

## Code signing and privacy

The Windows programs are currently **not** signed with a publisher certificate, so Windows SmartScreen may
report an "Unknown publisher" (*More info → Run anyway*), and **Smart App Control** (Windows 11) may block fpt
completely, see the [Guide](docs/GUIDE.md#smart-app-control). To check that a download is genuine, use the
checksums of every release ([How to check your download](docs/GUIDE.md#check-your-download)); the list is signed with
Ed25519, see [SECURITY.md](SECURITY.md).

**Privacy:** This program will not transfer any information to other networked systems unless
specifically requested by the user or the person installing or operating it – e.g. "Check for updates",
downloading a live system or a Linux ISO, "Submit report" after a hardware test, "Report on GitHub" after a job (you see the text first), or
sending certificates to an fpt central server you set up yourself. There is no telemetry.

## License

Copyright 2026 FleXIT01 and contributors. Licensed under the **Apache License 2.0** – see
[LICENSE](LICENSE) and [NOTICE](NOTICE). The live system additionally contains third-party programs
(Linux, BusyBox, GRUB, shim) under their own licenses; see `/LIZENZEN` in the ISO.
