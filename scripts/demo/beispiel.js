// Gemeinsames für Demo-Video (demo.js) und Bilder der Anleitung (bilder.js): fpt starten und erfundene
// Laufwerke vorgeben, damit keine echten Modelle und Seriennummern in den Aufnahmen landen.
'use strict';
const { spawn, execFileSync } = require('child_process');
const fs = require('fs'), path = require('path'), os = require('os'), zlib = require('zlib');

const GB = 1e9, MB = 1e6, DAY = 864e5, now = Date.now();
const STICK = 'sim:ata:stick:usb:demo'; // simulierter Stick: hier läuft das Löschen wirklich
const parts = (...p) => { let s = 1048576; return p.map(([fs_, size, name, type], i) => { const r = { index: i + 1, start: s, size, fs: fs_, name, label: name, type }; s += size; return r; }); };

function daten(de) {
  const disks = [
    { path: '/dev/nvme0n1', name: 'nvme0n1', model: 'Samsung SSD 990 PRO 2TB', size: 2000398934016, transport: 'nvme', media: 'NVMe-SSD', system: true, system_reason: de ? 'Systemlaufwerk (C:)' : 'system drive (C:)', health: 'GUT', temp: 38, serial: 'S7DNNJ0W512345', table: { kind: 'gpt', parts: parts(['vfat', 260 * MB, 'EFI', 'EFI-System'], ['', 16 * MB, 'Microsoft reserved', 'MSR'], ['ntfs', 1998 * GB - 1300 * MB, 'Windows', de ? 'Basisdaten' : 'Basic data'], ['ntfs', 1024 * MB, 'Recovery', 'Windows RE']) } },
    { path: '/dev/sda', name: 'sda', model: 'WDC WD40EFRX-68N32N0', size: 4000787030016, transport: 'sata', media: 'HDD', rotational: true, health: 'VORSICHT', temp: 44, serial: 'WD-WCC7K0AB1234', table: { kind: 'gpt', parts: parts(['ntfs', 3000 * GB, de ? 'Daten' : 'Data', de ? 'Basisdaten' : 'Basic data'], ['ext4', 1000 * GB - 2 * MB, 'backup', 'Linux']) } },
    { path: STICK, name: 'sdb', model: 'SanDisk Cruzer Blade', size: 64 << 20, transport: 'usb', media: 'USB-Stick', removable: true, health: '', temp: -1, serial: 'SIM0000001', table: { kind: 'mbr', parts: parts(['vfat', (64 << 20) - 1048576, 'STICK', 'FAT32']) } },
    { path: '/dev/mmcblk0', name: 'mmcblk0', model: 'SanDisk Extreme 64GB', size: 63864569856, transport: 'mmc', media: 'Speicherkarte', removable: true, health: '', temp: -1, serial: '0x1a2b3c4d', table: { kind: 'mbr', parts: parts(['exfat', 63864569856 - 1048576, 'CANON', 'exFAT']) } },
  ];
  const usage = {
    '/dev/nvme0n1': { used: 1240 * GB, known: 1998 * GB, unknown: 0 }, '/dev/sda': { used: 3480 * GB, known: 4000 * GB, unknown: 0 },
    [STICK]: { used: 41 * MB, known: 66 * MB, unknown: 0 }, '/dev/mmcblk0': { used: 22 * GB, known: 63 * GB, unknown: 0 },
  };
  const smart = {
    '/dev/nvme0n1': { health: 'GUT', health_percent: 96, temperature_c: 38, power_on_hours: 2140, power_cycles: 812, bytes_written: 18.4e12, reallocated_sectors: 0, pending_sectors: 0, uncorrectable_sectors: 0 },
    '/dev/sda': { health: 'VORSICHT', health_percent: 71, temperature_c: 44, power_on_hours: 31842, power_cycles: 214, reallocated_sectors: 24, pending_sectors: 0, uncorrectable_sectors: 0, warnings: [de ? '24 neu zugewiesene Sektoren' : '24 reallocated sectors'] },
  };
  const detail = d => ({ path: d.path, size: d.size, sector: 512, media: d.media, info: { ...d, firmware: d.media === 'HDD' ? '82.00A82' : '4B2QJXD7' }, table: d.table });
  const history = q => Array.from({ length: 24 }, (_, i) => ({ time: new Date(now - (24 - i) * 2 * DAY), health: 'GUT', health_percent: 98 - Math.floor(i / 10), temperature_c: (/WD/.test(q.get('model')) ? 39 : 33) + [1, 0, 1, 3, 4, 2, 3, 5][i % 8] }));
  return {
    disks, usage, smart, detail, history,
    changes: [{ model: disks[1].model, serial: disks[1].serial, kind: 'realloc', from: 8, to: 24, since: new Date(now - 21 * DAY) }],
  };
}

