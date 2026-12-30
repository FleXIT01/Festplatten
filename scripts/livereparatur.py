#!/usr/bin/env python3
"""Systemreparatur im echten Live-System prüfen (qemu, auch ohne KVM).

Aufruf: scripts/livereparatur.py ISO LAUFWERK.img [--server IP NAME…]

Startet das Live-System, lässt „fpt sysrepair“ das Laufwerk erst untersuchen und dann reparieren. LAUFWERK.img wird
dabei verändert: immer eine Kopie nehmen. --server leitet die genannten Rechnernamen auf einen Paket-Zwischenspeicher
um (10.0.2.2 ist aus der VM gesehen der eigene Rechner). Ob das reparierte System startet, prüft man danach selbst.
"""
import os, re, subprocess, sys, tempfile, time

iso, img = sys.argv[1], sys.argv[2]
server = sys.argv[4:] if len(sys.argv) > 4 and sys.argv[3] == "--server" else []
tmp = tempfile.mkdtemp(prefix="fpt-livereparatur-")
subprocess.run(["xorriso", "-osirrox", "on", "-indev", iso, "-extract", "/boot/vmlinuz", tmp + "/vmlinuz",
                "-extract", "/boot/initrd.img", tmp + "/initrd.img"], check=True, capture_output=True)
log = open(tmp + "/serial.log", "wb")
p = subprocess.Popen(["qemu-system-x86_64", "-cpu", "max", "-m", "2048", "-smp", "2", "-nographic", "-no-reboot",
                      "-kernel", tmp + "/vmlinuz", "-initrd", tmp + "/initrd.img",
                      "-append", "console=tty0 console=ttyS0,115200 initramfs_options=size=90%",
                      "-nic", "user,model=e1000", "-drive", "file=%s,format=raw,if=none,id=d" % img,
                      "-device", "ahci,id=a", "-device", "ide-hd,drive=d,bus=a.0"],
                     stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
os.set_blocking(p.stdout.fileno(), False)
buf = b""


def wait(pat, seconds, since=0):
    global buf
    end = time.time() + seconds
    while time.time() < end:
        d = p.stdout.read()
        if d:
            buf += d
            log.write(d)
            log.flush()
        m = re.search(pat, buf[since:])
        if m:
            return m
        time.sleep(0.3)
    p.kill()
    sys.exit("ABBRUCH: %r nicht innerhalb von %d s (Protokoll: %s)" % (pat, seconds, log.name))


def run(cmd, seconds):
    """Befehl in der Shell; liefert Ausgabe und Exit-Code."""
    mark = len(buf)
    p.stdin.write((cmd + "; echo E-$?-ENDE\n").encode())
    p.stdin.flush()
    m = wait(rb"(?s)(.*?)E-(\d+)-ENDE\s*\r?\n", seconds, mark)
    text = re.sub(r"\x1b\[[0-9;?]*[A-Za-z]", "", m.group(1).decode("utf-8", "replace")).replace("\r", "\n")
    return "\n".join(l for l in text.splitlines() if l.strip() and "Herunterladen" not in l), int(m.group(2))


try:
    wait(rb"Auswahl: ", 900)
    time.sleep(2)
    p.stdin.write(b"0\n")
    p.stdin.flush()
    time.sleep(5)
    run("until [ -e /tmp/.module-fertig ]; do sleep 1; done", 600)
    if server:
        run("echo '%s' >> /etc/hosts" % " ".join(server), 60)
    print(run("ip -4 addr show | grep inet; fpt disks", 120)[0])
    out, code = run("fpt --no-color sysrepair", 900)
    print("=== UNTERSUCHT: Exit %d\n%s" % (code, out))
    out, code = run("fpt --no-color --yes sysrepair --apply", 3000)
    print("=== REPARIERT: Exit %d\n%s" % (code, out))
    ok = code == 0
    out, code = run("fpt --no-color sysrepair; sync", 900)
    print("=== NOCHMALS UNTERSUCHT: Exit %d\n%s" % (code, out))
    p.stdin.write(b"poweroff\n")
    p.stdin.flush()
    try:
        p.wait(timeout=120)
    except subprocess.TimeoutExpired:
        print("Das Live-System hat sich nicht ausgeschaltet")
finally:
    p.kill()
print("Protokoll: " + log.name)
sys.exit(0 if ok else 1)
