#!/usr/bin/env python3
"""Wählt die Firmware-Dateien für die Treiber des Live-Systems aus (Teil von build-live.sh).

Aufruf: fwselect.py FIRMWARE_QUELLE ZIEL MODUL.ko ...

Grundlage sind die Firmware-Namen, die jeder Treiber selbst angibt (modinfo -F firmware, auch mit
Platzhaltern wie ath11k/WCN6855/hw2.0/*). Intel-WLAN (iwlwifi) nennt die neueste Schnittstellen-
version; liegt die nicht vor, nimmt der Treiber eine ältere – deshalb wird je Baureihe die höchste
vorhandene Version genommen statt aller (spart über 100 MB). Treiber ohne Angaben (rtw88, rtw89,
ath9k_htc) bekommen ihr ganzes Verzeichnis.
"""
import glob, os, re, shutil, subprocess, sys

src, dst, mods = sys.argv[1], sys.argv[2], sys.argv[3:]
# Nicht für PCs/Laptops: Router-/Server-Chips (Qualcomm IPQ/QCN) und Einplatinenrechner (brcmfmac SDIO)
# – auf ARM (FPT_ARM=1) gehört gerade das WLAN des Raspberry Pi dazu.
EXCLUDE = re.compile(r"ath1[12]k/(IPQ|QCN|QCA6698)" if os.environ.get("FPT_ARM") else r"(ath1[12]k/(IPQ|QCN|QCA6698)|brcm/.*-sdio)")
WHOLE = {"rtw88": ["rtw88"], "rtw89": ["rtw89"], "ath9k_htc": ["ath9k_htc", "htc_*.fw"], "mwifiex": ["mrvl"]}

def strip(p):
    return p[:-4] if p.endswith((".zst", ".xz")) and p[-4] == "." else (p[:-3] if p.endswith(".xz") else p)

files = set()
def add(pattern):
    hits = glob.glob(os.path.join(src, pattern)) + glob.glob(os.path.join(src, pattern + ".zst")) + glob.glob(os.path.join(src, pattern + ".xz"))
    for h in hits:
        if EXCLUDE.search(os.path.relpath(h, src)):
            continue
        if os.path.isdir(h):
            for root, _, fs in os.walk(h):
                for f in fs:
                    if not EXCLUDE.search(os.path.relpath(os.path.join(root, f), src)):
                        files.add(os.path.join(root, f))
        else:
            files.add(h)
    return bool(hits)

missing = 0
for m in mods:
    base = re.sub(r"\.ko(\.zst|\.xz)?$", "", os.path.basename(m)).replace("-", "_")
    for key, pats in WHOLE.items():
        if base.startswith(key):
            for p in pats:
                add(p)
    out = subprocess.run(["modinfo", "-F", "firmware", m], capture_output=True, text=True).stdout.split()
    for fw in out:
        if add(fw):
            continue
        mm = re.match(r"^(iwlwifi-.+)-(\d+)\.ucode$", fw)
        if mm:  # ältere Schnittstellenversion derselben Baureihe
            cands = []
            for h in glob.glob(os.path.join(src, mm.group(1) + "-*.ucode*")):
                v = re.match(r".*-(\d+)\.ucode", h)
                if v and int(v.group(1)) <= int(mm.group(2)):
                    cands.append((int(v.group(1)), h))
            if cands:
                files.add(max(cands)[1])
                continue
        missing += 1
    if base == "iwlwifi":  # Plattformdaten (pnvm) gehören zu den Baureihen
        for h in glob.glob(os.path.join(src, "iwlwifi-*.pnvm*")):
            files.add(h)

# Verknüpfungen (z. B. brcm-Varianten) als echte Dateien kopieren
total = 0
for f in sorted(files):
    rel = os.path.relpath(f, src)
    d = os.path.join(dst, rel)
    os.makedirs(os.path.dirname(d), exist_ok=True)
    shutil.copyfile(f, d)
    total += os.path.getsize(d)
print("Firmware: %d Dateien, %.1f MB (%d genannte Dateien gibt es nicht – meist sehr alte oder Sonderhardware)" % (len(files), total / 1e6, missing))
