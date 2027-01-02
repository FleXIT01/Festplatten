// Oberflächentest ALLER Assistenten mit echtem Browser (Playwright + Chromium).
//
// Für jede Aufgabe der Oberfläche – auf Deutsch und auf Englisch – wird der Assistent geöffnet,
// mit Testwerten (Image-Datei, simuliertes Laufwerk, Zielordner) gefüllt und geprüft:
//   * keine JavaScript-Fehler, Befehlsvorschau wird gebildet,
//   * auf Englisch keine vergessenen deutschen Texte (Assistent und Kategorieseiten),
// danach laufen ausgewählte Aufträge wirklich – per Klick, inklusive Bestätigungsdialog –
// gegen Image-Dateien und den Laufwerkssimulator (FPT_SIM=1) und müssen erfolgreich enden.
//
// Aufruf: node scripts/guitest/guitest.js PFAD/ZU/fpt     (aus dem Projektordner)
'use strict';
const playwright = require('playwright');
const BROWSER = process.env.GUITEST_BROWSER || 'chromium'; // chromium, firefox oder webkit (Safari)
const { spawn } = require('child_process');
const { once } = require('events');
const assert = require('node:assert/strict');
const fs = require('fs'), path = require('path'), os = require('os'), zlib = require('zlib');

let fails = 0, proc, share;
// Vorgetäuschte Antwort, so wie fpt sie schickt: die Laufwerksliste mit ?stream=1 zeilenweise (erst alle, dann jedes).
const antwort = (route, json) => {
  const u = new URL(route.request().url());
  return route.fulfill(u.pathname === '/api/disks' && u.searchParams.get('stream')
    ? { contentType: 'application/x-ndjson', body: [json, ...json].map(x => JSON.stringify(x)).join('\n') + '\n' }
    : { json });
};
const fail = (...a) => { fails++; console.log('✖', ...a); };
const ok = (...a) => console.log('✔', ...a);
// Testschlüssel für signierte Veröffentlichungen: das Prüfprogramm (check.sh) baut fpt mit dem
// öffentlichen Teil (-ldflags -X …/updsign.testKey=…); Veröffentlichungen enthalten ihn nie.
const TESTKEY = JSON.parse(fs.readFileSync(path.join(__dirname, 'testkey.json'), 'utf8'));
const signSums = sums => require('crypto').sign(null, Buffer.concat([Buffer.from('fpt-sha256sums-v1\n'), Buffer.from(sums)]),
  require('crypto').createPrivateKey({ key: { kty: 'OKP', crv: 'Ed25519', d: TESTKEY.d, x: TESTKEY.x }, format: 'jwk' })).toString('base64') + '\n';

// Erkennung deutscher Reste in der englischen Oberfläche
const GERMAN = /[äöüÄÖÜß]|\b(und|oder|nicht|kein|keine|bitte|Laufwerk\w*|Datei\w*|Ordner|wählen|Zertifikat\w*|Verfahren|löschen|Zielordner|Quelle|Ziel|Auswählen|Starten|Zusammenfassung|ja|nein)\b/;

