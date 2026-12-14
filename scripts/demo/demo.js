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
const { spawn, execFileSync } = require('child_process');
const fs = require('fs'), path = require('path'), os = require('os'), zlib = require('zlib');

const exe = path.resolve(process.argv[2] || 'fpt');
const out = path.resolve(process.argv[3] || 'demo-out');
const lang = process.argv[4] || 'de';
const de = lang === 'de';
fs.mkdirSync(out, { recursive: true });

const GB = 1e9, MB = 1e6;
const STICK = 'sim:ata:stick:usb:demo';
const parts = (...p) => { let s = 1048576; return p.map(([fs_, size, name, type], i) => { const r = { index: i + 1, start: s, size, fs: fs_, name, label: name, type }; s += size; return r; }); };
const nvmeParts = parts(['vfat', 260 * MB, 'EFI', 'EFI-System'], ['', 16 * MB, 'Microsoft reserved', 'MSR'], ['ntfs', 1998 * GB - 1300 * MB, 'Windows', 'Basisdaten'], ['ntfs', 1024 * MB, 'Recovery', 'Windows RE']);
const DISKS = [
  { path: '/dev/nvme0n1', name: 'nvme0n1', model: 'Samsung SSD 990 PRO 2TB', size: 2000398934016, transport: 'nvme', media: 'NVMe-SSD', system: true, system_reason: de ? 'Systemlaufwerk (C:)' : 'system drive (C:)', health: 'GUT', temp: 38, serial: 'S7DNNJ0W512345', table: { kind: 'gpt', parts: nvmeParts } },
  { path: '/dev/sda', name: 'sda', model: 'WDC WD40EFRX-68N32N0', size: 4000787030016, transport: 'sata', media: 'HDD', rotational: true, health: 'VORSICHT', temp: 44, serial: 'WD-WCC7K0AB1234', table: { kind: 'gpt', parts: parts(['ntfs', 4000 * GB - 2 * MB, de ? 'Daten' : 'Data', 'Basisdaten']) } },
  { path: STICK, name: 'sdb', model: 'SanDisk Cruzer Blade', size: 64 << 20, transport: 'usb', media: 'USB-Stick', removable: true, health: '', temp: -1, serial: 'SIM0000001', table: { kind: 'mbr', parts: parts(['vfat', (64 << 20) - 1048576, 'STICK', 'FAT32']) } },
  { path: '/dev/mmcblk0', name: 'mmcblk0', model: 'SanDisk Extreme 64GB', size: 63864569856, transport: 'mmc', media: 'Speicherkarte', removable: true, health: '', temp: -1, table: { kind: 'mbr', parts: parts(['exfat', 63864569856 - 1048576, 'CANON', 'exFAT']) } },
];
const DETAIL = {
  '/dev/nvme0n1': {
    path: '/dev/nvme0n1', size: DISKS[0].size, sector: 512, media: 'NVMe-SSD',
    info: { model: DISKS[0].model, transport: 'nvme', serial: DISKS[0].serial, firmware: '4B2QJXD7', system: true, system_reason: DISKS[0].system_reason },
    table: { kind: 'gpt', parts: nvmeParts, problems: null },
  },
};
const SMART = {
  '/dev/nvme0n1': { smart: { health: 'GUT', health_percent: 98, temperature_c: 38, power_on_hours: 2140, power_cycles: 812, bytes_written: 18.4e12, reallocated_sectors: 0, pending_sectors: 0, uncorrectable_sectors: 0 } },
};

