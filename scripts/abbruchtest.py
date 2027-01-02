#!/usr/bin/env python3
"""Schießt das echte fpt mitten in langen Vorgängen hart ab (SIGKILL, wie ein Absturz) und macht danach weiter.
Am Ende muss dasselbe herauskommen wie ohne Abbruch, Byte für Byte.

  scripts/abbruchtest.py FPT [--mb 384] [--runden 3] [--saat 1] [--nur clone,wipe]

Nur mit Dateien, nie mit echten Laufwerken. Ein Stromausfall ist strenger: Was noch im Arbeitsspeicher des Betriebssystems
liegt, geht hier nicht verloren. Dafür gibt es eigene Tests (resize, fde)."""
import argparse, filecmp, hashlib, json, os, random, shutil, subprocess, sys, tempfile, time

ap = argparse.ArgumentParser()
ap.add_argument("fpt")
ap.add_argument("--mb", type=int, default=384)
ap.add_argument("--runden", type=int, default=3)
ap.add_argument("--saat", type=int, default=1)
ap.add_argument("--nur", default="")
a = ap.parse_args()
FPT = os.path.abspath(a.fpt)
rnd = random.Random(a.saat)
W = tempfile.mkdtemp(prefix="fpt-abbruch.")
ENV = dict(os.environ, FPT_CONFIG=os.path.join(W, "config.json"), HOME=W, FPT_LANG="de", LANG="de_AT.UTF-8")


def p(*n):
    return os.path.join(W, *n)


def lauf(args, abschuss=None):
    """Startet fpt. Mit abschuss (Sekunden) wird es so lange danach getötet. Liefert (Rückgabewert, Ausgabe, Dauer)."""
    t = time.time()
    with open(p("log"), "wb") as log:
        k = subprocess.Popen([FPT] + args, stdin=subprocess.DEVNULL, stdout=log, stderr=log, env=ENV, cwd=W)
        try:
            r = k.wait(abschuss if abschuss else 300)
        except subprocess.TimeoutExpired:
            k.kill()
            k.wait()
            r = None if abschuss else "Zeit überschritten"
    return r, open(p("log"), errors="replace").read(), time.time() - t


def muss(args):
    r, out, dauer = lauf(args)
    if r != 0:
        raise SystemExit("FEHLER: fpt %s endet mit %s\n%s" % (" ".join(args), r, out[-1500:]))
    return dauer


def mit_abbruechen(args, dauer, nachher=None, weiter=None, hoechstens=6):
    """Tötet fpt bis zu sechsmal an zufälligen Stellen, danach läuft es zu Ende. Liefert die Zahl der Treffer.
    nachher prüft nach jedem Abschuss und liefert True, wenn die Arbeit schon fertig war."""
    treffer = 0
    for _ in range(hoechstens):
        r, out, _ = lauf(args, dauer * rnd.uniform(0.05, 0.95))
        if r is None:
            treffer += 1
            if nachher and nachher():
                return treffer  # der Abschuss kam erst nach getaner Arbeit
            if weiter and os.path.exists(p("aus", "fpt-carve-stand.json")):
                args = weiter
        elif r == 0:
            return treffer
        else:
            raise SystemExit("FEHLER nach %d Abbrüchen: fpt %s endet mit %s\n%s" % (treffer, " ".join(args), r, out[-1500:]))
    muss(args)
    return treffer


def gleich(x, y, was):
    if not filecmp.cmp(x, y, shallow=False):
        raise SystemExit("FEHLER: %s unterscheidet sich" % was)


def baum(d):
    res = {}
    for o, _, fs in os.walk(d):
        for f in fs:
            if not f.startswith("fpt-carve") and not f.startswith("."):
                with open(os.path.join(o, f), "rb") as h:
                    res[os.path.relpath(os.path.join(o, f), d)] = hashlib.sha256(h.read()).hexdigest()
    return res


def weg(*n):
    for x in n:
        if os.path.isdir(p(x)):
            shutil.rmtree(p(x))
        elif os.path.exists(p(x)):
            os.remove(p(x))


def zufall(ziel, mb):
    with open(ziel, "wb") as f:
        for _ in range(mb):
            f.write(rnd.randbytes(1 << 20))


def leer(ziel, mb):
    with open(ziel, "wb") as f:
        f.truncate(mb << 20)


