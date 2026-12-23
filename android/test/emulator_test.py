#!/usr/bin/env python3
"""Android-App im Emulator prüfen (GitHub-Workflow android.yml, braucht adb und einen laufenden Emulator).

1. QR-Link einer echten fpt-Fernbedienung öffnen → die fpt-Oberfläche erscheint in der App
   (Schlüssel aus dem QR-Code bestätigt, keine Zertifikatswarnung).
2. Link mit falschem Schlüssel → App verbindet nicht und sagt es.
3. Selbst-Aktualisierung wie ein Anwender: veraltete App (0.0.1) findet 9.9.9 auf einem
   Veröffentlichungs-Server; mit falscher Prüfsumme wird nichts installiert, mit richtiger
   „Update now“ → Android-Installer → „Update“ → App ist 9.9.9.
"""
import hashlib, http.server, json, os, re, subprocess, sys, tempfile, threading, time

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
PKG = "io.github.flexit01.fpt"
OUT = os.path.join(ROOT, "dist", "emulator")
os.makedirs(OUT, exist_ok=True)
fails = []


def sh(*a, check=True, **kw):
    r = subprocess.run(a, capture_output=True, text=True, **kw)
    if check and r.returncode != 0:
        raise RuntimeError("%s: %s %s" % (a, r.stdout, r.stderr))
    return r.stdout


def adb(*a, check=True):
    return sh("adb", *a, check=check)


def ok(cond, good, bad):
    print(("OK      " if cond else "FEHLER  ") + (good if cond else bad), flush=True)
    if not cond:
        fails.append(bad)
        lage()


def screen(name):
    with open(os.path.join(OUT, name + ".png"), "wb") as f:
        f.write(subprocess.run(["adb", "exec-out", "screencap", "-p"], capture_output=True).stdout)


anfragen = []  # was die App beim Test-Server abgerufen hat


def lage():
    """Bei einem Fehler sagen, was wirklich los war: sichtbare Texte, Vordergrund, Anfragen, Protokoll der App."""
    x = dump()
    print("        sichtbar:   %s" % [t for t in re.findall(r'text="([^"]+)"', x)][:25])
    print("        Pakete:     %s" % sorted(set(re.findall(r'package="([^"]+)"', x))))
    print("        uiautomator: %s" % letzter_dump.strip()[-200:])
    print("        Anfragen:   %s" % anfragen[-8:])
    fokus = [z.strip() for z in adb("shell", "dumpsys", "window", check=False).splitlines() if "mCurrentFocus" in z]
    print("        Vordergrund: %s" % fokus[:2], flush=True)


letzter_dump = ""