(async () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'fpt-demo-'));
  const img = path.join(tmp, 'kamera-karte.img');
  try { execFileSync('python3', [path.join(__dirname, 'karte.py'), img], { stdio: 'inherit' }); }
  catch (e) { console.log('karte.py ging nicht – nehme FAT16-Testabbild'); fs.writeFileSync(img, zlib.gunzipSync(fs.readFileSync('internal/fsx/testdata/fat16.img.gz'))); }
  const env = { ...process.env, FPT_SIM: '1', FPT_NO_ELEVATE: '1', HOME: tmp, USERPROFILE: tmp, FPT_KEY_DIR: path.join(tmp, 'schluessel'), FPT_HISTORY: path.join(tmp, 'verlauf.jsonl'), FPT_LANG: lang, XDG_CONFIG_HOME: path.join(tmp, '.config') };
  const proc = global.proc = spawn(exe, ['gui', '--no-window', '--no-color'], { cwd: tmp, env, stdio: ['ignore', 'pipe', 'inherit'] });
  const url = await new Promise((res, rej) => {
    let buf = '';
    const t = setTimeout(() => rej(new Error('keine Adresse von fpt gui')), 30000);
    proc.stdout.on('data', d => { buf += d; const m = buf.match(/http:\/\/127\.0\.0\.1:\d+\/\?t=[0-9a-f]+/); if (m) { clearTimeout(t); res(m[0]); } });
  });

  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 }, recordVideo: { dir: out, size: { width: 1280, height: 800 } } });
  await ctx.addInitScript(l => { try { localStorage.setItem('fptLang', l); localStorage.setItem('fptTheme', 'light'); } catch (e) { } }, lang);
  const page = await ctx.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));

  // erfundene Laufwerke; alles andere (Löschen, Retten, Zertifikate) läuft echt
  await page.route(u => u.pathname === '/api/disks', r => r.fulfill({ json: DISKS }));
  await page.route(u => u.pathname === '/api/disk', r => {
    const q = new URL(r.request().url()).searchParams, p = q.get('path');
    if (q.get('smart') && SMART[p]) return r.fulfill({ json: SMART[p] });
    if (!q.get('smart') && DETAIL[p]) return r.fulfill({ json: DETAIL[p] });
    return r.continue();
  });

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
      Object.assign(c.style, { position: 'fixed', left: '50%', bottom: '26px', transform: 'translateX(-50%)', background: 'rgba(15,20,26,.88)', color: '#fff', padding: '10px 22px', borderRadius: '24px', font: '600 18px system-ui,sans-serif', zIndex: 99998, transition: 'opacity .3s', boxShadow: '0 6px 24px rgba(0,0,0,.3)' });
      document.body.appendChild(c);
    }
    c.style.opacity = t ? '1' : '0'; if (t) c.textContent = t;
  }, text);

  await page.goto(url);
  await page.waitForFunction(() => typeof S !== 'undefined' && S.info && S.methods && S.methods.length);
  await page.waitForSelector('.disk-card');
  await wait(600); await shot('0-sauber'); // ohne Mauszeiger und Untertitel (für Vorschaubilder)
  await cursor();

  // 1 Übersicht
  await caption(de ? 'Alle Laufwerke auf einen Blick – mit Gesundheitszustand' : 'All drives at a glance – with health status');
  await wait(2800); await shot('1-uebersicht');

  // 2 Laufwerk
  await click('.disk-card', 1200);
  await caption(de ? 'Partitionen, SMART, Seriennummer – Systemlaufwerk ist gesperrt' : 'Partitions, SMART, serial – the system drive is locked');
  await page.waitForSelector('#smartBox .health');
  await wait(1500); await shot('2-laufwerk');
  await page.mouse.wheel(0, 700); await wait(1800);

  // 3 Sicher löschen
  await caption(de ? 'Sicher löschen – mit Verifikation und signiertem Zertifikat' : 'Secure erase – verified, with a signed certificate');
  await page.evaluate(() => { location.hash = '#/cat/wipe'; });
  await wait(1200);
  await click('.card.task[data-href="#/task/wipe"]', 1000);
  await point(page.locator('select[data-k="dev"]'));
  await page.selectOption('select[data-k="dev"]', STICK);
  await page.evaluate(() => { W.val.method = 'zero'; W.val.verify = 'full'; renderTask($('#view')); });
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
  proc.kill();
  if (errors.length) { console.log('JS-Fehler:', errors); process.exitCode = 1; }
  console.log('fertig:', path.join(out, `demo-${lang}.webm`));
})().catch(e => { console.error(e); if (global.proc) global.proc.kill(); process.exit(1); });
