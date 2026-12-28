// Schlafendes Fenster: Edge und Chrome lassen Fenster im Hintergrund einschlafen (Ereignisse „freeze“ und „resume“).
// Playwrights eigener Start hält die Seite „sichtbar“, dort kommt „freeze“ nie. Darum startet dieser Teil Chromium
// selbst und steuert es direkt über CDP (Page.setWebLifecycleState). Braucht Node 22 oder neuer (WebSocket).
'use strict';
const { spawn } = require('child_process');
const fs = require('fs'), path = require('path'), os = require('os');

const warte = ms => new Promise(f => setTimeout(f, ms));
async function bis(was, ms = 15000) {
  for (const ende = Date.now() + ms; Date.now() < ende; await warte(200)) if (await was()) return true;
  return false;
}

// cdp verbindet sich mit der Seite url des gestarteten Chromium und liefert „sende(methode, werte)“.
async function cdp(browser, url) {
  const port = await new Promise((res, rej) => {
    let b = '';
    setTimeout(() => rej(new Error('Chromium meldet keinen Anschluss')), 30000).unref();
    browser.stderr.on('data', d => { b += d; const m = b.match(/ws:\/\/127\.0\.0\.1:(\d+)\//); if (m) res(m[1]); });
  });
  let seite;
  await bis(async () => (seite = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find(x => x.url.startsWith(url.split('?')[0]))));
  const ws = new WebSocket(seite.webSocketDebuggerUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
  const offen = new Map();
  let nr = 0;
  ws.onmessage = m => { const d = JSON.parse(m.data); if (offen.has(d.id)) offen.get(d.id)(d); };
  return (method, params = {}) => new Promise(res => { offen.set(++nr, res); ws.send(JSON.stringify({ id: nr, method, params })); });
}

module.exports = async function schlaf({ chromium, exe, env, cwd, fail, ok }) {
  if (typeof WebSocket === 'undefined') return fail('Schlafendes Fenster: Node 22 oder neuer nötig (WebSocket fehlt)');
  const profil = fs.mkdtempSync(path.join(os.tmpdir(), 'fpt-schlaf-'));
  const fpt = spawn(exe, ['gui', '--no-window', '--no-color'], { cwd, env: { ...env, FPT_GUI_DEBUG: '1' }, stdio: ['ignore', 'pipe', 'pipe'] });
  let anfragen = '', aus = '', browser;
  fpt.stderr.on('data', d => { anfragen += d; });
  fpt.stdout.on('data', d => { aus += d; });
  try {
    let url;
    if (!await bis(() => (url = (aus.match(/http:\/\/127\.0\.0\.1:\d+\/\?t=[0-9a-f]+/) || [])[0]), 30000)) return fail('Schlafendes Fenster: keine Adresse von fpt gui');
    browser = spawn(chromium.executablePath(), ['--headless=new', '--no-sandbox', '--no-first-run', '--disable-background-networking',
      '--disable-component-update', '--remote-debugging-port=0', '--user-data-dir=' + profil, '--app=' + url], { stdio: ['ignore', 'ignore', 'pipe'] });
    const sende = await cdp(browser, url);
    const werte = async js => (await sende('Runtime.evaluate', { expression: js, returnByValue: true })).result?.result?.value;
    const zustand = state => sende('Page.setWebLifecycleState', { state });
    const neu = async (was, tun) => { const ab = anfragen.length; await tun(); return bis(() => anfragen.slice(ab).includes(was), 5000); };

    if (!await bis(() => anfragen.includes('POST /api/heartbeat'))) return fail('Schlafendes Fenster: Seite meldet sich nicht');
    if (await neu('POST /api/sleep', () => zustand('frozen'))) ok('Schlafendes Fenster: vor dem Einschlafen kommt „ich schlafe“ an');
    else fail('Schlafendes Fenster: keine Meldung beim Einschlafen');
    if (await neu('POST /api/heartbeat', () => zustand('active'))) ok('Schlafendes Fenster: beim Aufwachen sofort ein Lebenszeichen');
    else fail('Schlafendes Fenster: kein Lebenszeichen beim Aufwachen');

    // fpt endet, während das Fenster schläft: Beim Aufwachen muss die Meldung erscheinen
    await zustand('frozen');
    fpt.kill();
    await warte(1000);
    await zustand('active');
    const text = () => werte('(document.querySelector("#gone") || {}).textContent || ""');
    let meldung = '';
    await bis(async () => (meldung = await text()), 40000);
    if (/läuft nicht mehr|no longer running/.test(meldung)) ok('Schlafendes Fenster: nach dem Aufwachen steht da, dass fpt nicht mehr läuft');
    else fail(`Schlafendes Fenster: nach dem Aufwachen „${meldung}“`);
  } finally {
    if (browser) browser.kill();
    fpt.kill();
    await warte(500);
    fs.rmSync(profil, { recursive: true, force: true });
  }
};