def dump():
    # Alte Datei zuerst löschen: Scheitert uiautomator, käme sonst unbemerkt der vorige Bildschirm zurück.
    global letzter_dump
    r = subprocess.run(["adb", "shell", "rm -f /sdcard/ui.xml; uiautomator dump /sdcard/ui.xml"], capture_output=True, text=True)
    letzter_dump = r.stdout + r.stderr
    x = adb("shell", "cat", "/sdcard/ui.xml", check=False)
    # Auf ausgelasteten Rechnern meldet Android „System UI/Launcher reagiert nicht“ über der App. Fremde Dialoge
    # dieser Art wegtippen – einer über fpt selbst bleibt stehen und lässt den Test scheitern.
    m = re.search(r'text="([^"]*(?:isn.{1,6}t responding|reagiert nicht)[^"]*)"', x)
    if m and "fpt" not in m.group(1).lower():
        print("        (Systemdialog weggetippt: %s)" % m.group(1), flush=True)
        for node in re.findall(r'<node [^>]*>', x):
            if re.search(r'text="(Wait|Warten)"', node):
                x1, y1, x2, y2 = map(int, re.search(r'bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"', node).groups())
                adb("shell", "input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))
    return x


def wait_text(pattern, timeout=60):
    end = time.time() + timeout
    x = ""
    while time.time() < end:
        x = dump()
        if re.search(pattern, x):
            return x
        time.sleep(2)
    return None


def tap_text(pattern, timeout=60):
    # Muster gilt für den Text eines einzelnen Elements (^…$ = genau dieser Text), nicht für die ganze XML.
    end = time.time() + timeout
    while time.time() < end:
        for node in re.finditer(r'<node [^>]*>', dump()):
            n = node.group(0)
            t = re.search(r'text="([^"]*)"', n)
            if t and re.search(pattern, t.group(1)):
                b = re.search(r'bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"', n)
                x1, y1, x2, y2 = map(int, b.groups())
                adb("shell", "input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))
                return True
        time.sleep(2)
    return False


def version():
    m = re.search(r"versionName=(\S+)", adb("shell", "dumpsys", "package", PKG, check=False))
    return m.group(1) if m else None


def build(ver, out):
    env = dict(os.environ, VERSION=ver, OUT=out, DEBUG="1")
    subprocess.run([os.path.join(ROOT, "android", "build.sh")], check=True, env=env)


tmp = tempfile.mkdtemp()
old_apk, new_apk = os.path.join(tmp, "old.apk"), os.path.join(tmp, "fpt-fernbedienung.apk")
build("0.0.1", old_apk)
build("9.9.9", new_apk)
sh("go", "build", "-o", os.path.join(tmp, "fpt"), os.path.join(ROOT, "cmd", "fpt"))

adb("uninstall", PKG, check=False)
adb("install", "-r", old_apk)
ok(version() == "0.0.1", "App 0.0.1 installiert", "Installation fehlgeschlagen")

# --- 1. echte fpt-Fernbedienung, Link wie aus dem QR-Code ---
env = dict(os.environ, FPT_NO_ELEVATE="1", FPT_SIM="1", HOME=tmp, XDG_CONFIG_HOME=tmp + "/.c")
fpt = subprocess.Popen([os.path.join(tmp, "fpt"), "gui", "--remote", "--listen", "127.0.0.1:8444", "--no-window", "--no-color"],
                       stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=env, text=True)
url = None
t0 = time.time()
buf = ""
while time.time() - t0 < 30 and not url:
    line = fpt.stdout.readline()
    buf += line
    m = re.search(r"https://127\.0\.0\.1:8444/\?t=[0-9a-f]+&k=[A-Za-z0-9_-]{22}", line)
    if m:
        url = m.group(0)
ok(url is not None, "fpt-Fernbedienung läuft: %s" % url, "fpt lieferte keinen Link mit Schlüssel: %s" % buf[-500:])
threading.Thread(target=lambda: [None for _ in fpt.stdout], daemon=True).start()
adb("reverse", "tcp:8444", "tcp:8444")


def open_link(u):
    adb("shell", "am", "start", "-W", "-a", "android.intent.action.VIEW", "-d", "'%s'" % u, "-n", PKG + "/.MainActivity")


open_link(url)
x = wait_text(r'text="(Übersicht|Overview)"', 90)
screen("1-oberflaeche")
ok(x is not None, "QR-Link geöffnet: fpt-Oberfläche in der App (Schlüssel bestätigt, keine Warnung)", "fpt-Oberfläche erschien nicht in der App")
ok(x is not None and re.search(r'text="(Löschen|Erase)"', x) is not None, "Handy-Ansicht mit Tabs unten", "Tabs der Handy-Ansicht fehlen")
adb("shell", "am", "force-stop", PKG)

# --- 2. falscher Schlüssel ---
k = url[-22:]
bad = url[:-22] + ("A" if k[0] != "A" else "B") + k[1:]
open_link(bad)
x = wait_text(r'(Schlüssel passt nicht|Key does not match)', 60)
screen("2-falscher-schluessel")
ok(x is not None and not re.search(r'text="(Übersicht|Overview)"', x), "falscher Schlüssel: App verbindet nicht und meldet es", "falscher Schlüssel nicht erkannt")
adb("shell", "am", "force-stop", PKG)
fpt.terminate()

# --- 3. Selbst-Aktualisierung ---
srv = os.path.join(tmp, "rel")
os.makedirs(srv)
os.replace(new_apk, os.path.join(srv, "fpt-fernbedienung.apk"))
good = hashlib.sha256(open(os.path.join(srv, "fpt-fernbedienung.apk"), "rb").read()).hexdigest()


def publish(sumline):
    open(os.path.join(srv, "SHA256SUMS.txt"), "w").write(sumline + "  fpt-fernbedienung.apk\n")
    rel = {"tag_name": "v9.9.9", "html_url": "http://127.0.0.1:8090/",
           "assets": [{"name": "fpt-fernbedienung.apk", "browser_download_url": "http://127.0.0.1:8090/fpt-fernbedienung.apk"},
                      {"name": "SHA256SUMS.txt", "browser_download_url": "http://127.0.0.1:8090/SHA256SUMS.txt"}]}
    open(os.path.join(srv, "latest.json"), "w").write(json.dumps(rel))


class H(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *a, **kw):
        super().__init__(*a, directory=srv, **kw)

    def log_message(self, fmt, *a):
        anfragen.append(time.strftime("%H:%M:%S ") + fmt % a)


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 8090), H)
threading.Thread(target=httpd.serve_forever, daemon=True).start()
adb("reverse", "tcp:8090", "tcp:8090")
adb("shell", "appops", "set", PKG, "REQUEST_INSTALL_PACKAGES", "allow")


