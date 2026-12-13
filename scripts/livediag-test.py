#!/usr/bin/env python3
"""Menüpunkt 26 „Diagnose speichern“ im Live-System prüfen (qemu, ohne KVM möglich, einige Minuten).

Aufruf: scripts/livediag-test.py LIVE.iso FPT-PROGRAMM

Das Live-System aus LIVE.iso läuft mit dem angegebenen fpt-Programm (statisch gebaut, ersetzt /bin/fpt);
als zweiter USB-Stick steckt ein leerer FAT32-Stick. Im Menü wird Punkt 26 gewählt und der Stick
angegeben. Geprüft wird:
  1. fpt meldet „Diagnose gespeichert“ und dass der Stick ausgehängt ist.
  2. Auf dem Stick liegt fpt-diagnose-*.zip mit Zusammenfassung, Netzwerk, Hardware und Kernel-Meldungen;
     die Zusammenfassung nennt das Live-System, die Netzwerkkarte samt Treiber und die Hardware-Liste die
     Kennung des USB-Sticks.
  3. Der Melde-Schlüssel aus den Startparametern steht nirgends im Paket.
"""
import io, os, re, subprocess, sys, tempfile, time, zipfile

iso, exe = (os.path.abspath(a) for a in sys.argv[1:3])
tmp = tempfile.mkdtemp(prefix="fpt-livediag-")
log = open(os.path.join(tmp, "serial.log"), "wb")
subprocess.run(["xorriso", "-osirrox", "on", "-indev", iso, "-extract", "/boot/vmlinuz", tmp + "/vmlinuz",
                "-extract", "/boot/initrd.img", tmp + "/initrd.img"], check=True, capture_output=True)
ov = os.path.join(tmp, "ov")
os.makedirs(ov + "/bin")
subprocess.run(["cp", exe, ov + "/bin/fpt"], check=True)
os.chmod(ov + "/bin/fpt", 0o755)
cp = subprocess.run("cd %s && find . | cpio -o -H newc --quiet" % ov, shell=True, capture_output=True, check=True).stdout
with open(tmp + "/initrd.img", "ab") as f:
    f.write(b"\0" * ((4 - f.tell() % 4) % 4) + cp)

stick = os.path.join(tmp, "stick.img")
subprocess.run(["truncate", "-s", "64M", stick], check=True)
subprocess.run(["mkfs.vfat", "-F", "32", "-n", "DIAG", stick], check=True, capture_output=True)

SECRET = "GEHEIM-melde-7f3a"
p = subprocess.Popen(["qemu-system-x86_64", "-m", "2048", "-smp", "2", "-nographic", "-no-reboot",
                      "-kernel", tmp + "/vmlinuz", "-initrd", tmp + "/initrd.img",
                      "-append", "console=tty0 console=ttyS0,115200 fpt.report_token=" + SECRET,
                      "-nic", "user,model=e1000",
                      "-device", "qemu-xhci", "-drive", "if=none,id=u,format=raw,file=" + stick,
                      "-device", "usb-storage,drive=u,serial=DIAGSTICK"],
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
time.sleep(15)  # DHCP und Nachladen der Treiber
mark = len(buf)
send("26\n")
wait(rb"USB-Stick f\xc3\xbcr die Diagnose", 60, mark)
time.sleep(1)
send("/dev/sda\n")
m = wait(rb"(Diagnose gespeichert[^\r\n]*|\xe2\x9c\x96[^\r\n]*)", 180, mark)
out = buf[mark:].decode("utf-8", "replace")
if "Diagnose gespeichert" not in m.group(1).decode("utf-8", "replace"):
    fails.append("Speichern fehlgeschlagen: " + m.group(1).decode("utf-8", "replace"))
elif "ausgehängt" not in out:
    fails.append("keine Meldung, dass der Stick ausgehängt ist")
time.sleep(2)
send("\n")
wait(rb"Auswahl:", 60, mark)
send("a\n")
time.sleep(1)
send("j\n")
try:
    p.wait(120)
except subprocess.TimeoutExpired:
    p.kill()

if not fails:
    names = subprocess.run(["mdir", "-b", "-i", stick, "::"], capture_output=True, text=True).stdout.split()
    zips = [n for n in names if re.search(r"fpt-diagnose-.*\.zip$", n, re.I)]
    if len(zips) != 1:
        fails.append("keine (eindeutige) Diagnose-Datei auf dem Stick: %r" % names)
    else:
        data = subprocess.run(["mcopy", "-i", stick, zips[0], "-"], capture_output=True, check=True).stdout
        z = zipfile.ZipFile(io.BytesIO(data))
        files = {n: z.read(n).decode("utf-8", "replace") for n in z.namelist()}
        for need in ["zusammenfassung.txt", "netzwerk.txt", "hardware.txt", "kernel.txt", "laufwerke.txt"]:
            if need not in files:
                fails.append(need + " fehlt")
        s = files.get("zusammenfassung.txt", "")
        if "fpt-Live-System" not in s:
            fails.append("Zusammenfassung nennt das Live-System nicht")
        if not re.search(r"Treiber e1000", s):
            fails.append("Netzwerkkarte samt Treiber fehlt in der Zusammenfassung:\n" + s)
        if not re.search(r"46f4:0001", files.get("hardware.txt", "")):  # QEMU-USB-Stick
            fails.append("USB-Stick fehlt in hardware.txt")
        if "Kernel-Meldungen" not in files.get("kernel.txt", ""):
            fails.append("keine Kernel-Meldungen")
        for n, c in files.items():
            if SECRET in c:
                fails.append("Melde-Schlüssel steht in " + n)
        if not fails:
            print("Paket:", zips[0], "–", ", ".join("%s (%d B)" % (n, len(c)) for n, c in sorted(files.items())))
            print(s)

if fails:
    print("FEHLER:\n  " + "\n  ".join(fails) + "\n(Protokoll: %s)" % log.name)
    sys.exit(1)
print("Diagnose im Live-System: auf USB-Stick gespeichert, Stick ausgehängt, Inhalt vollständig, keine Geheimnisse")
