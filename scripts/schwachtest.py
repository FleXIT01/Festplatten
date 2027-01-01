#!/usr/bin/env python3
"""fpt auf einem nachgestellten schwachen Rechner: wenig Arbeitsspeicher, ein Kern.

  sudo python3 scripts/schwachtest.py FPT [--mb 256] [--kerne 1] [--max MB]

Jeder große Auftrag läuft in einer Speichergruppe (cgroup v1 oder v2), die nicht mehr als --mb hergibt. Auslagern ist gesperrt:
Wer mehr braucht, wird vom Kernel beendet, wie auf einem Raspberry Pi. Gemessen werden Zeit und Spitzenspeicher. Der Test ist
rot, wenn ein Auftrag scheitert, das Ergebnis nicht stimmt oder fpt mehr als --max belegt. Ohne --mb nur messen.

  python3 scripts/schwachtest.py FPT --alt FPT_DER_LETZTEN_VERSION

Vergleicht die Rechenzeit beider Fassungen auf einem Kern, abwechselnd gemessen. Rot, wenn ein Auftrag deutlich mehr braucht.
"""
import argparse, hashlib, lzma, os, random, shutil, subprocess, sys, tempfile, time

ap = argparse.ArgumentParser()
ap.add_argument("fpt")
ap.add_argument("--mb", type=int, default=0)
ap.add_argument("--kerne", type=int, default=0)
ap.add_argument("--max", type=int, default=0)
ap.add_argument("--groesse", type=int, default=256, help="Größe des Testlaufwerks in MB")
ap.add_argument("--ordner", default=None)
ap.add_argument("--nur", default="")
ap.add_argument("--hast", type=float, default=0.5, help="in so vielen Sekunden nimmt sich das andere Programm seinen Speicher")
ap.add_argument("--alt", default="", help="ältere Fassung zum Vergleichen")
o = ap.parse_args()
fpt = os.path.abspath(o.fpt)
MB = 1 << 20


def cgroup(mb):
    """Legt die Speichergruppe an und liefert die Datei, in die sich ein Prozess einträgt."""
    v1 = "/sys/fs/cgroup/memory"
    if os.path.isdir(v1):
        g, grenzen = v1 + "/fpt-schwach", ["memory.limit_in_bytes"]
        os.makedirs(g, exist_ok=True)
        werte = [("memory.limit_in_bytes", mb * MB), ("memory.swappiness", 0)]
    else:
        g = "/sys/fs/cgroup/fpt-schwach"
        os.makedirs(g, exist_ok=True)
        werte = [("memory.max", mb * MB), ("memory.swap.max", 0)]
    for name, wert in werte:
        p = os.path.join(g, name)
        if name.endswith(("swappiness", "swap.max")) and not os.path.exists(p):
            continue
        with open(p, "w") as f:
            f.write(str(wert))
    return g + "/cgroup.procs"


if o.mb and subprocess.run(["stat", "-f", "-c", "%T", o.ordner or tempfile.gettempdir()], capture_output=True, text=True).stdout.strip() in ("tmpfs", "ramfs"):
    sys.exit("Der Ordner liegt im Arbeitsspeicher, geschriebene Dateien zählten dann mit. Mit --ordner einen auf einem Laufwerk nennen.")
procs = cgroup(o.mb) if o.mb else None
work = tempfile.mkdtemp(prefix="fpt-schwach-", dir=o.ordner)
env = dict(os.environ, HOME=work, XDG_CONFIG_HOME=os.path.join(work, ".config"), FPT_KEY="Testkennwort-1", FPT_LANG="de")
fehler = []


def eng():
    if procs:
        with open(procs, "w") as f:
            f.write(str(os.getpid()))
    if o.kerne:
        os.sched_setaffinity(0, set(sorted(os.sched_getaffinity(0))[:o.kerne]))


def nimm(mb):
    """Ein anderes Programm in derselben Gruppe, das nach und nach mb MB belegt, während fpt arbeitet."""
    code = "import time\nx=[]\nfor i in range(%d):\n x.append(bytearray(b'x')*1048576)\n time.sleep(%f)\ntime.sleep(60)" % (mb, o.hast / mb)
    return subprocess.Popen([sys.executable, "-c", code], preexec_fn=eng)


