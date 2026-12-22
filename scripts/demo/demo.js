// Demo-Aufnahme der Oberfläche (Video + Bildschirmfotos) für README, Release-Seite und Social Media.
//
// Die Laufwerksliste ist erfunden (Beispielgeräte, damit keine echten Seriennummern im Video landen);
// Löschen und Retten laufen aber wirklich: gelöscht wird ein simulierter USB-Stick (FPT_SIM=1),
// gerettet wird von einer echten FAT32-Demo-Speicherkarte mit gelöschten Fotos (scripts/demo/karte.py).
//
// Aufruf (aus dem Projektordner):  node scripts/demo/demo.js PFAD/ZU/fpt AUSGABEORDNER [de|en]
// Ergebnis: AUSGABEORDNER/demo-<lang>.webm und szene-*.png; scripts/demo/schnitt.sh macht daraus MP4 + GIF.
'use strict';
const { chromium } = require('playwright');
const fs = require('fs'), path = require('path');
const { STICK, starten, vorgeben } = require('./beispiel');

const exe = path.resolve(process.argv[2] || 'fpt');
const out = path.resolve(process.argv[3] || 'demo-out');
const lang = process.argv[4] || 'de';
const de = lang === 'de';
fs.mkdirSync(out, { recursive: true });

(async () => {
  const { url, karte: img, stop } = await starten(exe, lang);

  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 }, recordVideo: { dir: out, size: { width: 1280, height: 800 } } });
  await ctx.addInitScript(l => { try { localStorage.setItem('fptLang', l); localStorage.setItem('fptTheme', 'dark'); } catch (e) { } }, lang);
  const page = await ctx.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));

  await vorgeben(page, lang); // erfundene Laufwerke; Löschen, Retten und Zertifikate laufen echt

  // sichtbarer Mauszeiger (Playwright-Videos zeigen keinen)
  const cursor = async () => page.evaluate(() => {
    if (document.getElementById('demoCursor')) return;
    const c = document.createElement('div');
    c.id = 'demoCursor';
    c.innerHTML = '<svg width="26" height="26" viewBox="0 0 24 24"><path d="M4 2l16 11-7 1.5 4 7-3 1.5-4-7L4 21z" fill="#111" stroke="#fff" stroke-width="1.5"/></svg>';
    Object.assign(c.style, { position: 'fixed', left: '640px', top: '420px', zIndex: 99999, pointerEvents: 'none', transition: 'left .6s ease, top .6s ease', filter: 'drop-shadow(0 2px 3px rgba(0,0,0,.35))' });
    document.body.appendChild(c);
  });
  const wait = ms => page.waitForTimeout(ms);
  const point = async loc => {
    await cursor();
    const b = await loc.boundingBox();
    if (!b) throw new Error('nicht sichtbar');
    await page.evaluate(([x, y]) => { const c = document.getElementById('demoCursor'); c.style.left = x + 'px'; c.style.top = y + 'px'; }, [b.x + b.width / 2 - 4, b.y + b.height / 2 - 2]);
    await wait(700);
  };
  const click = async (sel, pause = 500) => { const l = typeof sel === 'string' ? page.locator(sel).first() : sel; await l.scrollIntoViewIfNeeded(); await point(l); await l.click(); await wait(pause); };
  const shot = async name => page.screenshot({ path: path.join(out, `szene-${lang}-${name}.png`) });
  const caption = async text => page.evaluate(t => {
    let c = document.getElementById('demoCap');
    if (!c) {
      c = document.createElement('div'); c.id = 'demoCap';
      Object.assign(c.style, { position: 'fixed', left: '50%', bottom: '26px', transform: 'translateX(-50%)', background: '#2f6fed', color: '#fff', padding: '10px 22px', borderRadius: '24px', font: '600 18px system-ui,sans-serif', zIndex: 99998, transition: 'opacity .3s', boxShadow: '0 6px 24px rgba(0,0,0,.3)' });
      document.body.appendChild(c);
    }
    c.style.opacity = t ? '1' : '0'; if (t) c.textContent = t;
  }, text);

  await page.goto(url);
  await page.waitForFunction(() => typeof S !== 'undefined' && S.info && S.methods && S.methods.length);
  await page.waitForFunction(() => $('#dDisks') && /35 %/.test($('#dDisks').textContent));
  await wait(600); await shot('0-sauber'); // ohne Mauszeiger und Untertitel (für Vorschaubilder)
  await cursor();
  await page.addStyleTag({ content: '#toasts{bottom:auto;top:18px}' }); // nicht über den Untertitel

  // 1 Übersicht
  await caption(de ? 'Alle Laufwerke auf einen Blick – mit Gesundheitszustand' : 'All drives at a glance – with health status');
  await wait(2800); await shot('1-uebersicht');

  // 2 Laufwerk
  await click('table.disks .c-name a', 1200);
  await caption(de ? 'Partitionen, SMART, Seriennummer – Systemlaufwerk ist gesperrt' : 'Partitions, SMART, serial – the system drive is locked');
  await page.waitForFunction(() => $('#pStats') && /62 %/.test($('#pStats').textContent));
  await wait(1500); await shot('2-laufwerk');
  await page.mouse.wheel(0, 700); await wait(1800);

  // 3 Sicher löschen
  await caption(de ? 'Sicher löschen – mit Verifikation und signiertem Zertifikat' : 'Secure erase – verified, with a signed certificate');
  await page.evaluate(() => { location.hash = '#/cat/wipe'; });
  await wait(1200);
  await click('.card.task[href="#/task/wipe"]', 1000);
  await point(page.locator('select[data-k="dev"]'));
  await page.selectOption('select[data-k="dev"]', STICK);
  await wait(1500); await shot('3-assistent');
  await click('#startBtn', 800);
  await page.waitForSelector('#confIn', { timeout: 20000 });
  await page.waitForFunction(() => /\d/.test((document.querySelector('#confPlan') || {}).textContent || ''), null, { timeout: 20000 }).catch(() => { });
  await wait(1500); await shot('4-bestaetigen');
  await point(page.locator('#confIn'));
  await page.type('#confIn', de ? 'LÖSCHEN' : 'ERASE', { delay: 120 }).catch(() => { });
  if (!(await page.locator('#confOk').isEnabled())) await page.fill('#confIn', 'LÖSCHEN');
  await click('#confOk', 600);
  await page.waitForFunction(() => /^#\/job\//.test(location.hash), null, { timeout: 15000 });
  await caption(de ? 'Echter Löschlauf (hier auf einem simulierten Stick)' : 'Real erase run (here on a simulated stick)');
  await wait(1200); await shot('5-auftrag');
  await page.waitForSelector('#jstat .ok, #jstat .bad', { timeout: 120000 });
  await wait(1200);
  await caption(de ? 'Fertig – Zertifikat als PDF, fälschungssicher signiert' : 'Done – certificate as PDF, tamper-proof signature');
  await page.mouse.wheel(0, 400); await wait(2500); await shot('6-fertig');

  // 4 Retten
  await caption(de ? 'Gelöschte Fotos von einer Speicherkarte zurückholen' : 'Recover deleted photos from a memory card');
  await page.evaluate(() => { location.hash = '#/cat/rescue'; });
  await wait(1400);
  await page.evaluate(i => { location.hash = '#/task/undelete'; setTimeout(() => { W.val.dev = i; renderTask($('#view')); }, 300); }, img);
  await wait(1800);
  await click('#startBtn', 800);
  await page.waitForFunction(() => /^#\/job\//.test(location.hash), null, { timeout: 15000 });
  await page.waitForSelector('#jstat .ok, #jstat .bad', { timeout: 120000 });
  await wait(1500);
  await click('#ugal', 2200);
  await shot('7-retten');
  await click('#ugood', 1800);
  await caption(de ? 'Vorschau ansehen, auswählen, wiederherstellen' : 'Preview, select, restore');
  await wait(2200);

  await caption(de ? 'fpt – eine Datei für Windows, Linux und macOS · github.com/FleXIT01/Festplatten' : 'fpt – one file for Windows, Linux and macOS · github.com/FleXIT01/Festplatten');
  await page.evaluate(() => { location.hash = '#/'; }); await wait(3500);

  const video = page.video();
  await ctx.close();
  fs.renameSync(await video.path(), path.join(out, `demo-${lang}.webm`));
  await browser.close();
  stop();
  if (errors.length) { console.log('JS-Fehler:', errors); process.exitCode = 1; }
  console.log('fertig:', path.join(out, `demo-${lang}.webm`));
})().catch(e => { console.error(e); process.exit(1); });
