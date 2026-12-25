# Plan für 2.14: stabiler, schneller, leichter zu warten

An der Bedienung ändert sich nichts. Kleine Schritte, nach jedem laufen alle Tests.

## Stabiler
- [x] Schreibfehler werden nirgends mehr verschluckt (volles Laufwerk, Fehler beim Sichern)
- [ ] Abbruch und Fehler mitten im Lauf: nichts bleibt hängen, keine halben Ergebnisse
- [ ] Tests auf gleichzeitige Zugriffe (Race) und Fuzzing über alle Pakete

## Schneller
- [ ] Messen: Abbild, Klonen, Sichern, Löschen, Retten, Start der Oberfläche
- [ ] Die größten Bremsen beheben und in [BENCHMARKS.md](BENCHMARKS.md) nachmessen

## Leichter zu warten
- [ ] Bauplan [AUFBAU.md](AUFBAU.md) ausbauen: Anleitungen für neue Befehle, Assistenten und Dateisysteme
- [x] Prüfung, die neue überlange Funktionen meldet
- [ ] Lange Funktionen aufteilen (Ende 2.13: 106 über 100 Zeilen, 11 über 200), zuerst die schreibenden
- [ ] `internal/app` und `app.js` nach Themen trennen
- [ ] Texte je Sprache an einer Stelle, mit einem Skript, das fehlende einträgt
- [x] Mehr Tests bei Schwachstellen, zuerst `internal/usb` (36 → 78 % des Codes)