def start_app():
    adb("shell", "am", "force-stop", PKG)
    adb("shell", "pm", "clear", PKG)  # „zuletzt geprüft“ vergessen → App prüft beim Start von selbst
    adb("shell", "appops", "set", PKG, "REQUEST_INSTALL_PACKAGES", "allow")
    adb("shell", "am", "start", "-W", "-n", PKG + "/.MainActivity", "--es", "updateApi", "http://127.0.0.1:8090/latest.json")


publish("0" * 64)  # manipulierte Prüfsumme
start_app()
x = wait_text(r'(Neue Version 9\.9\.9|New version 9\.9\.9)', 60)
ok(x is not None, "veraltete App meldet von selbst: neue Version 9.9.9", "App meldet die neue Version nicht")
ok(tap_text(r'^(Jetzt aktualisieren|Update now)$', 30), "„Jetzt aktualisieren“ getippt (falsche Prüfsumme)", "Knopf „Jetzt aktualisieren“ fehlt")
x = wait_text(r'(Prüfsumme stimmt nicht|Checksum mismatch)', 60)
screen("3-pruefsumme-falsch")
ok(x is not None and version() == "0.0.1", "falsche Prüfsumme: nichts installiert, verständliche Meldung", "falsche Prüfsumme nicht abgefangen (Version %s)" % version())

publish(good)
start_app()
ok(wait_text(r'text="(Jetzt aktualisieren|Update now)"', 60) is not None, "App bietet das Update wieder an", "Knopf „Jetzt aktualisieren“ fehlt")
# App beendet und neu geöffnet, Suche erst in 6 Stunden wieder fällig: Der Hinweis muss trotzdem da sein.
adb("shell", "am", "force-stop", PKG)
vorher = len(anfragen)
adb("shell", "am", "start", "-W", "-n", PKG + "/.MainActivity")
ok(wait_text(r'text="(Jetzt aktualisieren|Update now)"', 60) is not None and len(anfragen) == vorher,
   "App neu geöffnet: Hinweis auf 9.9.9 ist noch da, ohne neue Abfrage", "Hinweis auf die neue Version nach dem Neuöffnen verschwunden")
# Zeichnet Android die Ansicht gerade neu, geht ein Tipp ins Leere. Wie ein Mensch dann noch einmal tippen –
# gezählt wird, ob die App wirklich zu laden beginnt.
geladen = False
for _ in range(3):
    if not tap_text(r'^(Jetzt aktualisieren|Update now)$', 30):
        break
    end = time.time() + 15
    while time.time() < end and not geladen:
        geladen = any("SHA256SUMS" in a for a in anfragen[vorher:])
        time.sleep(0.5)
    if geladen:
        break
ok(geladen, "„Jetzt aktualisieren“ getippt, App lädt", "App beginnt nach „Jetzt aktualisieren“ nicht zu laden")
time.sleep(3)
screen("4-installer")
tapped = tap_text(r'^(Update|UPDATE|Aktualisieren|AKTUALISIEREN|Install|INSTALL|Installieren|INSTALLIEREN)$', 60)
ok(tapped, "Android-Installer bestätigt", "Bestätigung des Android-Installers nicht gefunden")
end = time.time() + 90
while time.time() < end and version() != "9.9.9":
    time.sleep(2)
screen("5-aktualisiert")
ok(version() == "9.9.9", "App per Tipp auf 9.9.9 aktualisiert (geladen, Prüfsumme geprüft, installiert)", "Aktualisierung fehlgeschlagen (Version %s)" % version())
httpd.shutdown()

if fails:
    print("FEHLGESCHLAGEN (%d)" % len(fails))
    sys.exit(1)
print("Android-App im Emulator: alles in Ordnung")