(async () => {
  const exe = path.resolve(process.argv[2] || 'fpt');
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'guitest-'));
  const img = path.join(tmp, 'fat16.img');
  fs.writeFileSync(img, zlib.gunzipSync(fs.readFileSync('internal/fsx/testdata/fat16.img.gz')));
  const env = { ...process.env, FPT_SIM: '1', FPT_NO_ELEVATE: '1', HOME: tmp, USERPROFILE: tmp, FPT_KEY_DIR: path.join(tmp, 'schluessel'), FPT_HISTORY: path.join(tmp, 'verlauf.jsonl'), FPT_LANG: '', XDG_CONFIG_HOME: path.join(tmp, '.config') };
  const startGUI = (cwd, bin = exe) => new Promise((res, rej) => {
    proc = spawn(bin, ['gui', '--no-window', '--no-color'], { cwd, env, stdio: ['ignore', 'pipe', 'inherit'] });
    const timer = setTimeout(() => rej(new Error('keine Adresse von fpt gui')), 30000);
    let buf = '';
    proc.stdout.on('data', d => {
      buf += d;
      const m = buf.match(/http:\/\/127\.0\.0\.1:\d+\/\?t=[0-9a-f]+/);
      if (m) { clearTimeout(timer); res(m[0]); }
    });
    proc.once('exit', c => { clearTimeout(timer); rej(new Error('fpt gui beendet: ' + c)); });
    proc.once('error', e => { clearTimeout(timer); rej(e); });
  });
  // Der „Standardbrowser“ dieses Tests schreibt nur auf, was er öffnen soll.
  const opened = path.join(tmp, 'geoeffnet.txt'), fakeBin = path.join(tmp, 'bin');
  fs.mkdirSync(fakeBin);
  fs.writeFileSync(path.join(fakeBin, 'xdg-open'), `#!/bin/sh\nprintf %s "$1" > '${opened}.neu' && mv '${opened}.neu' '${opened}'\n`, { mode: 0o755 });
  env.PATH = fakeBin + path.delimiter + env.PATH;
  let url = await startGUI();
  const api = async (p, body) => {
    const base = new URL(url);
    const headers = { 'X-FPT-Token': base.searchParams.get('t'), 'Content-Type': 'application/json' };
    const response = await fetch(new URL(p, base), body ? { method: 'POST', headers, body: JSON.stringify(body) } : { headers });
    if (!response.ok) throw new Error(await response.text());
    return response.json();
  };

  const browser = await playwright[BROWSER].launch();
  const page = await browser.newPage({ viewport: { width: 1400, height: 900 } });
  const errors = [];
  page.on('pageerror', e => errors.push('JS-Fehler: ' + e.message + ' @ ' + String(e.stack || '').split('\n').slice(1, 3).join(' ').trim()));
  // Verbindungsabbrüche (Test beendet fpt oder startet es neu, Seite wird verlassen) meldet jeder Browser anders.
  page.on('console', m => { if (m.type() === 'error' && !/Failed to load resource|can’t establish a connection to the server|was interrupted while the page was loading/.test(m.text())) errors.push('Konsole: ' + m.text()); });
  const ready = () => page.waitForFunction(() => typeof S !== 'undefined' && S.info && S.info.outDir && S.methods && S.methods.length);

  // Testwerte je Feldtyp setzen und den Assistenten neu zeichnen
  const fill = (id, sim) => page.evaluate(({ id, img, tmp, sim }) => {
    location.hash = '#/task/' + id;
    return new Promise(res => setTimeout(() => {
      for (const f of W.t.fields) {
        switch (f.type) {
          case 'disk': W.val[f.k] = f.allowFile ? img : sim; if (f.save) W.val[f.k] = tmp + '/ziel-' + id + '.img'; break;
          case 'disks': W.val[f.k] = [img, img, 'missing']; break;
          case 'files': W.val[f.k] = [img]; break;
          case 'file': if (!f.opt) W.val[f.k] = img; break;
          case 'save': if (!f.opt) W.val[f.k] = tmp + '/aus-' + id + '-' + f.k + (/E01/.test(f.label) ? '.E01' : '.img'); break;
          case 'dir': W.val[f.k] = tmp + '/ordner-' + id + '-' + f.k; break;
          case 'password': W.val[f.k] = 'geheim-Wort-1'; if (f.again) W.val[f.k + '_2'] = W.val[f.k]; break;
          case 'number': if ((W.val[f.k] === '' || W.val[f.k] == null) && !f.opt) W.val[f.k] = 1; break;
          case 'check': case 'select': break;
          default: if (!W.val[f.k] && !f.opt) W.val[f.k] = 'Test';
        }
      }
      renderTask($('#view'));
      res($('#sum .cmd') ? $('#sum .cmd').textContent : '');
    }, 30));
  }, { id, img, tmp, sim });

  // sichtbare Texte (je Textknoten eine Zeile) ohne Befehlsvorschau, Pfade, Eingabefelder
  const visibleText = sel => page.evaluate(sel => {
    const out = [];
    const w = document.createTreeWalker(document.querySelector(sel), NodeFilter.SHOW_TEXT);
    for (let n = w.nextNode(); n; n = w.nextNode()) {
      const el = n.parentElement;
      if (!el || el.closest('.cmd, .mono, select, option, script, style, svg, [hidden], .hidden')) continue;
      const t = n.textContent.trim();
      if (t) out.push(t);
    }
    for (const el of document.querySelectorAll(sel + ' [placeholder], ' + sel + ' [title]')) {
      if (el.placeholder) out.push(el.placeholder);
      if (el.title) out.push(el.title);
    }
    for (const o of document.querySelectorAll(sel + ' select option')) if (o.value !== '' || o.textContent.trim()) out.push(o.textContent.trim());
    return out.join('\n');
  }, sel);
  const germanLines = txt => [...new Set(txt.split('\n').map(s => s.trim()).filter(s => s && GERMAN.test(s) && !/guitest-|fat16|sim:|Festplatten-Toolkit|fpt-Z|fpt-R|“LÖSCHEN”|^\/|^[A-Z]:\\/.test(s)))];

  for (const lang of ['de', 'en']) {
    await page.goto(url);
    await page.evaluate(l => localStorage.setItem('fptLang', l), lang);
    await page.goto(url);
    await ready();
    if (lang === 'de') {
      // CSP: eingeschleustes HTML (z. B. ein Dateiname mit onerror=…) darf nicht ausgeführt werden.
      const before = errors.length;
      const xss = await page.evaluate(() => new Promise(res => {
        const d = document.createElement('div');
        d.innerHTML = '<img src="data:," onerror="window.__xss=1"><img src="x:y" onerror="window.__xss=1">';
        document.body.append(d);
        setTimeout(() => { d.remove(); res(window.__xss === 1); }, 300);
      }));
      errors.splice(before); // die erwartete CSP-Meldung ist kein Fehler
      if (xss) fail('CSP: Inline-Ereignis-Handler wurde ausgeführt'); else ok('CSP blockiert eingeschleuste Inline-Skripte');
    }
    const tasks = await page.evaluate(() => TASKS.map(t => t.id));
    const cats = await page.evaluate(() => CATS.map(c => c[0]));
    let n = 0;
    for (const id of tasks) {
      const before = errors.length;
      const cmd = await fill(id, 'sim:ata:gui-' + id);
      await page.waitForTimeout(40); // Übersetzung per MutationObserver
      if (!cmd.startsWith('fpt ') || cmd.includes('…')) fail(`[${lang}] ${id}: Befehlsvorschau fehlerhaft: ${cmd}`);
      if (lang === 'en') {
        const g = germanLines(await visibleText('#view'));
        if (g.length) fail(`[en] ${id}: deutsche Texte:\n     ` + g.join('\n     '));
      }
      if (errors.length > before) fail(`[${lang}] ${id}:`, errors.slice(before).join(' | '));
      n++;
    }
    for (const c of cats) {
      await page.evaluate(c => { location.hash = '#/cat/' + c; }, c);
      await page.waitForTimeout(60);
      if (lang === 'en') {
        const g = germanLines(await visibleText('#view'));
        if (g.length) fail(`[en] Kategorie ${c}: deutsche Texte:\n     ` + g.join('\n     '));
      }
    }
    for (const h of ['#/', '#/jobs', '#/certs', '#/reports', '#/about']) {
      await page.evaluate(h => { location.hash = h; }, h);
      await page.waitForTimeout(150);
      if (lang === 'en') {
        const g = germanLines(await visibleText('#view'));
        if (g.length) fail(`[en] Seite ${h}: deutsche Texte:\n     ` + g.join('\n     '));
      }
    }
    if (lang === 'en') {
      // Zustände, die der Test als root sonst nie sieht: ohne Administratorrechte, keine Laufwerke
      // (so in der zweiten externen Prüfung aufgefallen – der Hinweis blieb deutsch).
      for (const h of ['#/', '#/task/wipe', '#/task/rescue', '#/about']) {
        await page.evaluate(h => { S.info.admin = false; S.disks = []; renderBanner(); location.hash = h; }, h);
        await page.waitForTimeout(150);
        await page.evaluate(() => { S.info.admin = false; S.disks = []; renderBanner(); if (location.hash === '#/') renderDash($('#view')); });
        await page.waitForTimeout(60);
        const g = germanLines((await visibleText('#view')) + '\n' + (await visibleText('#banner')));
        if (g.length) fail(`[en] ohne Administratorrechte ${h}: deutsche Texte:\n     ` + g.join('\n     '));
      }
      await page.goto(url); // echten Zustand wiederherstellen
      await ready();
    }
    ok(`[${lang}] ${n} Assistenten und ${cats.length} Kategorien geöffnet`);
  }

  // Partitionen bearbeiten ohne Partitionen: eine verständliche Meldung statt eines Programmfehlers
  const peMeldung = async dev => {
    await fill('pedit', 'sim:ata:pe');
    await page.evaluate(d => { if (d) { W.val.dev = d; renderTask($('#view')); } }, dev);
    return page.waitForFunction(() => { const b = document.querySelector('#pe .badbox'); return b && b.textContent; }, null, { timeout: 15000 }).then(h => h.jsonValue()).catch(() => '');
  };
  for (const [name, dev, want] of [['leeres Laufwerk', 'sim:ata:leer', /keine Partitionstabelle|no partition table/], ['Dateisystem ohne Tabelle', '', /keine Partitionen|no partitions/]]) {
    const m = await peMeldung(dev);
    if (!want.test(m)) fail(`Partitionen bearbeiten, ${name}: ${m}`);
    else ok(`Partitionen bearbeiten sagt bei „${name}“, woran es liegt`);
  }

  // fpt weg: große Meldung; ein kurzer Aussetzer zählt nicht, und kommt fpt wieder, verschwindet sie
  {
    const auftraege = u => u.pathname === '/api/jobs', weg = r => r.abort('connectionrefused');
    const sichtbar = () => page.evaluate(() => { const g = document.querySelector('#gone'); return g ? g.textContent : ''; });
    await page.route(auftraege, weg);
    await page.waitForTimeout(3000);
    await page.unroute(auftraege, weg);
    await page.waitForTimeout(6000);
    if (await sichtbar()) fail('Meldung „läuft nicht mehr“ schon nach einem kurzen Aussetzer');
    for (const [name, lokal, want] of [['am Rechner', true, /läuft nicht mehr|no longer running/], ['am Handy', false, /Keine Verbindung|No connection/]]) {
      await page.evaluate(l => { S.info.local = l; }, lokal);
      await page.route(auftraege, weg);
      const text = await page.waitForSelector('#gone', { timeout: 30000 }).then(sichtbar).catch(() => '');
      await page.unroute(auftraege, weg);
      const fort = await page.waitForSelector('#gone', { state: 'detached', timeout: 15000 }).then(() => true).catch(() => false);
      if (!want.test(text) || !fort) fail(`fpt weg, ${name}: „${text}“, ${fort ? 'wieder verschwunden' : 'bleibt stehen'}`);
      else ok(`fpt weg, ${name}: Meldung kommt und geht wieder`);
    }
    await page.evaluate(() => { S.info.local = true; });
  }
  if (BROWSER === 'chromium') await require('./schlaf')({ chromium: playwright.chromium, exe, env, cwd: tmp, fail, ok });

  // Ausgewählte Aufträge wirklich ausführen (per Klick auf „Starten“, Bestätigung wie ein Mensch)
  const runs = [
    ['undelete', 'sim:ata:r1'], ['carve', 'sim:ata:r2'], ['pscan', 'sim:ata:r3'], ['imgc', 'sim:ata:r4'],
    ['rescue', 'sim:ata:r5'], ['smart', 'sim:ata:r6'], ['info', 'sim:ata:r7'], ['caps', 'sim:nvme:r8'],
    ['hpa', 'sim:ata:r9'], ['clone', 'sim:ata:r10'], ['wipe', 'sim:ata:r11'], ['fzugang', 'sim:ata:r12'],
    ['pbak', 'sim:ata:r13'], ['imgv', 'sim:ata:r14'], ['datamap', 'sim:ata:r15'], ['slack', 'sim:ata:r16'],
    ['encdev', 'sim:ata:r17'], ['encfile', ''], ['enczip', ''], ['deczip', ''],
  ];
  let fullRescue;
  for (const lang of ['de', 'en']) {
    await page.evaluate(l => localStorage.setItem('fptLang', l), lang);
    await page.goto(url);
    await ready();
    for (const [id, sim] of runs) {
      if (lang === 'en' && !['smart', 'wipe', 'undelete', 'datamap', 'encdev', 'enczip'].includes(id)) continue;
      const have = await page.evaluate(id => !!TASKS.find(t => t.id === id), id);
      if (!have) { fail(`Aufgabe ${id} gibt es nicht`); continue; }
      await fill(id, sim);
      if (id === 'wipe') await page.evaluate(() => { W.val.method = 'zero'; W.val.verify = 'last'; renderTask($('#view')); });
      if (id === 'fzugang') await page.evaluate(() => { W.val.name = 'Testzugang'; renderTask($('#view')); });
      if (id === 'encdev') { // Kennwortfehler zeigt die Seite sofort, nicht erst der Auftrag
        for (const [a, b] of [['kurz', 'kurz'], [' Leerzeichen', ' Leerzeichen'], ['geheim-Wort-1', 'geheim-Wort-2']]) {
          await page.fill('#f-key', a); await page.fill('#f-key_2', b); await page.click('#startBtn');
          await page.waitForTimeout(150);
          if (await page.locator('#confIn').isVisible() || await page.locator('#askOk').count() || !await page.locator('.toast').count()) fail(`[${lang}] Kennwort „${a}“/„${b}“ angenommen`);
        }
        await page.fill('#f-key', 'geheim-Wort-1'); await page.fill('#f-key_2', 'geheim-Wort-1');
        await page.evaluate(() => document.querySelectorAll('.toast').forEach(t => t.remove()));
        // „Dateien behalten“ ist voreingestellt: nur eine Rückfrage, kein „LÖSCHEN“; abbrechen startet nichts
        const cmd = await page.evaluate(() => taskArgs().join(' '));
        if (!/--keep/.test(cmd) || await page.locator('#f-fs').count()) fail(`[${lang}] Dateien behalten nicht voreingestellt: ${cmd}`);
        await page.click('#startBtn');
        const asked = await page.locator('#askOk').waitFor({ timeout: 5000 }).then(() => true).catch(() => false);
        if (!asked || await page.locator('#confIn').count()) fail(`[${lang}] Dateien behalten: falsche Rückfrage`);
        else ok(`[${lang}] Dateien behalten fragt nur nach`);
        await page.keyboard.press('Escape'); await page.waitForTimeout(200);
        if (/^#\/job\//.test(await page.evaluate(() => location.hash))) fail(`[${lang}] trotz Abbrechen gestartet`);
        await page.evaluate(() => { W.val.mode = 'leeren'; renderTask($('#view')); });
      }
      if (id === 'encfile') await page.evaluate(() => { W.val.size = '20M'; renderTask($('#view')); });
      if (id === 'enczip') await page.evaluate(out => { W.val.out = out; renderTask($('#view')); }, `${tmp}/sicher-${lang}.zip`);
      if (id === 'deczip') await page.evaluate(f => { W.val.file = f; renderTask($('#view')); }, `${tmp}/sicher-de.zip`);
      if (id === 'imgv') await page.evaluate(img => { W.val.file = img; renderTask($('#view')); }, img);
      const rescueStatus = url => url.pathname === '/api/job' || url.pathname === '/api/stream';
      let loadedPending = false;
      if (id === 'rescue') {
        await page.route(rescueStatus, async route => {
          if (new URL(route.request().url()).pathname === '/api/stream') { await route.abort(); return; }
          if (loadedPending) { await route.continue(); return; }
          // Auftrag erscheint beim Öffnen noch laufend. Die Abschlussmeldung im Stream erreicht die Seite nicht.
          const response = await route.fetch();
          const job = await response.json();
          loadedPending = true;
          await route.fulfill({ response, json: { ...job, done: false } });
        });
      }
      await page.click('#startBtn');
      if (id === 'rescue') {
        const confirm = page.locator('#rescueConfirm');
        await confirm.waitFor({ timeout: 10000 });
        const target = await page.evaluate(() => W.val.dst);
        if (fs.existsSync(target) || fs.existsSync(target + '.map')) fail('Rettungsvorschau hat das Ziel oder die Map angelegt');
        await confirm.click();
      }
      await page.waitForTimeout(100);
      if (id === 'wipe') { // Bestätigungsdialog nennt Vorgehen und geschätzte Dauer, bevor gelöscht wird
        const want = lang === 'en' ? /Estimated duration:/ : /Geschätzte Dauer:/;
        const plan = await page.waitForFunction(re => { const el = document.querySelector('#confPlan'); return el && new RegExp(re).test(el.textContent) && el.textContent; }, want.source, { timeout: 20000 }).then(h => h.jsonValue()).catch(() => '');
        if (!plan) fail(`[${lang}] wipe: Bestätigungsdialog ohne geschätzte Dauer`);
        else if (lang === 'en' && /Geschätzt|Vorgehen|Laufwerksart/.test(plan)) fail('[en] wipe: Dialog mit deutschem Vorgehen: ' + plan);
        else ok(`[${lang}] Löschdialog nennt Vorgehen und Dauer`);
      }
      if (await page.locator('#confIn').isVisible().catch(() => false)) {
        await page.fill('#confIn', 'LÖSCHEN');
        if (id === 'encdev') { // mit Enter bestätigen: Dialog bleibt zu, genau ein Auftrag (früher ging er gleich wieder auf)
          let posts = 0;
          const count = r => { if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/run') posts++; };
          page.on('request', count);
          await page.keyboard.press('Enter');
          await page.waitForTimeout(400);
          page.off('request', count);
          if (await page.locator('#confIn').isVisible().catch(() => false)) fail(`[${lang}] Bestätigungsdialog nach Enter wieder offen`);
          else if (posts !== 1) fail(`[${lang}] Enter im Dialog: ${posts} Aufträge statt 1`);
          else ok(`[${lang}] Enter bestätigt genau einmal`);
        } else await page.click('#confOk');
      }
      await page.waitForFunction(() => /^#\/job\//.test(location.hash), null, { timeout: 10000 }).catch(() => {});
      const jid = await page.evaluate(() => (location.hash.match(/#\/job\/(.+)/) || [])[1]);
      if (!jid) {
        if (id === 'rescue') await page.unroute(rescueStatus);
        fail(`[${lang}] ${id}: kein Auftrag gestartet (${await page.evaluate(() => [...document.querySelectorAll('.toast')].map(t => t.textContent).join(' | '))})`);
        continue;
      }
      let j;
      for (let i = 0; i < 240; i++) { j = await api('/api/job?id=' + jid); if (j.done) break; await new Promise(r => setTimeout(r, 250)); }
      if (id === 'rescue') {
        try {
          await page.locator('#jstat .ok').waitFor({ timeout: 8000 });
          if (!loadedPending) fail('Rettung: kein laufender Status vor der Statusprüfung angekommen');
          else ok('Rettung trotz unterbrochenem Live-Stream als abgeschlossen angezeigt');
        } catch (e) { fail('Rettung: Abschluss fehlt ohne Live-Stream'); }
        finally { await page.unroute(rescueStatus); }
      }
      const lines = (j.lines || []).join('\n');
      if (!j.done || j.code !== 0) { fail(`[${lang}] ${id}: Auftrag endete mit ${j.code}\n` + lines.split('\n').slice(-8).join('\n')); continue; }
      if (lang === 'en' && /[äöüß]/.test(lines.replace(/\/\S+/g, ''))) fail(`[en] ${id}: deutsche Meldungen im Auftrag:\n` + lines.split('\n').filter(l => /[äöüß]/.test(l)).slice(0, 8).join('\n'));
      ok(`[${lang}] Auftrag ${id} erfolgreich`);
      if (id === 'rescue') {
        await page.locator('#jresult').getByText('Vollständig gerettet').waitFor();
        assert.equal(await page.locator('#resumeRescue').count(), 0);
        assert.equal(j.rescue.rescued_bytes, fs.statSync(img).size);
        fullRescue = j;
      }
      if (id === 'datamap') { // Karte erscheint eingebettet im Auftrag, mit Bild und Legende
        const fr = page.frameLocator('#jresult iframe');
        try {
          await fr.locator('#map').waitFor({ timeout: 10000 });
          const legend = await fr.locator('table').first().textContent();
          if (!/Nullen|%/.test(legend)) fail(`[${lang}] Datenkarte: Legende fehlt: ${legend}`);
          else ok(`[${lang}] Datenkarte eingebettet angezeigt`);
        } catch (e) {
          const src = await page.locator('#jresult iframe').getAttribute('src').catch(() => '');
          const r = src ? await page.evaluate(async u => { const x = await fetch(u); return x.status + ' ' + (await x.text()).slice(0, 200); }, src) : 'kein iframe';
          fail(`[${lang}] Datenkarte nicht im Auftrag angezeigt: ${src} → ${r}`);
        }
      }
      if (id === 'undelete') { // Vorschau der ersten gefundenen Datei
        await page.waitForSelector('button[data-pv]', { timeout: 10000 }).catch(() => {});
        const pv = page.locator('button[data-pv]').first();
        if (!(await pv.count())) { fail(`[${lang}] undelete: kein Vorschau-Knopf`); continue; }
        await pv.click();
        await page.waitForFunction(() => { const b = document.querySelector('#pv'); return b && !/wird geladen|Loading preview/.test(b.textContent); }, null, { timeout: 30000 }).catch(() => {});
        const res = await page.evaluate(() => { const b = document.querySelector('#pv'); return b ? { bad: !!b.querySelector('.badbox'), html: b.innerHTML.slice(0, 300) } : null; });
        if (!res || res.bad || !/<pre|<img|<video|<audio|<iframe/.test(res.html)) fail(`[${lang}] Vorschau: ${res && res.html}`);
        else ok(`[${lang}] Vorschau einer gefundenen Datei`);
        await page.evaluate(() => closeModal());
        // Miniaturen laden über dieselbe Schnittstelle – auch sie brauchen den Zugangsschlüssel
        const thumb = await page.evaluate(async () => {
          const j = await api('/api/job?id=' + encodeURIComponent(location.hash.split('/')[2]));
          const e = (Array.isArray(j.result) ? j.result : []).find(x => x.size > 0);
          if (!e) return 'keine Datei im Ergebnis';
          const orig = window.fetch; let st = 0;
          window.fetch = async (...a) => { const r = await orig(...a); if (String(a[0]).includes('/api/preview')) st = r.status; return r; };
          try { await loadThumb(j, document.createElement('div'), e); } finally { window.fetch = orig; }
          return st;
        });
        if (thumb !== 200) fail(`[${lang}] Miniatur: /api/preview → ${thumb}`);
        else ok(`[${lang}] Miniatur-Anfrage zugelassen`);
        // Vorschaubilder kommen als blob:-Adresse – die Sicherheitsrichtlinie (CSP) muss sie anzeigen lassen
        const shown = await page.evaluate(async () => {
          const png = Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=='), c => c.charCodeAt(0));
          const im = new Image();
          const done = new Promise(r => { im.onload = () => r(im.naturalWidth); im.onerror = () => r(0); });
          im.src = URL.createObjectURL(new Blob([png], { type: 'image/png' }));
          document.body.appendChild(im);
          const w = await done; im.remove(); return w;
        });
        if (shown !== 1) fail(`[${lang}] Vorschaubild (blob:) wird nicht angezeigt – CSP?`);
        else ok(`[${lang}] Vorschaubilder werden angezeigt`);
      }
    }
  }
  // Verschlüsseln und öffnen: jedes Verfahren per Auswahl, danach Dateien ansehen, kopieren, falsches Kennwort
  const runForm = async (what, wantCode) => {
    await page.click('#startBtn');
    await page.waitForFunction(() => /^#\/job\//.test(location.hash), null, { timeout: 10000 }).catch(() => {});
    const jid = await page.evaluate(() => (location.hash.match(/#\/job\/(.+)/) || [])[1]);
    if (!jid) { fail(`${what}: kein Auftrag (${await page.evaluate(() => [...document.querySelectorAll('.toast')].map(t => t.textContent).join(' | '))})`); return null; }
    let j;
    for (let i = 0; i < 480; i++) { j = await api('/api/job?id=' + jid); if (j.done) break; await new Promise(r => setTimeout(r, 250)); } // VeraCrypt mit falschem Kennwort rechnet lange
    if (!j.done) { fail(`${what}: Auftrag nach 2 Minuten nicht fertig\n` + (j.lines || []).slice(-8).join('\n')); return null; }
    if ((j.code === 0) !== (wantCode === 0)) { fail(`${what}: Auftrag endete mit ${j.code}\n` + (j.lines || []).slice(-8).join('\n')); return null; }
    ok(what);
    return j;
  };
  for (const lang of ['de', 'en']) {
    await page.evaluate(l => localStorage.setItem('fptLang', l), lang);
    await page.goto(url); await ready();
    const T2 = (de, en) => new RegExp(lang === 'de' ? de : en);
    for (const [kind, ext, cipher] of [['veracrypt', 'hc', 'Serpent'], ['luks', 'luks', 'twofish'], ['bitlocker-neu', 'vhd', 'aes128']]) {
      if (lang === 'en' && kind !== 'bitlocker-neu') continue;
      await fill('encfile', '');
      const out = `${tmp}/tresor-${lang}-${kind}`;
      await page.fill('#f-out', out); await page.fill('#f-size', '70M');
      for (const k of ['luks', 'veracrypt', kind]) { // hin- und herschalten: Verfahren und Dateisystem bleiben gültig
        await page.selectOption('#f-kind', k);
        const bad = await page.evaluate(() => ['cipher', 'fs'].filter(k => W.val[k] !== document.querySelector('#f-' + k).value));
        if (bad.length) fail(`encfile ${k}: ${bad} passt nicht zur Auswahl`);
      }
      await page.selectOption('#f-cipher', cipher);
      if (kind === 'bitlocker-neu') await page.fill('#f-keydir', tmp + '/bl-' + lang);
      const j = await runForm(`[${lang}] encfile ${kind} ${cipher}`, 0);
      if (!j) continue;
      if (!j.args.includes(cipher)) fail(`encfile ${kind}: ${cipher} fehlt im Aufruf ${j.args.join(' ')}`);
      const file = `${out}.${ext}`;
      await fill('unlock', '');
      await page.evaluate(f => { W.val.dev = f; W.val.keyfile = W.val.part = ''; W.val.how = 'list'; renderTask($('#view')); }, file);
      if (await runForm(`[${lang}] unlock ${kind}`, 0)) await page.getByText(T2('Das Kennwort stimmt\\. Auf dem Laufwerk liegen noch keine', 'The password is correct\\. There are no files')).waitFor({ timeout: 10000 }).catch(() => fail(`[${lang}] unlock ${kind}: Hinweis fehlt`));
    }
    // echter VeraCrypt-Container mit Dateien
    const vc = path.join(tmp, 'vc-normal.hc');
    fs.copyFileSync('internal/fde/testdata/veracrypt/vc-normal.hc', vc);
    const open = async (how, key) => { await fill('unlock', ''); await page.evaluate(v => { Object.assign(W.val, { part: '', keyfile: '' }, v); renderTask($('#view')); }, { dev: vc, how, key }); };
    await open('list', 'fpt-test-normal');
    if (await runForm(`[${lang}] unlock: Dateien ansehen`, 0)) await page.waitForSelector('button[data-pv]', { timeout: 10000 }).catch(() => fail(`[${lang}] unlock: keine Dateien in der Liste`));
    await open('files', 'fpt-test-normal');
    const dst = `${tmp}/raus-${lang}`;
    await page.evaluate(d => { for (const f of W.t.fields) if (f.type === 'dir') W.val[f.k] = d; renderTask($('#view')); }, dst);
    if (await runForm(`[${lang}] unlock: Dateien kopieren`, 0) && !(fs.existsSync(dst) && fs.readdirSync(dst).length)) fail(`[${lang}] unlock: nichts kopiert`);
    for (const how of ['list', 'check']) {
      await open(how, 'ganz-falsch');
      if (await runForm(`[${lang}] unlock ${how}: falsches Kennwort abgelehnt`, 1)) {
        await page.locator('#jresult .badbox').getByText(T2('ließ sich nicht öffnen', 'could not be opened')).waitFor({ timeout: 10000 }).catch(() => fail(`[${lang}] unlock ${how}: Fehlerkasten fehlt`));
        await page.locator('#jresult .badbox a.btn').click();
        await page.waitForFunction(f => location.hash.startsWith('#/task/unlock') && W && W.val.dev === f, vc, { timeout: 5000 }).catch(() => fail(`[${lang}] unlock ${how}: „Noch einmal versuchen“ öffnet das Laufwerk nicht wieder`));
      }
    }
  }
  if (fullRescue) {
    const { source, target, map_file } = fullRescue.rescue;
    const map = path.join(tmp, 'Fortsetzung & Stand #1.map');
    const total = fs.statSync(source).size;
    const comments = fs.readFileSync(map_file, 'utf8').split('\n').filter(line => line.startsWith('#'));
    // Zwei Sektoren für BadSector und NonTrimmed reservieren, die übrigen bleiben gerettet.
    fs.writeFileSync(map, [...comments, '0x0 ? 1', '0x0 0x200 -', '0x200 0x200 *', `0x400 0x${(total - 1024).toString(16)} +`, ''].join('\n'));
    const partial = await api('/api/run', { args: ['rescue', source, target, '--map=' + path.relative(process.cwd(), map), '--resume-only', '--no-trim', '--no-scrape', '--retries', '0'] });
    await page.goto(url + '#/job/' + partial.id);
    await page.locator('#resumeRescue').waitFor();
    const saved = await api('/api/job?id=' + partial.id);
    assert.equal(saved.code, 0);
    const snapshotSummary = ({ source, target, map_file, rescued_bytes, bad_bytes, pending_bytes, has_map }) =>
      ({ source, target, map_file, rescued_bytes, bad_bytes, pending_bytes, has_map });
    assert.deepEqual(snapshotSummary(saved.rescue), { source, target, map_file: map, rescued_bytes: total - 1024, bad_bytes: 512, pending_bytes: 512, has_map: true });

    const exited = once(proc, 'exit');
    proc.kill();
    await exited;
    url = await startGUI(tmp);
    await page.goto(url + '#/jobs');
    await page.locator(`#jobList [href="#/job/${partial.id}"]`).click();
    await page.locator('#jresult').getByText('Rettung unvollständig').waitFor();
    assert.equal(await page.locator('#jresult .kv span').filter({ hasText: /^512 B$/ }).count(), 2);
    assert.deepEqual((await api('/api/job?id=' + partial.id)).rescue, saved.rescue);
    await page.locator('#rescueMap').click();
    await page.locator('#rescueMapDetails').getByText('Unlesbar', { exact: true }).waitFor();
    await page.locator('#rescueMapDetails').getByText('Offen', { exact: true }).waitFor();
    const download = page.waitForEvent('download');
    await page.locator('#exportRescueMap').click();
    const csv = fs.readFileSync(await (await download).path(), 'utf8');
    assert.match(csv, /0,512,unreadable\n512,512,pending/);
    await page.locator('#modal').getByRole('button', { name: 'Schließen' }).click();
    await page.locator('#rescueImage').click();
    await page.locator('#rescuePart').getByText('Ganzes Image').waitFor({ state: 'attached' });
    await page.locator('#browseRescuedFiles').click();
    await page.locator('input[data-k="all"]').waitFor();
    assert.ok(await page.locator('input[data-k="all"]').isChecked());
    assert.equal(new URLSearchParams(new URL(page.url()).hash.split('?')[1]).get('dev'), target);
    await page.locator('#startBtn').click();
    await page.locator('#urec').waitFor();
    await page.goto(url + '#/job/' + partial.id);
    await page.locator('#resumeRescue').waitFor();
    const jobCount = (await api('/api/jobs')).length;
    const mapBefore = fs.readFileSync(map, 'utf8');
    await page.locator('#resumeRescue').click();
    await page.locator('#rescueConfirm').waitFor();
    for (const value of [source, target, map]) await page.locator('#modal').getByText(value, { exact: true }).waitFor();
    assert.equal((await api('/api/jobs')).length, jobCount);
    assert.equal(fs.readFileSync(map, 'utf8'), mapBefore);
    await page.locator('#rescueConfirm').click();
    await page.locator('#jresult .chip.ok').filter({ hasText: /^Vollständig gerettet$/ }).waitFor();
    const resumedID = new URL(page.url()).hash.split('/').pop();
    const resumed = await api('/api/job?id=' + resumedID);
    assert.deepEqual(snapshotSummary(resumed.rescue), { source, target, map_file: map, rescued_bytes: total, bad_bytes: 0, pending_bytes: 0, has_map: true });
    assert.deepEqual((await api('/api/job?id=' + partial.id)).rescue, saved.rescue);
    assert.equal(await (await fetch(new URL('/api/rescue-map?' + new URLSearchParams({ id: partial.id, format: 'csv', t: new URL(url).searchParams.get('t') }), url))).text(), csv);
    ok('Rettungskarte, CSV und Dateisuche nach Neustart geprüft; Fortsetzung erhält den früheren Stand');

    share = spawn(exe, ['--no-color', 'serve', img, '--listen', '127.0.0.1:0'], { env, stdio: ['ignore', 'pipe', 'inherit'] });
    const connection = await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('keine Adresse der Netzwerkfreigabe')), 10000);
      let output = '';
      share.stdout.on('data', chunk => {
        output += chunk;
        const address = output.match(/fpt:\/\/[^\s]+\?fp=[0-9a-f]+&token=[0-9a-f]+\s/);
        if (address) { clearTimeout(timer); resolve(new URL(address[0].trim())); }
      });
      share.once('error', e => { clearTimeout(timer); reject(e); });
    });
    connection.hostname = '127.0.0.1';
    const token = connection.searchParams.get('token');
    const localImage = path.join(tmp, 'netz.img');
    await page.goto(url + '#/task/remote');
    await page.locator('input[data-k="url"]').fill(connection.toString());
    await page.locator('input[data-k="dst"]').fill(localImage);
    await page.locator('#startBtn').click();
    await page.locator('#rescueConfirm').click();
    await page.locator('#jresult .chip.ok').filter({ hasText: /^Vollständig gerettet$/ }).waitFor();
    const network = await api('/api/job?id=' + new URL(page.url()).hash.split('/').pop());
    connection.searchParams.delete('token');
    assert.equal(network.rescue.source, connection.toString());
    assert.ok(!JSON.stringify(network).includes(token));
    const networkMap = network.rescue.map_file;
    const header = fs.readFileSync(networkMap, 'utf8').split('\n').filter(line => line.startsWith('#'));
    fs.writeFileSync(networkMap, [...header, '0x0 ? 1', '0x0 0x200 -', `0x200 0x${(total - 512).toString(16)} +`, ''].join('\n'));
    const remotePartial = await api('/api/run', {
      args: ['rescue', connection.toString(), localImage, '--map=' + networkMap, '--resume-only', '--retries', '0'],
      env: { FPT_TOKEN: token },
    });
    await page.goto(url + '#/job/' + remotePartial.id);
    await page.locator('#resumeRescue').click();
    await page.waitForURL(/#\/task\/remote\?/);
    assert.equal(await page.locator('[data-k="url"]').inputValue(), connection.toString());
    assert.equal(await page.locator('[data-k="dst"]').inputValue(), localImage);
    assert.equal(await page.locator('[data-k="map"]').inputValue(), networkMap);
    assert.equal(await page.locator('[data-k="tok"]').inputValue(), '');
    await page.locator('[data-k="tok"]').fill(token);
    await page.locator('#startBtn').click();
    await page.locator('#rescueConfirm').click();
    await page.locator('#jresult .chip.ok').filter({ hasText: /^Vollständig gerettet$/ }).waitFor();
    const shareExited = once(share, 'exit');
    share.kill();
    await shareExited;
    ok('Netzwerkrettung öffnet den richtigen Assistenten und setzt nach erneuter Anmeldung fort');
  }
  // Fallakte wie ein Anwender: „Prüfen und Bericht“ ohne aktive Fallakte zeigt die Ordnerauswahl
  // (früher: leere Karte und nur „Keine Fallakte aktiv“), ein falscher Ordner wird vor dem Start
  // erkannt; eine angelegte Fallakte bleibt nach einem Neustart von fpt (neuer Port) aktiv.
  {
    await page.evaluate(l => localStorage.setItem('fptLang', l), 'de');
    await page.goto(url);
    await ready();
    await page.evaluate(() => setCase(''));
    await page.evaluate(() => { location.hash = '#/task/fbericht'; });
    const field = page.locator('input[data-k="fall"]');
    await field.waitFor({ timeout: 5000 });
    if (!/Keine Fallakte aktiv/.test(await page.locator('#form').textContent())) fail('Fallakte: Hinweis ohne aktive Fallakte fehlt');
    const jobsBefore = (await api('/api/jobs')).length;
    await field.fill(tmp);
    await page.click('#startBtn');
    const msg = await page.locator('.toast.bad').last().textContent({ timeout: 5000 }).catch(() => '');
    if (!/fall\.json fehlt/.test(msg)) fail('Fallakte: falscher Ordner nicht vor dem Start gemeldet: ' + msg);
    else if ((await api('/api/jobs')).length !== jobsBefore) fail('Fallakte: Auftrag trotz falschem Ordner gestartet');
    else ok('Fallakte: Ordnerauswahl ohne aktive Fallakte, falscher Ordner vor dem Start erkannt');

    const caseDir = path.join(tmp, 'fallakten', 'Fall-GUI');
    const runCase = async (id, values) => {
      await page.evaluate(id => { location.hash = '#/task/' + id; }, id);
      await page.locator('#startBtn').waitFor();
      for (const [k, v] of Object.entries(values)) await page.locator(`input[data-k="${k}"]`).fill(v);
      await page.click('#startBtn');
      if (await page.locator('#confIn').isVisible().catch(() => false)) { await page.fill('#confIn', 'LÖSCHEN'); await page.click('#confOk'); }
      await page.waitForFunction(() => /^#\/job\//.test(location.hash), null, { timeout: 10000 });
      const jid = await page.evaluate(() => location.hash.split('/').pop());
      let j;
      for (let i = 0; i < 120; i++) { j = await api('/api/job?id=' + jid); if (j.done) break; await new Promise(r => setTimeout(r, 250)); }
      if (!j.done || j.code !== 0) throw new Error(`Fallakte ${id}: Auftrag endete mit ${j.code}\n` + (j.lines || []).slice(-8).join('\n'));
    };
    await runCase('fneu', { dir: caseDir, az: 'AZ-GUI-1' });
    // Sprache und Darstellung wie ein Anwender umstellen (Knöpfe in der Seitenleiste)
    await page.evaluate(() => { location.hash = '#/'; });
    if (await page.evaluate(() => document.documentElement.dataset.theme) !== 'dark') await page.click('#themeBtn');
    await Promise.all([page.waitForEvent('load'), page.selectOption('#langSel', 'en')]);
    await ready();
    if (await page.evaluate(() => LANG) !== 'en') fail('Sprache: Umschalten auf Englisch wirkt nicht');
    const exited = once(proc, 'exit');
    proc.kill();
    await exited;
    const oldURL = url;
    url = await startGUI(tmp);
    if (new URL(url).port === new URL(oldURL).port) fail('Fallakte: Neustart lief auf demselben Port – Test aussagelos');
    await page.goto(url);
    await ready();
    await page.waitForFunction(dir => S.fall === dir, caseDir, { timeout: 5000 }).catch(() => {});
    const prefs = await page.evaluate(() => [LANG, document.documentElement.dataset.theme, localStorage.getItem('fptLang')]);
    if (prefs[2] !== null) fail('Test aussagelos: Browser-Speicher des neuen Ports nicht leer');
    if (prefs[0] !== 'en' || prefs[1] !== 'dark') fail(`Sprache/Darstellung nach Neustart verloren: ${prefs[0]}/${prefs[1]}`);
    else ok('Sprache (Englisch) und Darstellung (dunkel) nach Neustart von fpt erhalten');
    await page.evaluate(() => post('/api/prefs', { theme: 'light' }));
    await Promise.all([page.waitForEvent('load'), page.evaluate(() => setLang('de'))]);
    await ready();
    const active = await page.evaluate(() => S.fall);
    if (active !== caseDir) fail(`Fallakte: nach Neustart nicht mehr aktiv (${active || 'keine'})`);
    else if (!(await page.locator('#banner').textContent()).includes(caseDir)) fail('Fallakte: Hinweisleiste nach Neustart fehlt');
    else {
      await page.evaluate(() => { location.hash = '#/task/fbericht'; });
      await page.locator('input[data-k="fall"]').waitFor();
      if (await page.locator('input[data-k="fall"]').inputValue() !== caseDir) fail('Fallakte: Bericht nicht mit aktiver Fallakte vorbelegt');
      await runCase('fbericht', {});
      if (!fs.existsSync(path.join(caseDir, 'bericht.html'))) fail('Fallakte: bericht.html fehlt');
      else ok('Fallakte angelegt, nach Neustart von fpt (neuer Port) weiter aktiv, Bericht erzeugt');
    }
    await page.evaluate(() => setCase(''));
  }
  // Snapshot-Kette mit Basis in einem anderen Ordner: Feld „Basisdatei“ erscheint nur bei
  // differenziellen Image-Dateien und wird als FPT_BASIS an den Auftrag übergeben.
  {
    await page.goto(url);
    await ready();
    const snap = path.join(tmp, 'snap.qcow2'), basis = path.join(tmp, 'basis', 'basis.qcow2');
    await page.evaluate(s => { location.hash = '#/task/imgc?src=' + encodeURIComponent(s); }, path.join(tmp, 'sicherung.img'));
    await page.locator('#startBtn').waitFor();
    const hiddenForImg = await page.locator('input[data-k="basis"]').count() === 0;
    await page.evaluate(s => { location.hash = '#/task/imgc?src=' + encodeURIComponent(s); }, snap);
    const field = page.locator('input[data-k="basis"]');
    await field.waitFor({ timeout: 5000 }).catch(() => {});
    if (!hiddenForImg) fail('Basisdatei: Feld auch bei normalem Image sichtbar');
    else if (!(await field.count())) fail('Basisdatei: Feld fehlt bei Snapshot-Datei (.qcow2)');
    else {
      await field.fill(basis);
      let sent = null;
      const isRun = u => u.pathname === '/api/run';
      await page.route(isRun, async route => { sent = route.request().postDataJSON(); await route.fulfill({ status: 500, body: 'abgefangen' }); });
      await page.click('#startBtn');
      for (let i = 0; i < 40 && !sent; i++) await page.waitForTimeout(100);
      await page.unroute(isRun);
      if (!sent || sent.env?.FPT_BASIS !== basis) fail('Basisdatei: nicht als FPT_BASIS an den Auftrag übergeben: ' + JSON.stringify(sent && sent.env));
      else ok('Basisdatei: Feld nur bei Snapshot-Dateien, wird als FPT_BASIS übergeben');
    }
  }
  // Langsame Seiten dürfen die inzwischen geöffnete Seite nicht überschreiben: Server künstlich
  // verzögern und schnell weiterklicken. Jeder Zwischenstand der Seite wird mitgeschrieben – die
  // Auftragsliste zeichnet sich z. B. alle 2 s neu und würde ein kurzes Überschreiben sonst verdecken.
  {
    const failsBefore = fails;
    const slow = ms => async route => { await new Promise(r => setTimeout(r, ms)); await route.continue().catch(() => {}); };
    const watch = () => page.evaluate(() => {
      window.__views = [];
      new MutationObserver(() => window.__views.push($('#view').textContent)).observe($('#view'), { childList: true, subtree: true, characterData: true });
    });
    const seen = () => page.evaluate(() => window.__views.join('\n'));
    const isDisks = u => u.pathname === '/api/disks';
    await page.route(isDisks, slow(1500));
    await page.goto(url);
    await ready();
    await page.evaluate(() => { location.hash = '#/task/fbericht'; });
    await watch();
    await page.waitForTimeout(2500);
    if (/Alle angeschlossenen Laufwerke/.test(await seen())) fail('Wettlauf: Übersicht hat den geöffneten Assistenten überschrieben');
    await page.unroute(isDisks);
    const disks = await page.evaluate(() => S.disks.map(d => d.path));
    if (!disks.length) fail('Wettlauf: kein Laufwerk für den Test');
    else {
      // Zwei vorgetäuschte Laufwerke: Prüfrechner haben oft nur eines, und nicht jedes ist lesbar
      const a = '/dev/erstlaufwerk', b = '/dev/zweitlaufwerk';
      const detail = p => ({ json: { size: 1e9, media: 'SSD', info: { path: p, model: 'Test ' + p } } });
      await page.evaluate(ps => { for (const path of ps) S.disks.push({ ...S.disks[0], path }); }, [a, b]);
      const isA = u => u.pathname === '/api/disk' && u.searchParams.get('path') === a;
      const isB = u => u.pathname === '/api/disk' && u.searchParams.get('path') === b;
      await page.route(isA, async r => { await new Promise(f => setTimeout(f, 1500)); await r.fulfill(detail(a)).catch(() => {}); });
      await page.route(isB, r => r.fulfill(detail(b)));
      await page.evaluate(([a, b]) => { location.hash = '#/disk/' + encodeURIComponent(a); setTimeout(() => { window.__views = []; location.hash = '#/disk/' + encodeURIComponent(b); }, 100); }, [a, b]);
      await watch();
      await page.waitForTimeout(3000);
      const after = (await seen()).split('\n').filter(x => x.includes('Laufwerk wird gelesen') === false);
      if (!after.some(x => x.includes(b))) fail('Wettlauf: zweites Laufwerk wurde nicht angezeigt');
      if (after.some(x => x.includes(a) && !x.includes(b))) fail(`Wettlauf: Laufwerk ${a} überschreibt ${b}`);
      await page.unroute(isA);
      await page.unroute(isB);
    }
    const isCerts = u => u.pathname === '/api/certs';
    await page.route(isCerts, slow(1500));
    await page.evaluate(() => { location.hash = '#/certs'; setTimeout(() => { location.hash = '#/jobs'; }, 100); });
    await watch();
    await page.waitForTimeout(2500);
    if (/Prüfkette prüfen/.test(await seen())) fail('Wettlauf: Zertifikatsseite überschreibt die Auftragsliste');
    await page.unroute(isCerts);
    if (fails === failsBefore) ok('Langsame Seiten überschreiben die inzwischen geöffnete Seite nicht (Übersicht, Laufwerk, Zertifikate)');
  }
  // Linux-Stick: Auswahl mit PC- und ARM-Systemen (aus fpt selbst), Befehl passend zur Wahl.
  {
    await page.evaluate(l => localStorage.setItem('fptLang', l), 'de');
    await page.goto(url);
    await ready();
    const sim = 'sim:ata:stick:usb:lx';
    const cmd = await fill('usblinux', sim);
    if (cmd !== 'fpt usb linux ubuntu ' + sim) fail('Linux-Stick: Standardbefehl ' + cmd);
    const opts = await page.$$eval('#view select option', os => os.map(o => o.value + '|' + o.textContent));
    const want = ['ubuntu|PC · Ubuntu Desktop (LTS)', 'raspios-lite:arm64|ARM 64 · Raspberry Pi OS Lite (64 Bit)', 'raspios-lite:armhf|ARM 32 · Raspberry Pi OS Lite (32 Bit)', 'fedora:arm64|ARM 64 · Fedora Workstation (ARM)'];
    const missing = want.filter(w => !opts.some(o => o.startsWith(w)));
    if (missing.length) fail('Linux-Stick: fehlt in der Auswahl: ' + missing.join(', '));
    const cmd2 = await page.evaluate(() => { W.val.distro = 'raspios-lite:armhf'; W.val.keep = true; renderTask($('#view')); return $('#sum .cmd').textContent; });
    if (cmd2 !== 'fpt usb linux raspios-lite:armhf ' + sim + ' --behalten') fail('Linux-Stick: Befehl nach Auswahl ' + cmd2);
    const cmd3 = await page.evaluate(img => { W.val.file = img; renderTask($('#view')); return $('#sum .cmd').textContent; }, img);
    if (cmd3 !== 'fpt usb linux ' + img + ' ' + sim) fail('Linux-Stick: Befehl mit eigener Datei ' + cmd3);
    // Voreinstellungen: nur passende Felder, Kennwörter nie im Befehl.
    const conf = (id, val) => page.evaluate(([id, val]) => { location.hash = '#/task/' + id; Object.assign(W.val, val); renderTask($('#view')); return { cmd: $('#sum .cmd').textContent, text: $('#view').textContent }; }, [id, val]);
    const live = await conf('usblinux', { file: '', distro: 'ubuntu', keep: false, persist: '8G' });
    if (live.cmd !== 'fpt usb linux ubuntu ' + sim + ' --persistence 8G' || /WLAN-Name/.test(live.text)) fail('Linux-Stick mit Datenspeicher: ' + live.cmd);
    const pi = await conf('usblinux', { distro: 'raspios:arm64', host: 'pi', user: 'max', ssh: true, wifi: 'Netz', key: 'GEHEIM12', key2: 'GEHEIM12', wkey: 'GEHEIM34', region: 'de-AT' });
    if (pi.cmd !== 'fpt usb linux raspios:arm64 ' + sim + ' --computer-name pi --local-user max --ssh --wifi Netz --region de-AT' || /GEHEIM/.test(pi.cmd) || !/WLAN-Name/.test(pi.text)) fail('Raspberry-Pi-Stick: ' + pi.cmd);
    const off = await conf('usblinux', { distro: 'fedora', persist: '8G' });
    if (off.cmd !== 'fpt usb linux fedora ' + sim) fail('Fedora-Stick übernimmt fremde Einstellungen: ' + off.cmd);
    if (!missing.length && cmd === 'fpt usb linux ubuntu ' + sim) ok(`Linux-Stick: ${opts.length} Systeme (PC + ARM) zur Wahl, Befehl folgt der Auswahl`);
  }
  // Multiboot-Stick: mehrere Systeme wie ein Mensch aus der Klappliste wählen, eines wieder entfernen.
  {
    const sim = 'sim:ata:stick:usb:lx';
    await fill('usbmb', sim);
    const list = '#view select[data-key="systems"]', names = () => page.$$eval('#view input[aria-label^="Systeme "]', a => a.map(x => x.value));
    for (const id of ['ubuntu', 'fedora', 'debian']) await page.selectOption(list, id);
    const picked = await names(), left = await page.$$eval(list + ' option', o => o.map(x => x.value));
    await page.click('#view button[data-click="listDel"][data-key="systems"][data-i="1"]');
    const cmd = await page.evaluate(img => { W.val.isos = [img]; renderTask($('#view')); return $('#sum .cmd').textContent; }, img), sum = await page.textContent('#sum');
    if (picked.length !== 3 || !/^Ubuntu Desktop/.test(picked[0]) || left.includes('ubuntu') || left.some(x => /arm/.test(x))) fail('Multiboot: Auswahl ' + JSON.stringify([picked, left]));
    else if (!cmd.startsWith('fpt usb multiboot ' + sim + ' --label FPT-BOOT --system ubuntu,debian --iso ' + img) || !/Debian/.test(sum)) fail('Multiboot: Befehl ' + cmd);
    else ok('Multiboot-Stick: Systeme aus der Liste wählen und wieder entfernen');
  }
  // fpt-Live-Stick für ARM: Die Wahl „Für welchen Rechner?“ hängt --arch arm64 an, und die von selbst
  // gefundene ISO (nur Intel/AMD) geht dabei nie mit.
  {
    const failsBefore = fails;
    await page.evaluate(l => localStorage.setItem('fptLang', l), 'de');
    await page.goto(url);
    await ready();
    const sim = 'sim:ata:stick:usb:lx', found = '/gefunden/fpt-live.iso';
    const stick = auto => page.evaluate(([sim, auto]) => { S.info.liveIso = auto; location.hash = '#/jobs'; return new Promise(res => setTimeout(() => { location.hash = '#/task/usblive'; setTimeout(() => { W.val.dev = sim; renderTask($('#view')); res(); }, 30); }, 30)); }, [sim, auto]);
    const view = () => page.evaluate(() => ({ cmd: $('#sum .cmd').textContent, iso: $$('#view input[data-k^="iso"]').map(i => i.value), text: $('#view').textContent }));
    await stick(found);
    let now = await view();
    const choice = await page.$$eval('#f-arch option', o => o.map(x => x.value + '|' + x.textContent));
    if (choice.join(';') !== 'amd64|PC oder Laptop (Intel/AMD);arm64|ARM-PC oder Raspberry Pi 3, 4, 5, Zero 2') fail('Live-Stick: Auswahl „Für welchen Rechner?“ ' + choice.join(';'));
    else {
      if (now.cmd !== `fpt usb live ${sim} --iso ${found}`) fail('Live-Stick Intel/AMD: Befehl ' + now.cmd);
      await page.selectOption('#f-arch', 'arm64');
      now = await view();
      if (now.cmd !== `fpt usb live ${sim} --arch arm64` || now.iso.includes(found) || now.text.includes(found)) fail('Live-Stick ARM: Intel-ISO geht mit oder Befehl falsch: ' + now.cmd + ' ' + now.iso);
      if (!/fpt-live-arm64\.iso beim Start selbst herunter \(ca\. 245 MB/.test(now.text)) fail('Live-Stick ARM: Hilfe nennt nicht die ARM-Datei mit ihrer Größe');
      await page.fill('#view input[data-k^="iso"]', '/eigene/fpt-live-arm64.iso');
      now = await view();
      if (now.cmd !== `fpt usb live ${sim} --iso /eigene/fpt-live-arm64.iso --arch arm64`) fail('Live-Stick ARM mit eigener Datei: ' + now.cmd);
      await page.selectOption('#f-arch', 'amd64');
      now = await view();
      if (now.cmd !== `fpt usb live ${sim} --iso ${found}`) fail('Live-Stick zurück auf Intel/AMD: ' + now.cmd);
      await stick('');
      now = await view();
      if (now.cmd !== `fpt usb live ${sim}` || !/passende fpt-live\.iso beim Start selbst herunter \(ca\. 130 MB/.test(now.text)) fail('Live-Stick ohne gefundene ISO: ' + now.cmd);
    }
    if (/65 MB/.test(now.text)) fail('Live-Stick: alte Größenangabe 65 MB');
    if (fails === failsBefore) ok('Live-Stick: Wahl Intel/AMD oder ARM, ARM ohne die gefundene Intel-ISO');
  }
  // Windows-Reparatur-Stick: eigener Eintrag bei „USB & Start“, ehrlich beschrieben, Befehl mit --repair.
  {
    const failsBefore = fails;
    await page.evaluate(l => localStorage.setItem('fptLang', l), 'de');
    await page.goto(url);
    await ready();
    const sim = 'sim:ata:stick:usb:lx';
    const t = await page.evaluate(() => { const t = TASKS.find(x => x.id === 'usbrepair'); return t && { title: t.title, cat: t.cat, danger: t.danger, desc: t.desc, fields: t.fields.map(f => f.k + ':' + f.type + ':' + f.label) }; });
    if (!t) fail('Windows-Reparatur-Stick: kein Eintrag');
    else {
      if (t.title !== 'Windows-Reparatur-Stick' || t.cat !== 'usb' || t.danger !== 1 || t.fields.join() !== 'iso:file:Windows-ISO,dev:disk:USB-Stick (alle Daten gehen verloren)') fail('Windows-Reparatur-Stick: ' + JSON.stringify(t));
      for (const want of [/dieselbe Ausgabe und Jahresversion/, /ARM-Prozessor.*Windows-ISO für ARM/, /Der Stick wird gelöscht/, /erst nach einer Rückfrage/]) if (!want.test(t.desc)) fail('Windows-Reparatur-Stick: Beschreibung sagt nicht ' + want);
      const cmd = await page.evaluate(([sim, img]) => { location.hash = '#/task/usbrepair'; return new Promise(res => setTimeout(() => { W.val.dev = sim; W.val.iso = img; renderTask($('#view')); res($('#sum .cmd').textContent); }, 30)); }, [sim, img]);
      if (cmd !== `fpt usb windows ${img} ${sim} --repair`) fail('Windows-Reparatur-Stick: Befehl ' + cmd);
    }
    if (fails === failsBefore) ok('Windows-Reparatur-Stick: Eintrag bei USB, ehrliche Beschreibung, Befehl mit --repair');
  }
  // fpt-Live-Stick wie ein Einsteiger: keine ISO vorhanden → fpt lädt sie selbst (hier von einem
  // lokalen Veröffentlichungs-Server), prüft die Prüfsumme, schreibt den (simulierten) Stick und
  // verifiziert ihn. Vorher derselbe Ablauf mit falscher Prüfsumme: dann darf nichts geschrieben werden.
  {
    const rel = path.join(tmp, 'veroeffentlichung');
    fs.mkdirSync(rel);
    const iso = require('crypto').randomBytes(3 << 20);
    const isoSum = require('crypto').createHash('sha256').update(iso).digest('hex');
    const armIso = require('crypto').randomBytes(3 << 20), armSum = require('crypto').createHash('sha256').update(armIso).digest('hex');
    let sums = '0'.repeat(64) + '  fpt-live.iso\n';
    const server = require('http').createServer((req, res) => {
      if (req.url === '/SHA256SUMS.txt') { res.end(sums); return; }
      if (req.url === '/SHA256SUMS.txt.sig') { res.end(signSums(sums)); return; }
      if (req.url === '/fpt-live.iso') { res.setHeader('Content-Length', iso.length); res.end(iso); return; }
      if (req.url === '/fpt-live-arm64.iso') { res.setHeader('Content-Length', armIso.length); res.end(armIso); return; }
      res.statusCode = 404; res.end();
    });
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    const exited = once(proc, 'exit');
    proc.kill();
    await exited;
    env.FPT_RELEASE_URL = `http://127.0.0.1:${server.address().port}`;
    url = await startGUI(tmp); // Arbeitsordner ohne dist/fpt-live.iso, HOME ohne Downloads
    const live = async (sim, wantOK, arch = 'amd64') => {
      const name = arch === 'arm64' ? 'fpt-live-arm64.iso' : 'fpt-live.iso', cached = path.join(tmp, '.cache', 'fpt', name);
      const [data, sum] = arch === 'arm64' ? [armIso, armSum] : [iso, isoSum];
      await page.evaluate(l => localStorage.setItem('fptLang', l), 'de');
      await page.goto(url);
      await ready();
      if (await page.evaluate(() => S.info.liveIso || '')) fail('Live-Stick: ISO schon vorhanden – Download wird nicht geprüft');
      let cmd = await fill('usblive', sim);
      if (arch === 'arm64') { await page.selectOption('#f-arch', arch); cmd = await page.textContent('#sum .cmd'); }
      if (cmd !== 'fpt usb live ' + sim + (arch === 'arm64' ? ' --arch arm64' : '')) fail('Live-Stick: Befehl ohne automatische ISO: ' + cmd);
      await page.click('#startBtn');
      await page.waitForTimeout(100);
      if (await page.locator('#confIn').isVisible().catch(() => false)) {
        await page.fill('#confIn', 'LÖSCHEN');
        await page.click('#confOk');
      }
      await page.waitForFunction(() => /^#\/job\//.test(location.hash), null, { timeout: 10000 }).catch(() => {});
      const jid = await page.evaluate(() => (location.hash.match(/#\/job\/(.+)/) || [])[1]);
      if (!jid) { fail('Live-Stick: kein Auftrag gestartet'); return; }
      let j;
      for (let i = 0; i < 240; i++) { j = await api('/api/job?id=' + jid); if (j.done) break; await new Promise(r => setTimeout(r, 250)); }
      const lines = (j.lines || []).join('\n');
      if (!wantOK) {
        if (j.code === 0 || !/Prüfsumme von fpt-live\.iso stimmt nicht/.test(lines) || /Stick geschrieben/.test(lines)) fail('Live-Stick: falsche Prüfsumme nicht abgewiesen:\n' + lines.split('\n').slice(-6).join('\n'));
        else if (fs.existsSync(cached)) fail('Live-Stick: verworfene ISO liegt im Zwischenspeicher');
        else ok('Live-Stick: Download mit falscher Prüfsumme verworfen, Stick nicht beschrieben');
        return;
      }
      const okAll = j.code === 0 && lines.includes(name + ' geladen und geprüft') && lines.includes('Stick geschrieben') && lines.includes(sum) && /Verifikation erfolgreich/.test(lines) && (arch === 'arm64' ? /Raspberry Pi: Stick oder SD-Karte/ : /Secure Boot darf eingeschaltet/).test(lines);
      if (!okAll) { fail(`Live-Stick: Auftrag endete mit ${j.code}\n` + lines.split('\n').slice(-10).join('\n')); return; }
      if (!fs.existsSync(cached) || !fs.readFileSync(cached).equals(data)) fail('Live-Stick: geladene ISO weicht ab');
      await page.locator('#jstat .ok').waitFor({ timeout: 8000 }).catch(() => fail('Live-Stick: Erfolg nicht angezeigt'));
      ok(`Live-Stick: ${name} selbst geladen, Prüfsumme geprüft, Stick geschrieben und verifiziert (SHA-256 gleich)`);
    };
    await live('sim:ata:stick:usb:l1', false);
    sums = isoSum + '  fpt-live.iso\n' + armSum + '  fpt-live-arm64.iso\n';
    await live('sim:ata:stick:usb:l2', true);
    await live('sim:ata:stick:usb:l3', true, 'arm64');
    server.close();
  }

  // Weitere Sprachen: alle Assistenten, Kategorien und Seiten öffnen; sichtbare Texte, die noch
  // deutsch oder unübersetzt englisch sind, sowie Skriptfehler melden.
  for (const lang of ['en', 'fr', 'it', 'es', 'nl', 'pl']) {
    // wie ein Mensch: Sprache in der Klappliste wählen (speichert in fpt, lädt neu)
    await page.goto(url);
    await ready();
    await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.selectOption('#langSel', lang)]);
    await page.waitForFunction(l => typeof LANG !== 'undefined' && LANG === l, lang, { timeout: 20000 }).catch(() => {});
    await ready();
    const has = await page.evaluate(() => !!window.FPT_XL && Object.keys(window.FPT_XL).length > 500);
    if (!has && lang !== 'en') { fail(`[${lang}] Wörterbuch i18n-${lang}.js nicht geladen`); continue; }
    const leftovers = async where => {
      const txt = await visibleText('#view');
      const bad = await page.evaluate(lines => {
        const xl = window.FPT_XL || {}, out = [];
        const vals = new Set(Object.values(xl)); // z. B. italienisch „Note“ (= Notizen) ist zugleich englisch
        for (const l of lines) if (xl[l] !== undefined && xl[l] !== l && !vals.has(l) && !/^[a-z0-9:._-]+$/.test(l)) out.push('EN: ' + l);
        return out;
      }, [...new Set(txt.split('\n').map(s => s.trim()).filter(Boolean))]);
      // „LÖSCHEN“ tippt man absichtlich deutsch; „ja“ ist auch niederländisch/polnisch
      const g = germanLines(txt).filter(l => !/LÖSCHEN/.test(l) && !(l === 'ja' && (lang === 'nl' || lang === 'pl')))
        .filter(l => !/[ąćęłńóśźżàâçéèêëîïôùûœ¿¡ñ]/i.test(l) || /\b(und|oder|nicht|bitte)\b/.test(l));
      const all = [...bad, ...g.map(l => 'DE: ' + l)];
      if (all.length) fail(`[${lang}] ${where}:\n     ` + all.join('\n     '));
    };
    const tasks = await page.evaluate(() => TASKS.map(t => t.id));
    const cats = await page.evaluate(() => CATS.map(c => c[0]));
    let n = 0;
    for (const id of tasks) {
      const before = errors.length;
      const cmd = await fill(id, 'sim:ata:gui-' + id);
      await page.waitForTimeout(40);
      if (!cmd.startsWith('fpt ') || cmd.includes('…')) fail(`[${lang}] ${id}: Befehlsvorschau fehlerhaft: ${cmd}`);
      await leftovers(id);
      if (errors.length > before) fail(`[${lang}] ${id}:`, errors.slice(before).join(' | '));
      n++;
    }
    for (const c of cats) {
      await page.evaluate(c => { location.hash = '#/cat/' + c; }, c);
      await page.waitForTimeout(60);
      await leftovers('Kategorie ' + c);
    }
    for (const h of ['#/', '#/jobs', '#/certs', '#/reports', '#/about']) {
      await page.evaluate(h => { location.hash = h; }, h);
      await page.waitForTimeout(150);
      await leftovers('Seite ' + h);
    }
    ok(`[${lang}] ${n} Assistenten und ${cats.length} Kategorien geöffnet`);
  }
  await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.selectOption('#langSel', 'de')]);

  // Übersicht mit vorgetäuschten Laufwerken: Filter, Belegung (nie geraten), Empfehlungen, Verlauf, Suche
  // mit der Tastatur, laufende Aufträge ohne Neuzeichnen der Seite, Texte in allen Sprachen.
  {
    const failsBefore = fails;
    const evil = '<img src=x onerror="window.__xss=1">';
    const mk = o => ({ name: '', table: null, virtual: false, removable: false, system: false, transport: 'sata', ...o });
    const disks = [mk({ path: '/dev/a', model: 'Gut SSD', serial: 'A1', size: 1e12, media: 'SSD', health: 'GUT', temp: 35 }),
      mk({ path: '/dev/b', model: 'Alte HDD', serial: 'B1', size: 2e12, media: 'HDD', health: 'SCHLECHT', temp: 60 }),
      mk({ path: '/dev/c', model: evil, serial: '', size: 6e10, media: 'Flash', transport: 'usb', removable: true, health: 'UNBEKANNT', temp: -1 })];
    const asked = [];
    const t0 = Date.now(), job = { id: 'x1', title: 'Laufwerk klonen', args: ['clone'], done: false, code: 0, started: new Date(t0), last: '',
      progress: [{ name: '', label: 'Kopieren', done: 25e9, total: 100e9, rate: 1e8, eta: 750 }] };
    const hist = [20, 10, 1].map((d, i) => ({ time: new Date(t0 - d * 864e5), model: 'm', serial: 's', health: 'GUT', health_percent: 90 - i, temperature_c: 36 + i }));
    const routes = { '/api/smart-changes': () => [{ model: 'Gut SSD', serial: 'A1', kind: 'life', from: 90, to: 78, since: new Date(t0 - 40 * 864e5) }, { model: 'Alte HDD', serial: 'B1', kind: 'life', from: 100, to: 10, since: new Date(t0) }],
      '/api/disks': () => disks, '/api/jobs': () => [job], '/api/smart-history': () => hist, '/api/certs': () => ({ dir: '/z', certs: [{ file: 'zertifikat.json', pdf: 'zertifikat.pdf', kind: 'wipe', device: evil, created: new Date(t0), result: 'ERFOLGREICH', valid: true }] }),
      '/api/usage': u => { const d = u.searchParams.get('path'); asked.push(d); return d === '/dev/a' ? { used: 25e10, known: 1e12, unknown: 0 } : { used: 0, known: 0, unknown: 6e10, reasons: ['LUKS'] }; } };
    const match = u => !!routes[u.pathname];
    let slow = 0;
    await page.route(match, async r => { const u = new URL(r.request().url()); if (slow && u.pathname === '/api/usage') await new Promise(f => setTimeout(f, slow)); return antwort(r, routes[u.pathname](u)); });
    await page.goto('about:blank'); // sonst wechselt nur die Raute und die echten Laufwerke bleiben
    await page.goto(url + '#/');
    await ready();
    await page.waitForFunction(() => $('#dDisks') && /25 %/.test($('#dDisks').textContent) && !$$('.c-use').some(e => /…/.test(e.textContent)) && $('.trend'), null, { timeout: 8000 }).catch(() => fail('Übersicht: Belegung oder Verlauf erscheint nicht'));
    const st = await page.evaluate(() => ({ rows: $$('table.disks tbody tr').length, use: $$('.c-use').map(e => e.textContent.trim()), tips: $$('.dtip').map(a => a.getAttribute('href')),
      quick: $$('.quick a').map(a => a.getAttribute('href')), xss: !!window.__xss, img: !!$('#view img') }));
    if (st.rows !== 3) fail('Übersicht: ' + st.rows + ' statt 3 Laufwerke');
    if (!/^25 %$/.test(st.use[0]) || st.use[1] !== 'unbekannt' || st.use[2] !== 'unbekannt') fail('Übersicht: Belegung ' + JSON.stringify(st.use));
    if (asked.includes('/dev/b')) fail('Übersicht: sterbendes Laufwerk für die Belegung gelesen');
    if (st.tips[0] !== '#/task/rescue?dev=%2Fdev%2Fb') fail('Übersicht: Empfehlung für defektes Laufwerk: ' + st.tips.join(' '));
    if (st.xss || st.img) fail('Übersicht: Laufwerksname als HTML ausgeführt');
    // Verschlechterungen kommen erst, wenn alle Laufwerke gelesen sind – die Belegung kann vorher schon da sein
    await page.waitForFunction(() => $$('.dtip').some(a => /wird schlechter/.test(a.textContent)), null, { timeout: 8000 }).catch(() => {});
    const worse = await page.evaluate(() => $$('.dtip').map(a => a.textContent.replace(/\s+/g, ' ')));
    if (!worse.some(t => /Laufwerk wird schlechter.*Gut SSD.*Lebensdauer 90 % → 78 % seit \d\d\.\d\d\.\d{4}/.test(t))) fail('Übersicht: Verschlechterung nicht gemeldet: ' + worse.join(' | '));
    if (worse.some(t => /100 % → 10 %/.test(t))) fail('Übersicht: geschätzte Lebensdauer einer Magnetplatte als Verschleiß gemeldet');
    for (const h of st.quick) { // jede Schnellaktion führt auf eine vorhandene Seite
      const okPage = await page.evaluate(h => { const [, k, id] = h.split('/'); return k === 'task' ? TASKS.some(t => t.id === id) : CATS.some(c => c[0] === id); }, h);
      if (!okPage) fail('Schnellaktion ohne Ziel: ' + h);
    }
    for (const [f, n] of [['ssd', 1], ['hdd', 1], ['ext', 1], ['all', 3]]) {
      await page.click(`.seg [data-f=${f}]`);
      const got = await page.evaluate(() => [$$('table.disks tbody tr').length, $('.seg [data-f][aria-pressed=true]').dataset.f]);
      if (got[0] !== n || got[1] !== f) fail(`Übersicht: Filter ${f} zeigt ${got}`);
    }
    // Seite verlassen und wieder öffnen, während noch gelesen wird: Belegung erscheint trotzdem
    slow = 700;
    await page.click('[data-click=refreshDash]');
    await page.waitForFunction(() => S.usageBusy, null, { timeout: 5000 }).catch(() => fail('Übersicht: Aktualisieren liest die Belegung nicht neu'));
    await page.evaluate(() => { location.hash = '#/about'; });
    await page.waitForTimeout(100);
    await page.evaluate(() => { location.hash = '#/'; });
    await page.waitForFunction(() => $('#dDisks') && !/…/.test($$('.c-use').map(e => e.textContent).join()) && $$('.c-use').length === 3, null, { timeout: 8000 }).catch(() => fail('Übersicht: Belegung bleibt nach dem Zurückkehren auf „…“'));
    slow = 0;
    // Auftrag läuft weiter: nur der Kasten ändert sich, die Seite bleibt stehen (Fokus bleibt)
    await page.focus('.seg [data-f=ssd]');
    job.progress[0].done = 50e9;
    await page.waitForFunction(() => $('#dJobs') && /50\.0 %/.test($('#dJobs').textContent), null, { timeout: 6000 }).catch(() => fail('Übersicht: Fortschritt wird nicht aktualisiert'));
    if (await page.evaluate(() => document.activeElement.dataset.f) !== 'ssd') fail('Übersicht: Aktualisierung nimmt den Tastaturfokus weg');
    await page.click('[data-m=health]');
    await page.waitForFunction(() => $('.trend-tab') && /88 %/.test($('.trend-tab').textContent), null, { timeout: 4000 }).catch(() => fail('Übersicht: Verlauf der Lebensdauer fehlt'));
    // Kurznamen der Schnellaktionen führen die Trefferliste an
    for (const [q, want] of [['stick', '#/cat/usb'], ['löschen', '#/task/wipe'], ['klonen', '#/task/clone']]) {
      const h = await page.evaluate(q => searchHits(searchIndex(), q)[0].h, q);
      if (h !== want) fail(`Suche „${q}“ findet zuerst ${h}`);
    }
    // Suche nur mit der Tastatur
    await page.keyboard.press('Control+k');
    await page.keyboard.type('laufwerk klon');
    const first = await page.evaluate(() => $('.shit[aria-selected=true]').getAttribute('href'));
    if (first !== '#/task/clone') fail('Suche „laufwerk klon“ findet zuerst ' + first);
    await page.keyboard.press('Enter');
    await page.waitForTimeout(200);
    if (await page.evaluate(() => location.hash !== '#/task/clone' || !$('#modal').classList.contains('hidden'))) fail('Suche: Enter öffnet den Treffer nicht');
    await page.keyboard.press('Control+k');
    await page.keyboard.type('xyzgibtesnicht');
    if (!/Nichts gefunden/.test(await page.textContent('#sres'))) fail('Suche: Hinweis bei keinem Treffer fehlt');
    await page.keyboard.press('Escape');
    if (await page.evaluate(() => !$('#modal').classList.contains('hidden'))) fail('Suche: Esc schließt nicht');
    for (const lang of ['en', 'fr', 'it', 'es', 'nl', 'pl', 'de']) {
      await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.evaluate(l => { location.hash = '#/'; setLang(l); }, lang)]);
      await page.waitForFunction(l => typeof S !== 'undefined' && LANG === l && $('.trend') && $('.dtip'), lang, { timeout: 20000 }).catch(() => fail(`[${lang}] Übersicht lädt nicht`));
      if (lang === 'de') break;
      const prog = await page.evaluate(() => $('#dJobs .mut').textContent.trim());
      if (lang === 'en' ? prog !== '50.0 GB of 100 GB · 100 MB/s · 12 min 30 s left' : !/^50\.0 GB \S+ 100 GB · 100 MB\/s · .*12 min 30 s/.test(prog)) fail(`[${lang}] Fortschrittstext: ${prog}`);
      await page.keyboard.press('Control+k');
      const g = germanLines((await visibleText('#view')) + '\n' + (await visibleText('#modal'))).filter(l => !/Gut SSD|Alte HDD/.test(l));
      const en = lang === 'en' ? [] : await page.evaluate(() => { const v = new Set(Object.values(FPT_XL)); return [...new Set(($('#view').innerText + '\n' + $('#modal').innerText).split('\n').map(x => x.trim()))].filter(l => FPT_XL[l] !== undefined && FPT_XL[l] !== l && !v.has(l)); });
      if (g.length || en.length) fail(`[${lang}] Übersicht: unübersetzt: ` + [...g, ...en].join(' | '));
      await page.keyboard.press('Escape');
    }
    await page.unroute(match);
    await page.goto(url);
    await ready();
    if (fails === failsBefore) ok('Übersicht: Schnellaktionen, Filter, Belegung, Empfehlungen, Verlauf, Aufträge und Suche (nur Tastatur), 7 Sprachen');
  }

  // Laufwerksseite: Zustand, Verlauf, Belegung, Empfehlungen und Aktionen eines Laufwerks auf einer Seite.
  {
    const failsBefore = fails, t0 = Date.now(), asked = [];
    const sick = p => p === '/dev/krank';
    const routes = {
      '/api/disk': u => { const p = u.searchParams.get('path'), sm = u.searchParams.get('smart');
        return { path: p, size: 1e12, sector: 512, media: 'SSD', info: { path: p, model: 'Test <b>SSD</b>', serial: 'S1', transport: 'sata', size: 1e12, system: p === '/dev/sys', system_reason: 'läuft davon' },
          table: { kind: 'gpt', parts: [{ index: 1, start: 1048576, size: 9e11, fs: 'ntfs', type: 'Daten', label: 'Windows' }] },
          ...(sm ? { smart: { health: sick(p) ? 'SCHLECHT' : 'GUT', health_percent: 78, temperature_c: 41, power_on_hours: 12345, attributes: [{ id: 5, name: 'Neu zugewiesene Sektoren', current: 100, worst: 100, threshold: 10, raw: 0 }] } } : {}) }; },
      '/api/usage': u => { asked.push(u.searchParams.get('path')); return { used: 45e10, known: 9e11, unknown: 0 }; },
      '/api/smart-history': () => [30, 1].map((d, i) => ({ time: new Date(t0 - d * 864e5), health: 'GUT', health_percent: 90 - i * 12, temperature_c: 40 + i })),
      '/api/smart-changes': () => [{ model: 'Test <b>SSD</b>', serial: 'S1', kind: 'life', from: 90, to: 78, since: new Date(t0 - 30 * 864e5) }, { model: 'Test <b>SSD</b>', serial: 'S1', kind: 'crc', from: 0, to: 7, since: new Date(t0 - 3 * 864e5) }],
    };
    const match = u => !!routes[u.pathname];
    await page.route(match, r => { const u = new URL(r.request().url()); return antwort(r, routes[u.pathname](u)); });
    const open = async p => {
      await page.evaluate(p => { S.usage = {}; location.hash = '#/'; location.hash = diskURL(p); }, p);
      await page.waitForFunction(p => $('#view .pname .mono') && $('#view .pname .mono').textContent === p && /12.345/.test($('#pStats').textContent) && $('.trend') && !/…/.test($('#pStats').textContent), p, { timeout: 8000 }).catch(() => fail('Laufwerksseite unvollständig: ' + p));
    };
    await open('/dev/gut');
    let st = await page.evaluate(() => ({ stats: $('#pStats').innerText.replace(/\s+/g, ' '), tips: $('#dTips').textContent.replace(/\s+/g, ' '), hrefs: $$('.acts a').map(a => a.getAttribute('href')), b: !!$('#view h1 b'), over: document.documentElement.scrollWidth > innerWidth }));
    if (!/GUT/.test(st.stats) || !/41 °C/.test(st.stats) || !/50 %/.test(st.stats)) fail('Laufwerksseite: Werte ' + st.stats);
    if (!/Laufwerk wird schlechter.*90 % → 78 %/.test(st.tips) || !/Übertragungsfehler nehmen zu.*0 → 7/.test(st.tips)) fail('Laufwerksseite: Empfehlungen ' + st.tips);
    if (st.b) fail('Laufwerksseite: Laufwerksname als HTML ausgeführt');
    for (const h of st.hrefs) { // jede Aktion öffnet ihren Assistenten mit diesem Laufwerk
      const good = await page.evaluate(h => { const [, k, q] = h.match(/#\/task\/(\w+)\?(.*)/), t = TASKS.find(t => t.id === k), key = q.split('=')[0]; return !!t && t.fields.some(f => f.k === key || (key === 'dev' && f.k === 'src')); }, h);
      if (!good) fail('Laufwerksseite: Aktion ohne Ziel: ' + h);
    }
    await open('/dev/krank');
    if (asked.includes('/dev/krank')) fail('Laufwerksseite: ausfallendes Laufwerk für die Belegung gelesen');
    if (!/Laufwerk fällt aus/.test(await page.textContent('#dTips'))) fail('Laufwerksseite: Warnung fehlt');
    await open('/dev/sys');
    if (await page.evaluate(() => $$('.acts a').some(a => /\/(wipe|sanitize|quick|padd|pfmt|ptab)\?/.test(a.getAttribute('href'))))) fail('Laufwerksseite: Löschen am Systemlaufwerk angeboten');
    const vp = page.viewportSize();
    for (const w of [375, 800, 1100]) {
      await page.setViewportSize({ width: w, height: 800 });
      await open('/dev/gut');
      const o = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      if (o > 0) fail(`Laufwerksseite: ${o} px zu breit bei ${w} px`);
    }
    await page.setViewportSize(vp);
    for (const lang of ['en', 'fr', 'it', 'es', 'nl', 'pl', 'de']) {
      await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.evaluate(l => { location.hash = '#/about'; setLang(l); }, lang)]);
      await page.waitForFunction(l => typeof S !== 'undefined' && LANG === l && $('#view h1'), lang, { timeout: 20000 }).catch(() => fail(`[${lang}] Seite lädt nicht`));
      if (lang === 'de') break;
      await open('/dev/gut');
      const g = germanLines(await visibleText('#view'));
      const en = lang === 'en' ? [] : await page.evaluate(() => { const v = new Set(Object.values(FPT_XL)); return [...new Set($('#view').innerText.split('\n').map(x => x.trim()))].filter(l => FPT_XL[l] !== undefined && FPT_XL[l] !== l && !v.has(l)); });
      if (g.length || en.length) fail(`[${lang}] Laufwerksseite: unübersetzt: ` + [...g, ...en].join(' | '));
    }
    await page.unroute(match);
    await page.goto(url);
    await ready();
    if (fails === failsBefore) ok('Laufwerksseite: Zustand, Belegung, Verlauf, Verschlechterung, Aktionen, 3 Breiten, 7 Sprachen');
  }

  // Hardware-Prüfung: Nur lesend ist auch das Systemlaufwerk wählbar, mit schreibenden Tests nicht.
  {
    const failsBefore = fails;
    const liste = u => u.pathname === '/api/disks';
    await page.route(liste, r => antwort(r, [{ path: '/dev/sys', model: 'Systemplatte', size: 1e12, transport: 'sata', media: 'SSD', system: true }]));
    await page.goto(url);
    await ready();
    await page.evaluate(() => { location.hash = '#/task/hwtest'; });
    await page.waitForSelector('#f-dev option[value="/dev/sys"]', { state: 'attached', timeout: 10000 });
    const gesperrt = () => page.$eval('#f-dev option[value="/dev/sys"]', o => o.disabled);
    if (await gesperrt()) fail('Hardware-Prüfung: Systemlaufwerk auch fürs reine Lesen gesperrt');
    await page.check('#f-destr');
    if (!await gesperrt()) fail('Hardware-Prüfung: Systemlaufwerk mit schreibenden Tests wählbar');
    await page.uncheck('#f-destr');
    if (await gesperrt()) fail('Hardware-Prüfung: Systemlaufwerk bleibt nach dem Abwählen gesperrt');
    await page.unroute(liste);
    await page.goto(url);
    await ready();
    if (fails === failsBefore) ok('Hardware-Prüfung: Systemlaufwerk nur lesend wählbar');
  }

  // Laufwerk lässt sich nicht öffnen: Bekanntes bleibt sichtbar, je Grund ein Text, „Erneut versuchen“ per Tastatur.
  {
    const failsBefore = fails;
    const pfad = '/dev/gesperrt', fake = { path: pfad, model: 'Testplatte', size: 2e12, transport: 'sata', media: 'HDD' };
    const liste = u => u.pathname === '/api/disks', eins = u => u.pathname === '/api/disk';
    let grund = 'rechte';
    await page.route(liste, r => antwort(r, [fake]));
    await page.route(eins, r => grund === null ? r.fulfill({ json: { size: 2e12, sector: 512, media: 'HDD', info: fake } })
      : r.fulfill({ status: 400, headers: { 'X-FPT-Grund': grund, 'content-type': 'text/plain' }, body: 'open /dev/gesperrt: operation not permitted' }));
    await page.goto(url);
    await ready();
    const zeige = async (p, admin = true) => {
      await page.evaluate(() => { location.hash = '#/jobs'; });
      await page.waitForFunction(() => !$('.dproblem'));
      await page.evaluate(([p, a]) => { S.info.admin = a; location.hash = '#/disk/' + encodeURIComponent(p); }, [p, admin]);
      await page.waitForSelector('.dproblem', { timeout: 10000 });
      return page.evaluate(() => $('#view').innerText);
    };
    const vp = page.viewportSize();
    for (const [g, admin, muss] of [['rechte', false, 'sudo fpt gui'], ['rechte', true, 'obwohl fpt mit Administratorrechten läuft'], ['weg', true, 'Laufwerk nicht gefunden'], ['antwort', true, 'Laufwerk antwortet nicht'], ['', true, 'lässt sich nicht öffnen']]) {
      grund = g;
      const t = await zeige(pfad, admin);
      for (const teil of [muss, 'Testplatte', '2.00 TB', 'SATA', 'operation not permitted', 'Erneut versuchen']) if (!t.includes(teil)) fail(`Laufwerk nicht offen (${g || 'unbekannt'}): „${teil}“ fehlt: ` + t.replace(/\n/g, ' | '));
      await page.setViewportSize({ width: 375, height: 800 });
      const o = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      if (o > 0) fail(`Laufwerk nicht offen (${g}): ${o} px zu breit am Handy`);
      await page.setViewportSize(vp);
    }
    for (const lang of ['en', 'fr', 'it', 'es', 'nl', 'pl', 'de']) {
      await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.evaluate(l => { location.hash = '#/about'; setLang(l); }, lang)]);
      await page.waitForFunction(l => typeof S !== 'undefined' && LANG === l && S.info && $('#view h1'), lang, { timeout: 20000 }).catch(() => fail(`[${lang}] Seite lädt nicht`));
      if (lang === 'de') break;
      for (const [g, admin] of [['rechte', false], ['rechte', true], ['weg', true], ['antwort', true], ['', true]]) {
        grund = g;
        await zeige(pfad, admin);
        const de = germanLines(await visibleText('#view'));
        const offen = lang === 'en' ? [] : await page.evaluate(() => { const v = new Set(Object.values(FPT_XL)); return [...new Set($('#view').innerText.split('\n').map(x => x.trim()))].filter(l => FPT_XL[l] !== undefined && FPT_XL[l] !== l && !v.has(l)); });
        if (de.length || offen.length) fail(`[${lang}] Laufwerk nicht offen (${g}): unübersetzt: ` + [...de, ...offen].join(' | '));
      }
    }
    // Nur Tastatur: bis zum Knopf, Eingabe – danach ist die Seite da
    grund = 'rechte';
    await zeige(pfad);
    let da = false;
    for (let n = 0; n < 40 && !da; n++) {
      await page.keyboard.press('Tab');
      da = await page.evaluate(() => document.activeElement.dataset.click === 'retry');
    }
    if (!da) fail('Laufwerk nicht offen: „Erneut versuchen“ mit Tab nicht erreichbar');
    grund = null;
    await page.keyboard.press('Enter');
    await page.waitForSelector('#pStats', { timeout: 10000 }).catch(() => fail('Laufwerk nicht offen: „Erneut versuchen“ lädt die Seite nicht'));
    await page.unroute(eins);
    // Ohne Vortäuschen: fpt selbst nennt für ein fehlendes Laufwerk den Grund
    const t = await zeige('/dev/gibtsnicht');
    if (!t.includes('Laufwerk nicht gefunden')) fail('Laufwerk nicht offen: fehlendes Gerät: ' + t.replace(/\n/g, ' | '));
    await page.unroute(liste);
    await page.goto(url);
    await ready();
    if (fails === failsBefore) ok('Laufwerk lässt sich nicht öffnen: 4 Gründe, 7 Sprachen, Handybreite, Tastatur');
  }

  // „Wie geht's weiter?“: Die Schritte entstehen aus den echten Argumenten der Assistenten; jeder führt in einen
  // Assistenten, der die Angaben (Laufwerk, Ordner, Datei) wirklich übernimmt.
  {
    const failsBefore = fails;
    const mk = (path, size) => ({ path, name: path.slice(5), model: 'M ' + path, serial: path, size, media: 'SSD', transport: 'sata', partitions: [] });
    const disks = [mk('/dev/a', 1e12), mk('/dev/b', 2e12)];
    const wf = '/z/zertifikat-7.json';
    let job = null;
    const routes = { '/api/disks': () => disks, '/api/disk-mark': () => ({ mark: 'x' }), '/api/job': () => job, '/api/jobs': () => job ? [{ ...job, lines: undefined }] : [], '/api/certs': () => ({ dir: '/z', certs: [{ file: '/z/fremd.json', pdf: '/z/fremd.pdf' }, { file: wf, pdf: '/z/zertifikat-7.pdf' }] }) };
    const match = u => !!routes[u.pathname];
    await page.route(match, r => antwort(r, routes[new URL(r.request().url()).pathname]()));
    await page.goto('about:blank');
    await page.goto(url);
    await ready();
    // [Assistent, Werte, Rückgabewert, Ausgabe, erwartete Ziele ('' = nur Hinweis, 'cert' = Zertifikat)]
    const cases = [
      ['wipe', { dev: '/dev/b' }, 0, ['✔ Zertifikat: ' + wf], ['cert', 'ptab']],
      ['wipe', { dev: '/dev/b', cert: false }, 0, ['fertig'], ['ptab']],
      ['wipe', { dev: '/dev/b' }, 1, ['Fehler'], []],
      ['quick', { dev: '/dev/b' }, 0, [], ['ptab']],
      ['clone', { src: '/dev/a', dst: '/dev/b' }, 0, [], ['pextend', '', 'bootrepair']],
      ['clone', { src: '/dev/a', dst: '/dev/b', extend: true }, 0, [], ['', 'bootrepair']],
      ['clone', { src: '/dev/b', dst: '/dev/a' }, 0, [], ['', 'bootrepair']],
      ['clone', { src: '/dev/a', dst: '/dev/b' }, 1, ['✖ Lesefehler bei 12 MB'], ['rescue']],
      ['clone', { src: '/dev/a', dst: '/dev/b' }, 130, ['abgebrochen'], []],
      ['imgc', { src: '/dev/a', dst: '/z/p&1.img.gz' }, 0, [], ['imgv', 'undelete']],
      ['imgr', { file: '/z/p.img', dev: '/dev/b' }, 0, [], ['pextend', 'bootrepair']],
      ['bkrun', { src: '/dev/a', dir: '/z/Meine Sicherung' }, 0, [], ['bkcheck', 'bkplan']],
      ['bkrestore', { dir: '/z/s', dst: '/dev/b' }, 0, [], ['pextend', 'bootrepair']],
      ['carve', { dev: '/dev/a', out: '/z/fund' }, 0, [], ['photosort', 'photodups', 'repair']],
      ['usblinux', { distro: 'debian', dev: '/dev/b' }, 0, [], ['', 'usbreset']],
      ['usbwin', { iso: '/z/w.iso', dev: '/dev/b' }, 0, [], ['', 'usbreset']],
      ['ptab', { dev: '/dev/b', kind: 'gpt' }, 0, [], ['padd']],
      ['pshrink', { dev: '/dev/b', nr: 1, size: '10G' }, 0, [], ['padd']],
      ['pshrink', { dev: '/dev/b', nr: 1, size: '10G' }, 1, ['» Journal: j – nach einem Abbruch: fpt part umbau /dev/b --resume --journal j', '✖ angehalten', 'Fortsetzen: fpt part umbau /dev/b --resume --journal j'], ['presume']],
      ['pshrink', { dev: '/dev/b', nr: 1, size: '10G' }, 1, ['» Journal: j – nach einem Abbruch: fpt part umbau /dev/b --resume --journal j', '✖ x'], []],
      ['smart', { dev: '/dev/a', test: 'short' }, 0, [], []],
      ['smart', { dev: '/dev/a', test: 'long' }, 0, [], ['smart']],
      ['smart', { dev: '/dev/a', test: 'short' }, 1, ['────────', '✖ Selbsttest NICHT bestanden'], ['rescue']],
      ['smart', { dev: '/dev/a', test: 'short' }, 1, ['✖ abgebrochen'], []],
      ['check', { dev: '/dev/a' }, 0, [], ['smart', 'surface']],
      ['check', { dev: '/dev/a' }, 1, ['────────', '✖ Urteil: TAUSCHEN.'], ['rescue']],
      ['check', { dev: '/dev/a' }, 1, ['✖ Zugriff verweigert'], []],
      ['smart', { dev: '/dev/a' }, 0, [], []],
    ];
    let n = 0;
    for (const [id, vals, code, lines, want] of cases) {
      const args = await page.evaluate(([id, vals]) => { const t = TASKS.find(t => t.id === id), v = {}; for (const f of t.fields) v[f.k] = defVal(f) ?? ''; return t.args({ ...v, ...vals }); }, [id, vals]);
      job = { id: 'n' + ++n, title: 'Test ' + n, args, done: true, code, started: new Date(), lines };
      await page.evaluate(i => { location.hash = '#/job/' + i; }, job.id);
      await page.waitForFunction(([t, l, w]) => $('#view h1') && $('#view h1').textContent.trim() === t && $('#jlog') && $('#jlog').textContent === l && $$('#jnext .dtip').length >= w, [job.title, lines.join('\n'), want.length], { timeout: 4000 }).catch(() => {});
      const got = await page.evaluate(() => $$('#jnext .dtip').map(a => a.dataset.click ? 'cert' : a.getAttribute('href') ? a.getAttribute('href').split(/[/?]/)[2] : ''));
      if (JSON.stringify(got) !== JSON.stringify(want)) fail(`Nächste Schritte nach ${id} (${code}): ${JSON.stringify(got)} statt ${JSON.stringify(want)}`);
      if (await page.evaluate(() => $$('#jnext i').some(i => !/ d="M/.test(i.innerHTML)))) fail('Nächste Schritte nach ' + id + ': Symbol fehlt');
      const bad = await page.evaluate(() => { const out = [], keep = location.hash;
        for (const a of $$('#jnext a')) { const h = a.getAttribute('href'), [, tid] = h.match(/task\/(\w+)/); const box = document.createElement('div'); document.body.append(box);
          const old = $('#view'); old.id = 'x'; box.id = 'view'; viewTask(box, tid, qs(h)); readForm();
          for (const [k, v] of Object.entries(qs(h))) if (W.val[k] !== v) out.push(`${h}: ${k}=${W.val[k]}`);
          box.remove(); old.id = 'view'; }
        return out; });
      if (bad.length) fail('Nächste Schritte nach ' + id + ': Angaben gehen verloren: ' + bad.join(' | '));
      const cert = await page.evaluate(() => { const b = $('#jnext [data-click=openCert]'); return b && b.dataset.file; });
      if (want.includes('cert') && cert !== '/z/zertifikat-7.pdf') fail('Nächste Schritte: falsches Zertifikat ' + cert);
    }
    for (const lang of ['en', 'fr', 'it', 'es', 'nl', 'pl', 'de']) {
      job = { id: 's' + lang, title: 'Test', args: ['clone', '/dev/a', '/dev/b'], done: true, code: 0, started: new Date(), lines: [] };
      await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.evaluate(l => { location.hash = '#/about'; setLang(l); }, lang)]);
      await page.waitForFunction(l => typeof S !== 'undefined' && LANG === l && $('#view h1'), lang, { timeout: 20000 }).catch(() => fail(`[${lang}] Seite lädt nicht`));
      if (lang === 'de') break;
      await page.evaluate(i => { location.hash = '#/job/' + i; }, job.id);
      await page.waitForSelector('#jnext .dtip', { timeout: 4000 }).catch(() => fail(`[${lang}] Nächste Schritte fehlen`));
      const g = germanLines(await visibleText('#jnext'));
      if (g.length) fail(`[${lang}] Nächste Schritte: unübersetzt: ` + g.join(' | '));
    }
    await page.unroute(match);
    await page.goto('about:blank');
    await page.goto(url);
    await ready();
    if (fails === failsBefore) ok(`Nächste Schritte nach ${cases.length} Auftragsarten: richtige Ziele, Angaben übernommen, Zertifikat des Auftrags, 7 Sprachen`);
  }

  // Assistent geöffnet, während beim Start noch die Laufwerke gelesen werden: Eingaben bleiben, die Liste kommt nach.
  {
    const failsBefore = fails;
    let free; const held = new Promise(r => { free = r; });
    const match = u => u.pathname === '/api/disks';
    await page.route(match, async r => { await held; return antwort(r, [{ path: '/dev/spaet', name: 'spaet', model: 'Spät', serial: 'Z1', size: 1e12, media: 'HDD', transport: 'sata', partitions: [] }]); });
    await page.goto('about:blank');
    await page.goto(url + '#/');
    await ready();
    await page.evaluate(() => { location.hash = '#/task/carve'; });
    await page.waitForSelector('#f-out');
    await page.fill('#f-out', '/tmp/mein-ordner');
    const before = await page.evaluate(() => { window.__w = W; return !!$('#f-dev option[value="/dev/spaet"]'); });
    free();
    await page.waitForFunction(() => S.disks.length && $('#f-dev option[value="/dev/spaet"]'), null, { timeout: 8000 }).catch(() => fail('Früher Start: Laufwerk kommt nicht in die Auswahl'));
    const got = await page.evaluate(() => ({ same: window.__w === W, out: $('#f-out').value }));
    if (before) fail('Früher Start: Laufwerke waren schon da, nichts geprüft');
    if (!got.same || got.out !== '/tmp/mein-ordner') fail('Früher Start: Formular neu gezeichnet, Eingabe verloren: ' + JSON.stringify(got));
    await page.unroute(match);
    await page.goto('about:blank');
    await page.goto(url);
    await ready();
    if (fails === failsBefore) ok('Früher Start: Eingaben bleiben, Laufwerke werden nachgetragen');
  }

  // Automatische Erkennung: Laufwerk an- und abstecken ohne „Aktualisieren“. Wichtig für die Sicherheit: Wird
  // umgesteckt, darf eine Auswahl nie still auf das neue Laufwerk mit demselben Namen zeigen.
  {
    const failsBefore = fails;
    const mk = (path, model, serial, size, media = 'HDD', o = {}) => ({ path, name: base(path), model, serial, size, media, transport: 'sata', removable: false, system: false, partitions: [], ...o });
    const base = p => p.split('/').pop();
    const A = mk('/dev/a', 'Platte A', 'A1', 1e12), B = mk('/dev/b', 'Stick B', 'B1', 6e10, 'Flash', { transport: 'usb', removable: true, instance: 's7', partitions: [{ name: 'b1', path: '/dev/b1', size: 5e10, mountpoints: [] }] }), C = mk('/dev/b', 'Archivplatte C', 'C9', 4e12);
    let now = [A], mark = 1, asked = [], runs = [];
    const plug = l => { now = l; mark++; };
    const match = u => ['/api/disks', '/api/disk-mark', '/api/usage', '/api/run', '/api/wipe-plan', '/api/disk'].includes(u.pathname);
    await page.route(match, r => {
      const u = new URL(r.request().url()), q = u.searchParams, only = q.getAll('only');
      if (u.pathname === '/api/disk-mark') return r.fulfill({ json: { mark: 'm' + mark } });
      if (u.pathname === '/api/usage') return r.fulfill({ json: { used: 1e9, known: 1e10, unknown: 0 } });
      if (u.pathname === '/api/wipe-plan') return r.fulfill({ json: { lines: [] } });
      if (u.pathname === '/api/run') { runs.push(r.request().postDataJSON()); return r.fulfill({ status: 500, body: 'nur Test' }); }
      if (u.pathname === '/api/disk') { const d = now.find(d => d.path === q.get('path')); return d ? r.fulfill({ json: { info: d, media: d.media, size: d.size, sector: 512 } }) : r.fulfill({ status: 500, body: 'weg' }); }
      asked.push(u.search);
      return antwort(r, now.filter(d => !only.length || only.includes(d.path)).map(d => q.get('brief') ? d : { ...d, health: q.get('smart') ? 'GUT' : '', temp: 30 }));
    });
    const until = (what, fn, arg) => page.waitForFunction(fn, arg, { timeout: 8000 }).catch(() => fail('Erkennung: ' + what));
    await page.goto('about:blank');
    await page.goto(url + '#/');
    await ready();
    await until('Übersicht lädt nicht', () => $$('.c-use').length === 1 && /10 %/.test($('.c-use').textContent));
    await page.focus('.seg [data-f=all]');
    asked = [];
    plug([A, B]);
    await until('angesteckter Stick erscheint nicht', () => /Stick B/.test($('#dDisks').textContent) && /GUT/.test($$('.c-health')[1].textContent) && /10 %/.test($$('.c-use')[1].textContent) && /Laufwerk angesteckt/.test($('#toasts').textContent) && $('#dStats b').textContent === '2');
    if (await page.evaluate(() => document.activeElement.dataset.f) !== 'all') fail('Erkennung: Tastaturfokus geht verloren');
    if (asked.length !== 2 || !/brief=1/.test(asked[0]) || !/only=%2Fdev%2Fb/.test(asked[1])) fail('Erkennung: liest nicht nur das neue Laufwerk: ' + asked.join(' | '));
    await page.waitForTimeout(2500);
    if (asked.length !== 2) fail('Erkennung: liest ohne Änderung erneut: ' + asked.join(' | '));
    plug([A]);
    await until('abgesteckter Stick bleibt stehen', () => !/Stick B/.test($('#dDisks').textContent) && /Laufwerk entfernt/.test($('#toasts').textContent));
    // Assistent offen, Auswahlliste zieht nach, Eingaben bleiben
    await page.evaluate(() => { location.hash = '#/task/wipe'; });
    await until('Löschassistent öffnet nicht', () => $('#form select[data-k=dev]'));
    await page.selectOption('#form select[data-k=dev]', '/dev/a');
    plug([A, B]);
    await until('Auswahlliste zieht nicht nach', () => $('#form select[data-k=dev] option[value="/dev/b"]') && $('#form select[data-k=dev]').value === '/dev/a');
    // Umstecken bei offener Auswahl: gleicher Name, anderes Laufwerk
    await page.selectOption('#form select[data-k=dev]', '/dev/b');
    plug([A, C]);
    await until('Auswahl zeigt still auf ein anderes Laufwerk', () => $('#form select[data-k=dev]').value === '' && W.val.dev === '' && /nicht mehr da/.test($('#toasts').textContent));
    if (!/Archivplatte C/.test(await page.textContent('#form select[data-k=dev]'))) fail('Erkennung: neues Laufwerk fehlt in der Auswahl');
    // Umstecken bei offenem Löschdialog: Dialog schließt, nichts startet
    plug([A, B]);
    await until('Stick fehlt in der Auswahl', () => /Stick B/.test($('#form select[data-k=dev]').textContent));
    await page.selectOption('#form select[data-k=dev]', '/dev/b');
    await page.click('#startBtn');
    await page.waitForSelector('#confIn');
    await page.fill('#confIn', 'LÖSCHEN');
    plug([A, C]);
    await until('Löschdialog bleibt nach dem Umstecken offen', () => $('#modal').classList.contains('hidden') && W.val.dev === '');
    if (runs.length) fail('Erkennung: Löschen trotz Umsteckens gestartet: ' + JSON.stringify(runs));
    // Umgesteckt und sofort bestätigt, bevor die Oberfläche es merkt: Der Auftrag nennt das bestätigte Laufwerk
    plug([A, B]);
    await until('Stick fehlt in der Auswahl', () => /Stick B/.test($('#form select[data-k=dev]').textContent));
    await page.selectOption('#form select[data-k=dev]', '/dev/b');
    await page.click('#startBtn');
    await page.waitForSelector('#confIn');
    await page.fill('#confIn', 'LÖSCHEN');
    await page.click('#confOk');
    await until('Auftrag startet nicht', () => /Start fehlgeschlagen/.test($('#toasts').textContent));
    if (runs.length !== 1 || runs[0].env.FPT_EXPECT !== '/dev/b=B1:60000000000@s7') fail('Erkennung: bestätigtes Laufwerk nicht mitgegeben: ' + JSON.stringify(runs));
    // Baugleicher Stick mit derselben Seriennummer: Nur die Kennung des Ansteckens ist neu
    if (await page.evaluate(() => expectOf('/dev/b1')) !== '/dev/b1=B1:50000000000@s7') fail('Erkennung: Partition ohne Identität ihres Laufwerks');
    plug([A, { ...B, instance: 's9' }]);
    await until('baugleicher Stick übernimmt die Auswahl', () => $('#form select[data-k=dev]').value === '' && W.val.dev === '');
    // Laufwerksseite
    await page.evaluate(() => { location.hash = diskURL('/dev/b'); });
    await until('Laufwerksseite öffnet nicht', () => /Stick B/.test($('#view h1') && $('#view h1').textContent));
    plug([A]);
    await until('Laufwerksseite merkt das Abstecken nicht', () => /nicht mehr angeschlossen/.test($('#view').textContent));
    await page.unroute(match);
    await page.goto('about:blank');
    await page.goto(url);
    await ready();
    if (fails === failsBefore) ok('Laufwerke werden beim An- und Abstecken erkannt; umgestecktes Laufwerk verliert die Auswahl, Löschdialog schließt');
  }

  // „System startet nicht“: Untersuchen, Rückfrage, Reparieren, Zurücknehmen. Abgelehnte Systeme bekommen kein „Reparieren“.
  {
    const failsBefore = fails;
    const mk = (path, model, system) => ({ path, name: path.slice(5), model, serial: 'S-' + model, size: 5e11, media: 'SSD', transport: 'sata', removable: false, system, partitions: [] });
    const platten = [mk('/dev/kaputt', 'Disk one', false), mk('/dev/eigen', 'Disk two', true)];
    const sys = (state, o = {}) => ({ kind: 'linux', name: 'Testlinux 1', state, ...o }), bad = error => ({ error });
    // Fall: [Optionen des Auftrags, Ergebnis, Ende, erwartete Knöpfe]
    const cases = {
      faults: [[], [sys('faults', { faults: ['alpha-fault'] })], 0, ['sysFix']],
      fine: [[], [sys('fine')], 0, []],
      stuck: [[], [{ kind: 'windows', name: 'Windows 11', state: 'stuck', stuck: ['alpha-part'] }], 1, ['sysRescue']],
      sealed: [[], [bad('sealed')], 1, ['sysRescue']],
      unknown: [[], [bad('unknown')], 1, ['sysRescue']],
      none: [[], [bad('none')], 1, ['sysRescue']],
      busy: [[], [bad('busy')], 1, []],
      locked: [[], [bad('locked')], 1, []],
      several: [[], [{ kind: 'choice', name: 'Alpha', part: 2 }, { kind: 'choice', name: 'Beta', part: 5 }, bad('several')], 1, []],
      sick: [[], [sys('faults', { faults: ['alpha-fault'], sick: true })], 0, ['sysRescue']],
      offline: [['--apply'], [sys('faults', { faults: ['alpha-fault'] }), bad('offline')], 1, ['sysFix', 'sysUndo']],
      repaired: [['--apply'], [sys('faults', { faults: ['alpha-fault'] }), sys('repaired')], 0, ['sysUndo']],
      partly: [['--apply'], [sys('partly', { faults: ['alpha-fault'] })], 1, ['sysRescue', 'sysUndo']],
      undone: [['--undo'], [sys('undone')], 0, []],
      winfiles: [[], [{ kind: 'windows', name: 'Windows 11', state: 'stuck', stuck: ['alpha-part'], files: true }], 1, ['sysRescue']],
      winpartly: [['--apply'], [{ kind: 'windows', name: 'Windows 11', state: 'partly', stuck: ['alpha-part'], files: true }], 1, ['sysRescue', 'sysUndo']],
      winsick: [[], [{ kind: 'windows', name: 'Windows 11', state: 'stuck', stuck: ['alpha-part'], files: true, sick: true }], 1, ['sysRescue']],
    };
    let runs = [], next = 'faults';
    const match = u => ['/api/disks', '/api/disk-mark', '/api/usage', '/api/run', '/api/job'].includes(u.pathname);
    await page.route(match, r => {
      const u = new URL(r.request().url());
      if (u.pathname === '/api/disk-mark') return r.fulfill({ json: { mark: 'm1' } });
      if (u.pathname === '/api/usage') return r.fulfill({ json: { used: 1e9, known: 1e10, unknown: 0 } });
      if (u.pathname === '/api/run') { runs.push(r.request().postDataJSON()); return r.fulfill({ json: { id: next + '-' + runs.length } }); }
      if (u.pathname === '/api/disks') return antwort(r, platten);
      const [flags, repair, code, , lines = []] = cases[u.searchParams.get('id').split('-')[0]];
      return r.fulfill({ json: { id: u.searchParams.get('id'), title: 'sysrepair', args: ['sysrepair', '/dev/kaputt', ...flags], done: true, code, lines, kind: '', meta: {}, repair } });
    });
    const open = async lang => { // wie ein Mensch: Sprache in der Oberfläche umstellen
      await page.goto(url);
      await ready();
      if (await page.evaluate(() => LANG) !== lang) await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.evaluate(l => setLang(l), lang)]);
      await page.waitForFunction(l => typeof S !== 'undefined' && LANG === l && S.info && $('#view h1'), lang, { timeout: 20000 }).catch(() => fail(`[${lang}] Seite lädt nicht`));
      await ready();
    };
    const task = async (id = 'sysrepair') => {
      await page.evaluate(id => { location.hash = '#/task/' + id; }, id);
      await page.waitForFunction(id => W && W.t.id === id && $('#startBtn'), id);
    };
    const confirmWith = async word => {
      await page.waitForSelector('#confIn');
      await page.fill('#confIn', 'nein');
      if (!await page.isDisabled('#confOk')) fail('Systemreparatur: falsches Wort genügt zum Bestätigen');
      await page.fill('#confIn', word);
      await page.click('#confOk');
    };
    const waitRuns = async n => { // nach dem Start springt die Oberfläche auf den Auftrag – erst dann weiterklicken
      for (let i = 0; i < 100 && runs.length < n; i++) await page.waitForTimeout(50);
      await page.waitForFunction(h => location.hash === h, `#/job/${next}-${n}`, { timeout: 15000 }).catch(() => fail(`Systemreparatur: Auftrag ${next}-${n} nicht geöffnet`));
    };
    const buttons = () => page.evaluate(() => ['sysFix', 'sysRescue', 'sysUndo'].filter(i => $('#' + i)));
    const show = async name => {
      await page.evaluate(() => { location.hash = '#/jobs'; });
      await page.waitForFunction(() => !$('#jresult')); // sonst zählt noch das Ergebnis von vorher
      await page.evaluate(n => { location.hash = '#/job/' + n; }, name);
      await page.waitForFunction(n => location.hash === '#/job/' + n && $('#jresult') && $('#jresult').children.length, name, { timeout: 8000 }).catch(() => fail('Systemreparatur: kein Ergebnis bei ' + name));
    };

    await open('de');
    await task();
    await page.selectOption('#f-dev', '/dev/kaputt');
    await page.fill('#f-key', 'geheim-Wort-1');
    if ((await page.textContent('#startBtn')).trim() !== 'Untersuchen') fail('Systemreparatur: erster Knopf heißt nicht „Untersuchen“');
    await page.click('#startBtn');
    await waitRuns(1);
    await page.waitForSelector('#sysFix', { timeout: 8000 }).catch(() => fail('Systemreparatur: nach dem Untersuchen kein „Reparieren“'));
    await page.click('#sysFix');
    await confirmWith('ja');
    await waitRuns(2);
    const [look, fix] = runs;
    if (!look || look.args.join(' ') !== 'sysrepair /dev/kaputt' || !fix || fix.args.join(' ') !== 'sysrepair /dev/kaputt --apply') fail('Systemreparatur: falsche Befehle ' + JSON.stringify(runs.map(r => r.args)));
    else if (look.env.FPT_KEY !== 'geheim-Wort-1' || fix.env.FPT_KEY !== 'geheim-Wort-1' || JSON.stringify([look.args, fix.args]).includes('geheim')) fail('Systemreparatur: Kennwort nicht nur in der Umgebung');
    else if (!fix.env.FPT_EXPECT || !fix.env.FPT_EXPECT.startsWith('/dev/kaputt=S-Disk one:')) fail('Systemreparatur: bestätigtes Laufwerk nicht mitgegeben: ' + fix.env.FPT_EXPECT);

    for (const [name, [, , , want]] of Object.entries(cases)) {
      await show(name);
      const got = await buttons();
      if (got.join() !== want.join()) fail(`Systemreparatur, ${name}: Knöpfe [${got}] statt [${want}]`);
    }
    // Zerstörte Windows-Systemdateien: Hinweis auf den Reparatur-Stick – nur dann, und nie bei krankem Laufwerk
    for (const name of ['winfiles', 'winpartly', 'winsick', 'stuck', 'faults']) {
      await show(name);
      const got = !!await page.$('#jresult a[href="#/task/usbrepair"]'), want = name === 'winfiles' || name === 'winpartly';
      if (got !== want) fail(`Systemreparatur, ${name}: Hinweis auf den Windows-Reparatur-Stick ${got ? 'zu viel' : 'fehlt'}`);
    }
    // Der fertige Bericht steht unter dem Ergebnis, und das Ergebnis bleibt sichtbar
    const melden = 'Bericht einreichen: https://github.com/FleXIT01/Festplatten/issues/new?title=T&body=Testbericht';
    cases.gemeldet = [['--apply'], [sys('repaired')], 0, ['sysUndo'], [melden]];
    await show('gemeldet');
    const ziel = await page.$eval('#hwSubmit', a => a.href).catch(() => '');
    if (!ziel.endsWith('body=Testbericht') || !await page.$('#jresult .sr') || !await page.$('#sysUndo')) fail('Systemreparatur: Bericht oder Ergebnis fehlt, Ziel: ' + ziel);
    await show('several');
    const parts = await page.$$eval('#jresult a[href*="part="]', a => a.map(x => x.getAttribute('href')));
    if (parts.length !== 2 || !/part=2/.test(parts[0]) || !/part=5/.test(parts[1])) fail('Systemreparatur: Auswahl bei mehreren Systemen ' + parts);

    // Zurücknehmen geht auch ohne vorheriges Untersuchen, mit derselben Rückfrage
    runs = []; next = 'undone';
    await task();
    await page.selectOption('#f-dev', '/dev/kaputt');
    await page.click('#undoBtn');
    await confirmWith('JA');
    await waitRuns(1);
    if (!runs[0] || runs[0].args.join(' ') !== 'sysrepair /dev/kaputt --undo') fail('Systemreparatur: Zurücknehmen startet ' + JSON.stringify(runs));
    // Die Windows-Startreparatur fragt vor dem Anwenden ebenfalls nach
    runs = [];
    await task('bootrepair');
    await page.selectOption('#f-dev', '/dev/kaputt');
    await page.check('#f-apply');
    await page.click('#startBtn');
    await page.waitForSelector('#confIn', { timeout: 5000 }).catch(() => fail('Startreparatur: keine Rückfrage vor dem Anwenden'));
    await page.click('#modal [data-click=closeModal]');
    if (runs.length) fail('Startreparatur: trotz Abbrechen gestartet');

    // Laufendes System und anderes Betriebssystem: erklären, Live-Stick anbieten, nicht starten
    const stopped = () => page.evaluate(() => ({ start: !!$('#startBtn').offsetParent, stick: !!$('#view a[href="#/task/usblive"]'), box: ($('#view .warnbox') || {}).textContent || '' }));
    await task();
    await page.selectOption('#f-dev', '/dev/eigen');
    let st = await stopped();
    if (st.start || !st.stick || await page.$('#view a[href="#/task/usbrepair"]')) fail('Systemreparatur: Systemlaufwerk nicht abgefangen ' + JSON.stringify(st));
    await page.evaluate(() => { S.info.os = 'windows'; location.hash = '#/jobs'; });
    await task();
    st = await stopped();
    if (st.start || !st.stick || await page.$('#f-dev') || !await page.$('#view a[href="#/task/usbrepair"]')) fail('Systemreparatur unter Windows: ' + JSON.stringify(st));

    for (const lang of ['en', 'es', 'fr', 'it', 'nl', 'pl']) {
      await open(lang);
      const check = async what => {
        const rest = germanLines(await visibleText('#view'));
        const offen = lang === 'en' ? [] : await page.evaluate(() => { const v = new Set(Object.values(FPT_XL)); return [...new Set($('#view').innerText.split('\n').map(x => x.trim()))].filter(l => FPT_XL[l] !== undefined && FPT_XL[l] !== l && !v.has(l)); });
        if (rest.filter(l => lang === 'en' || /\b(und|oder|nicht|bitte)\b/.test(l)).length || offen.length) fail(`[${lang}] Systemreparatur, ${what}: unübersetzt: ` + [...rest, ...offen].join(' | '));
      };
      await task();
      await page.selectOption('#f-dev', '/dev/kaputt');
      await check('Assistent');
      for (const name of Object.keys(cases)) { await show(name); await check(name); }
      await page.evaluate(() => { S.info.os = 'windows'; location.hash = '#/jobs'; });
      await task();
      await check('unter Windows');
      await page.evaluate(() => { S.info.os = 'linux'; location.hash = '#/jobs'; });
      await task('bootrepair');
      await check('Startreparatur');
      await page.evaluate(() => { S.info.os = 'darwin'; location.hash = '#/jobs'; });
      await task();
      await check('anderes System');
    }
    await page.unroute(match);
    await open('de');
    if (fails === failsBefore) ok('„System startet nicht“: untersuchen, Rückfrage, reparieren, zurücknehmen; abgelehnte Systeme ohne „Reparieren“, 7 Sprachen');
  }

  // Verschlüsselung: „Daten bleiben“ mit Rückfrage, Fortsetzen nach Unterbrechung, Notfall-Datei nach dem Verschlüsseln.
  {
    const failsBefore = fails;
    const stick = { path: '/dev/stick', name: 'stick', model: 'Crypt stick', serial: 'S-crypt', size: 6e10, media: 'USB', transport: 'usb', removable: true, system: false, partitions: [] };
    const dev = 'dev=%2Fdev%2Fstick', enc = kind => ['encrypt', '/dev/stick', '--keep', '--type', kind];
    const hint = '» alpha: fpt unlock /dev/stick --remove'; // Hinweis vor dem Start: heißt NICHT „unterbrochen“
    const jobs = {
      stopped: [['unlock', '/dev/stick', '--remove'], 1, [hint, '✖ alpha-cause', 'alpha: fpt unlock /dev/stick --remove']],
      refused: [['unlock', '/dev/stick', '--remove'], 1, [hint, '✖ alpha-cause']],
      removed: [['unlock', '/dev/stick', '--remove'], 0, [hint]],
      luks: [enc('luks'), 0, []], bitlocker: [enc('bitlocker'), 0, []], apfs: [['encrypt', '/dev/stick', '--type', 'apfs'], 0, []],
    };
    let runs = [];
    const match = u => ['/api/disks', '/api/disk-mark', '/api/usage', '/api/run', '/api/job'].includes(u.pathname);
    await page.route(match, r => {
      const u = new URL(r.request().url());
      if (u.pathname === '/api/disk-mark') return r.fulfill({ json: { mark: 'm1' } });
      if (u.pathname === '/api/usage') return r.fulfill({ json: { used: 1e9, known: 1e10, unknown: 0 } });
      if (u.pathname === '/api/run') { runs.push(r.request().postDataJSON()); return r.fulfill({ json: { id: 'removed-' + runs.length } }); }
      if (u.pathname === '/api/disks') return antwort(r, [stick]);
      const [args, code, lines] = jobs[u.searchParams.get('id').split('-')[0]];
      return r.fulfill({ json: { id: u.searchParams.get('id'), title: args[0], args, done: true, code, lines, kind: '', meta: {} } });
    });
    const open = async lang => {
      await page.goto(url);
      await ready();
      if (await page.evaluate(() => LANG) !== lang) await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.evaluate(l => setLang(l), lang)]);
      await page.waitForFunction(l => typeof S !== 'undefined' && LANG === l && S.info && $('#view h1'), lang, { timeout: 20000 }).catch(() => fail(`[${lang}] Seite lädt nicht`));
      await ready();
    };
    const task = async (id, q) => {
      await page.evaluate(h => { location.hash = h; }, '#/task/' + id + (q ? '?' + q : ''));
      await page.waitForFunction(id => W && W.t.id === id && $('#startBtn'), id);
    };
    const show = async name => {
      await page.evaluate(() => { location.hash = '#/jobs'; });
      await page.waitForFunction(() => !$('#jresult'));
      await page.evaluate(n => { location.hash = '#/job/' + n; }, name);
      await page.waitForFunction(n => location.hash === '#/job/' + n && $('#jresult'), name);
      await page.waitForTimeout(400);
    };
    const links = () => page.evaluate(() => [...document.querySelectorAll('#view a[href^="#/task/"]')].filter(a => !a.closest('nav')).map(a => a.getAttribute('href')));
    const start = async (n, what) => {
      await page.click('#startBtn');
      await page.waitForSelector('#confIn', { timeout: 5000 }).catch(() => fail(what + ': keine Rückfrage'));
      const text = await page.textContent('#modal');
      if (!/NICHT formatieren/.test(text)) fail(what + ': Rückfrage ohne „NICHT formatieren“: ' + text);
      await page.fill('#confIn', 'JA');
      await page.click('#confOk');
      await page.waitForFunction(() => location.hash.startsWith('#/job/')); // erst dann ist der Auftrag wirklich gestartet
      if (runs.length !== n) fail(what + ': nicht genau ein Auftrag');
    };

    await open('de');
    await task('decryptd');
    await page.selectOption('#f-dev', '/dev/stick');
    if (await page.inputValue('#f-how') !== 'copy') fail('Entschlüsseln: unter Linux ist nicht mehr „kopieren“ voreingestellt');
    await page.selectOption('#f-how', 'keep');
    await page.fill('#f-key', 'geheim-Wort-1');
    await start(1, 'Entschlüsseln');
    await task('decresume', dev);
    await page.fill('#f-key', 'geheim-Wort-1');
    await start(2, 'Fortsetzen');
    for (const r of [0, 1].map(i => runs[i])) {
      if (!r || r.args.join(' ') !== 'unlock /dev/stick --remove' || r.env.FPT_KEY !== 'geheim-Wort-1') fail('Entschlüsseln: falscher Auftrag ' + JSON.stringify(r && r.args));
      else if (!String(r.env.FPT_EXPECT).startsWith('/dev/stick=S-crypt:')) fail('Entschlüsseln: bestätigtes Laufwerk nicht mitgegeben: ' + r.env.FPT_EXPECT);
    }

    await show('stopped');
    if (!await page.$('#decResume') || await page.$('#decBack') || !(await links()).includes('#/task/decresume?' + dev)) fail('Unterbrochene Entschlüsselung: kein „Fortsetzen“');
    if (!/NICHT formatieren/.test(await page.textContent('#jresult'))) fail('Unterbrochene Entschlüsselung: ohne „NICHT formatieren“');
    await show('refused');
    if (!await page.$('#decBack') || (await links()).some(h => h.includes('decresume'))) fail('Abgelehnte Entschlüsselung gilt als unterbrochen (Hinweis vor dem Start gezählt)');
    await show('removed');
    if (await page.$('#decBack') || await page.$('#decResume')) fail('Fertige Entschlüsselung zeigt einen Fehler');
    for (const [name, want] of [['luks', true], ['bitlocker', true], ['apfs', false]]) {
      await show(name);
      const got = (await links()).some(h => h === '#/task/hdrsave?' + dev);
      if (got !== want) fail(`Notfall-Datei nach dem Verschlüsseln (${name}): ${got ? 'angeboten' : 'fehlt'}`);
    }
    await show('luks');
    await page.click('a[href="#/task/hdrsave?' + dev + '"]');
    await page.waitForFunction(() => W && W.t.id === 'hdrsave' && $('#f-dev'));
    if (await page.inputValue('#f-dev') !== '/dev/stick') fail('Notfall-Datei: Laufwerk nicht vorgewählt');

    for (const lang of ['en', 'es', 'fr', 'it', 'nl', 'pl']) {
      await open(lang);
      const check = async (what, where) => {
        const rest = germanLines(await visibleText(where)).filter(l => !l.includes('alpha') && (lang === 'en' || /\b(und|oder|nicht|bitte)\b/.test(l)));
        const offen = lang === 'en' ? [] : await page.evaluate(w => { const v = new Set(Object.values(FPT_XL)); return [...new Set($(w).innerText.split('\n').map(x => x.trim()))].filter(l => FPT_XL[l] !== undefined && FPT_XL[l] !== l && !v.has(l)); }, where);
        if (rest.length || offen.length) fail(`[${lang}] Verschlüsselung, ${what}: unübersetzt: ` + [...rest, ...offen].join(' | '));
      };
      await task('decryptd', dev);
      await page.selectOption('#f-how', 'keep');
      await check('Entschlüsseln', '#view');
      await task('decresume', dev);
      await check('Fortsetzen', '#view');
      await show('stopped');
      await check('unterbrochen', '#jresult');
      await show('luks');
      await check('nach dem Verschlüsseln', '#view .next');
    }
    await page.unroute(match);
    await open('de');
    if (fails === failsBefore) ok('Verschlüsselung: Daten bleiben mit Rückfrage, Fortsetzen nach Unterbrechung, Notfall-Datei; 7 Sprachen');
  }

  // Nur mit der Tastatur und mit Screenreader: Jedes Bedienelement auf allen Seiten hat einen Namen, jedes Feld seine
  // Beschriftung, nichts geht nur per Maus. Danach ein Assistent ohne Maus: Kachel → Feld → Dateidialog → Übernehmen.
  {
    const kb = await browser.newPage({ viewport: { width: 1200, height: 800 } });
    kb.on('pageerror', e => errors.push('Tastatur: ' + e.message));
    await kb.goto(url);
    await kb.waitForFunction(() => typeof S !== 'undefined' && S.info && S.disks && S.methods && $('#view h1'));
    const check = name => kb.evaluate(name => {
      const bad = [], seen = e => e.checkVisibility() && !e.closest('[aria-hidden=true]');
      const label = e => (e.getAttribute('aria-label') || (e.getAttribute('aria-labelledby') || '').split(' ').map(i => (document.getElementById(i) || {}).textContent || '').join('') ||
        (e.labels && [...e.labels].map(l => l.textContent).join('')) || (/^(INPUT|SELECT|TEXTAREA)$/.test(e.tagName) ? '' : e.innerText) || e.title || '').trim();
      for (const e of document.querySelectorAll('a,button,input,select,textarea,summary,[tabindex="0"],[role=option]')) if (seen(e) && !label(e)) bad.push('ohne Namen: ' + e.outerHTML.slice(0, 90));
      for (const e of document.querySelectorAll('[data-click],[data-pv]')) if (seen(e) && !/^(A|BUTTON|INPUT|SELECT)$/.test(e.tagName) && !e.querySelector('a[href],button')) bad.push('nur per Maus: ' + e.outerHTML.slice(0, 90));
      for (const e of document.querySelectorAll('[aria-describedby],[aria-labelledby],label[for]')) for (const a of ['aria-describedby', 'aria-labelledby', 'for']) for (const i of (e.getAttribute(a) || '').split(' ').filter(Boolean)) if (!document.getElementById(i)) bad.push(a + ' ins Leere: ' + i);
      const ids = [...document.querySelectorAll('[id]')].map(e => e.id), dup = ids.filter((x, i) => ids.indexOf(x) !== i);
      if (dup.length) bad.push('doppelte id: ' + dup.join(', '));
      if (document.querySelectorAll('#view h1').length !== 1) bad.push('nicht genau eine Hauptüberschrift');
      return bad.map(b => name + ': ' + b);
    }, name);
    // Zwei Felder mit demselben Namen überschreiben sich gegenseitig (so ging in „Infizierte Platte“ die Bezeichnung verloren)
    const twice = await kb.evaluate(() => TASKS.filter(t => new Set(t.fields.map(f => f.k)).size !== t.fields.length).map(t => t.id));
    if (twice.length) fail('Assistenten mit doppeltem Feldnamen: ' + twice.join(', '));
    kb.setDefaultTimeout(10000);
    const pages = await kb.evaluate(() => ['#/jobs', '#/certs', '#/about', '#/', ...CATS.map(c => '#/cat/' + c[0]), ...TASKS.map(t => '#/task/' + t.id)]);
    const bad = await check('Start');
    for (const h of pages) {
      await kb.evaluate(h => { location.hash = h; }, h);
      await kb.waitForFunction(() => document.activeElement && document.activeElement.tagName === 'H1', null, { timeout: 5000 }).catch(() => bad.push(h + ': Fokus nicht auf der Überschrift'));
      bad.push(...await check(h));
    }
    if (bad.length) fail('Bedienhilfen:\n   ' + [...new Set(bad)].slice(0, 25).join('\n   ')); else ok(`Bedienhilfen: ${pages.length} Seiten, alles benannt und per Tastatur erreichbar, Fokus auf der Überschrift`);
    // Tastendruck für Tastendruck
    const focus = () => kb.evaluate(() => { const a = document.activeElement; return a.id || a.getAttribute('href') || a.className || a.tagName; });
    const tabTo = async (want, max = 60) => { for (let i = 0; i < max; i++) { if (await focus() === want) return; await kb.keyboard.press('Tab'); } throw new Error('mit Tab nicht erreichbar: ' + want + ' (zuletzt ' + await focus() + ')'); };
    try {
      await kb.evaluate(() => { location.hash = '#/cat/rescue'; });
      await kb.waitForFunction(() => /^H1$/.test(document.activeElement.tagName) && location.hash === '#/cat/rescue');
      assert.match(await kb.title(), /Datenrettung/);
      await tabTo('#/task/undelete'); await kb.keyboard.press('Enter');
      await kb.waitForSelector('#startBtn');
      await tabTo('startBtn'); await kb.keyboard.press('Enter');
      await kb.waitForFunction(() => document.activeElement.id === 'f-dev' && document.activeElement.getAttribute('aria-invalid') === 'true'); // fehlendes Feld ist markiert und hat den Fokus
      await kb.keyboard.press('Tab');
      assert.equal(await kb.evaluate(() => document.activeElement.dataset.click), 'pickInto');
      await kb.keyboard.press('Enter');
      await kb.waitForSelector('.fb-item');
      assert.equal(await kb.evaluate(() => [document.activeElement.className, $('#app').inert, $('#modalBox').getAttribute('aria-labelledby')].join()), 'fb-list,true,modalTitle');
      // Ordner des Tests öffnen, dort die Datei per Anfangsbuchstaben wählen; Rücktaste geht hoch
      await kb.evaluate(d => { const b = $('[data-go]'); b.dataset.go = d; b.click(); }, tmp);
      await kb.waitForFunction(d => $('.crumb').textContent === d, tmp);
      await kb.keyboard.press('Backspace');
      await kb.waitForFunction(d => $('.crumb').textContent === d, path.dirname(tmp));
      await kb.keyboard.type(path.basename(tmp), { delay: 5 });
      assert.equal(await kb.evaluate(() => $('.fb-item.sel .n').textContent), path.basename(tmp));
      assert.equal(await kb.evaluate(() => $('.fb-list').getAttribute('aria-activedescendant') === $('.fb-item[aria-selected=true]').id), true);
      await kb.keyboard.press('Enter');
      await kb.waitForFunction(d => $('.crumb').textContent === d, tmp);
      await kb.keyboard.type('fat16'); await kb.keyboard.press('Enter');
      await kb.waitForFunction(() => $('#modal').classList.contains('hidden'));
      assert.deepEqual(await kb.evaluate(() => [W.val.dev, document.activeElement.id, $('#app').inert]), [img, 'f-dev', false]);
      // Die nächste Auswahl beginnt im selben Ordner; der Filter lässt sich abschalten
      await kb.evaluate(() => { window.pf = pickFile({ mode: 'file', ext: ['.gibtsnicht'] }); });
      await kb.waitForFunction(d => $('.crumb') && $('.crumb').textContent === d && $('#fbAll'), tmp);
      assert.equal(await kb.evaluate(() => $$('.fb-item:not([data-dir="1"])').length), 0);
      await kb.locator('#fbAll').check();
      await kb.waitForFunction(() => $$('.fb-item:not([data-dir="1"])').length > 0);
      assert.equal(await kb.evaluate(() => $('#fbAll').checked), true);
      await kb.locator('#fbCancel').click();
      assert.equal(await kb.evaluate(() => window.pf), null);
      await kb.locator('#f-dev').focus();
      // Das Neuzeichnen alle 2 s darf den Fokus nicht wegnehmen
      await kb.evaluate(() => $('#nav a[href="#/certs"]').focus());
      await kb.evaluate(async () => { S.jobs = []; navHTML(); $('#nav').dataset.h = ''; navHTML(); });
      assert.equal(await focus(), '#/certs');
      // Gefundene Dateien: Häkchen mit der Leertaste, die Liste bleibt stehen; Sortieren mit Eingabe
      await kb.evaluate(() => { $('#view').innerHTML = '<h1>T</h1><div id="jresult"></div>'; renderUndelete($('#jresult'), { id: 'x', meta: { all: '1' }, result: [...Array(80)].map((_, n) => ({ key: 'k' + n, path: '/b/foto' + String(n).padStart(2, '0') + '.jpg', size: n + 1, deleted: true, chance: 'gut', modified: '2026-01-01T00:00:00Z' })) }); });
      await kb.locator('[data-key=k60]').focus();
      // Safari scrollt nach dem Fokussieren verzögert: erst messen, wenn die Liste steht
      const before = await kb.evaluate(async () => { let a = -1, b; while ((b = $('#uscroll').scrollTop) !== a) { a = b; await new Promise(r => setTimeout(r, 150)); } return b; });
      await kb.keyboard.press('Space');
      assert.deepEqual(await kb.evaluate(() => [document.activeElement.dataset.key, document.activeElement.checked, $('#uscroll').scrollTop]), ['k60', true, before]);
      assert.ok(before > 0);
      await kb.locator('[data-s=size]').focus(); await kb.keyboard.press('Enter'); await kb.keyboard.press('Enter');
      assert.deepEqual(await kb.evaluate(() => [document.activeElement.dataset.s, document.activeElement.parentElement.getAttribute('aria-sort'), $('#utbody input').dataset.key]), ['size', 'descending', 'k79']);
      // Löschdialog: Fokus im Eingabefeld, Tab bleibt im Dialog, Esc bricht ab und gibt den Fokus zurück
      await kb.evaluate(() => { location.hash = '#/task/quick'; }); await kb.waitForSelector('#startBtn');
      await kb.evaluate(() => { $('#startBtn').focus(); window.antwort = confirmDanger('Test', '/dev/x', null); });
      assert.equal(await focus(), 'confIn');
      for (let i = 0; i < 6; i++) { await kb.keyboard.press('Tab'); assert.ok(await kb.evaluate(() => document.activeElement === document.body || !!document.activeElement.closest('#modal,#toasts')), 'Fokus hinter dem Dialog'); }
      await kb.keyboard.press('Escape');
      assert.equal(await kb.evaluate(async () => [await window.antwort, document.activeElement.id].join()), 'false,startBtn');
      ok('Tastatur: Assistent, Dateidialog, Dateiliste und Löschdialog ganz ohne Maus');
    } catch (e) { fail('Tastatur: ' + e.message.split('\n').slice(0, 14).join(' | ') + ' @ ' + (String(e.stack).match(/js:(\d+)/) || [])[1]); }
    await kb.close();
  }

  // Handy: eigene Ansicht (Leiste oben, Tabs unten, Menü als Schublade) – nichts ragt seitlich hinaus,
  // Menü öffnet und schließt, der passende Tab ist markiert, Eingabefelder lösen am iPhone keinen Zoom aus,
  // die Web-App-Beschreibung („Zum Startbildschirm“) startet mit gültigem Zugang. Am PC bleibt alles wie gehabt.
  {
    const { devices } = require('playwright');
    if (await page.evaluate(() => getComputedStyle(document.getElementById('tabbar')).display) !== 'none') fail('PC-Ansicht: Handy-Tabs sichtbar');
    // Fußleiste links: Neustart/Ausschalten nur im Live-System; mit allen fünf Knöpfen nichts überlappend
    // oder abgeschnitten (früher hob „display:inline-flex“ das hidden-Attribut auf und alles lag übereinander).
    const foot = () => page.evaluate(() => {
      const f = document.querySelector('.side-foot').getBoundingClientRect();
      const rs = [...document.querySelectorAll('.side-foot button, .side-foot select')].filter(b => b.offsetParent).map(b => {
        const x = b.getBoundingClientRect(); return { t: b.id, l: x.left, r: x.right, top: x.top, clip: b.scrollWidth > b.clientWidth + 1 }; });
      const bad = [];
      rs.forEach((a, i) => { if (a.l < f.left - 0.5 || a.r > f.right + 0.5) bad.push('ragt hinaus: ' + a.t); if (a.clip) bad.push('abgeschnitten: ' + a.t);
        rs.slice(i + 1).forEach(b => { if (Math.abs(a.top - b.top) < 2 && a.r > b.l + 0.5 && b.r > a.l + 0.5) bad.push('überlappt: ' + a.t + '/' + b.t); }); });
      return { ids: rs.map(r => r.t), bad };
    });
    let fr = await foot();
    if (fr.ids.includes('rebootBtn') || fr.ids.includes('poweroffBtn')) fail('PC-Ansicht: Neustart/Ausschalten sichtbar, obwohl kein Live-System');
    if (fr.bad.length) fail('PC-Ansicht Fußleiste: ' + fr.bad.join(', '));
    const footFails = fails;
    for (const lang of ['en', 'de']) {
      // Sprachwechsel lädt die Seite neu – erst danach die Live-Knöpfe einblenden
      await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.evaluate(l => setLang(l), lang)]);
      await page.waitForFunction(l => typeof S !== 'undefined' && S.info && LANG === l, lang, { timeout: 20000 }).catch(() => {});
      await page.evaluate(() => { document.getElementById('rebootBtn').hidden = false; document.getElementById('poweroffBtn').hidden = false; });
      await page.waitForTimeout(200);
      fr = await foot();
      if (fr.ids.length !== 5 || fr.bad.length) fail(`Live-Fußleiste (${lang}): ${fr.ids.join(',')} ${fr.bad.join(', ')}`);
    }
    await page.evaluate(() => { document.getElementById('rebootBtn').hidden = true; document.getElementById('poweroffBtn').hidden = true; });
    if (fails === footFails) ok('Fußleiste: am PC ohne Neustart/Ausschalten, im Live-System alle fünf Knöpfe ohne Überlappung (de/en)');
    // Lange Namen ohne Umbruchstelle (Safari bricht Pfade nicht an „/“ um) dürfen nichts hinausschieben
    const lang = await api('/api/run', { args: ['list'], title: 'Sichern – /media/' + 'sehr_langer_ordnername_'.repeat(8) + '.img' });
    while (!(await api('/api/job?id=' + lang.id)).done) await page.waitForTimeout(100);
    for (const dev of ['Pixel 7', 'iPhone 13']) {
      const ctx = await browser.newContext({ ...devices[dev] });
      const mp = await ctx.newPage();
      const merr = [];
      mp.on('pageerror', e => merr.push(e.message));
      let bad = 0;
      for (const h of ['#/', '#/cat/wipe', '#/task/wipe', '#/cat/rescue', '#/task/undelete', '#/jobs', '#/job/' + lang.id, '#/certs', '#/about']) {
        await mp.goto(url + h);
        await mp.waitForFunction(() => typeof S !== 'undefined' && S.info && S.info.outDir);
        await mp.waitForTimeout(400);
        const r = await mp.evaluate(() => ({
          over: document.documentElement.scrollWidth - innerWidth,
          tabs: getComputedStyle(document.getElementById('tabbar')).display,
          side: document.getElementById('side').getBoundingClientRect().right,
          small: [...document.querySelectorAll('#view input:not([type=checkbox]):not([type=radio]),#view select,#view textarea')].filter(e => e.offsetParent && parseFloat(getComputedStyle(e).fontSize) < 16).length,
          on: (document.querySelector('#tabbar .on span') || {}).textContent || '',
          title: document.getElementById('topTitle').textContent,
        }));
        if (r.over > 1) { bad++; fail(`${dev} ${h}: ragt ${r.over} px seitlich hinaus`); }
        if (r.tabs === 'none' || r.side > 0) { bad++; fail(`${dev} ${h}: Handy-Ansicht nicht aktiv (Tabs ${r.tabs}, Menü bei ${r.side})`); }
        if (r.small) { bad++; fail(`${dev} ${h}: ${r.small} Eingabefelder unter 16 px (iPhone zoomt)`); }
        if (h === '#/task/wipe' && (r.on !== 'Löschen' || r.title !== 'Sicher löschen')) { bad++; fail(`${dev}: Assistent „Sicher löschen“ – Tab „${r.on}“, Titel „${r.title}“`); }
      }
      await mp.click('#menuBtn');
      const bis = f => mp.waitForFunction(f, null, { timeout: 10000 }).then(() => true, () => false); // Ergebnis zählt, nicht die Dauer der Animation
      const open = await bis(() => document.getElementById('side').getBoundingClientRect().left >= 0);
      await mp.click('#nav a[href="#/cat/diag"]');
      const closed = await bis(() => document.getElementById('side').getBoundingClientRect().right <= 0 && location.hash === '#/cat/diag');
      if (!open || !closed) { bad++; fail(`${dev}: Menü-Schublade (offen ${open}, nach Auswahl zu und gewechselt ${closed})`); }
      const man = await mp.evaluate(async () => { const l = document.querySelector('link[rel=manifest]'); const m = await (await fetch(l.href)).json(); const st = await fetch(m.start_url); return { name: m.name, display: m.display, ok: st.ok, icons: m.icons.length }; });
      if (man.display !== 'standalone' || !man.ok || man.icons < 2) { bad++; fail(`${dev}: Web-App-Beschreibung ${JSON.stringify(man)}`); }
      if (merr.length) { bad++; fail(`${dev}: JS-Fehler ${merr.join('; ')}`); }
      if (!bad) ok(`Handy-Ansicht ${dev}: 8 Seiten ohne seitliches Überstehen, Tabs und Menü-Schublade, Felder ≥ 16 px, Web-App startbar`);
      await ctx.close();
    }
    const exp = await fetch(new URL('/?t=0000', url));
    if (exp.status !== 401 || !/QR-Code am Rechner neu scannen/.test(await exp.text())) fail('Veralteter Zugang: keine verständliche Seite');
    else ok('Veralteter Zugang (z. B. Web-App nach Neustart): verständliche Seite statt Fehlertext');
  }

  // „Diagnose speichern“ (Info & Hilfe): lokal legt fpt die ZIP selbst im Download-Ordner ab;
  // über die Fernbedienung kommt sie als normaler Download (GET mit Zugangsschlüssel).
  {
    await page.goto(url + '#/about');
    await ready();
    await page.click('#diagBtn');
    await page.waitForFunction(() => /Downloads|Fehler/.test(document.getElementById('diagRes').textContent), null, { timeout: 30000 }).catch(() => {});
    const res = await page.locator('#diagRes').textContent();
    const m = /(\S*fpt-diagnose-\S+\.zip)/.exec(res);
    const zipOK = m && fs.existsSync(m[1]) && fs.readFileSync(m[1]).subarray(0, 2).toString() === 'PK';
    const base = new URL(url);
    const dl = await fetch(new URL('/api/support?t=' + base.searchParams.get('t'), base));
    const cd = dl.headers.get('content-disposition') || '';
    const body = Buffer.from(await dl.arrayBuffer());
    const noTok = await fetch(new URL('/api/support', base));
    if (!zipOK) fail('Diagnose speichern: keine ZIP im Download-Ordner – ' + res);
    else if (!dl.ok || !/attachment; filename="fpt-diagnose-.*\.zip"/.test(cd) || body.subarray(0, 2).toString() !== 'PK') fail(`Diagnose herunterladen: ${dl.status} ${cd}`);
    else if (noTok.status !== 401) fail('Diagnose ohne Zugangsschlüssel abrufbar: ' + noTok.status);
    else ok(`Diagnose: lokal gespeichert (${path.basename(m[1])}), als Download abrufbar, ohne Zugangsschlüssel gesperrt`);
  }

  // Partitionseditor wie ein Anwender: Laufwerk (Image mit zwei Partitionen) wählen, Partition 2
  // mit der Maus nach hinten ziehen → fpt zeigt den Plan; auf Englisch ohne deutsche Reste; zu klein
  // → Fehlermeldung statt Plan; „UMBAUEN“ bestätigen → Auftrag verschiebt die Daten wirklich.
  {
    const { execFileSync } = require('child_process');
    const dimg = path.join(tmp, 'umbau.img');
    fs.writeFileSync(dimg, Buffer.alloc(0)); fs.truncateSync(dimg, 64 << 20);
    const fptq = (...a) => execFileSync(exe, ['--no-color', '--yes', ...a], { env, stdio: ['ignore', 'pipe', 'pipe'] }).toString();
    fptq('part', 'create-table', dimg, 'gpt');
    fptq('part', 'add', dimg, '--size', '20M');
    fptq('part', 'add', dimg, '--size', '10M');
    const lay0 = JSON.parse(fptq('part', 'layout', dimg));
    const p2 = lay0.partitions.find(p => p.index === 2);
    const marker = Buffer.from('fpt-umbau-markierung-' + Date.now());
    const fd = fs.openSync(dimg, 'r+'); fs.writeSync(fd, marker, 0, marker.length, p2.start * 512 + 4096); fs.closeSync(fd);
    const open = async () => {
      await page.evaluate(i => { location.hash = '#/task/pedit?dev=' + encodeURIComponent(i); }, dimg);
      await page.waitForSelector('.pe-part[data-i="2"]', { timeout: 20000 });
      await page.$eval('#peBar', e => e.scrollIntoView({ block: 'center' }));
      const b = await (await page.$('.pe-part[data-i="2"]')).boundingBox();
      await page.mouse.move(b.x + 8, b.y + b.height / 2); await page.mouse.down();
      await page.mouse.move(b.x + 120, b.y + b.height / 2, { steps: 8 }); await page.mouse.up();
      await page.waitForFunction(() => document.querySelectorAll('.pe-steps li').length > 0 && !PE.busy, null, { timeout: 30000 });
      return page.$$eval('.pe-steps li', l => l.map(x => x.textContent));
    };
    try {
      await page.goto(url); await ready();
      await Promise.all([page.waitForEvent('load'), page.evaluate(() => setLang('en'))]); await ready();
      const stepsEN = await open();
      const g = germanLines(await visibleText('#view'));
      if (g.length) fail('[en] Partitionseditor: deutsche Texte:\n     ' + g.join('\n     '));
      if (!stepsEN.some(x => /move/i.test(x))) fail('[en] Partitionseditor: Plan ohne „move“: ' + stepsEN.join(' | '));
      await Promise.all([page.waitForEvent('load'), page.evaluate(() => setLang('de'))]); await ready();
      const steps = await open();
      if (!steps.some(x => /verschieben/.test(x))) fail('Partitionseditor: Plan ohne Verschieben: ' + steps.join(' | '));
      const cmd = await page.textContent('#sum .cmd');
      if (!/part umbau .* 2:start=\d+,size=\d+/.test(cmd)) fail('Partitionseditor: Befehl passt nicht: ' + cmd);
      await page.click('#startBtn');
      await page.waitForSelector('#confIn');
      const warn = await page.textContent('#modalBox .badbox');
      if (/gehen unwiderruflich verloren/.test(warn)) fail('Partitionseditor: Bestätigung spricht von Löschen: ' + warn);
      await page.fill('#confIn', 'umbauen');
      await page.click('#confOk');
      await page.waitForURL(/#\/job\//, { timeout: 20000 });
      await page.waitForFunction(() => /Umbau abgeschlossen|✖/.test(document.querySelector('#view').innerText), null, { timeout: 120000 });
      const log = await page.$eval('#view', e => e.innerText);
      const lay1 = JSON.parse(fptq('part', 'layout', dimg));
      const n2 = lay1.partitions.find(p => p.index === 2);
      const back = Buffer.alloc(marker.length); const fd2 = fs.openSync(dimg, 'r'); fs.readSync(fd2, back, 0, marker.length, n2.start * 512 + 4096); fs.closeSync(fd2);
      if (!/Umbau abgeschlossen/.test(log)) fail('Partitionseditor: Auftrag nicht abgeschlossen:\n' + log.split('\n').slice(-10).join('\n'));
      else if (n2.start <= p2.start || n2.end - n2.start !== p2.end - p2.start) fail(`Partitionseditor: Partition 2 nicht verschoben (${p2.start} → ${n2.start})`);
      else if (!back.equals(marker)) fail('Partitionseditor: Daten nach dem Verschieben nicht an der neuen Stelle');
      else ok(`Partitionseditor: gezogen, Plan (${steps.length} Schritte), auf Englisch übersetzt, UMBAUEN bestätigt, Partition 2 von Sektor ${p2.start} nach ${n2.start} verschoben, Daten mitgewandert`);
      // zu klein: Fehlermeldung im Editor statt Plan (Partition ohne Dateisystem: nur verschiebbar → Größenfeld gesperrt)
      await page.evaluate(i => { location.hash = '#/task/pedit?dev=' + encodeURIComponent(i); }, dimg);
      await page.waitForSelector('.pe-part[data-i="1"]');
      const dis = await page.$eval('input[data-pe="size"][data-i="1"]', e => e.disabled);
      if (!dis) fail('Partitionseditor: Größe einer Partition ohne Dateisystem änderbar');
    } catch (e) { fail('Partitionseditor: ' + e.message); }
  }

  // „Auf GitHub melden“: nach jedem Auftrag und unter Info & Hilfe; der Standardbrowser bekommt das fertige Formular.
  if (process.platform === 'linux') {
    await page.evaluate(l => localStorage.setItem('fptLang', l), 'de');
    const geheim = path.join(tmp, 'Familie Huber', 'liste.img');
    const waitJob = async id => { for (;;) { const j = await api('/api/job?id=' + id); if (j.done) return j; await page.waitForTimeout(100); } };
    const melden = async (box, was, soll) => {
      await page.locator(box + ' summary').click();
      await page.waitForFunction(b => $(b + ' .rbody') && $(b + ' .rbody').value, box);
      const body = await page.locator(box + ' .rbody').inputValue();
      if (body.includes('Huber') || body.includes(tmp)) fail(`Melden (${was}): Pfad im Bericht: ${body}`);
      if (!soll.test(body)) fail(`Melden (${was}): Text unvollständig: ${body}`);
      await page.locator(box + ' .rtitle').fill('Mein Titel');
      await page.locator(box + ' .rbody').fill(body + '\nÄnderung von mir ' + 'x'.repeat(9000));
      fs.rmSync(opened, { force: true });
      const pages = page.context().pages().length;
      if (!await page.locator(box + ' a[href*="/issues?q="]').isVisible()) fail(`Melden (${was}): kein Link „Gibt es das schon?“`);
      // beide Felder leer: erst freundlich nachfragen
      await page.locator(box + ' .rgo').click();
      await page.waitForTimeout(500);
      if (!await page.locator(box + ' .rask').isVisible() || fs.existsSync(opened)) fail(`Melden (${was}): bei leeren Feldern nicht nachgefragt`);
      // ausfüllen und sofort klicken: hinaus geht erst, was fpt gefiltert hat
      await page.locator(box + ' .rwant').fill(`Liste aus "${geheim}" sichern`);
      await page.locator(box + ' .rgot').fill('Nichts kam an, SN: WD-WCC4E1234567');
      await page.locator(box + ' .rgo').click();
      for (let i = 0; i < 50 && !fs.existsSync(opened); i++) await page.waitForTimeout(100);
      if (!fs.existsSync(opened)) return fail(`Melden (${was}): Standardbrowser nicht geöffnet`);
      const r = await fetch(fs.readFileSync(opened, 'utf8'), { redirect: 'manual' });
      const to = new URL(r.headers.get('location') || 'about:blank');
      if (to.origin + to.pathname !== 'https://github.com/FleXIT01/Festplatten/issues/new' || to.searchParams.get('title') !== 'Mein Titel' || !to.searchParams.get('body').includes('Änderung von mir')) fail(`Melden (${was}): falsche Adresse ${String(to).slice(0, 200)}`);
      else if (!/^\*\*Was wolltest du tun\?\*\*\nListe aus [^\n]*sichern\n\n\*\*Was ist stattdessen passiert\?\*\*\nNichts kam an/.test(to.searchParams.get('body'))) fail(`Melden (${was}): Antworten fehlen oben: ${to.searchParams.get('body').slice(0, 300)}`);
      else if (/Huber|WCC4E1234567/.test(to.searchParams.get('body'))) fail(`Melden (${was}): Antworten ungefiltert: ${to.searchParams.get('body').slice(0, 300)}`);
      else if (encodeURIComponent(String(to)).length > 7500) fail(`Melden (${was}): Adresse zu lang für die Anmeldung bei GitHub`);
      else if (page.context().pages().length !== pages) fail(`Melden (${was}): zusätzliches Fenster im App-Profil`);
      else ok(`Auf GitHub melden (${was}): geändertes Formular im Standardbrowser, ohne Pfade`);
    };
    for (const [was, args, soll] of [['Fehler', ['info', geheim], /Fehler \d/], ['Erfolg', ['list'], /erfolgreich/]]) {
      const { id } = await api('/api/run', { args, title: 'Meldetest ' + was });
      await waitJob(id);
      await page.goto(url + '#/job/' + id); await page.reload();
      await page.locator('#jreport summary').waitFor();
      const [titel, karte] = [await page.locator('#jreport summary').innerText(), await page.locator('#jreport section.card').count()];
      if (was === 'Erfolg' ? titel.trim() !== 'Etwas Unerwartetes bemerkt?' || karte : !/nicht geklappt/.test(titel) || !karte) fail(`Melden (${was}): Kasten „${titel}“, Karte ${karte}`);
      await melden('#jreport', was, soll);
    }
    await page.goto(url + '#/about'); await page.reload(); await ready();
    await page.locator('#aboutReport summary').waitFor();
    await melden('#aboutReport', 'Info & Hilfe', /System:/);
    // Gespeicherte Berichte: Liste, Text ohne Pfade, erst der Klick auf „Abhaken“ zählt
    await page.goto(url + '#/reports'); await page.reload(); await ready();
    await page.locator('[data-rep="0"] summary').waitFor();
    const offen = await page.locator('[data-rep]').count();
    await melden('[data-rep="0"]', 'Gespeicherter Bericht', /Auftrag/);
    if (await page.locator('[data-rep]').count() !== offen || !await page.locator('[data-done="0"].primary').count()) fail('Berichte: nach dem Öffnen von GitHub schon abgehakt oder Knopf nicht hervorgehoben');
    await page.locator('[data-done="0"]').click();
    await page.waitForFunction(n => $$('[data-rep]').length === n - 1, offen, { timeout: 5000 }).catch(() => fail('Berichte: Abhaken wirkt nicht'));
    await page.locator('#repAll').click();
    await page.waitForFunction(n => $$('[data-rep]').length === n, offen, { timeout: 5000 }).catch(() => fail('Berichte: gemeldete nicht einblendbar'));
    // Hinweis auf der Übersicht, wenn am angesteckten Stick offene Berichte liegen
    const stick = u => u.pathname === '/api/reports';
    await page.route(stick, r => r.fulfill({ json: { reports: [{ file: '/s/a.json', title: 'Laufwerk klonen', time: new Date(), ok: true, stick: '<b>S</b>' }, { file: '/s/b.json', title: 'x', time: new Date(), ok: false, stick: 'S', sent: true }] } }));
    await page.goto(url + '#/'); await page.reload(); await ready();
    await page.waitForFunction(() => $('#dReports') && /noch nicht gemeldet:\s*1/.test($('#dReports').textContent), null, { timeout: 8000 }).catch(() => fail('Übersicht: Hinweis auf Berichte am Stick fehlt'));
    await page.locator('#dReports a').click();
    await page.waitForFunction(() => $$('[data-rep]').length === 1 && $('#view .chip.acc').textContent.includes('<b>S</b>'), null, { timeout: 5000 }).catch(() => fail('Berichte: Liste vom Stick falsch'));
    await page.unroute(stick);
    // Arbeitsnachweise auf der Zertifikatsseite
    await page.goto(url + '#/certs'); await page.reload(); await ready();
    await page.locator('#cwork').click();
    await page.waitForFunction(() => $('#view h1') && $('#view h1').textContent === 'Arbeitsnachweise', null, { timeout: 5000 }).catch(() => fail('Zertifikate: Arbeitsnachweise nicht umschaltbar'));
    await page.locator('#cworkOn:not([disabled])').click();
    await page.waitForTimeout(300);
    if ((await api('/api/workcert')).on) fail('Arbeitsnachweise: Ausschalten wirkt nicht');
    await page.locator('#cworkOn').click();
    await page.waitForTimeout(300);
    if (!(await api('/api/workcert')).on) fail('Arbeitsnachweise: Einschalten wirkt nicht');
    ok(`Berichte: ${offen} gespeichert, abhaken, einblenden, Hinweis vom Stick, Arbeitsnachweise`);
    // in allen Sprachen und am Handy
    const vp = page.viewportSize();
    const sprache = async l => { // wie ein Mensch über die Klappliste (speichert in fpt)
      await page.setViewportSize(vp);
      await page.goto(url); await ready();
      if (await page.evaluate(() => LANG) !== l) await Promise.all([page.waitForNavigation({ timeout: 20000 }).catch(() => {}), page.selectOption('#langSel', l)]);
      await page.waitForFunction(l => typeof LANG !== 'undefined' && LANG === l, l, { timeout: 20000 });
      await ready();
    };
    for (const l of ['de', 'en', 'fr', 'it', 'es', 'nl', 'pl']) {
      await sprache(l);
      await page.setViewportSize({ width: 375, height: 800 });
      await page.goto(url + '#/about'); await page.reload(); await ready();
      await page.locator('#aboutReport summary').click();
      await page.waitForFunction(() => document.querySelector('#aboutReport .rbody').value);
      await page.locator('#aboutReport .rgo').click();
      await page.locator('#aboutReport .rask').waitFor();
      const breit = await page.evaluate(() => document.documentElement.scrollWidth);
      if (breit > 375) fail(`[${l}] Melden am Handy: ${breit} px breit`);
      const deutsch = l === 'de' ? [] : germanLines(await visibleText('#aboutReport')).filter(x => !/[ąćęłńóśźżàâçéèêëîïôùûœ¿¡ñ]/i.test(x) || /\b(und|oder|nicht|bitte)\b/.test(x));
      if (deutsch.length) fail(`[${l}] Melden:\n     ` + deutsch.join('\n     '));
      if (process.env.SHOTS) await page.locator('#aboutReport').screenshot({ path: path.join(process.env.SHOTS, `melden-${l}.png`) });
    }
    ok('Melden: Nachfrage, kleiner Kasten nach Erfolg, 7 Sprachen am Handy');
    await sprache('de');
  }

  // Selbst aktualisieren wie ein Anwender: „Auf neue Version prüfen“ → „Jetzt aktualisieren“.
  // fpt lädt die passende Datei vom (lokalen) Veröffentlichungs-Server, prüft SHA256SUMS.txt,
  // startet die neue Fassung probeweise, ersetzt sich und startet auf derselben Adresse neu –
  // das Fenster lädt neu und zeigt die neue Version. Die Programmdatei des Tests bleibt unberührt
  // (es wird eine Kopie aktualisiert).
  {
    const crypto = require('crypto');
    const { execFileSync } = require('child_process');
    const dir = path.join(tmp, 'aktualisieren');
    fs.mkdirSync(dir);
    const oldExe = path.join(dir, 'fpt');
    fs.copyFileSync(exe, oldExe);
    fs.chmodSync(oldExe, 0o755);
    const neuExe = path.join(dir, 'neu');
    execFileSync('go', ['build', '-trimpath', '-ldflags', '-X github.com/flexit01/festplatten.Version=99.0.0', '-o', neuExe, './cmd/fpt'], { stdio: 'inherit' });
    const neu = fs.readFileSync(neuExe);
    const arch = { x64: 'amd64', arm64: 'arm64', ia32: '386', arm: 'armv7' }[process.arch];
    const asset = `fpt-linux-${arch}`;
    const sum = crypto.createHash('sha256').update(neu).digest('hex');
    const server = require('http').createServer((req, res) => {
      const base = `http://127.0.0.1:${server.address().port}`;
      if (req.url === '/latest') {
        res.setHeader('Content-Type', 'application/json');
        res.end(JSON.stringify({ tag_name: 'v99.0.0', url: base + '/api/releases/1', html_url: base + '/releases/tag/v99.0.0', body: 'Testveröffentlichung',
          assets: [{ name: asset, browser_download_url: base + '/dl/' + asset }, { name: 'SHA256SUMS.txt', browser_download_url: base + '/dl/SHA256SUMS.txt' }, { name: 'SHA256SUMS.txt.sig', browser_download_url: base + '/dl/SHA256SUMS.txt.sig' }] }));
      } else if (req.url === '/dl/' + asset) res.end(neu);
      else if (req.url === '/dl/SHA256SUMS.txt') res.end(`${sum}  ${asset}\n`);
      else if (req.url === '/dl/SHA256SUMS.txt.sig') res.end(signSums(`${sum}  ${asset}\n`));
      else { res.statusCode = 404; res.end(); }
    });
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    env.FPT_CONFIG = path.join(dir, 'einstellungen.json');
    execFileSync(oldExe, ['--no-color', 'config', 'set', 'update-url', `http://127.0.0.1:${server.address().port}/latest`], { env, stdio: 'ignore' });
    const exited = once(proc, 'exit');
    proc.kill();
    await exited;
    url = await startGUI(tmp, oldExe);
    const pid = proc.pid;
    let loads = 0;
    page.on('load', () => loads++);
    await page.evaluate(l => localStorage.setItem('fptLang', l), 'de');
    await page.goto(url + '#/about');
    await ready();
    const before = await page.evaluate(() => S.info.version);
    await page.click('#updBtn');
    const inst = page.locator('#updInstall');
    await inst.waitFor({ timeout: 15000 }).catch(() => {});
    const card = await page.locator('#updRes').textContent();
    if (!(await inst.count())) fail('Aktualisieren: kein Knopf „Jetzt aktualisieren“: ' + card);
    else if (/api\/releases/.test(await page.locator('#updRes').innerHTML())) fail('Aktualisieren: Link zeigt auf die API-Adresse');
    else {
      await inst.click();
      const ok2 = await page.waitForFunction(() => typeof S !== 'undefined' && S.info && S.info.version === '99.0.0', null, { timeout: 90000 }).then(() => true).catch(() => false);
      const bin = fs.readFileSync(oldExe);
      if (!ok2) fail(`Aktualisieren: Oberfläche zeigt nicht die neue Version (vorher ${before}, Fehler: ${await page.evaluate(() => ($('#jresult') || {}).textContent || '')})`);
      else if (!bin.equals(neu)) fail('Aktualisieren: Programmdatei nicht ersetzt');
      else if (proc.pid !== pid || proc.exitCode !== null) fail('Aktualisieren: Prozess nicht an Ort und Stelle neu gestartet');
      else {
        const n = loads;
        await page.waitForTimeout(4000);
        const again = await api('/api/info');
        if (loads !== n) fail('Aktualisieren: Seite lädt nach dem Neustart wiederholt neu');
        else if (again.version !== '99.0.0') fail('Aktualisieren: neue Fassung antwortet nicht');
        else ok(`Aktualisieren in der Oberfläche: ${before} → 99.0.0 geladen, geprüft, ersetzt und neu gestartet (gleiches Fenster, gleicher Zugang)`);
      }
    }
    server.close();
  }

  if (errors.length) fail('JavaScript-Fehler insgesamt: ' + errors.length + '\n     ' + [...new Set(errors)].join('\n     '));
  await browser.close();
  proc.kill();
  fs.rmSync(tmp, { recursive: true, force: true });
  if (fails) { console.log(`\n${fails} Fehler im Oberflächentest`); process.exit(1); }
  console.log('\nOberflächentest aller Assistenten bestanden');
})().catch(e => { console.error('FEHLER:', e); if (share) share.kill(); if (proc) proc.kill(); process.exit(1); });
