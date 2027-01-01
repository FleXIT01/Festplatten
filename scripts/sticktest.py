#!/usr/bin/env python3
"""Bereich FPT-DATEN am Live-Stick prüfen (qemu, ohne KVM einige Minuten).

Aufruf: scripts/sticktest.py STICK.img

STICK.img ist ein Abbild eines mit fpt geschriebenen Live-Sticks (mindestens 2 GB). Der Test
  1. startet Kernel und Live-System von diesem Stick (mit Ausgabe auf die serielle Schnittstelle),
  2. erledigt dort einen Auftrag (Laufwerks-Check einer leeren Platte) und schaltet aus,
  3. liest den Stick wie ein zweiter Rechner: Bericht und Nachweis müssen im Bereich FPT-DATEN liegen,
     das Dateisystem muss in Ordnung sein und im Bericht darf keine Seriennummer stehen.
"""
import glob, json, os, re, subprocess, sys, tempfile, time

START = 1 << 30
SERIAL = "GEHEIM4711X"
stick = os.path.abspath(sys.argv[1])
tmp = tempfile.mkdtemp(prefix="fpt-sticktest-")
platte = os.path.join(tmp, "platte.img")
with open(platte, "wb") as f:
    f.truncate(64 << 20)

subprocess.run(["xorriso", "-osirrox", "on", "-indev", stick, "-extract", "/boot/vmlinuz", tmp + "/vmlinuz",
                "-extract", "/boot/initrd.img", tmp + "/initrd.img"], check=True, capture_output=True)
cmd = ["qemu-system-x86_64", "-kernel", tmp + "/vmlinuz", "-initrd", tmp + "/initrd.img",
       "-append", "console=tty0 console=ttyS0,115200 initramfs_options=size=90%", "-m", "1536", "-smp", "2", "-display", "none", "-no-reboot", "-nic", "none",
       "-serial", "stdio", "-monitor", "none", "-device", "qemu-xhci,id=xhci",
       "-drive", "if=none,id=stick,file=%s,format=raw" % stick,
       "-device", "usb-storage,bus=xhci.0,drive=stick,removable=on",
       "-drive", "if=none,id=platte,file=%s,format=raw" % platte,
       "-device", "ide-hd,drive=platte,serial=" + SERIAL]
p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
os.set_blocking(p.stdout.fileno(), False)
log = open(os.path.join(tmp, "serial.log"), "wb")
buf = b""
fails = 0


def wait(pat, t, since=0):
    global buf
    end = time.time() + t
    while time.time() < end:
        d = p.stdout.read()
        if d:
            buf += d
            log.write(d)
            log.flush()
        m = re.search(pat, buf[since:])
        if m:
            return m
        if p.poll() is not None:
            break
        time.sleep(0.2)
    p.kill()
    sys.exit("ABBRUCH: %r kam nicht (Protokoll: %s)\n%s" % (pat, log.name, buf[-1500:].decode("utf-8", "replace")))


def send(s):
    p.stdin.write(s.encode())
    p.stdin.flush()


def check(cond, good, bad):
    global fails
    print(("OK      " if cond else "FEHLER  ") + (good if cond else bad), flush=True)
    fails += not cond


wait(rb"Auswahl: ", 1200)
time.sleep(2)
send("0\n")
time.sleep(4)
send("D=; for d in /sys/block/sd*; do [ $(cat $d/size) = 131072 ] && D=/dev/${d##*/}; done; "
     "fpt --yes check $D; echo C-$((0+1))ENDE\n")
m = wait(rb"(?s)(.*)C-1ENDE\s*\r?\n", 900)
check("Auf dem fpt-Stick gesichert" in m.group(1).decode("utf-8", "replace"), "fpt meldet: am Stick gesichert",
      "keine Meldung über das Sichern: %s" % m.group(1)[-900:].decode("utf-8", "replace"))
n = len(buf)
send("grep -c ' vfat ' /proc/mounts; sync; echo F-$((0+1))ENDE; poweroff -f\n")
m = wait(rb"(?s)(\d+)\s*\r?\nF-1ENDE", 60, n)
check(m.group(1) == b"0", "der Stick bleibt nicht eingehängt", "der Stick ist noch eingehängt")
try:
    p.wait(60)
except subprocess.TimeoutExpired:
    p.kill()

# ab hier wie ein zweiter Rechner
env = dict(os.environ, MTOOLS_SKIP_CHECK="1")
area = "%s@@%d" % (stick, START)
loop = subprocess.run(["losetup", "-f", "--show", "-r", "-o", str(START), stick], capture_output=True, text=True, check=True).stdout.strip()
try:
    r = subprocess.run(["fsck.fat", "-n", loop], capture_output=True, text=True)
    check(r.returncode == 0, "Dateisystem in Ordnung (fsck.fat)", "fsck.fat: " + r.stdout + r.stderr)
finally:
    subprocess.run(["losetup", "-d", loop])
out = os.path.join(tmp, "daten")
os.makedirs(out)
subprocess.run(["mcopy", "-s", "-n", "-i", area, "::/", out], env=env, capture_output=True)
files = [f for f in glob.glob(out + "/**/*", recursive=True) if os.path.isfile(f)]
print("INFO    Am Stick: " + ", ".join(sorted(os.path.relpath(f, out) for f in files)))
rep = [f for f in files if "/fpt-Berichte/fpt-auftrag-" in f]
pdf = [f for f in files if "/fpt-Nachweise/" in f and f.endswith(".pdf")]
check(len(rep) == 1, "Bericht am Stick", "%d Berichte am Stick" % len(rep))
check(len(pdf) == 1, "Nachweis als PDF am Stick", "%d Nachweise am Stick" % len(pdf))
if rep:
    text = open(rep[0], encoding="utf-8").read()
    json.loads(text)
    check(SERIAL not in text, "keine Seriennummer im Bericht", "Seriennummer im Bericht")
if pdf:
    txt = open(pdf[0][:-4] + ".txt", encoding="utf-8").read()
    check(SERIAL in txt, "Seriennummer steht im Nachweis", "Seriennummer fehlt im Nachweis")
print("Protokoll: " + log.name)
sys.exit(1 if fails else 0)
