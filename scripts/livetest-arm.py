#!/usr/bin/env python3
"""ARM-Live-Stick in der Nachbildung prüfen (qemu-system-aarch64, dauert einige Minuten).

Aufruf: scripts/livetest-arm.py [dist/fpt-live-arm64.iso]

  1. ARM-PC: Das Abbild hängt wie ein USB-Stick an einem Rechner mit UEFI. Im Startmenü wird „Fernbedienung“ gewählt;
     danach muss die Oberfläche über das Netz antworten. Das beweist die ganze Kette: UEFI, shim, GRUB, Kernel, initrd, fpt.
  2. Raspberry Pi 3: Start mit genau den Dateien der Startpartition bis zum Menü, dann Befehle in der Shell. Die Firmware
     (start.elf) kann QEMU nicht ausführen; geprüft wird, ob alles da ist, was sie laut config.txt lädt.
  3. Das Medium bleibt unverändert und wird als Stick für ARM erkannt.
"""
import hashlib, os, re, ssl, subprocess, sys, tempfile, threading, time, urllib.error, urllib.request

iso = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else "dist/fpt-live-arm64.iso")
tmp = tempfile.mkdtemp(prefix="fpt-livetest-arm-")
fails = []


def check(ok, text):
    print(("OK      " if ok else "FEHLER  ") + text, flush=True)
    if not ok:
        fails.append(text)


class VM:
    def __init__(self, name, args):
        self.log = os.path.join(tmp, name + ".log")
        self.p = subprocess.Popen(["qemu-system-aarch64", "-nographic", "-no-reboot"] + args, stdin=subprocess.PIPE,
                                  stdout=open(self.log, "wb"), stderr=subprocess.STDOUT)

    def text(self):
        return re.sub(rb"\x1b\[[0-9;?]*[A-Za-z]", b"", open(self.log, "rb").read()).decode("utf-8", "replace")

    def wait(self, pat, t, since=0):
        end = time.time() + t
        while time.time() < end and self.p.poll() is None:
            m = re.search(pat, self.text()[since:])
            if m:
                return m
            time.sleep(1)
        return None

    def send(self, s):
        self.p.stdin.write(s.encode()); self.p.stdin.flush()

    def run(self, cmd, t=120):
        n = len(self.text())
        self.send(cmd + "; echo FER''TIG\n")
        self.wait(r"FERTIG", t, n)
        return self.text()[n:]

    def end(self):
        self.p.kill(); self.p.wait()


