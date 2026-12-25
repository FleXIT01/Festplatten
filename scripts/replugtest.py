#!/usr/bin/env python3
"""Löschen und Wackelkontakt mit echten USB-Sticks prüfen – in einer VM (qemu, ohne KVM möglich).

Der Linux-Kern im Gast sieht richtige USB-Laufwerke, die während des Löschens abgezogen, neu angesteckt und gegen
baugleiche getauscht werden. Geprüft wird am Ende immer der Inhalt der Sticks, nicht nur die Meldung.

Aufruf: python3 scripts/replugtest.py FPT KERN MODULORDNER
  FPT          statisch gebautes fpt für linux/amd64 (CGO_ENABLED=0)
  KERN         z. B. /boot/vmlinuz-…        MODULORDNER  z. B. /lib/modules/…
Braucht qemu-system-x86_64 und ein statisches busybox.
"""
import codecs, glob, json, os, re, shutil, socket, subprocess, sys, tempfile, threading, time

FPT, KERNEL, MODS = sys.argv[1:4]
T = tempfile.mkdtemp(prefix="replug-")
MB = 1 << 20
OLD = b"Brief an die Bank, Kontonummer 12345\n"
failed = []
if not os.path.isdir(MODS):
    raise SystemExit("Modulordner fehlt: %r" % MODS)


def check(ok, what):
    print(("  ok     " if ok else "  FEHLER ") + what, flush=True)
    if not ok:
        failed.append(what)


def modules(root):
    """Legt die USB-Treiber samt allem, was sie brauchen, in root ab; liefert die Reihenfolge zum Laden.
    Welche davon fest im Kern stecken, ist je Ubuntu-Version verschieden."""
    files = {re.sub(r"\.ko.*", "", os.path.basename(f)).replace("-", "_"): f
             for f in glob.glob(MODS + "/kernel/**/*.ko*", recursive=True)}
    order = []

    def add(name):
        if name in order or name not in files:  # nicht vorhanden: fest eingebaut
            return
        out = "%s/%s.ko" % (root, name)
        if files[name].endswith(".zst"):
            subprocess.check_call(["zstd", "-dqf", files[name], "-o", out])
        else:
            shutil.copy(files[name], out)
        with open(out, "rb") as f:
            m = re.search(rb"\0depends=([^\0]*)\0", f.read())
        for d in (m.group(1).decode().split(",") if m else []):
            add(d.replace("-", "_"))
        order.append(name)

    for name in ("xhci_pci", "sd_mod", "usb_storage"):
        add(name)
    return order


def initrd():
    root = os.path.join(T, "ird")
    for d in ("bin", "dev", "proc", "sys", "tmp", "cert", "etc"):
        os.makedirs(os.path.join(root, d))
    shutil.copy("/usr/bin/busybox" if os.path.exists("/usr/bin/busybox") else shutil.which("busybox"), root + "/bin/busybox")
    shutil.copy(FPT, root + "/bin/fpt")
    os.chmod(root + "/bin/fpt", 0o755)
    order = modules(root)
    with open(root + "/init", "w") as f:
        f.write("""#!/bin/busybox sh
/bin/busybox --install -s /bin
export PATH=/bin HOME=/tmp FPT_LANG=de FPT_NO_ELEVATE=1
mount -t devtmpfs dev /dev; mount -t proc proc /proc; mount -t sysfs sys /sys
for m in MODULE; do insmod /$m.ko; done
echo 0 > /sys/module/usb_storage/parameters/delay_use
stty -echo -F /dev/ttyS0
echo BEREIT
exec setsid sh -c 'while IFS= read -r z; do echo "$z"; done </dev/ttyS0 | sh >/dev/ttyS0 2>&1' # über die Pipe: ohne Eingabezeichen und Job-Meldungen
""".replace("MODULE", " ".join(order)))
    os.chmod(root + "/init", 0o755)
    img = T + "/initrd"
    subprocess.check_call("find . | busybox cpio -o -H newc 2>/dev/null > " + img, shell=True, cwd=root)
    return img