def belegt():
    """Womit die Speichergruppe gerade voll ist (für die Meldung bei einem Abbruch)."""
    try:
        with open(os.path.join(os.path.dirname(procs), "memory.stat")) as f:
            werte = dict(z.split() for z in f)
    except (OSError, ValueError):
        return ""
    namen = ("anon", "rss", "file", "cache", "file_dirty", "dirty", "file_writeback", "writeback", "shmem", "slab")
    return ", ".join("%s %d MB" % (n, int(werte[n]) // MB) for n in namen if n in werte)


def lauf(name, *args, pruefe=None, stoerer=0):
    if o.nur and name not in o.nur.split(","):
        return
    # Was der vorige Auftrag geschrieben hat, liegt sonst noch im Käfig und füllt ihn, bevor der nächste anfängt. Auf einem
    # echten Rechner bremst der Kernel Schreiber schon bei einem Fünftel des Speichers.
    os.sync()
    log = os.path.join(work, name + ".log")
    gast = nimm(stoerer) if stoerer and procs else None
    t = time.time()
    with open(log, "wb") as f:
        p = subprocess.Popen([fpt, "--no-color", "--yes", *args], stdin=subprocess.DEVNULL, stdout=f, stderr=f, env=env, cwd=work, preexec_fn=eng)
        _, status, ru = os.wait4(p.pid, 0)
        p.returncode = os.waitstatus_to_exitcode(status)
    if gast:
        gast.kill()
        gast.wait()
    mb, rc = ru.ru_maxrss // 1024, p.returncode
    grund = ""
    if rc == -9:
        grund = "vom Kernel beendet: zu wenig Arbeitsspeicher (%s)" % belegt()
    elif rc:
        grund = "Ende %d" % rc
    elif pruefe and not pruefe():
        grund = "Ergebnis stimmt nicht"
    elif o.max and mb > o.max:
        grund = "mehr als %d MB" % o.max
    print("%-12s %5d MB %6.1f s  %s" % (name, mb, time.time() - t, "✖ " + grund if grund else "✔"), flush=True)
    if grund:
        fehler.append(name)
        with open(log, encoding="utf-8", errors="replace") as f:
            print("   " + "\n   ".join(f.read().replace("\r", "\n").strip().split("\n")[-12:]))


def summe(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        for b in iter(lambda: f.read(4 * MB), b""):
            h.update(b)
    return h.hexdigest()


def jpeg():
    """Ein großes Foto ohne fremde Hilfsprogramme: fpt liefert keins, deshalb über Pillow, sonst ohne Fotos."""
    try:
        from PIL import Image
        import io
    except ImportError:
        return None
    im = Image.frombytes("RGB", (400, 300), random.Random(1).randbytes(360000)).resize((6000, 4000))
    b = io.BytesIO()
    im.save(b, "JPEG", quality=90)
    return b.getvalue()


def quelle(p):
    r, foto, n = random.Random(2), jpeg(), 0
    with open(p, "wb") as f:
        # Ein Archiv ganz vorne: Seine Länge darf fpt nicht dazu verleiten, das ganze Laufwerk in den Speicher zu holen.
        f.write(lzma.compress(r.randbytes(24 * MB), preset=0) + b"\0" * 4096)
        f.write(b"\0" * (-f.tell() % 4096))
        while f.tell() < (o.groesse - 16) * MB:  # am Ende Platz lassen: kein abgeschnittenes Foto
            if foto:
                f.write(foto + b"\0" * (-len(foto) % 4096))
                n += 1
            f.write(r.randbytes(2 * MB) + b"\0" * (2 * MB))
        f.truncate(o.groesse * MB)
    return n


def vergleich(alt, runden=5, erlaubt=1.2):
    """Rechenzeit statt Uhrzeit: Die hängt kaum davon ab, was auf dem Rechner sonst noch läuft."""
    zeit = {}
    auftraege = {
        "klonen": ["clone", q, "v.img", "--verify"],
        "abbild-gz": ["image", "create", q, "v.img.gz"],
        "suchen": ["carve", q, "v"],
        "sichern": ["backup", "run", q, "vb"],
        "loeschen": ["wipe", w, "--method", "random", "--verify", "all"],
    }
    for _ in range(runden):
        for name, args in auftraege.items():
            for prog in (alt, fpt):
                for rest in ("v.img", "v.img.gz", "v.img.gz.json"):
                    if os.path.exists(os.path.join(work, rest)):
                        os.remove(os.path.join(work, rest))
                for rest in ("v", "vb"):
                    shutil.rmtree(os.path.join(work, rest), ignore_errors=True)
                p = subprocess.Popen([prog, "--no-color", "--yes", *args], stdin=subprocess.DEVNULL, stdout=open(os.path.join(work, "log"), "wb"), stderr=subprocess.STDOUT, env=env, cwd=work, preexec_fn=eng)
                _, status, ru = os.wait4(p.pid, 0)
                p.returncode = os.waitstatus_to_exitcode(status)
                if p.returncode:
                    sys.exit("%s: %s endet mit %d\n%s" % (prog, name, p.returncode, open(os.path.join(work, "log"), errors="replace").read()[-1500:]))
                zeit.setdefault((name, prog), []).append(ru.ru_utime + ru.ru_stime)
    for name in auftraege:
        a, n = (sorted(zeit[name, prog])[runden // 2] for prog in (alt, fpt))
        schlecht = n > a * erlaubt and n - a > 0.1
        print("%-12s vorher %5.2f s  jetzt %5.2f s  %+4.0f %%  %s" % (name, a, n, 100 * (n / a - 1), "✖ langsamer" if schlecht else "✔"), flush=True)
        if schlecht:
            fehler.append(name)


try:
    q = os.path.join(work, "q.img")
    fotos = quelle(q)
    soll = summe(q)
    w = os.path.join(work, "w.img")
    shutil.copyfile(q, w)
    if o.alt:
        o.kerne = o.kerne or 1
        vergleich(os.path.abspath(o.alt))
    else:
        eng_mb = o.mb // 3  # so viel schnappt sich ein anderes Programm mitten im Auftrag
        gefunden = lambda: any(f.endswith(".xz") for _, _, fs in os.walk(work + "/c") for f in fs) and (fotos < 1 or sum(f.endswith(".jpg") for _, _, fs in os.walk(work + "/c") for f in fs) >= fotos)
        lauf("liste", "list")
        lauf("klonen", "clone", q, "k.img", "--verify", pruefe=lambda: summe(work + "/k.img") == soll)
        lauf("abbild-gz", "image", "create", q, "k.img.gz")
        lauf("zurueck-gz", "image", "restore", "k.img.gz", "z.img", pruefe=lambda: summe(work + "/z.img") == soll)
        lauf("abbild-e01", "image", "create", q, "k.E01")
        lauf("sichern", "backup", "run", q, "b")
        lauf("pruefen", "backup", "check", "b", "--full")
        lauf("suchen", "carve", q, "c", pruefe=gefunden)
        lauf("retten", "rescue", q, "r.img", pruefe=lambda: summe(work + "/r.img") == soll)
        lauf("klonen-eng", "clone", q, "k2.img", "--verify", pruefe=lambda: summe(work + "/k2.img") == soll, stoerer=eng_mb)
        lauf("gz-eng", "image", "create", q, "k2.img.gz", stoerer=eng_mb)
        shutil.rmtree(work + "/c", ignore_errors=True)
        lauf("suchen-eng", "carve", q, "c", pruefe=gefunden, stoerer=eng_mb)
        lauf("container", "encrypt", "geheim.luks", "--size", "64M", "--fs", "fat32")
        lauf("aufsperren", "unlock", "geheim.luks", "--info")
        lauf("loeschen", "wipe", w, "--method", "random", "--verify", "all", pruefe=lambda: summe(w) != soll)
finally:
    shutil.rmtree(work)
if fehler:
    sys.exit("Gescheitert: " + ", ".join(fehler))
print("Alles in Ordnung.")
