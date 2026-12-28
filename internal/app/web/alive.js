'use strict';
// Läuft fpt noch? Antwortet es mehrmals hintereinander nicht, sagt das eine große Meldung – sonst stünde da ein
// Fenster, in dem nichts mehr geht. Ein einzelner Aussetzer zählt nicht; meldet sich fpt wieder, verschwindet sie.

const GONE = { since: 0, fails: 0 };

// fptAlive bekommt das Ergebnis jeder Abfrage der Aufträge (alle 2 Sekunden, im Hintergrund seltener).
function fptAlive(ok) {
  if (ok) { GONE.since = GONE.fails = 0; const old = $('#gone'); if (old) old.remove(); return; }
  if (S.quit || S.restarting) return; // selbst beendet oder Neustart nach dem Aktualisieren
  if (!GONE.since) GONE.since = Date.now();
  if (++GONE.fails < 3 || Date.now() - GONE.since < 6000 || $('#gone')) return;
  const d = document.createElement('div');
  d.id = 'gone';
  // Am Handy (Fernbedienung) kann auch nur das WLAN weg sein, und geschlossen wird dort nichts.
  d.innerHTML = `<div class="gone-box" role="alertdialog" aria-modal="true" aria-labelledby="goneH" aria-describedby="goneP" tabindex="-1">` + (S.info.local === false
    ? '<h1 id="goneH">Keine Verbindung zu fpt</h1><p id="goneP">Prüfe, ob der Rechner eingeschaltet ist und beide Geräte im selben WLAN sind. Läuft fpt dort nicht mehr, starte es neu und scanne den QR-Code noch einmal.</p>'
    : '<h1 id="goneH">fpt läuft nicht mehr.</h1><p id="goneP">Bitte dieses Fenster schließen und fpt neu starten.</p>') + '</div>';
  document.body.appendChild(d);
  d.firstChild.focus();
}

// Abfrage mit Zeitgrenze: Ist das WLAN weg, käme sonst lange weder Antwort noch Fehler.
async function apiAlive(path) {
  const stop = new AbortController(), timer = setTimeout(() => stop.abort(), 10000);
  try {
    const r = await api(path, { cache: 'no-store', signal: stop.signal });
    fptAlive(true);
    return r;
  } catch (e) {
    fptAlive(false);
    throw e;
  } finally { clearTimeout(timer); }
}