class VM:
    def __init__(self):
        sock = T + "/qmp"
        self.p = subprocess.Popen(["qemu-system-x86_64", "-cpu", "max", "-m", "768", "-smp", "2", "-nographic", "-no-reboot", "-nodefaults",
                                   "-kernel", KERNEL, "-initrd", initrd(), "-append", "console=ttyS0 quiet panic=-1", "-serial", "stdio",
                                   "-device", "qemu-xhci,id=xhci", "-qmp", "unix:%s,server,nowait" % sock],
                                  stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.buf = ""
        threading.Thread(target=self.reader, daemon=True).start()
        self.wait("BEREIT", 120)
        self.q = socket.socket(socket.AF_UNIX)
        self.q.connect(sock)
        self.qf = self.q.makefile("rw")
        self.qf.readline()
        self.qmp("qmp_capabilities")
        self.n = 0

    def reader(self):
        dec = codecs.getincrementaldecoder("utf-8")("replace")
        while True:
            b = os.read(self.p.stdout.fileno(), 65536)
            if not b:
                return
            self.buf += dec.decode(b).replace("\r", "")

    def wait(self, what, secs):
        end = time.time() + secs
        while time.time() < end:
            if re.search(what, self.buf):
                return True
            if self.p.poll() is not None:
                break
            time.sleep(0.05)
        raise SystemExit("VM: nichts von %r zu sehen:\n%s" % (what, self.buf[-3000:]))

    def sh(self, cmd, secs=60):
        self.n += 1
        self.buf = ""
        mark = "__%d__" % self.n
        self.p.stdin.write(("%s\necho; echo %s$?\n" % (cmd, mark)).encode())
        self.p.stdin.flush()
        self.wait(mark + r"\d+\n", secs)
        return self.buf[:self.buf.index(mark)]

    def qmp(self, cmd, **args):
        self.qf.write(json.dumps({"execute": cmd, "arguments": args}) + "\n")
        self.qf.flush()
        while True:
            r = json.loads(self.qf.readline())
            if "error" in r:
                raise SystemExit("qmp %s: %s" % (cmd, r))
            if "return" in r:
                return r["return"]


class Stick:
    def __init__(self, vm, name, mb, serial="", rate=0):
        self.vm, self.name, self.serial, self.file = vm, name, serial, "%s/%s.img" % (T, name)
        with open(self.file, "wb") as f:
            block = (OLD * (MB // len(OLD) + 1))[:MB]
            for _ in range(mb):
                f.write(block)
        vm.qmp("object-add", **{"qom-type": "throttle-group", "id": "t" + name, "limits": {"bps-total": rate * MB}})
        vm.qmp("blockdev-add", **{"driver": "throttle", "node-name": name, "throttle-group": "t" + name,
                                  "file": {"driver": "raw", "file": {"driver": "file", "filename": self.file}}})

    def plug(self):
        args = {"driver": "usb-storage", "id": "u" + self.name, "bus": "xhci.0", "drive": self.name, "removable": True}
        if self.serial:
            args["serial"] = self.serial
        self.vm.qmp("device_add", **args)

    def pull(self):
        self.vm.qmp("device_del", id="u" + self.name)

    def left(self):  # wie viele Zeilen der alten Daten sind noch da?
        n = 0
        with open(self.file, "rb") as f:
            while True:
                b = f.read(4 * MB)
                if not b:
                    return n
                n += b.count(OLD.strip())


def disks(vm):
    out = vm.sh("fpt list --json 2>/dev/null")
    return json.loads(out[out.index("["):out.rindex("]") + 1])


def appear(vm, count=1):
    for _ in range(100):
        l = [d for d in disks(vm) if d["transport"] == "usb"]
        if len(l) == count:
            return l
        time.sleep(0.2)
    raise SystemExit("USB-Stick erscheint nicht: %s\n%s" % (l, vm.sh("dmesg | tail -20")))


def expect(d):  # so gibt es die Oberfläche mit
    return "%s=%s:%d%s" % (d["path"], d.get("serial", ""), d["size"], "@" + d["instance"] if d.get("instance") else "")


def wipe_bg(vm, d, extra=""):
    vm.sh("rm -f /tmp/w /tmp/ende; (fpt --yes --expect '%s' wipe %s --method zero --cert-dir /cert %s > /tmp/w 2>&1; echo $? > /tmp/ende) &" % (expect(d), d["path"], extra))


def finish(vm, secs):
    end = time.time() + secs
    while time.time() < end:
        rc = vm.sh("cat /tmp/ende 2>/dev/null").strip()
        if rc:
            return int(rc), vm.sh("tr '\\r' '\\n' < /tmp/w | grep -v '█\\|░' | tail -25")
        time.sleep(0.5)
    out = vm.sh("tr '\\r' '\\n' < /tmp/w | tail -5; killall fpt")
    return None, out


def swapped(vm):
    print("Vor dem Löschen gegen einen baugleichen Stick getauscht")
    for serial in ("", "0123456789ABCDEF"):
        tag = "mit gleicher Seriennummer" if serial else "ohne Seriennummer"
        a, b = Stick(vm, "a" + tag[:3], 16, serial), Stick(vm, "b" + tag[:3], 16, serial)
        a.plug()
        d = appear(vm)[0]
        a.pull()
        appear(vm, 0)
        b.plug()
        e = appear(vm)[0]
        check(e["path"] == d["path"] and e["size"] == d["size"], "%s: Name und Größe sind gleich (%s)" % (tag, e["path"]))
        n = b.left()
        wipe_bg(vm, d)
        rc, out = finish(vm, 60)
        check(rc not in (0, None) and "anderes Laufwerk als bestätigt" in out, tag + ": fpt verweigert das Löschen")
        check(b.left() == n, tag + ": der falsche Stick ist unverändert")
        # neu ausgewählt und bestätigt: jetzt darf er
        wipe_bg(vm, e)
        rc, out = finish(vm, 60)
        check(rc == 0 and b.left() == 0, tag + ": nach neuer Auswahl gelöscht")
        b.pull()
        appear(vm, 0)


def loose(vm):
    print("Mitten im Löschen abgezogen und wieder angesteckt")
    a, b = Stick(vm, "wackel", 200, "WACKEL1", 12), Stick(vm, "anderer", 200, "ANDERER2")
    a.plug()
    d = appear(vm)[0]
    wipe_bg(vm, d)
    time.sleep(13)
    a.pull()
    b.plug()  # sofort ein anderer in dieselbe Buchse
    rc, out = finish(vm, 40)
    check(rc not in (0, None) and "nicht mehr erreichbar" in out, "fpt meldet das Abstecken")
    check("defekte Sektoren" not in out and "physisch vernichten" not in out, "gilt nicht als defekt")
    check(b.left() > 200 * 28000, "der andere Stick ist unverändert (heißt %s)" % appear(vm)[0]["path"])
    check(a.left() > 0, "Stick war wirklich erst halb gelöscht")
    a.plug()
    d = [x for x in appear(vm, 2) if x.get("serial") == "WACKEL1"]
    check(len(d) == 1, "Stick nach dem Anstecken wiedererkannt" + (" (heißt jetzt %s)" % d[0]["path"] if d else ""))
    if d:
        wipe_bg(vm, d[0])
        rc, out = finish(vm, 90)
        check(rc == 0 and "Setze unterbrochenen Löschvorgang fort" in out, "macht dort weiter, wo es war")
        check(a.left() == 0, "danach ist der ganze Stick gelöscht")
        check(b.left() > 0, "der andere Stick ist immer noch unverändert")
        if rc != 0:
            print(out)
    a.pull()
    b.pull()
    appear(vm, 0)


def station(vm):
    print("Löschstation: vorhandenes Laufwerk mit Wackelkontakt")
    for serial in ("ARCHIV7", ""):
        tag = "mit Seriennummer" if serial else "ohne Seriennummer"
        keep, new = Stick(vm, "archiv" + serial, 24, serial), Stick(vm, "neu" + serial, 16, "NEU3" if serial else "")
        keep.plug()
        old = appear(vm)[0]["path"]
        vm.sh("mkdir -p /cert; fpt station --confirm-station --method zero --settle 2 --cert-dir /cert > /tmp/s 2>&1 &")
        time.sleep(3)
        vm.sh("exec 9<%s" % old)  # Name bleibt belegt – wie bei einem Programm, das das Laufwerk noch offen hat
        keep.pull()
        appear(vm, 0)
        keep.plug()
        name = appear(vm)[0]["path"]
        check(name != old, "%s: heißt nach dem Wackelkontakt anders (%s statt %s)" % (tag, name, old))
        new.plug()
        appear(vm, 2)
        vm.sh("exec 9<&-")
        for _ in range(60):
            if "fertig – entnehmen" in vm.sh("cat /tmp/s"):
                break
            time.sleep(0.5)
        out = vm.sh("cat /tmp/s; killall fpt; sleep 1")
        check(keep.left() > 24 * 28000, tag + ": das vorhandene Laufwerk ist unverändert")
        check(new.left() == 0, tag + ": das neue Laufwerk ist gelöscht")
        if new.left() or keep.left() < 24 * 28000:
            print(out)
        keep.pull()
        new.pull()
        appear(vm, 0)


t0 = time.time()
vm = VM()
print("VM bereit nach %.0f s, Linux %s" % (time.time() - t0, vm.sh("uname -r").strip()))
try:
    swapped(vm)
    loose(vm)
    station(vm)
finally:
    vm.p.kill()
    shutil.rmtree(T, ignore_errors=True)
print("%.0f s, %d Fehler" % (time.time() - t0, len(failed)))
sys.exit(1 if failed else 0)
