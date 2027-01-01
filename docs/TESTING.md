# Testers wanted 🧪

🇦🇹 [Deutsche Fassung](TESTEN.md)

fpt is tested automatically, in virtual machines and with simulated drives. What is missing are **real drives**: every
model behaves a little differently. This is where you can help, in a few minutes and without prior knowledge.

## The quick test: 2 minutes, nothing gets erased

1. **Download and start fpt:** [Windows](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) ·
   [Mac](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip) ·
   [Linux](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64). One file, no installation.
   If Windows or macOS shows a warning: [here is what to do](GUIDE.md).
2. Open **Diagnostics** on the left, then **Hardware check (report)**. The language list is at the bottom left.
3. Select your drive. **Do not tick “Also write tests”.**
4. Click **Start** and wait until it is finished.
5. Send the result:
   * **with a GitHub account** (free): click **Submit on GitHub**. The form is already filled in, just submit it.
   * **without a GitHub account:** click **Copy report** and paste the text wherever you read about fpt.

**What happens:** fpt reads the model, firmware, health values (SMART) and the erase methods the drive offers, plus the first
and the last sector. The only thing written is the report, into the folder shown in the window.

**What the report contains:** model, firmware, size, connection, operating system and the test results. The serial number is
shortened. No files, no file names, not your name. You see the text before you send it.

Most helpful: **USB enclosures and adapters, NVMe SSDs, older hard drives, SAS drives** and anything that is not yet on the
[tested hardware](HARDWARE.md) list. “It did not work” is a valuable result, too.

## The full test: for empty drives only

> ⚠️ **This test erases the whole drive, permanently.** Only use a drive that may be wiped. Unplug all other drives you do
> not need beforehand.

This is the most important missing proof: **erasing via the firmware** (ATA Secure Erase, Sanitize, NVMe Format) has so far only
been tested with simulated drives. If you have an old hard drive or SSD to spare:

1. As above, but tick **“Also write tests”**. With the second box ticked, fpt tests every erase method.
2. Type the word shown to confirm.
3. fpt writes test photos to the drive, erases it and then searches for the photos. If it still finds one, the erase was
   ineffective, and the report says so.

Preferably connect the drive **directly via SATA or M.2**: many USB adapters do not pass the erase commands through. Do not
switch off or unplug during the test. A drive may become unusable after a test like this, so only use one you can do without.

## Testing the system repair

Do you have an old computer or a virtual machine on which Linux or Windows **no longer starts**? Boot the fpt live stick and
choose **System does not start** (text menu: item 29). Examining only reads. After the repair:

1. Click **Submit on GitHub**, in the text menu item 29 → 3. The report is already filled in.
2. Restart the computer.
3. Tick **“boots again”** or **“does not boot”** in the report on GitHub. The result then shows up in the
   [list of repaired systems](HARDWARE.md#reparierte-systeme--repaired-systems).

The report contains the system, the computer model, the faults found and what fpt did. No names, no files of yours, no serial numbers.

## Other things you can try

* **Recover deleted photos:** copy a few unimportant photos to a USB stick, delete them and look for them with
  *Recover data*. fpt only reads the stick; recovered files go to another drive.
* **Boot the live stick:** does it boot on your computer, do Wi-Fi and keyboard work? All points (German): [checklist](PRUEFLISTE.md).
* **Read your language:** French, Italian, Spanish, Dutch and Polish have not been reviewed by native speakers yet.

## Something does not work?

In fpt, **Info & help → Report a problem** prepares a report, or open an
[issue](https://github.com/FleXIT01/Festplatten/issues/new/choose). A photo of the screen is often enough. Please report
vulnerabilities [privately](../SECURITY.md).

Thank you! Every report makes fpt more reliable for everyone else.
