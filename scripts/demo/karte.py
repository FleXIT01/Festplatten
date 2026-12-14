#!/usr/bin/env python3
"""Erzeugt eine Demo-Speicherkarte (FAT32-Image) mit Fotos, von denen einige
gelöscht sind – für das Demo-Video (scripts/demo/demo.js).

Aufruf: python3 scripts/demo/karte.py AUSGABE.img
Braucht: Pillow, mkfs.fat (dosfstools), mtools (mcopy, mmd, mdel).
"""
import os, random, subprocess, sys, tempfile
from PIL import Image, ImageDraw, ImageFilter

W, H = 1600, 1067


def landschaft(seed):
    r = random.Random(seed)
    img = Image.new("RGB", (W, H))
    d = ImageDraw.Draw(img)
    # Himmel als Verlauf
    top = (r.randint(40, 90), r.randint(110, 160), r.randint(190, 240))
    bot = (r.randint(200, 250), r.randint(170, 220), r.randint(140, 200))
    for y in range(H):
        t = y / H
        d.line([(0, y), (W, y)], fill=tuple(int(top[i] * (1 - t) + bot[i] * t) for i in range(3)))
    # Sonne
    sx, sy, sr = r.randint(200, W - 200), r.randint(120, 380), r.randint(50, 90)
    d.ellipse([sx - sr, sy - sr, sx + sr, sy + sr], fill=(255, 236, 170))
    # Hügelketten
    for k in range(4):
        base = int(H * (0.45 + 0.13 * k))
        col = (r.randint(20, 60) + 10 * k, r.randint(70, 120) + 15 * k, r.randint(40, 80))
        pts, x, y = [(0, H)], 0, base
        while x <= W:
            pts.append((x, y))
            x += r.randint(40, 120)
            y = max(int(H * 0.3), min(H, y + r.randint(-60, 60)))
        pts.append((W, H))
        d.polygon(pts, fill=col)
    img = img.filter(ImageFilter.GaussianBlur(1.2))
    # Etwas Rauschen, damit es nach Foto aussieht
    noise = Image.effect_noise((W, H), 18).convert("RGB")
    return Image.blend(img, noise, 0.06)


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    out = sys.argv[1]
    with open(out, "wb") as f:
        f.truncate(64 * 1024 * 1024)
    subprocess.run(["mkfs.fat", "-F", "32", "-n", "KAMERA", out], check=True, stdout=subprocess.DEVNULL)
    env = dict(os.environ, MTOOLS_SKIP_CHECK="1")
    subprocess.run(["mmd", "-i", out, "::/DCIM", "::/DCIM/100CANON"], check=True, env=env)
    with tempfile.TemporaryDirectory() as tmp:
        names = []
        for i in range(1, 13):
            n = f"IMG_{i:04d}.JPG"
            p = os.path.join(tmp, n)
            landschaft(i).save(p, "JPEG", quality=88)
            names.append(n)
            subprocess.run(["mcopy", "-i", out, p, "::/DCIM/100CANON/" + n], check=True, env=env)
    # „Versehentlich gelöscht“
    for i in (3, 4, 7, 9, 10):
        subprocess.run(["mdel", "-i", out, f"::/DCIM/100CANON/IMG_{i:04d}.JPG"], check=True, env=env)


if __name__ == "__main__":
    main()
