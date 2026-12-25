#!/usr/bin/env python3
"""Trägt neue Texte in allen Sprachen ein.

  scripts/texte.py DATEI.json             Texte des Programms   (internal/ui)
  scripts/texte.py --web DATEI.json       Texte der Oberfläche  (internal/app/web)

Die Datei ist eine Liste, je Text ein Eintrag mit allen sieben Sprachen:
  [{"de": "Fertig", "en": "Done", "es": "…", "fr": "…", "it": "…", "nl": "…", "pl": "…"}]

Welche Texte fehlen, sagt der Test:  go test ./internal/ui ./internal/app -run 'Translated|Complete'
Schon vorhandene Texte bleiben, wie sie sind. Fehlt eine Sprache, wird nichts geändert.
"""
import json
import pathlib
import re
import sys

LANGS = ("es", "fr", "it", "nl", "pl")
ROOT = pathlib.Path(__file__).resolve().parent.parent


def quote(text):
    return json.dumps(text, ensure_ascii=False)


def has(source, key, web):
    if not web:
        return "\t{" + quote(key) + ", " in source
    single = "'" + key.replace("\\", "\\\\").replace("'", "\\'") + "'"
    return any(re.search(r"^\s*" + re.escape(k) + r"\s*:", source, re.M) for k in (quote(key), single))


def insert(source, line, web, lang):
    """Hängt die Zeile an das Ende der Liste."""
    if web:
        start = source.index("window.FPT_XL = {" if lang != "en" else "const EN = {")
        end = source.index("\n};", start)
        # Die Tests lesen die Listen als JSON: Komma nach jedem Eintrag außer dem letzten
        return source[:end].rstrip().rstrip(",") + ",\n" + line + source[end:]
    if lang == "en":
        end = source.rindex("\n}\n")
    else:
        end = source.rindex("\n}\n", 0, source.rindex("func init()"))
    return source[:end] + "\n" + line + source[end:]


def main(args):
    web = "--web" in args
    args = [a for a in args if a != "--web"]
    if len(args) != 1 or args[0].startswith("-"):
        sys.exit(__doc__)
    entries = json.loads(pathlib.Path(args[0]).read_text(encoding="utf-8"))
    for e in entries:
        missing = [k for k in ("de", "en") + LANGS if not str(e.get(k, "")).strip()]
        if missing:
            sys.exit(f"Es fehlt {', '.join(missing)}: {e.get('de') or e.get('en')}")
    added = 0
    for lang in ("en",) + LANGS:
        if web:
            path = ROOT / "internal/app/web" / ("i18n.js" if lang == "en" else f"i18n-{lang}.js")
        else:
            path = ROOT / "internal/ui" / ("en.go" if lang == "en" else f"lang_{lang}.go")
        source = path.read_text(encoding="utf-8")
        for e in entries:
            # Schlüssel ist in en der deutsche, in den anderen Sprachen der englische Text
            key, value = (e["de"], e["en"]) if lang == "en" else (e["en"], e[lang])
            if has(source, key, web):
                continue
            line = f"  {quote(key)}: {quote(value)}" if web else "\t{" + quote(key) + ", " + quote(value) + "},"
            source = insert(source, line, web, lang)
            added += 1
        path.write_text(source, encoding="utf-8")
    print(f"{added} Einträge ergänzt")


main(sys.argv[1:])
