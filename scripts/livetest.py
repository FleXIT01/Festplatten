#!/usr/bin/env python3
"""Live-System in einer VM prüfen (qemu, ohne KVM möglich, dauert dann einige Minuten).

Aufruf: scripts/livetest.py [dist/fpt-live.iso]

Nachgestellt wird der Fall vom Handy: Fernbedienung (fpt.remote=1) startet OHNE Netz, die
Netzwerkkarte wird erst danach eingesteckt.
  1. Ohne Netz: Hinweis statt QR-Code, keinesfalls 127.0.0.1 (am Handy wäre das das Handy selbst).
  2. Karte einstecken: Die Netzwerkadresse erscheint von selbst, die Oberfläche ist darüber erreichbar.
  3. Shell: Treiber ipheth geladen, usbmuxd (iPhone-Kopplung) läuft und ist bereit.
  4. WLAN: simuliertes Funknetz (mac80211_hwsim + hostapd, WPA2) – „fpt netz wlan“ verbindet sich
     und bekommt per DHCP eine Adresse.
  5. „reboot“ in der Shell startet den Rechner wirklich neu.
Zusätzlich wird die Startzeit bis zum Hinweis gemessen.
"""
import json, os, re, shutil, socket, ssl, subprocess, sys, tempfile, time, urllib.request

iso = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else "dist/fpt-live.iso")
tmp = tempfile.mkdtemp(prefix="fpt-livetest-")
log = open(os.path.join(tmp, "serial.log"), "wb")
subprocess.run(["xorriso", "-osirrox", "on", "-indev", iso, "-extract", "/boot/vmlinuz", tmp + "/vmlinuz",
                "-extract", "/boot/initrd.img", tmp + "/initrd.img"], check=True, capture_output=True)


def wlan_overlay():
    """Zusatz-initrd nur für den Test: WLAN-Simulator (Kernelmodul) und Zugangspunkt (hostapd)."""
    kv = re.search(rb"Linux version (\S+)", open(tmp + "/vmlinuz", "rb").read())
    if not kv:
        kv = re.search(rb"(\d+\.\d+\.\d+-\d+-generic)", open(tmp + "/vmlinuz", "rb").read())
    kv = kv.group(1).decode()
    w = os.path.join(tmp, "wl"); ov = os.path.join(tmp, "ov")
    os.makedirs(w); os.makedirs(ov + "/lib/modules"); os.makedirs(ov + "/etc"); os.makedirs(ov + "/bin")
    for pkg in ["linux-modules-" + kv, "linux-modules-extra-" + kv, "hostapd", "libnl-3-200", "libnl-genl-3-200",
                "libnl-route-3-200", "libssl3t64"]:
        subprocess.run(["apt-get", "download", pkg], cwd=w, capture_output=True)
    for d in os.listdir(w):
        if d.endswith(".deb"):
            subprocess.run(["dpkg-deb", "-x", os.path.join(w, d), w + "/root"], check=True)
    ko = subprocess.run(["find", w + "/root", "-name", "mac80211_hwsim.ko*"], capture_output=True, text=True).stdout.split()
    if not ko:
        return None
    dst = ov + "/lib/modules/mac80211_hwsim.ko"
    if ko[0].endswith(".zst"):
        subprocess.run(["zstd", "-q", "-d", ko[0], "-o", dst], check=True)
    else:
        shutil.copy(ko[0], dst)
    hb = w + "/root/usr/sbin/hostapd"
    shutil.copy(hb, ov + "/bin/hostapd")
    libdirs = w + "/root/usr/lib/x86_64-linux-gnu:" + w + "/root/lib/x86_64-linux-gnu"
    out = subprocess.run(["ldd", hb], capture_output=True, text=True, env=dict(os.environ, LD_LIBRARY_PATH=libdirs)).stdout
    os.makedirs(ov + "/lib/x86_64-linux-gnu")
    for l in re.findall(r"=> (/\S+)", out):
        if not re.match(r"(libc|libm|libpthread|libdl|ld-linux)[.-]", os.path.basename(l)):  # glibc hat das initrd schon
            shutil.copy(l, ov + "/lib/x86_64-linux-gnu/")
    open(ov + "/etc/hostapd-test.conf", "w").write(
        "interface=wlan1\ndriver=nl80211\nssid=fpt Test\nhw_mode=g\nchannel=6\nwpa=2\n"
        "wpa_passphrase=geheim123\nwpa_key_mgmt=WPA-PSK\nrsn_pairwise=CCMP\n")
    open(ov + "/etc/udhcpd-test.conf", "w").write(
        "start 192.168.77.50\nend 192.168.77.60\ninterface wlan1\nlease_file /tmp/udhcpd.leases\n")
    cp = subprocess.run("cd %s && find . | cpio -o -H newc --quiet" % ov, shell=True, capture_output=True, check=True).stdout
    with open(tmp + "/initrd.img", "ab") as f:  # angehängtes, unkomprimiertes cpio ergänzt das initrd
        f.write(b"\0" * ((4 - f.tell() % 4) % 4) + cp)
    return kv