def t_image():
    args = ["image", "create", p("quelle"), p("bild.img.gz"), "--yes"]
    d = muss(args)
    weg("bild.img.gz", "bild.img.gz.json")

    def nachher():  # ein halbes Abbild darf nie als gut durchgehen
        if os.path.exists(p("bild.img.gz")):
            r, out, _ = lauf(["image", "verify", p("bild.img.gz")])
            if r == 0:  # Der Abschuss kann auch erst nach dem fertigen Abbild treffen. Dann muss der Inhalt stimmen.
                r, zu, _ = lauf(["image", "restore", p("bild.img.gz"), p("probe.img"), "--yes"])
                if r != 0 or not filecmp.cmp(p("quelle"), p("probe.img"), shallow=False):
                    raise SystemExit("FEHLER: halbes Abbild gilt als heil\n" + out[-800:] + zu[-800:])
                weg("probe.img")
                return True
        return False
    n = mit_abbruechen(args, d, nachher)
    muss(["image", "restore", p("bild.img.gz"), p("zurück.img"), "--yes"])
    gleich(p("quelle"), p("zurück.img"), "zurückgespieltes Abbild")
    weg("bild.img.gz", "bild.img.gz.json", "zurück.img")
    return n


def t_clone():
    leer(p("ziel"), a.mb)
    args = ["clone", p("quelle"), p("ziel"), "--yes"]
    d = muss(args)
    leer(p("ziel"), a.mb)
    n = mit_abbruechen(args, d)
    gleich(p("quelle"), p("ziel"), "Klon")
    weg("ziel")
    return n


def t_wipe():
    shutil.copyfile(p("quelle"), p("ziel"))
    args = ["wipe", p("ziel"), "--method", "dod-3", "--verify", "all", "--cert-dir", p("zert"), "--yes"]
    d = muss(args)
    weg("zert")
    shutil.copyfile(p("quelle"), p("ziel"))

    def erfolg():
        return os.path.isdir(p("zert")) and any('"success": true' in open(p("zert", f), errors="replace").read()
                                                for f in os.listdir(p("zert")) if f.endswith(".json"))

    def nachher():
        # Nach dem Zertifikat schreibt fpt noch den Bericht. Trifft der Abschuss dieses Fenster, ist das Zertifikat nur
        # richtig, wenn wirklich jeder Block den letzten Durchgang (Zufall) hat: weder alte Daten noch 00 oder FF.
        if not erfolg():
            return False
        with open(p("quelle"), "rb") as q, open(p("ziel"), "rb") as z:
            while True:
                x, y = q.read(4096), z.read(4096)
                if not x:
                    return True
                if x == y or len(set(y)) < 20:
                    raise SystemExit("FEHLER: Zertifikat über Erfolg trotz Abbruch, Rest bei Byte %d" % (q.tell() - len(x)))
    n = mit_abbruechen(args, d, nachher)
    with open(p("quelle"), "rb") as q, open(p("ziel"), "rb") as z:
        while True:
            x, y = q.read(1 << 20), z.read(1 << 20)
            if not x:
                break
            if x[:64] == y[:64] or x[-64:] == y[-64:]:
                raise SystemExit("FEHLER: alte Daten nach dem Löschen")
    if not erfolg():
        raise SystemExit("FEHLER: kein Zertifikat")
    weg("ziel", "zert")
    return n


def t_rescue():
    args = ["rescue", p("quelle"), p("rett.img"), "--yes"]
    d = muss(args)
    weg("rett.img", "rett.img.map")
    n = mit_abbruechen(args, d)
    gleich(p("quelle"), p("rett.img"), "Rettungsabbild")
    weg("rett.img", "rett.img.map")
    return n


def t_carve():
    args = ["carve", p("fotos"), p("aus"), "--unaligned", "--types", "png,jpg,pdf,zip,mp4,office"]
    d = muss(args)
    soll = baum(p("aus"))
    if len(soll) < 50:
        raise SystemExit("FEHLER: nur %d Funde, der Test sagt nichts aus" % len(soll))
    weg("aus")
    staende = set()

    def nachher():
        if os.path.exists(p("aus", "fpt-carve-stand.json")):
            staende.add(json.load(open(p("aus", "fpt-carve-stand.json")))["next"])
    n = mit_abbruechen(args, d, nachher, weiter=args + ["--resume"])
    if d > 4 and len(staende) < 2:
        raise SystemExit("FEHLER: der Stand kommt nicht voran: %s" % staende)
    ist = baum(p("aus"))
    if ist != soll:
        x = [k for k in set(soll) | set(ist) if soll.get(k) != ist.get(k)]
        raise SystemExit("FEHLER: %d Funde anders als ohne Abbruch, z. B. %s" % (len(x), sorted(x)[:5]))
    weg("aus")
    return n