def digest():
    h = hashlib.sha256()
    with open(iso, "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""):
            h.update(b)
    return h.hexdigest()


def pc():
    fw = next((f for f in ["/usr/share/AAVMF/AAVMF_CODE.fd", "/usr/share/qemu-efi-aarch64/QEMU_EFI.fd"] if os.path.exists(f)), None)
    if not fw:
        check(False, "ARM-PC: Firmware fehlt (Paket qemu-efi-aarch64)")
        return
    port = 18544
    vm = VM("pc", ["-M", "virt", "-rtc", "base=2001-02-03T04:05:06", "-cpu", "cortex-a72", "-m", "1536", "-smp", "2", "-bios" if "QEMU_EFI" in fw else "-drive",
                   fw if "QEMU_EFI" in fw else "if=pflash,format=raw,readonly=on,file=" + fw,
                   "-device", "qemu-xhci", "-drive", "if=none,id=s,format=raw,snapshot=on,file=" + iso, "-device", "usb-storage,drive=s,removable=on",
                   "-nic", "user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:%d-:8444" % port])
    t0 = time.time()
    ok = vm.wait(r"Festplatten-Toolkit \(fpt\) Live", 300)
    check(ok, "ARM-PC: UEFI startet das Startmenü vom Stick (%d s)" % (time.time() - t0))
    if ok:
        vm.send("\x1b[B\x1b[B\r")
        ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
        got, year = "", ""

        def ask():
            rq = urllib.request.Request("https://127.0.0.1:%d/" % port, headers={"Host": "10.0.2.15:8444"})
            try:
                a = urllib.request.urlopen(rq, context=ctx, timeout=10)
            except urllib.error.HTTPError as e:
                a = e
            return a.read().decode("utf-8", "replace") or str(a), (a.headers.get("Date") or "")[12:16]

        while time.time() - t0 < 900 and not got and vm.p.poll() is None:
            try:
                got, year = ask()
            except Exception:
                time.sleep(3)
        check("fpt" in got.lower() or "festplatten" in got.lower(), "ARM-PC: Die Oberfläche antwortet über das Netz (%d s)" % (time.time() - t0))
        # Der Rechner startet mit einer Uhr von 2001, so wie ein Raspberry Pi ohne Uhr mit 1970.
        end = time.time() + 180
        while got and year < "2026" and time.time() < end and vm.p.poll() is None:
            time.sleep(5)
            try:
                year = ask()[1]
            except Exception:
                pass
        check(year >= "2026", "ARM-PC: Die falsche Uhr wird nach dem Internet gestellt (%s)" % year)
    vm.end()


def cd():
    """Als CD, so wie in einer virtuellen Maschine."""
    fw = "/usr/share/AAVMF/AAVMF_CODE.fd"
    if not os.path.exists(fw):
        return
    vm = VM("cd", ["-M", "virt", "-cpu", "cortex-a72", "-m", "1024", "-drive", "if=pflash,format=raw,readonly=on,file=" + fw,
                   "-device", "virtio-scsi-pci", "-drive", "if=none,id=c,media=cdrom,readonly=on,format=raw,file=" + iso, "-device", "scsi-cd,drive=c", "-nic", "none"])
    check(vm.wait(r"Festplatten-Toolkit \(fpt\) Live", 300), "ARM-PC: startet auch von CD")
    vm.end()


def pi():
    off = None
    with open(iso, "rb") as f:
        mbr = f.read(512)
    e = mbr[446:462]
    check(mbr[510:] == b"\x55\xaa" and e[4] == 0x0C, "Raspberry Pi: erste Partition ist FAT32 in einer MBR-Tabelle")
    off = int.from_bytes(e[8:12], "little") * 512
    img = "%s@@%d" % (iso, off)
    d = os.path.join(tmp, "pi"); os.mkdir(d)
    names = subprocess.run(["mdir", "-b", "-i", img, "::/"], capture_output=True, text=True).stdout
    need = ["config.txt", "cmdline.txt", "kernel8.img", "initramfs8", "bootcode.bin", "start.elf", "fixup.dat", "start4.elf", "fixup4.dat",
            "bcm2710-rpi-3-b.dtb", "bcm2711-rpi-4-b.dtb", "bcm2712-rpi-5-b.dtb", "overlays"]
    missing = [n for n in need if not re.search(r"::/%s/?$" % re.escape(n), names, re.M)]
    check(not missing, "Raspberry Pi: Startpartition vollständig" + (", es fehlt: " + ", ".join(missing) if missing else ""))
    for n in ["kernel8.img", "initramfs8", "bcm2710-rpi-3-b.dtb", "cmdline.txt"]:
        subprocess.run(["mcopy", "-n", "-i", img, "::" + n, d + "/"], check=True)
    # Am Pi 3 gehört dieser Anschluss dem Bluetooth, dann gibt es dort keine Eingabe. Nur für den Test: Bluetooth weg.
    subprocess.run(["fdtput", "-r", d + "/bcm2710-rpi-3-b.dtb", "/soc/serial@7e201000/bluetooth"], check=True)
    cmd = re.sub(r"console=\S+", "", open(d + "/cmdline.txt").read()).strip()
    sd = os.path.join(tmp, "sd.img")
    open(sd, "wb").truncate(512 << 20)
    # Der Zeitgeber (Watchdog) ist in QEMU falsch nachgebildet und startet den Rechner beim ersten Zugriff neu.
    vm = VM("pi", ["-M", "raspi3b", "-kernel", d + "/kernel8.img", "-initrd", d + "/initramfs8", "-dtb", d + "/bcm2710-rpi-3-b.dtb",
                   "-drive", "if=sd,format=raw,file=" + sd, "-append", cmd + " console=tty1 console=ttyAMA1,115200 initcall_blacklist=bcm2835_wdt_driver_init"])
    t0 = time.time()
    ok = vm.wait(r"Live-System", 900) and vm.wait(r"Auswahl: ", 300)
    check(ok, "Raspberry Pi: Live-System mit Menü erreicht (%d s)" % (time.time() - t0))
    if ok:
        time.sleep(3)
        vm.send("0\n"); vm.wait(r"Shell \(zurück", 60); time.sleep(3)
        out = vm.run("uname -rm; fpt version; fpt list; ls /lib/modules | wc -l")
        check("aarch64" in out and "linux/arm64" in out, "Raspberry Pi: fpt läuft als ARM-Programm")
        check("mmcblk0" in out, "Raspberry Pi: fpt sieht die SD-Karte")
        out = vm.run("for p in wpa_cli iw e2fsck ntfsresize xfs_repair btrfs fsck.fat dmsetup usbmuxd mkswap; do $p --version >/tmp/o 2>&1 || $p -v >/tmp/o 2>&1; grep -q 'not found\\|error while loading\\|No such file' /tmp/o && echo KAPUTT-$p; done")
        bad = re.findall(r"KAPUTT-([a-z0-9_.]+)", out)
        check(not bad and "FERTIG" in out, "Raspberry Pi: alle Werkzeuge starten" + (", kaputt: " + " ".join(bad) if bad else ""))
    vm.end()


before = digest()
ts = [threading.Thread(target=pc), threading.Thread(target=pi), threading.Thread(target=cd)]
[t.start() for t in ts]; [t.join() for t in ts]
check(digest() == before, "Das Abbild ist unverändert")
print("Protokolle:", tmp)
sys.exit(1 if fails else 0)
