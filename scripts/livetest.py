#!/usr/bin/env python3
"""Live-System in einer VM prüfen (qemu, ohne KVM möglich, dauert dann einige Minuten).

Aufruf: scripts/livetest.py [dist/fpt-live.iso]

Nachgestellt wird der Fall vom Handy: Fernbedienung (fpt.remote=1) startet OHNE Netz, die
Netzwerkkarte wird erst danach eingesteckt.
  1. Ohne Netz: Hinweis statt QR-Code, keinesfalls 127.0.0.1 (am Handy wäre das das Handy selbst).
  2. Karte einstecken: Die Netzwerkadresse erscheint von selbst, die Oberfläche ist darüber erreichbar.
  3. Shell: Treiber ipheth geladen, usbmuxd (iPhone-Kopplung) läuft und ist bereit.
"""
import json, os, re, shutil, socket, ssl, subprocess, sys, tempfile, time, urllib.request

iso = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else "dist/fpt-live.iso")
tmp = tempfile.mkdtemp(prefix="fpt-livetest-")
log = open(os.path.join(tmp, "serial.log"), "wb")
subprocess.run(["xorriso", "-osirrox", "on", "-indev", iso, "-extract", "/boot/vmlinuz", tmp + "/vmlinuz",
                "-extract", "/boot/initrd.img", tmp + "/initrd.img"], check=True, capture_output=True)
qmp_path = os.path.join(tmp, "qmp.sock")
port = 18444
p = subprocess.Popen(["qemu-system-x86_64", "-m", "1024", "-smp", "2", "-nographic", "-no-reboot",
                      "-kernel", tmp + "/vmlinuz", "-initrd", tmp + "/initrd.img",
                      # Bildschirm zuerst, seriell zuletzt: /dev/console (Menü, Fernbedienung) liegt auf ttyS0
                      "-append", "console=tty0 console=ttyS0,115200 fpt.remote=1",
                      "-nic", "none", "-qmp", "unix:" + qmp_path + ",server,nowait"],
                     stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
os.set_blocking(p.stdout.fileno(), False)
buf = b""
fails = []


def pump(t):
    global buf
    end = time.time() + t
    while time.time() < end:
        d = p.stdout.read()
        if d:
            buf += d
            log.write(d); log.flush()
        else:
            time.sleep(0.2)


def wait(pat, t, since=0):
    end = time.time() + t
    while time.time() < end:
        pump(0.5)
        m = re.search(pat, buf[since:])
        if m:
            return m
    p.kill()
    sys.exit("ABBRUCH: %r nicht innerhalb von %d s (Protokoll: %s)" % (pat, t, log.name))


def send(s):
    p.stdin.write(s.encode()); p.stdin.flush()


def check(cond, good, bad):
    print(("OK      " if cond else "FEHLER  ") + (good if cond else bad))
    if not cond:
        fails.append(bad)


try:
    wait(rb"Warte auf Netzwerk", 900)
    mark = len(buf)
    wait(rb"QR-Code erscheint dann hier von selbst|https://\S+:8444", 240, mark)
    seg = buf[mark:]
    check(b"127.0.0.1" not in seg and b"von selbst" in seg, "ohne Netz: Hinweis statt QR-Code, kein 127.0.0.1",
          "ohne Netz wurde 127.0.0.1 bzw. kein Hinweis angezeigt")
    check(b"Vertrauen" in seg, "Hinweis nennt das iPhone (Persönlicher Hotspot, Vertrauen)", "iPhone-Hinweis fehlt")

    # Netzwerkkarte erst jetzt einstecken (wie ein später angestecktes Kabel oder Handy)
    q = socket.socket(socket.AF_UNIX); q.connect(qmp_path)
    qf = q.makefile("rw"); qf.readline()
    for c in [{"execute": "qmp_capabilities"},
              {"execute": "netdev_add", "arguments": {"type": "user", "id": "n1",
                                                      "hostfwd": [{"str": "tcp:127.0.0.1:%d-:8444" % port}]}},
              {"execute": "device_add", "arguments": {"driver": "e1000", "netdev": "n1", "id": "nic1"}}]:
        qf.write(json.dumps(c) + "\n"); qf.flush()
        r = json.loads(qf.readline())
        if "error" in r:
            sys.exit("QMP %s: %s" % (c["execute"], r["error"]))
    t0 = time.time()
    m = wait(rb"https://10\.0\.2\.15:8444/\S*", 240, mark)
    url = re.sub(r"\x1b\[[0-9;]*m", "", m.group(0).decode())
    check(True, "Adresse erschien %.0f s nach dem Einstecken von selbst" % (time.time() - t0), "")
    ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
    try:
        req = urllib.request.Request(url.replace("10.0.2.15:8444", "127.0.0.1:%d" % port),
                                     headers={"Host": "10.0.2.15:8444"})
        r = urllib.request.urlopen(req, context=ctx, timeout=120)
        body = r.read()
        check(r.status == 200 and b"<html" in body.lower(), "Oberfläche über die neue Adresse geladen (%d Bytes)" % len(body),
              "Oberfläche lieferte keine Seite")
    except Exception as e:
        check(False, "", "Oberfläche über die neue Adresse nicht erreichbar: %s" % e)

    # Fernbedienung beenden → Menü → Shell; dort iPhone-Bausteine prüfen
    send("\x03")
    wait(rb"Auswahl: ", 120, mark)
    time.sleep(2)
    send("0\n")
    time.sleep(5)
    send("echo M1; grep -c '^ipheth ' /proc/modules; pidof usbmuxd >/dev/null && echo LAEUFT; "
         "grep -c 'Initialization complete' /tmp/usbmuxd.log; echo M2\n")
    m = wait(rb"(?s)M1\s*\r?\n(.*?)M2", 120, mark)
    out = m.group(1).decode(errors="replace")
    lines = [l.strip() for l in out.splitlines() if l.strip()]
    check(len(lines) >= 1 and lines[0] == "1", "Treiber ipheth (iPhone-Tethering) geladen", "ipheth nicht geladen: %r" % out)
    check("LAEUFT" in out, "usbmuxd läuft", "usbmuxd läuft nicht: %r" % out)
    check(len(lines) >= 1 and lines[-1] == "1", "usbmuxd bereit (Initialization complete)", "usbmuxd nicht bereit: %r" % out)
finally:
    p.kill()

if fails:
    print("FEHLGESCHLAGEN (%d) – Protokoll: %s" % (len(fails), log.name))
    sys.exit(1)
shutil.rmtree(tmp, ignore_errors=True)
print("Live-System in der VM: alles in Ordnung")
