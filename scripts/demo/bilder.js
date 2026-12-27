// Bilder für README, Anleitung und Vorschau (docs/bilder) – mit denselben erfundenen Laufwerken wie das Demo-Video.
//
// Aufruf (aus dem Projektordner):  node scripts/demo/bilder.js PFAD/ZU/fpt [AUSGABEORDNER]
// Braucht: ffmpeg (verkleinert die PNG auf 256 Farben)
'use strict';
const { chromium, devices } = require('playwright');
const { execFileSync } = require('child_process');
const fs = require('fs'), path = require('path');
const { STICK, GB, DAY, now, starten, vorgeben } = require('./beispiel');

const exe = path.resolve(process.argv[2] || 'fpt'), out = path.resolve(process.argv[3] || 'docs/bilder');
fs.mkdirSync(out, { recursive: true });

const H = DAY / 24, at = h => new Date(now - h * H);
const jobs = de => [
  { id: 'a1', title: de ? 'Laufwerk klonen – WDC WD40EFRX-68N32N0' : 'Clone drive – WDC WD40EFRX-68N32N0', args: ['clone'], done: false, code: 0, started: at(2), progress: [{ name: '', label: de ? 'Kopieren' : 'Copying', done: 2470 * GB, total: 4000 * GB, rate: 182e6, eta: 8400 }], last: '' },
  { id: 'a2', title: de ? 'Gesundheit / SMART' : 'Health / SMART', args: ['smart'], done: true, code: 0, started: at(3), ended: at(3) },
  { id: 'a3', title: de ? 'Laufwerk sicher löschen' : 'Securely wipe drive', args: ['wipe'], done: true, code: 0, started: at(30), ended: at(26) },
  { id: 'a4', title: de ? 'Gelöschte Dateien suchen' : 'Find deleted files', args: ['undelete'], done: true, code: 0, started: at(52), ended: at(51) },
];
const certs = () => ({ dir: '/x', chainIntact: true, chainLen: 3, certs: ['WDC WD10EZEX-08WN4A0', 'Samsung SSD 860 EVO', 'SanDisk Ultra'].map((device, i) => ({ file: `${i}.json`, pdf: `${i}.pdf`, kind: 'wipe', device, created: at(26 + i * 40), result: 'ERFOLGREICH', valid: true, standard: 'NIST SP 800-88' })) });

(async () => {
  const browser = await chromium.launch(), errors = [], fertig = [];
  const speichern = async (page, name, o = {}) => {
    const roh = path.join(out, `.${name}.png`), ziel = path.join(out, `${name}.png`);
    await page.evaluate(() => document.activeElement && document.activeElement.blur());
    await page.waitForTimeout(250);
    await page.screenshot({ path: roh });
    if (o.roh) return roh;
    execFileSync('ffmpeg', ['-loglevel', 'error', '-y', '-i', roh, '-vf', 'split[a][b];[a]palettegen=max_colors=256:stats_mode=full[p];[b][p]paletteuse=dither=none', '-frames:v', '1', '-update', '1', ziel]);
    fs.unlinkSync(roh); fertig.push(name);
  };
  const neu = async (lang, opt, extra) => {
    const f = await starten(exe, lang), ctx = await browser.newContext(opt), page = await ctx.newPage();
    await page.addInitScript(l => { localStorage.setItem('fptLang', l); localStorage.setItem('fptTheme', 'dark'); }, lang);
    page.on('pageerror', e => errors.push(e.message));
    await vorgeben(page, lang, extra);
    await page.goto(f.url);
    await page.waitForFunction(() => typeof S !== 'undefined' && S.info && S.methods && S.methods.length && $('#dDisks') && /35 %/.test($('#dDisks').textContent));
    await page.waitForTimeout(500);
    return { page, karte: f.karte, ende: async () => { await ctx.close(); f.stop(); } };
  };
  const pc = { viewport: { width: 1280, height: 880 }, deviceScaleFactor: 2 };
  const uebersicht = de => ({ '/api/jobs': () => jobs(de), '/api/certs': certs });

  // Übersicht: PC deutsch/englisch, Handy; dazu das Vorschaubild für soziale Netze
  for (const lang of ['de', 'en']) {
    const x = await neu(lang, pc, uebersicht(lang === 'de'));
    await speichern(x.page, lang === 'de' ? '01-uebersicht' : '01-uebersicht-en');
    const bild = await speichern(x.page, 'vorschau', { roh: true }), endung = lang === 'de' ? '' : '-en';
    const v = await browser.newPage({ viewport: { width: 1280, height: 640 } });
    await v.setContent(vorschau(lang, bild)); await v.waitForTimeout(400);
    await v.screenshot({ path: path.join(out, `social-preview${endung}.png`) });
    fs.unlinkSync(bild); fertig.push('social-preview' + endung);
    await v.close(); await x.ende();
  }
  { const x = await neu('de', devices['Pixel 7'], uebersicht(true)); await speichern(x.page, '08-handy'); await x.ende(); }

  // Anleitung: Laufwerk, Aufgaben, Löschen, Retten – Löschen und Retten laufen wirklich
  const { page, karte, ende } = await neu('de', pc);
  const gehe = async (h, warten) => { await page.evaluate(h => { location.hash = h; }, h); await page.waitForFunction(warten); await page.waitForTimeout(500); };
  await gehe('#/disk/' + encodeURIComponent('/dev/sda'), () => $('#pStats') && /87 %/.test($('#pStats').textContent) && $('#smartBox .health'));
  await speichern(page, '02-laufwerk');
  await page.locator('.d-smart').screenshot({ path: path.join(out, '02b-gesundheit.png') }); fertig.push('02b-gesundheit');
  await gehe('#/cat/wipe', () => $('.card.task'));
  await speichern(page, '03-aufgaben');
  await gehe('#/task/wipe', () => $('select[data-k="dev"]'));
  await page.selectOption('select[data-k="dev"]', STICK);
  await speichern(page, '04-assistent-loeschen');
  await page.click('#startBtn');
  await page.waitForFunction(() => $('#confPlan') && /\d/.test($('#confPlan').textContent));
  await speichern(page, '04b-bestaetigen');
  // Der 64-MB-Stick ist in einem Wimpernschlag gelöscht – für „läuft“ deshalb ein erfundener Auftrag
  const lauf = { id: 'lauf', title: 'Laufwerk sicher löschen – WDC WD40EFRX-68N32N0', args: ['wipe', '/dev/sda', '--method', 'auto', '--verify', 'last', '--remove-hpa'], done: false, code: 0, started: at(3),
    progress: [{ name: '/dev/sda', label: 'Durchgang 1/1 (Zufall)', done: 1685 * GB, total: 4001 * GB, rate: 152e6, eta: 15240 }] };
  const zeilen = ['$ fpt ' + lauf.args.join(' '), '', 'Verfahren: automatisch passend zur Laufwerksart', '', 'ACHTUNG: Ziele, die gelöscht werden: 1', 'Alle Daten auf dem Ziel gehen unwiderruflich verloren!', '✔ In der Oberfläche bestätigt', '» /dev/sda: Durchgang 1/1 (Zufall) startet'];
  await page.route(u => u.pathname === '/api/job' && u.searchParams.get('id') === 'lauf', r => r.fulfill({ json: lauf }));
  await page.route(u => u.pathname === '/api/stream' && u.searchParams.get('id') === 'lauf', r => r.fulfill({ contentType: 'text/event-stream', body: 'retry: 100000\n\n' + zeilen.map(z => `event: line\ndata: ${JSON.stringify(z)}\n\n`).join('') }));
  await page.keyboard.press('Escape');
  await gehe('#/job/lauf', () => $('#jlog') && /startet/.test($('#jlog').textContent));
  await speichern(page, '05-auftrag-laeuft');
  await page.evaluate(i => { location.hash = '#/task/undelete'; setTimeout(() => { W.val.dev = i; renderTask($('#view')); }, 300); }, karte);
  await page.waitForTimeout(900);
  await page.click('#startBtn');
  await page.waitForSelector('#ugood', { timeout: 60000 });
  await page.click('#ugood');
  await speichern(page, '06-geloeschte-dateien');
  await ende(); await browser.close();
  if (errors.length) { console.log('JS-Fehler:', errors); process.exitCode = 1; }
  console.log('fertig:', fertig.join(', '));
})().catch(e => { console.error(e); process.exit(1); });

