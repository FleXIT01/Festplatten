# Guide: install and use Festplatten-Toolkit

🇦🇹 **Deutsch: [ANLEITUNG.md](ANLEITUNG.md)**

fpt starts in **German** by default. Switch the language (German, English, French, Italian, Spanish, Dutch, Polish) in the list at the bottom left of the window
(the choice is remembered); on the command line use `fpt --lang en …` or set `FPT_LANG=en`.
The screenshots below show the German interface; the layout is identical in English.

**What fpt can do:** securely erase hard disks, SSDs, USB sticks and memory cards (with a certificate), bring back
deleted files, rescue failing drives, clone, check and repair drives, open encrypted drives and create bootable USB
sticks.

> **Important:** erasing, cloning and partitioning overwrite data **for good**. fpt asks first and makes you type a
> confirmation word (`ERASE` for erasing). Still, always check which drive is selected (model and size).

## Quick help: which problem?

Find your situation on the left; the right-hand columns say what to do. The "Command" column is for the
command line; in the interface use the path shown in the middle column.

| Your situation | In the interface | Command |
|---|---|---|
| Deleted a file/folder by mistake, emptied the recycle bin | Data recovery → **Find deleted files** | `fpt undelete` |
| Memory card/stick formatted, nothing visible anymore | Data recovery → **Find files by signature** (carving) | `fpt carve` |
| Photos, videos, Office files from a full card broke apart, only half readable | **Find files by signature** – reassembles fragments by itself | `fpt carve` |
| Recovered photo/Office document won't open or only half | Data recovery → **Repair images/videos** – intact parts stay bit-exact | `fpt repair` |
| Not sure whether anything is left on the card/drive (or whether it is encrypted) | Data recovery → **Data map** – shows in minutes where photos, text, encrypted and empty data lie | `fpt datamap --quick` |
| Deleted document already overwritten – are there remnants left? | Data recovery → **Analyse file slack** – remnants behind the end of existing files | `fpt slack` |
| Photos deleted and already overwritten (Windows/Linux) | Data recovery → **Recover thumbnails (Windows/Linux)** | `fpt thumbs` |
| Carving was interrupted (power cut, stick pulled) | Job → **Resume carving** | `fpt carve … --resume` |
| Laptop/PC broken, get the data off it | Data recovery → **Image failing drive**, then find files | `fpt rescue`, then `fpt undelete` |
| Drive is clicking or very slow | **Image failing drive** (gentle, direct) – stop accessing it normally | `fpt rescue --direct --fs-first` |
| Selling or disposing of a PC/drive | Secure erase → **Securely erase drive** (with certificate) | `fpt wipe --method auto` |
| Remove individual files for good | Secure erase → **Securely delete files/folders** | `fpt shred` |
| Move to a new, larger SSD | Clone & images → **Clone drive** (tick “extend the main partition”) | `fpt clone --extend` |
| C: is too small and there is free space behind it | Partitions → **Extend C:** | `fpt part ausdehnen` |
| Make room for a second system (e.g. Linux) | Partitions → **Make room for Linux** | `fpt part platz` |
| Move or resize partitions | Partitions → **Edit partitions** | `fpt part umbau` |
| Open an encrypted drive (BitLocker/LUKS/VeraCrypt/FileVault) | Encryption → **Open encrypted drive** | `fpt unlock` |
| Encrypt a USB stick or drive | Encryption → **Encrypt a drive or USB stick** | `fpt encrypt` |
| Send files encrypted | Encryption → **Encrypt files or folders (ZIP)** | `fpt encrypt … --zip` |
| Forgot your own password | Encryption → **Find a forgotten password** | `fpt crack` |
| Is this (used) drive OK? | Diagnostics → **Drive check** | `fpt check` |
| Is the cheap stick really that big? | Diagnostics → **Fake-capacity test USB/SD** | `fpt fakecheck` |
| Is the drive still healthy? | Diagnostics → **Health / SMART** | `fpt smart` |
| Windows won't boot after cloning/rebuild | USB & start → **Windows boot repair** | `fpt bootrepair` |
| Computer (Linux or Windows) no longer boots | From the live stick: USB & boot → **System does not boot** ([steps](#my-computer-no-longer-boots)) | `fpt sysrepair` |
| Windows does not boot, system files are destroyed | USB & boot → **Windows repair stick** ([steps](#windows-the-repair-stick)) | `fpt usb windows ISO DEVICE --repair` |
| Create a bootable USB stick (Windows, Linux, Raspberry Pi), with presets such as local account, data storage or Wi-Fi | USB & start → **Create stick** | `fpt usb` |

Each task is described in full below; complete worked examples with every step are in the
[manual](HANDBUCH.md#durchgespielte-beispiele) (German).

## Contents

1. [Download](#1-download)
2. [Install and start](#2-install-and-start)
3. [The interface](#3-the-interface)
4. [Securely erase a drive](#4-securely-erase-a-drive)
5. [Recover deleted files](#5-recover-deleted-files)
6. [Other common tasks](#6-other-common-tasks)
7. [Troubleshooting](#7-troubleshooting)
8. [Uninstall](#8-uninstall)

---

## 1. Download

You need exactly **one** file for your system. Click it to download the latest version:

| Your system | File |
|---|---|
| Windows 10 / 11 | [`fpt-gui-windows-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) |
| Windows on ARM | [`fpt-gui-windows-arm64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-arm64.exe) |
| Windows 7 / 8 / 8.1 (no remote control, see below) | [`fpt-gui-windows-legacy-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-legacy-amd64.exe) |
| Mac (Intel or Apple silicon), macOS 11 or newer | [`fpt-macos-app.zip`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip) |
| Linux (normal PC) | [`fpt-linux-amd64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) |
| Linux on Raspberry Pi | [`fpt-linux-arm64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-arm64) (64 bit) or [`fpt-linux-armv7`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-armv7) (32 bit) |
| Computer no longer boots | [`fpt-live.iso`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-live.iso) (see [live system](#computer-no-longer-boots-live-system)) |

> **Windows 7, 8 and 8.1** no longer get security updates from Microsoft. fpt runs there, but remote control over the
> network is blocked. Best keep such a computer offline, or start it from the fpt live stick – remote control works there.

fpt is **a single program** without installation. It changes nothing on your system until you run a task.

**Updating to a new version:** when a newer version exists, the interface shows a notice. Under
*Info & help → Version & updates* click **Update now**: fpt downloads the matching file, checks it against the
published checksums and restarts – the window stays open and then shows the new version. If anything fails,
the old version stays untouched. **Exception:** if you still have version 2.5.x or older, download the new
version **once by hand** (as above) – from 2.6.0 on it updates itself.


---

### Check your download

Windows shows "**Unknown publisher**" for fpt because it does not have a paid signature yet. The source code is open,
and GitHub builds the program from it. Only download fpt from the [official page](https://github.com/FleXIT01/Festplatten/releases/latest).
The checksum shows you whether your file is unchanged:

1. From the same page also download [`SHA256SUMS.txt`](https://github.com/FleXIT01/Festplatten/releases/latest/download/SHA256SUMS.txt). Leave both files in your
   "Downloads" folder.
2. Open "**PowerShell**" from the Start menu, paste this and press Enter:

```powershell
cd $HOME\Downloads
if (Select-String -Path .\SHA256SUMS.txt -SimpleMatch "$((Get-FileHash .\fpt-gui-windows-amd64.exe).Hash)  fpt-gui-windows-amd64.exe" -Quiet) { "OK: the file matches." } else { "NOT THE SAME: do not start the file." }
```

If it says **NOT THE SAME**, do not start the file and download it again. If you downloaded another file (the ARM one,
say), put its name in both places. If the browser added "(1)" to the name, delete both and download again. To also
check the signature of the checksum list: [SECURITY.md](../SECURITY.md).

---

## 2. Install and start

fpt needs **administrator rights** to access drives. It asks for them itself with your system's usual
dialog, then the **program window** opens. If you decline, fpt keeps running with limited functions
(drives are not accessible, image files are).

### Windows

1. Download `fpt-gui-windows-amd64.exe`, e.g. into "Downloads".
2. **Double-click** the file.
3. On first start you may see "**Windows protected your PC**" (SmartScreen, unknown publisher – see
   [Check your download](#check-your-download)): click **More info**, then **Run anyway**.
4. Answer "Do you want to allow this app to make changes to your device?" with **Yes**.
5. The window opens (it uses Microsoft Edge, which is always present on Windows).

**Permanent setup (recommended):** in the program **Info & help** → card **Set up** → **Set up**.
"Festplatten-Toolkit" then appears in the **Start menu** and on the **desktop** (also when the desktop
is redirected to OneDrive), and you can delete the downloaded file.

#### Smart App Control

If Windows 11 says "**Smart App Control blocked an app that may be unsafe**", fpt will not start on this PC. This is not a
virus finding: with this setting Windows only allows programs that Microsoft knows or that are signed with a publisher
certificate, and fpt does not have one yet. There is no "Run anyway" and no exception for a single program, no matter
whether fpt was downloaded or installed with Chocolatey, winget or Scoop.

* **Recommended: start fpt from the live stick** (`fpt-live.iso`, write it to a USB stick on another PC). The PC then boots
  from the stick instead of Windows, the setting stays as it is, and fpt can work on all drives.
* **Do not turn off Smart App Control for this.** That would remove the protection for **all** programs.

### macOS

1. Download `fpt-macos-app.zip` and extract it (Safari usually does this automatically).
2. Drag **"Festplatten-Toolkit.app"** into **Applications**.
3. **Double-click** the app. On first start macOS says the app was not checked by Apple. To open it
   anyway (only once):
   * **macOS 15 (Sequoia) and newer:** close the message with **Done** → Apple menu → **System Settings**
     → **Privacy & Security** → scroll down → "Festplatten-Toolkit was blocked" → **Open Anyway** →
     confirm with your password.
   * **macOS 11 to 14:** **right-click** (or Ctrl-click) the app → **Open** → **Open**.
4. fpt asks for the **administrator password**.
5. The window opens (Chrome, Edge, Chromium or Brave; otherwise Safari).

From then on start fpt like any other app, from Launchpad or the Applications folder.

> macOS does not allow direct access to drive firmware for normal programs (e.g. SMART on some drives,
> hardware erase). For those use the [live system](#computer-no-longer-boots-live-system) on a PC or Intel Mac.

### Linux

1. Download `fpt-linux-amd64`.
2. Make it executable: file manager → right-click → **Properties** → **Permissions** → "**Allow
   executing file as program**". Or in a terminal: `chmod +x ~/Downloads/fpt-linux-amd64`
3. **Double-click** it. If your file manager does not start programs by double-click (e.g. GNOME Files),
   run once in a terminal: `~/Downloads/fpt-linux-amd64 install-desktop` – "Festplatten-Toolkit" then
   appears in the **application menu**.
4. The password prompt comes from the system (polkit): enter your own password.
5. The program window opens (Chrome, Chromium, Edge or Brave; otherwise your default browser).

In a terminal this also works: `sudo ./fpt-linux-amd64 --lang en gui`.

**Prefer your package manager?** Ubuntu and Debian (Mint too) – once in a terminal:
```
curl -fsSL https://flexit01.github.io/Festplatten/fpt.gpg | sudo tee /usr/share/keyrings/fpt.gpg >/dev/null
echo "deb [signed-by=/usr/share/keyrings/fpt.gpg] https://flexit01.github.io/Festplatten/apt stable main" | sudo tee /etc/apt/sources.list.d/fpt.list
sudo apt update && sudo apt install fpt
```
"Festplatten-Toolkit" then appears in the application menu and is updated with your normal updates
(`sudo apt update && sudo apt upgrade`). Fedora, openSUSE, Arch, Snap, Homebrew, winget, Scoop and Chocolatey are
described in the [README](../README.en.md#install-with-a-package-manager-from-290).

### Computer no longer boots (live system)

1. On a working computer (with internet) start fpt.
2. **USB & boot** → **Create fpt live stick** → choose the USB stick → **Run** (the stick is erased).
   Leave **Which computer is it for?** at "PC or laptop (Intel/AMD)"; for an ARM PC or a Raspberry Pi 3, 4, 5
   and Zero 2 choose the other entry. fpt downloads the ISO itself and verifies it (`fpt-live.iso` about
   130 MB, `fpt-live-arm64.iso` about 245 MB). A `fpt-live.iso` already at hand is used automatically.
   **New fpt version?** Do not create the stick again: choose **USB & boot** → **Update fpt live
   stick**, fpt replaces only what has changed (also inside the live system, menu item 13 → 7).
3. Plug the stick into the broken computer and open the **boot menu** when switching on (depending on
   the vendor **F12**, **F11**, **F8**, **Esc** or **F9**), then choose the USB stick. A Raspberry Pi has no boot
   menu, see [Raspberry Pi](#raspberry-pi).
4. The live system starts straight into fpt (text menu, German keyboard). For English with a US keyboard
   choose the boot menu entry **"English, US keyboard"** (UEFI) or type `us` at the `boot:` prompt (BIOS)
   – this sets `kbd=us fpt.lang=en`.
5. **Operate it from your phone:** choose the boot entry **"Fernbedienung per Handy/Laptop (QR-Code)"** (remote control) or menu item
   **20** and scan the QR code. Connect the phone by network cable/Wi-Fi to the same router, or via USB
   tethering. The interface has its own phone layout. On Android, the app **“fpt Remote”**
   (`fpt-fernbedienung.apk` on the release page) scans the code itself, connects without a certificate
   warning and updates itself with one tap. On an iPhone use “Share → Add to Home Screen”.

---

## 3. The interface

### Overview

![Overview with all drives](bilder/01-uebersicht-en.png)

At the top are the **quick actions** (erase, recover, clone, back up, check, create a stick). Below them you see **all
connected drives** in a table:

* **Name**, below it the device name (Windows `\\.\PhysicalDrive1`, Linux `/dev/sdb`, Mac `/dev/disk2`), plus
  **type** and **size**.
* **Health:** **GOOD**, **WARNING** (first warning signs – back up your data!) or **BAD** (failure imminent – back up
  now), with the temperature. The command line says CAUTION instead of WARNING.
* **Used:** how full the drive is. Encrypted or unknown drives show "unknown".
* If one drive answers slowly, it shows "…" for a while – the others appear right away.
* The drive your system runs on is marked **System**. fpt cannot erase or overwrite it – a protection against
  mistakes.

On the right are **active jobs**, **recommendations** and the latest **certificates**, below them the **SMART
history**, which fills up over time. **Search** (Ctrl+K) finds every function and drive. On a phone everything is
stacked:

<img src="bilder/08-handy-en.png" width="280" alt="Overview on a phone">

On the left is the **sidebar** with all tasks, the **Jobs** (running and finished operations), the **Certificates** and
**Info & help**. At the bottom: **Theme** (light/dark), the **language list** and **Quit**.

### Drive view

Click a drive to see its details:

![Drive view with partitions and actions](bilder/02-laufwerk-en.png)

You find the **partitions**, the **SMART history**, **recommendations**, **all actions** for this drive and its
**health** with the values of the drive's self-monitoring (SMART):

![Health of the drive](bilder/02b-gesundheit-en.png)

In this example the disk has already replaced bad spots ("reallocated sectors") – a typical warning sign. Important
data should be backed up now.

### Tasks and wizards

Every task in the sidebar opens a list of matching wizards:

![Tasks under "Secure erase"](bilder/03-aufgaben-en.png)

A **wizard** asks for all settings. On the right a **summary** shows exactly what will happen, including the matching
command line. Only **Run** starts it. Fields marked "(optional)" may stay empty.

### Jobs

Every started operation is a **job** with progress, speed and remaining time; several can run at once. Messages of
the jobs appear in the language of the interface. If you close the window while something is still running, it opens
again – fpt does not abort anything unnoticed. Finished jobs stay in the list after a restart (the last 200, marked
with their start time); passwords are never stored.

---

## 4. Securely erase a drive

Before selling, giving away or disposing of a drive, normal deleting or formatting is **not enough** – the data can
easily be recovered.

1. Connect the drive (USB stick, external disk); for built-in drives use the
   [live system](#computer-no-longer-boots-live-system).
2. **Secure erase** → **Securely erase drive**.
3. Choose the **drive** – recognise the right one by **model and size**.

   ![Wizard "Securely erase drive"](bilder/04-assistent-loeschen-en.png)

4. **Method:** keep **Automatic – suited to the drive type**. fpt recognises the drive: hard disks are
   overwritten; SSDs and NVMe drives are erased by their own firmware (this also reaches the spare areas
   that no overwrite can reach) and checked with markers written beforehand; USB sticks and memory cards
   are overwritten once, fully verified and trimmed. More passes bring nothing on flash memory and only wear
   it out, so fpt asks for an explicit confirmation there. Methods with several passes, e.g. "US DoD 5220.22-M (ECE)"
   with 7 passes, only take longer and are not safer; pick one if an authority or a customer demands it.
5. **Examiner**, **Customer / order** and **Asset tag** are optional and appear in the certificate. Asset and serial number
   are also printed as **Code 128 barcodes** for hand scanners; **Certificate list (CSV/JSON)** exports all
   certificates of a folder for Excel or an asset system (`fpt cert export FOLDER --out list.csv`).
6. Click **Run**, check the details – the dialog also shows the procedure and the **estimated duration**
   (measured read speed, passes and verification) – and type the confirmation word `ERASE`.

   ![Confirmation before erasing](bilder/04b-bestaetigen-en.png)

   The progress is shown. A USB stick takes a few minutes, a large hard disk several hours.

   ![Erase job running](bilder/05-auftrag-laeuft-en.png)

7. Afterwards the **wipe certificate** (signed JSON plus **PDF**, HTML and text) is in
   `Documents/fpt-Zertifikate` and under **Certificates** in the sidebar. Certificates are
   written in the language of the interface.
8. All certificates in a folder form a **proof chain**. **Certificates** → **Verify proof chain** shows whether
   all of them are complete and unchanged – if one is missing or altered, fpt names the position.

**Tips:**

* **SSDs and NVMe drives:** **Secure erase** → **Hardware erase (SSD/NVMe)** is more thorough and much faster than
  overwriting: the drive erases itself, including spare areas no program can reach.
* Single files or folders: **Securely delete files/folders**. Remains of files deleted earlier: **Overwrite free
  space**.

The certificate states honestly what was covered (NIST Clear or Purge, spare areas yes/no).
Drives encrypted with BitLocker or LUKS can be erased in seconds with **Crypto erase** (the key areas are
destroyed). An interrupted wipe simply continues when started again with the
same settings. Many computers at once: see "Fleet wipe" in the [Handbuch](HANDBUCH.md#viele-rechner-löschen-flottenlöschung)
– also works with **Secure Boot switched on**.

---

## 5. Recover deleted files

Deleted a file by mistake, emptied the recycle bin, formatted a memory card? Chances are good if you **stop writing
to that drive immediately** (do not save or install anything, take no more photos). Every new file can overwrite
deleted data.

1. **Data recovery** → **Find deleted files**.
2. Choose the **drive, partition or image** and **Run**. The search only reads.
3. The **list of files found** shows folder, size, date and **chance**:

   ![Deleted files found](bilder/06-geloeschte-dateien-en.png)

   * *good:* very likely complete.
   * *partly overwritten:* parts are already used by new data – try anyway, text documents are often still partly
     readable.
   * *unknown:* the file system gives no reliable answer – just try.
   * *existing:* not deleted at all.

   The search box and the filter (**deleted only**, **deleted, good chance**, **existing only**, **all**) help you find
   your files. On FAT (e.g. memory cards) the first letter of the name is missing and shown as "_".
   The **eye** next to a file opens a **preview** (images, videos, music, PDF, text; otherwise the start of
   the file in hex) – the drive is not changed.
4. Tick the files → **Recover …** → choose a target folder on **another drive** (default
   `Documents/fpt-Rettung`).

**Nothing found?** **Find files by signature** (carving) finds photos, videos, documents and archives
even after formatting (without original names). On full drives files often break into several fragments;
fpt reassembles photos (JPEG), videos (MP4/MOV) and ZIP/Office files by itself. Every file in the result
list and report is marked **original** (found in one piece), **reconstructed** (reassembled and proven by
a check) or **hypothesis** (plausible but unproven – look at it before handing it on). After deleting a whole partition: **Find lost partitions**. Encrypted drives
(BitLocker, FileVault, LUKS): enter the password or recovery key in the wizard's password field.

Supported: NTFS, FAT, exFAT, APFS, HFS+, ext2/3/4, XFS, btrfs, F2FS and ZFS (single disk, mirror, stripe, RAID-Z1/2/3 – also with missing disks).

You can also copy files out of CDs, ISO images and SquashFS files. They hold no deleted files, so tick
**Also show existing files (full copy possible)**.

**Mac (APFS):** local Time Machine snapshots and snapshots taken before macOS updates still hold files
that have since been deleted or changed. `fpt undelete SOURCE --snapshots` lists them; enter a snapshot
name in the wizard's **APFS snapshot** field (or `--snapshot NAME`) to see and recover what the snapshot
has that the current state no longer has.

---

## 6. Other common tasks

### My computer no longer boots

fpt can get an installed **Linux** to boot again, even if the kernel, drivers, boot files or parts of the base system
are broken: on Intel and AMD computers, on the **Raspberry Pi** and on **ARM PCs**, including **Alpine** and **Void**.
For **Windows** it renews the boot files and the boot menu. If Windows system files are destroyed too, use the
[Windows repair stick](#windows-the-repair-stick).

To do this you boot the broken computer from the **fpt live stick** (for destroyed Windows system files from the
repair stick): a running system cannot repair itself.

1. **Create the stick** on a computer that works: **USB & boot** → **Create fpt live stick**. For Intel and AMD leave
   **Which computer is it for?** as it is; for ARM see [Raspberry Pi](#raspberry-pi) and [ARM PC](#arm-pc). An older
   stick does not know everything: run **Update fpt live stick** first.
2. **Boot from the stick** on the broken computer, see [live system](#computer-no-longer-boots-live-system).
3. **Internet:** to repair Linux, fpt downloads the original packages. Plug in a network cable or choose menu item **25**
   “Network & Wi-Fi”. The Windows boot files need no internet.
4. **Menu item 29 “System no longer boots”** → **1) Examine and repair**, then choose the drive. For an encrypted system
   fpt asks for the password.
5. **Examine:** this only reads. fpt says what is broken.
6. **Repair:** fpt asks “Repair now?” and, before writing, asks you to type “YES” (for an encrypted system also the
   password once more). Keep the computer switched on.
7. **Restart** without the stick. If it does not boot, or something is worse than before: item **29** →
   **2) Undo the last repair**.

**Rather use your phone?** Choose menu item **20** and scan the QR code. Then **USB & boot** → **System does not boot**:
the same steps with buttons (**Examine**, **Repair**, **Undo the last repair**). This is what it looks like (example with
an invented drive):

![Examination with two faults and the "Repair" button (example)](bilder/11-system-untersucht-en.png)
![Finished repair with the "Undo the last repair" button (example)](bilder/12-system-repariert-en.png)

**As a command:** choose **0** (Quit) in the menu, then on the command line:

```bash
fpt sysrepair                      # searches all drives, read only
fpt sysrepair /dev/sda --apply     # repairs
fpt sysrepair /dev/sda --undo      # takes the last repair back
```

If fpt says that the **drive itself** shows signs of a defect, copy your data first (**Image failing drive**) and repair
afterwards.

#### Raspberry Pi

For **Raspberry Pi 3, 4, 5 and Zero 2** with Raspberry Pi OS (version 12 or newer) or Ubuntu. If the boot partition is
destroyed, fpt creates it again, including firmware, `config.txt` and `cmdline.txt`. Your own entries in a destroyed
`config.txt` are then gone.

1. On a computer that works: **USB & boot** → **Create fpt live stick** → at **Which computer is it for?** choose
   “**ARM PC or Raspberry Pi 3, 4, 5, Zero 2**” → choose a USB stick or a second SD card → **Run**.

   ![Live stick for ARM: "Which computer is it for?" (example)](bilder/13-live-stick-arm-en.png)

2. Put the stick or SD card with the live system into the Pi.
3. Put the **broken SD card into a USB card reader** and plug that into the Pi (plug a broken USB disk in directly).
   Not into the SD slot.
4. Connect screen and keyboard, then switch on. fpt starts.
5. **Internet:** plug in a network cable or use menu item **25** (Wi-Fi). If fpt says there is not enough memory for
   the Wi-Fi drivers, use a cable or USB tethering.
6. Go on as above from step 4: menu item **29** → **1)**, choose the broken drive, examine, repair.
7. Switch off, pull out the live stick, put the repaired SD card back into the SD slot.

#### ARM PC

For ARM computers with UEFI. Create the stick as for the Raspberry Pi (step 1). Then as on Intel and AMD: choose the USB
stick in the computer's boot menu and menu item **29**. This is proven with Ubuntu; Debian and Fedora go the same way
but have not yet been checked on their own on ARM.

#### Alpine and Void

The same steps as above. fpt takes the original packages from the Alpine or Void repositories and checks their
signature, even if the package database is destroyed. This needs the internet.

#### Windows: the repair stick

When Windows system files or the registry are destroyed, or an update is stuck halfway. Microsoft's own tools do the
work (`dism`, `sfc`, `bcdboot`), and the files come from your Windows ISO.

**Important:** back up your files first if you can (**Data recovery** → **Image failing drive**). What Windows changes
here **cannot be undone**.

1. **Download the Windows ISO** (from Microsoft, the newest if possible): the **same edition** (e.g. Home or Pro) and
   **year version** as the broken Windows. If the computer has an **ARM processor**, you need the ISO **for ARM**.
2. On a computer that works and has internet: **USB & boot** → **Windows repair stick** → choose the ISO and the USB
   stick → **Run**. **The stick is erased.** As a command: `fpt usb windows ISO DEVICE --repair`.

   ![Windows repair stick: Windows ISO and USB stick chosen (example)](bilder/14-windows-reparatur-stick-en.png)

3. **Boot the broken computer from the stick** (boot menu, mostly **F12**, **F11**, **F8** or **Esc**).
4. If a Windows Setup window appears, click **Next**. After that fpt starts by itself. Nothing is installed. The stick
   speaks the language fpt was set to when you created it.
5. fpt looks for the broken Windows. With BitLocker it asks for the recovery key; with several Windows it asks which
   one.
6. fpt shows what it has found and asks before it changes anything. It only starts after **YES**. Before that it saves
   the old registry to the folder `fpt-reparatur` on the drive. The whole thing can take **more than an hour**.
7. At the end pull out the stick and restart with the Enter key.

If fpt says that the **boot partition is missing or destroyed**, repair that first with the fpt live stick (menu item
29) and then start the repair stick again. The report is on the stick in the folder `fpt\fpt-Reparaturberichte`.

#### What the repair cannot do

* It does not bring back overwritten files of your own. It leaves your files and settings as they are.
* After a virus the system may boot again, but it is not clean.
* **32-bit systems**, **Raspberry Pi OS before version 12** and **Arch Linux ARM** do not work.
* macOS can only be repaired by Apple's own recovery.
* Systems with a read-only core (Silverblue, Bazzite, SteamOS, MicroOS) are left unchanged.
* The repair does not know Gentoo, Slackware or NixOS. There, data recovery is what remains.

#### How well is this tested?

**Only in virtual machines, not yet on real computers.** Which systems booted again there after the repair is listed in
[Tested hardware](HARDWARE.md#reparierte-systeme--repaired-systems); Raspberry Pi and ARM PC are emulated. **It has not
been shown yet that a destroyed Windows boots again afterwards.** The repair stick has also not been tried with a real
Windows ISO yet. So back up important data first if you can.

* **Check a drive:** the overview already shows the health. For details use **Diagnostics** → **Health / SMART**
  (you can also start the drive's self-test there). **Surface scan** reads the whole drive and shows slow or bad
  spots; the mode **Read (safe)** changes nothing.
* **Is the connection too slow?** The **Drive check** and the speed test (`fpt bench`) tell you, for example when a
  USB 3 stick sits in a USB 2 port. If fpt cannot tell for sure how the drive is connected, it says nothing. On macOS
  it only knows for USB whether it could be faster.
* **Fake-capacity test USB/SD:** checks whether a cheap stick really is as big as it says. It writes briefly to the
  stick and puts the old content back afterwards. With a fake, files can still be lost – that is why it asks first.
  Back up what matters to you. If it reports **FAKE/DEFECTIVE**, do not trust the stick with any data. If the stick
  drops out during the check, unplug it, plug it in again and repeat. The full check
  (`fpt fakecheck FOLDER-ON-THE-STICK`) is the thorough one, but it takes long.
* **Suspected fake capacity:** the **Drive check** says this when, on a stick, card or USB drive, nothing can be read
  from some point to the end. It stays a suspicion, because a defective drive can look the same. The check only reads
  and does not detect every fake: a stick that returns empty or wrong data instead of errors only shows up in the
  fake-capacity test.
* **Report for the seller:** when the fake-capacity test finds something, fpt puts a PDF
  (`fpt-kapazitaetsbericht-….pdf`) into the certificate folder; in the interface a button under **What’s next?** opens
  it. It states the advertised size and the size found, model, serial number, date and how the check was done. The
  test cannot tell for certain whether the drive is fake or defective, and the report says so. It is not an erasure
  certificate.
  This is what it looks like – an example with a simulated stick that claims 2 TB and stores 34 GB. First the drive
  check, then the fake-capacity test:

  ![Drive check with a suspected fake capacity (example)](bilder/09-laufwerks-check-en.png)

  ![Result of the fake-capacity test (example)](bilder/10-faelschungstest-en.png)

* **Which operating system is on a drive?** **Diagnostics** → **Which operating system is installed?** (or
  `fpt os DEVICE`, menu item 27) shows per partition: Windows with version, edition, build and computer name
  (read from the registry), Linux distribution with host name and kernel, macOS and Android version, the EFI
  boot partition with its entries and Windows recovery. Encrypted partitions are named (BitLocker → Windows,
  LUKS → Linux, FileVault → macOS) and read with a password. Changes nothing – also works on images.
* **Back up regularly:** **Back up** → **Back up now** (pick the drive and a folder on an *external*
  disk; optionally encrypt on the first run – keep the password, there is no restore without it). Every
  run creates a complete snapshot but stores only changes. **Schedule backup** runs it daily, weekly or
  hourly as a system service (Windows Task Scheduler, systemd, launchd) with a retention rule and an
  optional email. For scheduled runs the computer must be on and the disk connected; on Linux fpt catches up on
  missed runs at the next start. **Show snapshots** lists what is there. **Get files from backup** and **Restore
  drive** bring data back; on the command line:
  `fpt backup run|list|files|restore|export|check|prune|schedule`.
* **Rescue a failing drive:** is the disk clicking, very slow, or does it show **WARNING/BAD**? **Make a copy first
  and work on the copy afterwards – every further access can damage the drive more.** **Data recovery** → **Image
  failing drive** → target is an image file on another, large enough drive. Good areas are read first, difficult
  spots last; it can be cancelled and resumed. Then search the **image file** for deleted files.
* **Move to a new disk/SSD:** **Clone & images** → **Clone drive** (the target is overwritten; the copy is
  verified with SHA-256; “Used areas only” is preselected and skips free space; the computer does not go
  to sleep while cloning, and if it is interrupted, starting the same job again continues where it
  stopped). If the new disk is larger, tick **On a larger target, extend the main partition**: fpt gives the extra
  space to the largest partition (usually C:). This works on Linux and in the fpt live system; on Windows or macOS use
  Disk Management or Disk Utility afterwards. Or **Create / convert image** to save the whole drive as a file – tick **Encrypt** for a
  password-protected image (LUKS2, AES-256; also opens with `cryptsetup` on Linux). Without the password
  the image cannot be restored.
* **Resize or move partitions:** **Partitions** → **Edit partitions** (drag the bar to move, the handle to
  resize; every step is listed before anything happens), **Extend C:** and **Make room for Linux**. Nothing changes
  until you click **Run** and type the word `CHANGE`. Best run from the **fpt live system** with a second USB stick for the journal (`--journal /dev/sdX`) – after a
  power cut, **Partitions** → **Resume an interrupted partition change** (or `fpt part umbau DEVICE --resume
  --journal /dev/sdX`) continues exactly where it stopped. fpt
  checks every file system first, tries the whole plan on a snapshot and checks again.
  **Back up first anyway** (**Clone & images** → **Create / convert image**). Encrypted partitions (BitLocker, LUKS)
  can only be moved as a whole; to change their size, turn BitLocker off in Windows first.
* **Forensic work:** **Clone & images** → **Write protection** sets a drive to read-only in the operating
  system (Linux, Windows) before you examine or image it; the E01 and rescue wizards have the same switch.
  When you release it, fpt compares a fingerprint and writes a signed protocol (“drive unchanged”).
  A hardware write blocker is still the safest choice.
* **Windows install stick:** download the Windows ISO from Microsoft, then **USB & boot** → **Windows install stick**.
* **Bootable USB sticks:** **Create Linux stick** (Ubuntu, Mint, Debian, Fedora, Raspberry Pi OS … for PCs
  and ARM – fpt downloads the current version itself, verifies it and checks the whole stick at the end),
  **Write ISO/image to stick** (your own file), **Multiboot stick** (several systems on one stick: pick them from the list, add your own
  ISO files including one Windows, and choose at startup).

  ![Multiboot stick with Ubuntu, Debian and Fedora (example)](bilder/15-multiboot-stick-en.png)
* **Use the stick normally again afterwards:** **Make stick normally usable again** – one FAT32 partition over
  the whole stick (also when Windows only shows a tiny part or asks to format it).
* **Encrypted drives:** **Encryption** → **Open encrypted drive** opens BitLocker, FileVault, LUKS and VeraCrypt/TrueCrypt
  (including hidden volumes) with password or recovery key (BitLocker keys: `account.microsoft.com/devices/recoverykey`).
  View and pick files, copy everything to a folder, or open the drive in the file manager (Linux: all kinds, Windows:
  BitLocker, Mac: FileVault). fpt finds the encrypted partition itself.
* **Encrypt a drive or stick:** BitLocker for Windows (also created on Linux, macOS and Windows Home), VeraCrypt for all
  systems, LUKS2 for Linux. The cipher can be chosen; the default AES is right almost always. **The files are kept** by
  default: with FAT32 and exFAT (almost all sticks and memory cards), on Linux and in the live system also with NTFS and
  ext4. The drive cannot be used until fpt has finished. If it is unplugged or the power fails, choose **Resume an
  interrupted encryption** on the same computer and **never format it**, even if Windows suggests it. A backup of
  important files is still advisable. “Erase and set up the drive anew” empties the drive.
* **Remove the encryption again:** **Encryption** → **Decrypt permanently** → “Remove the encryption, data stays”. LUKS and VeraCrypt work on every system,
  BitLocker only on Windows, FileVault only on a Mac. Do not unplug the drive and keep the computer switched on. If it
  stops with LUKS or VeraCrypt anyway, choose **Resume an interrupted decryption** on the same computer and **never format the drive**. Back up
  important files first.
* **Clean an infected disk:** **Secure erase** → **Safely clean an infected drive**, or `fpt clean DEVICE --proof`.
  fpt mounts and runs nothing; it overwrites the whole drive (boot sectors, EFI partition, HPA included),
  checks that nothing is recoverable and creates a fresh partition. Never plug an infected disk into a
  running Windows. For a laptop whose disk is hard to remove, boot it from the **fpt live stick** and use
  menu item **22**. The live system runs from RAM, so save the certificate to a second stick with menu
  item **24** before switching off. Boot-menu keys per vendor: `fpt bootsec --keys`. The complete workflow (also BIOS malware
  and reinstalling Windows 11) is in the German [practical guide](PRAXIS.md).
* **Command line:** every wizard shows its command. `fpt --lang en` opens the text menu,
  `fpt --lang en help` lists all commands, `fpt --lang en COMMAND --help` explains one.

---

## 7. Troubleshooting

* **No window opens:** fpt needs Edge, Chrome, Chromium or Brave, otherwise it uses the default browser.
  On Linux without a desktop: `sudo fpt gui --no-window` and open the shown address (e.g. via SSH tunnel).
* **"fpt is no longer running." / "127.0.0.1 refused to connect":** fpt has ended while the window stayed open. Close
  the window and start fpt again. On a phone (remote control) it says "No connection to fpt" instead: check that the
  computer is running and both devices are in the same Wi-Fi. Edge and Chrome sometimes put background windows to
  sleep; fpt then waits up to 4 hours for the window to wake up.
* **No drives visible / "without administrator rights":** the rights prompt was declined – quit and
  restart fpt and confirm it (Windows: right-click → "Run as administrator"; Linux/macOS: `sudo fpt gui`).
* **A drive is missing:** newly connected drives appear on their own after about 2 seconds, otherwise click **Refresh**; connect USB drives directly, not via a passive hub.
* **A drive cannot be selected:** the system drive is locked on purpose – use the live system.
* **Linux: double-click does nothing:** make the file executable (see [Linux](#linux)) or use `fpt install-desktop`.
* **An operation was interrupted:** secure erase and "Image failing drive" continue where they stopped when you start
  them again with the same settings.
* **There is a file named `fpt-unfertig-…`, `….fpt-neu` or `…UNVOLLSTAENDIG…`:** it is left over from an operation
  that did not finish (power cut, stop, target full, drive unplugged) and named so that you cannot mistake it for the
  finished file. `fpt-unfertig-…` and `.fpt-neu` can be deleted before you start again – except for cloning, which
  **Resume** can continue. `UNVOLLSTAENDIG` ("incomplete") holds what had been recovered or listed until then.
* **Cloning into an existing file:** the old file stays until the new one is finished, so both need room for that time;
  if there is not enough, fpt says so before it starts. The unfinished new one is called `<name>.fpt-neu`. Only if the
  owner, the permissions or a second name of the file (hard link) could not be kept otherwise, fpt writes into it
  directly – and tells you.
* **"… is no longer reachable – unplugged or loose connection?":** the drive disappeared while being read. Plug it in
  again (directly into the computer, another cable) and restart. If it happens again at the same place, the drive is
  probably failing – image it first.
* **Where are certificates and recovered files?** In `Documents/fpt-Zertifikate` and `Documents/fpt-Rettung` (you can
  change the folder in every wizard). **Info & help** shows the exact path.
* **macOS: "is damaged and can't be opened":** `xattr -dr com.apple.quarantine "/Applications/Festplatten-Toolkit.app"`
* **Antivirus warning:** new unsigned programs with drive access are sometimes flagged. First
  [check your download](#check-your-download) (`SHA256SUMS.txt`, `BUILDINFO.txt`) or rebuild bit-identically with `go run ./scripts/reproduce FOLDER`.
* **Anything else (network, Wi-Fi, a drive not detected …):** save a diagnosis and attach it to your report –
  **Info & help → Report a problem → Save diagnosis** (saved to *Downloads*; on a phone it is downloaded),
  in the live system menu item **26** (onto a second USB stick), or `fpt support`. The ZIP file contains no
  passwords, keys or file contents. A step-by-step list for testing on real hardware (German):
  [Prüfliste](PRUEFLISTE.md).
* **A job failed, or you want to give feedback:** below a failed job there is **Report on GitHub** (after a success
  just the small line **Noticed something unexpected?**). Open it, check **Has this been reported already?**, answer
  **What did you want to do?** and **What happened instead?**, read the text below, then **Open on GitHub** and send it there (free account). fpt removes paths,
  names and serial numbers first and opens your default browser. To use another one, choose it under
  **Info & help → Browser for links**.
* **Submit a job later:** click **Reports** on the left (text menu: item **30**, command line: `fpt report`). fpt writes a short
  report after every job, without names, serial numbers, file names and passwords. Once you have submitted it on GitHub, click
  **Mark as done**. fpt never sends anything by itself.
* **Certificates and reports from the live system** are on the live stick, in the area **FPT-DATEN**, which Windows, macOS and Linux
  show as a normal drive. This needs a stick of 2 GB or more created with fpt 2.18.0 or newer. With older sticks, save to a second
  stick with menu item **24**.
* **Proof of work without erasure:** after cloning, recovering, checking or repairing there is **Work record as PDF** below the job.
  It contains the serial number, so it does not belong on GitHub.
* **Help confirm fpt on real drives:** **Diagnostics → Hardware check (report)**, then **Submit on GitHub** – the
  report is pre-filled (serial number shortened), you only sign in and send it. All reports end up in
  [tested hardware](HARDWARE.md).

---

## 8. Uninstall

fpt leaves nothing behind except `Documents/fpt-Zertifikate` and `Documents/fpt-Rettung`.

* **Windows:** after "Set up": `"%LOCALAPPDATA%\Programs\fpt\fpt.exe" install-desktop --remove` – otherwise just
  delete the downloaded file.
* **macOS:** drag "Festplatten-Toolkit.app" to the Bin.
* **Linux:** `~/.local/bin/fpt install-desktop --remove` (all users: `sudo … --system --remove`); installed as
  a package: `sudo apt remove fpt` (or `dnf remove`, `zypper remove`, `pacman -R fpt-bin`, `snap remove`); otherwise just delete the file
* **Homebrew, winget, Scoop, Chocolatey:** `brew uninstall fpt`, `winget uninstall FleXIT01.Festplatten-Toolkit`,
  `scoop uninstall fpt`, `choco uninstall festplatten-toolkit`