// starten: fpt mit leerem Benutzerordner und Demo-Speicherkarte; liefert Adresse, Karte und stop().
async function starten(exe, lang) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'fpt-demo-'));
  const karte = path.join(tmp, 'kamera-karte.img');
  try { execFileSync('python3', [path.join(__dirname, 'karte.py'), karte], { stdio: 'inherit' }); }
  catch (e) { console.log('karte.py ging nicht – nehme FAT16-Testabbild'); fs.writeFileSync(karte, zlib.gunzipSync(fs.readFileSync('internal/fsx/testdata/fat16.img.gz'))); }
  const env = { ...process.env, FPT_SIM: '1', FPT_NO_ELEVATE: '1', HOME: tmp, USERPROFILE: tmp, FPT_KEY_DIR: path.join(tmp, 'schluessel'), FPT_HISTORY: path.join(tmp, 'verlauf.jsonl'), FPT_LANG: lang, XDG_CONFIG_HOME: path.join(tmp, '.config') };
  const proc = spawn(exe, ['gui', '--no-window', '--no-color'], { cwd: tmp, env, stdio: ['ignore', 'pipe', 'inherit'] });
  const stop = () => { proc.kill(); fs.rmSync(tmp, { recursive: true, force: true }); };
  process.on('exit', stop);
  const url = await new Promise((res, rej) => {
    let buf = '';
    const t = setTimeout(() => rej(new Error('keine Adresse von fpt gui')), 30000);
    proc.stdout.on('data', d => { buf += d; const m = buf.match(/http:\/\/127\.0\.0\.1:\d+\/\?t=[0-9a-f]+/); if (m) { clearTimeout(t); res(m[0]); } });
  });
  return { url, karte, stop };
}

// vorgeben: Laufwerksdaten erfinden. Löschen, Retten und Zertifikate laufen echt weiter;
// extra ergänzt weitere Antworten ({ '/api/…': q => JSON }).
async function vorgeben(page, lang, extra = {}) {
  const d = daten(lang === 'de');
  const routes = {
    '/api/disks': () => d.disks, '/api/usage': q => d.usage[q.get('path')], '/api/smart-history': d.history, '/api/smart-changes': () => d.changes,
    '/api/disk': q => { const x = d.disks.find(x => x.path === q.get('path')); return x && x.path !== STICK && { ...detailMit(d, x, q) }; }, ...extra,
  };
  for (const [name, f] of Object.entries(routes)) {
    await page.route(u => u.pathname === name, r => {
      const q = new URL(r.request().url()).searchParams, j = f(q);
      if (!j) return r.continue();
      // die Laufwerksliste kommt mit ?stream=1 zeilenweise: erst alle, dann jedes
      return r.fulfill(q.get('stream') ? { contentType: 'application/x-ndjson', body: [j, ...j].map(x => JSON.stringify(x)).join('\n') + '\n' } : { json: j });
    });
  }
  await page.route(u => u.pathname === '/api/info', async r => { const res = await r.fetch(); await r.fulfill({ response: res, json: { ...await res.json(), admin: true, local: true } }); });
}
const detailMit = (d, x, q) => ({ ...d.detail(x), ...(q.get('smart') && d.smart[x.path] ? { smart: d.smart[x.path] } : {}) });

module.exports = { STICK, GB, DAY, now, daten, starten, vorgeben };