wlan_kv = wlan_overlay()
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
    t_boot = time.time()
    m = wait(rb"QR-Code erscheint dann hier von selbst|https://\S+:8444", 900)
    mark = 0
    seg = buf
    k = re.findall(rb"\[ *([0-9]+\.[0-9]+)\] Run /init", buf)
    print("INFO    Start bis zum Hinweis: %.0f s in der VM ohne KVM (Kernel bis /init: %s s)" %
          (time.time() - t_boot, k[0].decode() if k else "?"))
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
    send("echo M$((0+1)); grep -c '^ipheth ' /proc/modules; pidof usbmuxd >/dev/null && echo LAEUFT; "
         "grep -c 'Initialization complete' /tmp/usbmuxd.log; echo M$((1+1))\n")
    m = wait(rb"(?s)M1\s*\r?\n(.*?)M2", 120, mark)
    out = m.group(1).decode(errors="replace")
    lines = [l.strip() for l in out.splitlines() if l.strip()]
    check(len(lines) >= 1 and lines[0] == "1", "Treiber ipheth (iPhone-Tethering) geladen", "ipheth nicht geladen: %r" % out)
    check("LAEUFT" in out, "usbmuxd läuft", "usbmuxd läuft nicht: %r" % out)
    check(len(lines) >= 1 and lines[-1] == "1", "usbmuxd bereit (Initialization complete)", "usbmuxd nicht bereit: %r" % out)

    # Nachladepaket entpackt, Ethernet-Treiber und Firmware da
    mk = len(buf)
    send("until [ -e /tmp/.module-fertig ]; do sleep 1; done; echo N$((0+1)); ls /lib/late.tar.xz 2>&1 | grep -c 'No such';"
         " grep -c '^iwlwifi ' /proc/modules; grep -c '^realtek ' /proc/modules; ls /lib/firmware/rtl_nic | wc -l; cat /sys/module/firmware_class/parameters/path; echo; echo N$((1+1))\n")
    m = wait(rb"(?s)N1\s*\r?\n(.*?)N2", 600, mk)
    v = [l.strip() for l in m.group(1).decode(errors="replace").splitlines() if l.strip()]
    check(len(v) == 5 and v[0] == "1" and v[1] == "1" and v[4] == "/late/lib/firmware", "Nachladepaket entpackt, WLAN-Treiber (iwlwifi) geladen, Firmware-Pfad gesetzt", "Nachladepaket/WLAN-Treiber: %r" % v)
    check(len(v) == 5 and v[2] == "1" and int(v[3]) > 10, "Realtek-PHY-Treiber geladen, Realtek-Firmware vorhanden (%s Dateien)" % (v[3] if len(v) == 5 else "?"),
          "Realtek-PHY/Firmware fehlt: %r" % v)

    # WLAN: simulierter Zugangspunkt auf wlan1, fpt verbindet wlan0
    if wlan_kv:
        mk = len(buf)
        send("insmod /lib/modules/mac80211_hwsim.ko radios=2; sleep 3; ip link set wlan1 up; "
             "ip addr add 192.168.77.1/24 dev wlan1; hostapd -B /etc/hostapd-test.conf >/tmp/hostapd.log 2>&1; "
             "udhcpd /etc/udhcpd-test.conf; sleep 3; fpt netz; FPT_WLAN_PASS=geheim123 fpt netz wlan 'fpt Test'; echo W-$((1+1))ENDE\n")
        m = wait(rb"W-2ENDE\s*\r?\n", 300, mk)
        seg = buf[mk:]
        check(b"nicht mit einem WLAN verbunden" in seg, "fpt netz: WLAN-Karte erkannt, noch nicht verbunden", "fpt netz meldet die WLAN-Karte nicht")
        a = re.search(rb"WLAN bereit: Adresse (192\.168\.77\.\d+)", seg)
        check(a is not None, "WLAN mit WPA2-Passwort verbunden, Adresse %s per DHCP" % (a.group(1).decode() if a else ""),
              "WLAN-Verbindung fehlgeschlagen: %r" % seg[-600:])
        if a is None:
            mk = len(buf)
            send("cat /tmp/hostapd.log; ps | grep -e hostap -e wpa_s; ip link; W=/run/wpa_supplicant; "
                 "wpa_cli -p $W -i wlan0 status; wpa_cli -p $W -i wlan0 scan; sleep 5; wpa_cli -p $W -i wlan0 scan_results; "
                 "dmesg | tail -20; echo D-$((3+1))ENDE\n")
            wait(rb"D-4ENDE\s*\r?\n", 120, mk)
            print("DIAGNOSE\n" + buf[mk:].decode("utf-8", "replace"))
        # falsches Passwort → verständliche Meldung
        mk = len(buf)
        send("FPT_WLAN_PASS=falsch1234 fpt netz wlan 'fpt Test'; echo W-$((2+1))ENDE\n")
        wait(rb"W-3ENDE\s*\r?\n", 300, mk)
        check(b"Passwort falsch" in buf[mk:], "falsches WLAN-Passwort wird erkannt", "falsches Passwort nicht erkannt: %r" % buf[mk:][-400:])
    else:
        print("HINWEIS WLAN-Test übersprungen (mac80211_hwsim nicht ladbar)")

    # Neustart aus der Shell (qemu läuft mit -no-reboot und beendet sich dabei)
    send("reboot\n")
    try:
        p.wait(timeout=120)
        check(True, "reboot in der Shell startet neu", "")
    except subprocess.TimeoutExpired:
        check(False, "", "reboot in der Shell hat nichts bewirkt")
finally:
    p.kill()

if fails:
    print("FEHLGESCHLAGEN (%d) – Protokoll: %s" % (len(fails), log.name))
    sys.exit(1)
shutil.rmtree(tmp, ignore_errors=True)
print("Live-System in der VM: alles in Ordnung")
