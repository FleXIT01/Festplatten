// Bilder für README, Anleitung und Vorschau (docs/bilder) – mit denselben erfundenen Laufwerken wie das Demo-Video.
//
// Alle Bilder auf Deutsch (name.png) und Englisch (name-en.png).
// Aufruf (aus dem Projektordner):  node scripts/demo/bilder.js PFAD/ZU/fpt [AUSGABEORDNER]
// Braucht: ffmpeg (verkleinert die PNG auf 256 Farben) und go (Ausgaben für Laufwerks-Check und Fälschungstest)
'use strict';
const { chromium, devices } = require('playwright');
const { execFileSync } = require('child_process');
const fs = require('fs'), path = require('path'), os = require('os');
const { STICK, GB, DAY, now, daten, starten, vorgeben } = require('./beispiel');

const exe = path.resolve(process.argv[2] || 'fpt'), out = path.resolve(process.argv[3] || 'docs/bilder');
fs.mkdirSync(out, { recursive: true });

const H = DAY / 24, at = h => new Date(now - h * H);
const jobs = de => [
  { id: 'a1', title: de ? 'Laufwerk klonen – WDC WD40EFRX-68N32N0' : 'Clone drive – WDC WD40EFRX-68N32N0', args: ['clone'], done: false, code: 0, started: at(2), progress: [{ name: '', label: de ? 'Kopieren' : 'Copying', done: 2470 * GB, total: 4000 * GB, rate: 182e6, eta: 8400 }], last: '' },
  { id: 'a2', title: de ? 'Gesundheit / SMART' : 'Health / SMART', args: ['smart'], done: true, code: 0, started: at(3), ended: at(3) },
  { id: 'a3', title: de ? 'Laufwerk sicher löschen' : 'Securely wipe drive', args: ['wipe'], done: true, code: 0, started: at(30), ended: at(26) },
  { id: 'a4', title: de ? 'Gelöschte Dateien suchen' : 'Find deleted files', args: ['undelete'], done: true, code: 0, started: at(52), ended: at(51) },
];
// Laufwerks-Check und Fälschungstest an einem nachgebauten Stick: die echten Ausgaben, erzeugt von einem Test
function beispielAusgaben() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'fpt-beispiel-')), datei = path.join(dir, 'ausgaben.json');
  execFileSync('go', ['test', './internal/app', '-run', 'TestBeispielAusgaben', '-count=1'], { env: { ...process.env, FPT_BEISPIEL: datei }, stdio: ['ignore', 'ignore', 'inherit'] });
  const r = JSON.parse(fs.readFileSync(datei));
  fs.rmSync(dir, { recursive: true, force: true });
  return r;
}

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

  const beispiel = beispielAusgaben();
  // Übersicht am PC und am Handy; dazu das Vorschaubild für soziale Netze
  for (const lang of ['de', 'en']) {
    const endung = lang === 'de' ? '' : '-en';
    const x = await neu(lang, pc, uebersicht(lang === 'de'));
    await speichern(x.page, '01-uebersicht' + endung);
    const bild = await speichern(x.page, 'vorschau', { roh: true });
    const v = await browser.newPage({ viewport: { width: 1280, height: 640 } });
    await v.setContent(vorschau(lang, bild)); await v.waitForTimeout(400);
    await v.screenshot({ path: path.join(out, `social-preview${endung}.png`) });
    fs.unlinkSync(bild); fertig.push('social-preview' + endung);
    await v.close(); await x.ende();
    const h = await neu(lang, devices['Pixel 7'], uebersicht(lang === 'de'));
    await speichern(h.page, '08-handy' + endung); await h.ende();
    await anleitung(lang, endung);
    await sticks(lang, endung);
  }
  await browser.close();
  if (errors.length) { console.log('JS-Fehler:', errors); process.exitCode = 1; }
  console.log('fertig:', fertig.join(', '));

  // Anleitung: Laufwerk, Aufgaben, Löschen, Retten – Löschen und Retten laufen wirklich
  async function anleitung(lang, endung) {
    const de = lang === 'de', { page, karte, ende } = await neu(lang, pc);
    const bild = name => speichern(page, name + endung);
    const gehe = async (h, warten) => { await page.evaluate(h => { location.hash = h; }, h); await page.waitForFunction(warten); await page.waitForTimeout(500); };
    await gehe('#/disk/' + encodeURIComponent('/dev/sda'), () => $('#pStats') && /87 ?%/.test($('#pStats').textContent) && $('#smartBox .health'));
    await bild('02-laufwerk');
    await page.locator('.d-smart').screenshot({ path: path.join(out, `02b-gesundheit${endung}.png`) }); fertig.push('02b-gesundheit' + endung);
    await gehe('#/cat/wipe', () => $('.card.task'));
    await bild('03-aufgaben');
    await gehe('#/task/wipe', () => $('select[data-k="dev"]'));
    await page.selectOption('select[data-k="dev"]', STICK);
    await bild('04-assistent-loeschen');
    await page.click('#startBtn');
    await page.waitForFunction(() => $('#confPlan') && /\d/.test($('#confPlan').textContent));
    await bild('04b-bestaetigen');
    await page.keyboard.press('Escape');

    // Aufträge mit vorgegebener Ausgabe: id → Auftrag; die Ausgabe kommt bei laufenden über /api/stream
    const zeigen = async (j, zeilen, warten) => {
      await page.route(u => u.pathname === '/api/job' && u.searchParams.get('id') === j.id, r => r.fulfill({ json: j.done ? { ...j, lines: zeilen } : j }));
      await page.route(u => u.pathname === '/api/stream' && u.searchParams.get('id') === j.id, r => r.fulfill({ contentType: 'text/event-stream', body: 'retry: 100000\n\n' + zeilen.map(z => `event: line\ndata: ${JSON.stringify(z)}\n\n`).join('') }));
      await gehe('#/job/' + j.id, warten);
    };
    // Der 64-MB-Stick ist in einem Wimpernschlag gelöscht – für „läuft“ deshalb ein erfundener Auftrag
    const lauf = { id: 'lauf', title: (de ? 'Laufwerk sicher löschen' : 'Securely wipe drive') + ' – WDC WD40EFRX-68N32N0', args: ['wipe', '/dev/sda', '--method', 'auto', '--verify', 'last', '--remove-hpa'], done: false, code: 0, started: at(3),
      progress: [{ name: '/dev/sda', label: de ? 'Durchgang 1/1 (Zufall)' : 'Pass 1/1 (random)', done: 1685 * GB, total: 4001 * GB, rate: 152e6, eta: 15240 }] };
    await zeigen(lauf, ['$ fpt ' + lauf.args.join(' '), '', ...(de
      ? ['Verfahren: automatisch passend zur Laufwerksart', '', 'ACHTUNG: Ziele, die gelöscht werden: 1', 'Alle Daten auf dem Ziel gehen unwiderruflich verloren!', '✔ In der Oberfläche bestätigt', '» /dev/sda: Durchgang 1/1 (Zufall) startet']
      : ['Method: automatic, suited to the drive type', '', 'WARNING: targets to be erased: 1', 'All data on the target will be irrevocably lost!', '✔ Confirmed in the app', '» /dev/sda: Pass 1/1 (random) starting'])],
      () => $('#jlog') && /\/dev\/sda: /.test($('#jlog').textContent));
    await bild('05-auftrag-laeuft');
    await page.evaluate(i => { location.hash = '#/task/undelete'; setTimeout(() => { W.val.dev = i; renderTask($('#view')); }, 300); }, karte);
    await page.waitForTimeout(900);
    await page.click('#startBtn');
    await page.waitForSelector('#ugood', { timeout: 60000 });
    await page.click('#ugood');
    await bild('06-geloeschte-dateien');

    // Gefälschter Stick: Verdacht im Check, Ergebnis im Fälschungstest – beides als Beispiel benannt
    const stick = de ? 'Beispiel-Stick (nachgebaut)' : 'Example stick (simulated)';
    const fertigerAuftrag = (id, titel, cmd) => ({ id, title: `${titel} – ${stick}`, args: [cmd, '/dev/sdk'], done: true, code: 1, started: at(1), ended: at(1), progress: [] });
    await page.setViewportSize({ width: 1280, height: 1000 });
    await page.addStyleTag({ content: '#toasts{display:none}' }); // Hinweise früherer Aufträge gehören nicht ins Bild
    for (const [name, j, text] of [
      ['09-laufwerks-check', fertigerAuftrag('check', de ? 'Laufwerks-Check' : 'Drive check', 'check'), beispiel[lang].check],
      ['10-faelschungstest', fertigerAuftrag('fake', de ? 'Fälschungstest USB/SD' : 'Fake-capacity test USB/SD', 'fakecheck'), beispiel[lang].fake],
    ]) {
      await zeigen(j, text, () => $('#jlog') && $('#jlog').textContent.length > 100 && $('#jnext').textContent);
      await page.evaluate(() => { $('#jlog').scrollTop = 1e6; window.scrollTo(0, 0); });
      await bild(name);
    }

    // System startet nicht: Fund der Untersuchung und fertige Reparatur – erfundener Fall mit den Meldungen aus fpt
    const faelle = de
      ? { titel: 'System startet nicht', kopf: ['  Systemreparatur: Ubuntu 24.04 LTS', '» Gefunden auf /dev/sda, Partition 2', '» Ich untersuche das System, dabei wird nur gelesen …'],
        fehler: ['im Startmenü fehlt der Eintrag für Kernel 6.8.0-45-generic oder er ist beschädigt', 'Kernel 6.8.0-45-generic: die Datei in /boot ist nicht mehr das Original'],
        nichts: '» Geändert wurde nichts. Reparieren: fpt sysrepair /dev/sda --apply',
        gut: ['✔ Repariert. Alles ist noch einmal geprüft und stimmt jetzt.', '» Jetzt den Stick abstecken und neu starten. Falls etwas nicht passt: fpt sysrepair /dev/sda --undo'] }
      : { titel: 'System does not boot', kopf: ['  System repair: Ubuntu 24.04 LTS', '» Found on /dev/sda, partition 2', '» I am examining the system, only reading …'],
        fehler: ['the boot menu entry for kernel 6.8.0-45-generic is missing or damaged', 'kernel 6.8.0-45-generic: the file in /boot is no longer the original'],
        nichts: '» Nothing was changed. To repair: fpt sysrepair /dev/sda --apply',
        gut: ['✔ Repaired. Everything has been checked again and is now correct.', '» Now unplug the stick and restart. If something is not right: fpt sysrepair /dev/sda --undo'] };
    const system = (state, o) => ({ kind: 'linux', name: 'Ubuntu 24.04 LTS', state, ...o }), fund = system('faults', { faults: faelle.fehler });
    const gefunden = [...faelle.kopf, ...faelle.fehler.map(f => '⚠ ' + f)];
    for (const [name, id, flag, repair, text] of [
      ['11-system-untersucht', 'fund', [], [fund], [...gefunden, faelle.nichts]],
      ['12-system-repariert', 'fertig', ['--apply'], [fund, system('repaired')], [...gefunden, ...faelle.gut]],
    ]) {
      const args = ['sysrepair', '/dev/sda', ...flag];
      await zeigen({ id, title: `${faelle.titel} – WDC WD40EFRX-68N32N0`, args, done: true, code: 0, started: at(1), ended: at(1), progress: [], repair },
        ['$ fpt ' + args.join(' '), '', ...text], () => $('#jresult') && $('#jresult').children.length && $('#jlog').textContent.length > 100);
      await page.evaluate(() => { $('#jlog').scrollTop = 1e6; window.scrollTo(0, 0); });
      await bild(name);
    }
    await ende();
  }

  // USB-Sticks: Live-Stick für ARM, Windows-Reparatur-Stick, Multiboot mit drei Systemen – mit einem erfundenen 32-GB-Stick
  async function sticks(lang, endung) {
    const de = lang === 'de', d = daten(de);
    const usb = { path: '/dev/sdc', name: 'sdc', model: 'Kingston DataTraveler 32GB', size: 30943995904, transport: 'usb', media: 'USB-Stick', removable: true, health: '', temp: -1, serial: 'SIM0000002',
      table: { kind: 'mbr', parts: [{ index: 1, start: 1048576, size: 30943995904 - 1048576, fs: 'vfat', name: 'STICK', label: 'STICK', type: 'FAT32' }] } };
    const { page, ende } = await neu(lang, pc, {
      '/api/disks': () => [...d.disks, usb],
      '/api/usage': q => q.get('path') === usb.path ? { used: 2 * GB, known: 30 * GB, unknown: 0 } : d.usage[q.get('path')],
    });
    // ein Formular öffnen, ausfüllen und so hoch aufnehmen, dass nichts abgeschnitten ist
    const formular = async (name, id, fuellen) => {
      await page.setViewportSize(pc.viewport);
      await page.evaluate(id => { location.hash = '#/task/' + id; }, id);
      await page.waitForSelector('select[data-k="dev"]');
      await fuellen();
      await page.waitForTimeout(500);
      const hoehe = await page.evaluate(() => Math.ceil(document.documentElement.scrollHeight));
      await page.setViewportSize({ width: pc.viewport.width, height: Math.max(pc.viewport.height, hoehe) });
      await page.evaluate(() => window.scrollTo(0, 0));
      await speichern(page, name + endung);
    };
    const geraet = () => page.selectOption('select[data-k="dev"]', usb.path);
    await formular('13-live-stick-arm', 'usblive', async () => { await geraet(); await page.selectOption('select[data-k="arch"]', 'arm64'); });
    await formular('14-windows-reparatur-stick', 'usbrepair', async () => {
      await page.evaluate(([iso, dev]) => { W.val.iso = iso; W.val.dev = dev; renderTask($('#view')); },
        [`/home/max/Downloads/Win11_25H2_${de ? 'German' : 'English'}_x64.iso`, usb.path]);
    });
    await formular('15-multiboot-stick', 'usbmb', async () => {
      await geraet();
      for (const id of ['ubuntu', 'debian', 'fedora']) await page.selectOption('select[data-key="systems"]', id);
    });
    await ende();
  }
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
