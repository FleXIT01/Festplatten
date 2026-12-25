# Plan für 2.14: stabiler, schneller, leichter zu warten

An der Bedienung ändert sich nichts. Kleine Schritte, nach jedem laufen alle Tests.

## Stabiler
- [x] Schreibfehler werden nirgends mehr verschluckt (volles Laufwerk, Fehler beim Sichern)
- [x] Abbruch und Fehler mitten im Lauf: nichts bleibt hängen, keine halben Ergebnisse
- [x] Tests auf gleichzeitige Zugriffe (Race) und Fuzzing über alle Pakete
- [x] Längen aus fremden Daten überall überlaufsicher, auch auf 32-Bit-Systemen
- [x] Hart abgeschossen (`scripts/abbruchtest.py`): Abbild, Klon, Löschen, Retten, Carving, Sicherung und Verschlüsseln kommen
      danach zum selben Ergebnis

## Schneller
- [x] Messen: Abbild, Klonen, Sichern, Löschen, Retten, Start der Oberfläche
- [x] Die größten Bremsen beheben und in [BENCHMARKS.md](BENCHMARKS.md) nachmessen
- [x] Carving: bei kleinen Dateien schneller als PhotoRec, bei großen Fotos bremst nur noch die Prüfung jedes Fotos

## Leichter zu warten
- [x] Bauplan [AUFBAU.md](AUFBAU.md) ausbauen: Anleitungen für neue Befehle, Assistenten und Dateisysteme
- [x] Prüfung, die neue überlange Funktionen meldet
- [x] Lange Funktionen aufgeteilt: 47 statt 106 über 100 Zeilen, keine mehr über 200
- [x] `app.js` nach Themen getrennt (neun Dateien statt einer mit 1800 Zeilen)
- [x] Texte je Sprache an einer Stelle, mit einem Skript, das fehlende einträgt
- [x] Mehr Tests bei Schwachstellen, zuerst `internal/usb` (36 → 77 % des Codes)