function vorschau(lang, bild) {
  const T = lang === 'de'
    ? { sub: 'Festplatten-Toolkit', h: 'Löschen, retten,<br>sichern –<br><span>eine Datei.</span>', l: ['Sicher löschen mit signiertem Zertifikat', 'Daten retten · BitLocker · LUKS · VeraCrypt', 'Klonen · Partitionen · Live-USB · Handy-App'], f: 'ohne Installation · Open Source (Apache-2.0)' }
    : { sub: 'Disk Toolkit', h: 'Erase, recover,<br>back up –<br><span>one file.</span>', l: ['Secure erase with a signed certificate', 'Data recovery · BitLocker · LUKS · VeraCrypt', 'Clone · partitions · live USB · phone app'], f: 'no installation · open source (Apache-2.0)' };
  const url = f => 'data:image/png;base64,' + fs.readFileSync(f).toString('base64');
  return `<!doctype html><meta charset="utf-8"><style>
*{box-sizing:border-box;margin:0}
body{width:1280px;height:640px;overflow:hidden;font-family:"DejaVu Sans","Liberation Sans",Arial,sans-serif;background:radial-gradient(circle at 15% 20%,#1d3b6e 0,#0b1120 55%);color:#e6edf3;position:relative}
.l{position:absolute;left:64px;top:70px;width:560px}
.logo{display:flex;align-items:center;gap:18px;margin-bottom:26px}.logo img{width:76px;height:76px;border-radius:16px}.logo .n{font-size:22px;color:#93a1b1;letter-spacing:.5px}.logo .t{font-size:40px;font-weight:700}
h1{font-size:44px;line-height:1.12;font-weight:700;margin-bottom:22px}h1 span{color:#5b9bff}
ul{list-style:none;padding:0;font-size:21px;line-height:1.7;color:#c9d4df}li::before{content:"✓  ";color:#3fb950;font-weight:700}
.f{position:absolute;left:64px;bottom:46px;font-size:19px;color:#93a1b1}.f b{color:#e6edf3}
.shot{position:absolute;right:-90px;top:80px;width:700px;border-radius:12px;box-shadow:0 20px 60px rgba(0,0,0,.6);border:1px solid #2a3a55;transform:perspective(1400px) rotateY(-12deg) rotateX(3deg)}
</style><div class="l"><div class="logo"><img src="${url('internal/app/web/icon.png')}"><div><div class="t">fpt</div><div class="n">${T.sub}</div></div></div>
<h1>${T.h}</h1><ul>${T.l.map(x => `<li>${x}</li>`).join('')}</ul></div>
<div class="f"><b>Windows · Linux · macOS</b> · ${T.f}</div><img class="shot" src="${url(bild)}">`;
}
