#!/usr/bin/env python3
"""„fpt usb update“ im Live-System selbst prüfen (qemu, ohne KVM möglich, dauert einige Minuten).

Aufruf: scripts/liveupdate-test.py ALT.iso NEU.iso

Das Live-System (aus NEU.iso) läuft im Arbeitsspeicher; als USB-Stick steckt ein fpt-Live-Stick mit
ALT.iso und Daten hinter dem ISO-Bereich. Im Live-System wird „fpt usb update --iso …“ ohne
Laufwerksangabe aufgerufen. Geprüft wird:
  1. Der eigene Startstick wird gefunden und trotz Schutz des Startmediums aktualisiert.
  2. Danach ist der Stick bitgleich mit NEU.iso, der Bereich dahinter ist unverändert.
  3. Löschen des Sticks bleibt im Live-System gesperrt.
"""
import os, re, subprocess, sys, tempfile, time

old, new = (os.path.abspath(a) for a in sys.argv[1:3])
tmp = tempfile.mkdtemp(prefix="fpt-liveupdate-")
log = open(os.path.join(tmp, "serial.log"), "wb")
subprocess.run(["xorriso", "-osirrox", "on", "-indev", new, "-extract", "/boot/vmlinuz", tmp + "/vmlinuz",
                "-extract", "/boot/initrd.img", tmp + "/initrd.img"], check=True, capture_output=True)
# NEU.iso als Datei ins Live-System legen (angehängtes, unkomprimiertes cpio ergänzt das initrd)
ov = os.path.join(tmp, "ov")
os.makedirs(ov + "/root")
os.link(new, ov + "/root/neu.iso") if os.stat(new).st_dev == os.stat(ov).st_dev else subprocess.run(["cp", new, ov + "/root/neu.iso"], check=True)
cp = subprocess.run("cd %s && find . | cpio -o -H newc --quiet" % ov, shell=True, capture_output=True, check=True).stdout
with open(tmp + "/initrd.img", "ab") as f:
    f.write(b"\0" * ((4 - f.tell() % 4) % 4) + cp)

stick = os.path.join(tmp, "stick.img")
oldb, newb = open(old, "rb").read(), open(new, "rb").read()
tail = b"DATEN-HINTER-DEM-ISO " * 50000
size = max(len(oldb), len(newb)) + len(tail) + (1 << 20)
with open(stick, "wb") as f:
    f.write(oldb)
    f.truncate(size)
    f.seek(size - len(tail))
    f.write(tail)

p = subprocess.Popen(["qemu-system-x86_64", "-m", "2048", "-smp", "2", "-nographic", "-no-reboot",
                      "-kernel", tmp + "/vmlinuz", "-initrd", tmp + "/initrd.img",
                      "-append", "console=tty0 console=ttyS0,115200", "-nic", "none",
                      "-device", "qemu-xhci", "-drive", "if=none,id=u,format=raw,file=" + stick,
                      "-device", "usb-storage,drive=u"],
                     stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
os.set_blocking(p.stdout.fileno(), False)
buf = b""


def wait(pat, t, since=0):
    global buf
    end = time.time() + t
    while time.time() < end:
        d = p.stdout.read()
        if d:
            buf += d
            log.write(d); log.flush()
        else:
            time.sleep(0.2)
        m = re.search(pat, buf[since:])
        if m:
            return m
    p.kill()
    sys.exit("ABBRUCH: %r nicht innerhalb von %d s (Protokoll: %s)" % (pat, t, log.name))


def send(s):
    p.stdin.write(s.encode()); p.stdin.flush()


fails = []
wait(rb"Auswahl:", 600)
send("0\n")
time.sleep(3)
mark = len(buf)
send("fpt --yes wipe /dev/sda --method zero; echo WIPE-RC=$?\n")
m = wait(rb"WIPE-RC=(\d+)", 120, mark)
if m.group(1) == b"0" or b"fpt-Live-Medium" not in buf[mark:]:
    fails.append("Löschen des eigenen Startsticks war nicht gesperrt")
mark = len(buf)
send("fpt --yes usb update --iso /root/neu.iso; echo UPD-RC=$?\n")
m = wait(rb"UPD-RC=(\d+)", 900, mark)
out = buf[mark:].decode("utf-8", "replace")
if m.group(1) != b"0":
    fails.append("usb update: Exit " + m.group(1).decode())
for want in ["fpt-Live-Stick gefunden", "Verifikation erfolgreich", "nächsten Start"]:
    if want not in out:
        fails.append("fehlt in der Ausgabe: " + want)
send("sync; poweroff -f\n")
time.sleep(5)
p.kill()
got = open(stick, "rb").read()
if got[:len(newb)] != newb:
    fails.append("Stick entspricht nicht NEU.iso")
if got[size - len(tail):] != tail:
    fails.append("Bereich hinter dem ISO wurde verändert")
print(re.sub(r"\x1b\[[0-9;]*[A-Za-z]|[^\n]*\r(?!\n)", "", out)[-1500:])
if fails:
    print("FEHLER:\n  " + "\n  ".join(fails) + "\nProtokoll: " + log.name)
    sys.exit(1)
print("Aktualisieren im Live-System bestanden (Stick: %s)" % stick)