def t_backup():
    args = ["backup", "run", p("quelle"), p("sich"), "--yes"]
    d = muss(args)
    weg("sich")
    shutil.copyfile(p("quelle"), p("alt"))
    n = mit_abbruechen(args, d)
    with open(p("quelle"), "r+b") as f:  # zweiter Stand mit Änderungen; der erste muss jeden Abbruch überstehen
        for _ in range(a.mb // 2):
            f.seek(rnd.randrange(a.mb) << 20)
            f.write(rnd.randbytes(1 << 20))
    n += mit_abbruechen(args, d)
    muss(["backup", "check", p("sich"), "--full"])
    for stand, soll in (("1", "alt"), ("-1", "quelle")):
        leer(p("ziel"), a.mb)
        muss(["backup", "restore", p("sich") + "@" + stand, p("ziel"), "--yes"])
        gleich(p(soll), p("ziel"), "Sicherungsstand " + stand)
    weg("sich", "ziel", "alt")
    return n


def t_encrypt():
    """Dateien behalten: FAT32 mit Dateien an Ort und Stelle verschlüsseln. Braucht mkfs.vfat und mcopy."""
    if not shutil.which("mkfs.vfat") or not shutil.which("mcopy"):
        print("    (encrypt ausgelassen: mkfs.vfat oder mcopy fehlt)")
        return 0
    ENV["FPT_KEY"] = "Pruef-Kennwort-2026"
    os.mkdir(p("soll"))
    for i in range(30):
        with open(p("soll", "d%d.bin" % i), "wb") as f:
            f.write(rnd.randbytes(rnd.randrange(3 << 20)))
    leer(p("leer"), a.mb)
    subprocess.run(["mkfs.vfat", "-F32", p("leer")], check=True, stdout=subprocess.DEVNULL)
    subprocess.run(["mcopy", "-i", p("leer")] + [p("soll", f) for f in os.listdir(p("soll"))] + ["::"], check=True)
    n = 0
    for art in ("luks", "bitlocker-neu"):
        os.mkdir(p("journal"))
        args = ["encrypt", p("ziel"), "--keep", "--type", art, "--key-dir", p("key"), "--journal", p("journal"), "--yes"]
        shutil.copyfile(p("leer"), p("ziel"))
        d = muss(args)
        shutil.copyfile(p("leer"), p("ziel"))
        for _ in range(8):  # immer derselbe Befehl; auch kurz vor dem Ende
            r, out, _ = lauf(args, d * rnd.uniform(0.3, 1.02))
            if r is not None:
                break
            n += 1
        if r != 0:  # genau am Ende erwischt: schon fertig
            muss(["encrypt", p("ziel"), "--resume", "--journal", p("journal")])
        if os.listdir(p("journal")):
            raise SystemExit("FEHLER: Journal nicht aufgeräumt")
        muss(["image", "create", "crypt:" + p("ziel"), p("offen.img"), "--yes"])
        os.mkdir(p("ist"))
        subprocess.run(["mcopy", "-s", "-i", p("offen.img"), "::", p("ist")], check=True)
        if baum(p("ist")) != baum(p("soll")):
            raise SystemExit("FEHLER: Dateien nach dem Verschlüsseln anders (%s)" % art)
        weg("ist", "offen.img", "ziel", "journal", "key")
    weg("soll", "leer")
    return n


def fotos(ziel):
    """Abbild mit vielen kleinen BMP- und PNG-Dateien zwischen Zufallsdaten."""
    import struct, zlib
    with open(ziel, "wb") as f:
        while f.tell() < a.mb << 20:
            b, h = rnd.randrange(20, 700), rnd.randrange(20, 700)
            roh = b"".join(b"\0" + rnd.randbytes(3 * b) for _ in range(h))
            stueck = lambda t, d: struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d))
            f.write(b"\x89PNG\r\n\x1a\n" + stueck(b"IHDR", struct.pack(">IIBBBBB", b, h, 8, 2, 0, 0, 0)) +
                    stueck(b"IDAT", zlib.compress(roh, 1)) + stueck(b"IEND", b""))
            f.write(rnd.randbytes(512 - f.tell() % 512 + 512 * rnd.randrange(200)))


TESTS = {"image": t_image, "clone": t_clone, "wipe": t_wipe, "rescue": t_rescue, "carve": t_carve, "backup": t_backup, "encrypt": t_encrypt}
try:
    nur = a.nur.split(",") if a.nur else list(TESTS)
    zufall(p("quelle"), a.mb)
    if "carve" in nur:
        fotos(p("fotos"))
    for runde in range(a.runden):
        for name in nur:
            t = time.time()
            n = TESTS[name]()
            print("ok  Runde %d  %-7s %d Abbrüche  %.1f s" % (runde + 1, name, n, time.time() - t), flush=True)
finally:
    shutil.rmtree(W, ignore_errors=True)
