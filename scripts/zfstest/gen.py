# deterministischer Testinhalt: gen.py ART GRÖSSE SEED
import sys, random
kind, size, seed = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
r = random.Random(seed)
out = sys.stdout.buffer
if kind == "rand":
    out.write(bytes(r.getrandbits(8) for _ in range(size)))
else:
    words = "Festplatte Daten Rettung Sektor Block Prüfsumme Zeile Text Wiederherstellung Kopie Speicher Dateisystem Pool".split()
    buf = bytearray()
    n = 0
    while len(buf) < size:
        buf += (" ".join(r.choice(words) for _ in range(9)) + f" {n}\n").encode()
        n += 1
    out.write(bytes(buf[:size]))
