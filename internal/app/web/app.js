'use strict';
// Festplatten-Toolkit – Oberfläche (ohne Fremdbibliotheken)

const T = new URLSearchParams(location.search).get('t') || sessionStorage.getItem('fptT') || '';
sessionStorage.setItem('fptT', T);
const S = { fall: localStorage.getItem('fptFall') || '', info: {}, disks: [], diskSmart: false, methods: [], jobs: [], seenDone: {}, results: {}, jobEnv: {}, theme: (window.FPT_PREFS && FPT_PREFS.theme) || localStorage.getItem('fptTheme') || '' };

// ---------- Hilfen ----------
async function api(path, opts = {}) {
  opts.headers = Object.assign({ 'X-FPT-Token': T }, opts.headers || {});
  const r = await fetch(path, opts);
  if (!r.ok) throw new Error((await r.text()) || r.statusText);
  return (r.headers.get('content-type') || '').includes('json') ? r.json() : r.text();
}
const post = (p, body) => {
  // Aufträge laufen in der Sprache der Oberfläche (Standard Deutsch)
  if (p === '/api/run' && typeof LANG !== 'undefined' && LANG !== 'de' && body && typeof body === 'object') body = { ...body, env: { ...(body.env || {}), FPT_LANG: LANG } };
  return api(p, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: typeof body === 'string' ? body : JSON.stringify(body) });
};
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = s => String(s == null ? '' : s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
function sz(n) { if (n == null || n < 0) return '–'; const u = ['B', 'kB', 'MB', 'GB', 'TB', 'PB']; let i = 0; n = +n; while (n >= 1000 && i < u.length - 1) { n /= 1000; i++; } return (i ? n.toFixed(n < 10 ? 2 : n < 100 ? 1 : 0) : n) + ' ' + u[i]; }
function dur(s) { s = Math.max(0, Math.round(s)); if (s < 60) return s + ' s'; if (s < 3600) return Math.floor(s / 60) + ' min ' + (s % 60) + ' s'; return Math.floor(s / 3600) + ' h ' + Math.floor(s % 3600 / 60) + ' min'; }
const fmtDate = d => { if (!d || d.startsWith('0001')) return ''; const x = new Date(d); return x.toLocaleDateString('de-AT') + ' ' + x.toLocaleTimeString('de-AT', { hour: '2-digit', minute: '2-digit' }); };
const base = p => String(p || '').split(/[\\/]/).filter(Boolean).pop() || p;
const qs = h => Object.fromEntries(new URLSearchParams((h.split('?')[1]) || ''));
// Klicks/Änderungen in erzeugtem HTML laufen über data-click/data-change und diese Tabelle –
// so kommt die Oberfläche ohne Inline-Skripte aus (CSP ohne 'unsafe-inline' für Skripte).
const ACTS = {
  nav: el => { location.hash = el.dataset.href; },
  skip: () => focusContent(),
  more: () => drawer(true),
  toggleVirtual: el => toggleVirtual(el.checked),
  refreshDash: () => refreshDash(),
  diskFilter: el => setDiskFilter(el),
  trendDev: el => { S.trendDev = el.value; dashTrend(); },
  trendMetric: el => { S.trendMetric = el.dataset.m; for (const b of $$('.seg [data-m]')) b.setAttribute('aria-pressed', String(b === el)); dashTrend(); },
  openSearch: () => openSearch(),
  openCert: el => openCert(el.dataset.file),
  openPath: el => api('/api/open?path=' + encodeURIComponent(el.dataset.file), { method: 'POST' }).catch(e => toast(esc(e.message), 'bad')),
  refreshTaskDisks: () => refreshTaskDisks(),
  closeModal: () => closeModal(),
  setCase: () => setCase(''),
  pickInto: el => pickInto(el.dataset.key, el.dataset.mode, el.dataset.ext ? JSON.parse(el.dataset.ext) : undefined),
  listDel: el => { W.val[el.dataset.key].splice(+el.dataset.i, 1); renderTask($('#view')); },
  listAddSel: el => { if (el.value) { W.val[el.dataset.key].push(el.value); renderTask($('#view')); } },
  listAddFile: el => pickFile({ mode: 'file', ext: el.dataset.ext ? JSON.parse(el.dataset.ext) : undefined }).then(p => { if (p) { W.val[el.dataset.key].push(p); renderTask($('#view')); } }),
  listAddMissing: el => { W.val[el.dataset.key].push('missing'); renderTask($('#view')); },
};
for (const ev of ['click', 'change']) document.addEventListener(ev, e => {
  const el = e.target.closest && e.target.closest('[data-' + ev + ']');
  const f = el && ACTS[el.dataset[ev]];
  if (f) f(el, e);
});
function toast(msg, kind = '', onclick) { const t = document.createElement('div'); t.className = 'toast ' + kind; t.innerHTML = msg; t.onclick = () => { t.remove(); onclick && onclick(); }; if (kind === 'bad') t.setAttribute('role', 'alert'); toastKeys(t, 9000); }
// Hinweise mit Aktion sind auch mit Tab und Eingabe erreichbar und bleiben stehen, solange der Fokus oder die Maus darauf ist.
function toastKeys(t, ms) {
  if (!$('button', t)) { t.tabIndex = 0; t.onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); t.click(); } }; }
  $('#toasts').append(t);
  const gone = () => { if (t.matches(':hover') || t.contains(document.activeElement)) setTimeout(gone, 2000); else t.remove(); };
  setTimeout(gone, ms);
}

// ---------- Symbole ----------
const P = {
  menu: 'M4 7h16M4 12h16M4 17h16',
  home: 'M3 11l9-8 9 8v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z',
  hdd: 'M3 6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM15 12a2 2 0 1 0 4 0 2 2 0 1 0-4 0M6 8h5M6 11h3',
  ssd: 'M4 4h16v16H4zM8 8h8v8H8zM4 9H2M4 15H2M22 9h-2M22 15h-2M9 4V2M15 4V2M9 22v-2M15 22v-2',
  usb: 'M9 2h6v6H9zM7 8h10v9a5 5 0 0 1-10 0zM11 4h.01M13 4h.01',
  file: 'M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8zM14 2v6h6',
  trash: 'M3 6h18M8 6V4h8v2M6 6l1 15h10l1-15M10 11v6M14 11v6',
  shield: 'M12 2l8 3v6c0 5-3.5 9-8 11-4.5-2-8-6-8-11V5z',
  life: 'M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20M12 8a4 4 0 1 0 0 8 4 4 0 1 0 0-8M4.9 4.9l4.3 4.3M14.8 14.8l4.3 4.3M19.1 4.9l-4.3 4.3M9.2 14.8l-4.3 4.3',
  lock: 'M5 11h14v10H5zM8 11V7a4 4 0 0 1 8 0v4',
  raid: 'M3 4h7v7H3zM14 4h7v7h-7zM3 13h7v7H3zM14 13h7v7h-7z',
  copy: 'M9 9h11v11H9zM5 15H4V4h11v1',
  archive: 'M3 4h18v5H3zM5 9v11h14V9M10 13h4',
  flame: 'M14 14.8V5a2 2 0 0 0-4 0v9.8a4 4 0 1 0 4 0M12 9v8',
  clock: 'M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20M12 6v6l4 2',
  upload: 'M12 16V4M7 9l5-5 5 5M4 20h16',
  pie: 'M12 2v10l8 4A10 10 0 1 1 12 2zM14 2.2A10 10 0 0 1 21.8 12H14z',
  boot: 'M12 2v10M5.6 5.6a9 9 0 1 0 12.8 0',
  pulse: 'M3 12h4l3-8 4 16 3-8h4',
  net: 'M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20M2 12h20M12 2c3 3 4 6 4 10s-1 7-4 10M12 2c-3 3-4 6-4 10s1 7 4 10',
  chip: 'M6 6h12v12H6zM9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4',
  list: 'M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01',
  cert: 'M4 3h16v12H4zM8 7h8M8 11h5M9 15l-2 6 3-2 2 2 2-6',
  info: 'M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20M12 16v-4M12 8h.01',
  search: 'M11 4a7 7 0 1 0 0 14 7 7 0 1 0 0-14M21 21l-4.3-4.3',
  eye: 'M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12zM9 12a3 3 0 1 0 6 0 3 3 0 1 0-6 0',
  folder: 'M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  play: 'M6 4l14 8-14 8z', stop: 'M6 6h12v12H6z', check: 'M4 12l5 5L20 6', x: 'M6 6l12 12M18 6L6 18',
  refresh: 'M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5', key: 'M15 7a4 4 0 1 0 0 .01M12.5 9.5L3 19v2h3l1-1v-2h2v-2h2l1.5-1.5',
};
const ic = (n, s = 18) => `<svg aria-hidden="true" viewBox="0 0 24 24" width="${s}" height="${s}" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="${P[n] || P.info}"/></svg>`;
const mediaIcon = d => /USB|\bSD\b|Wechsel|Flash/i.test(d.media || '') || d.removable ? 'usb' : /SSD|NVMe/.test(d.media || '') ? 'ssd' : /Image/.test(d.media || '') ? 'file' : 'hdd';
const FS_COL = { NTFS: 'var(--p1)', FAT32: 'var(--p3)', FAT16: 'var(--p3)', FAT12: 'var(--p3)', exFAT: 'var(--p6)', ext4: 'var(--p2)', ext3: 'var(--p2)', ext2: 'var(--p2)', XFS: 'var(--p2)', btrfs: 'var(--p2)', ZFS: 'var(--p2)', 'HFS+': 'var(--p4)', APFS: 'var(--p4)', BitLocker: 'var(--p5)', LUKS: 'var(--p5)', verschlüsselt: 'var(--p5)', swap: 'var(--p7)' };
const fsCol = f => { if (!f) return 'var(--p7)'; for (const k in FS_COL) if (f.toLowerCase().startsWith(k.toLowerCase())) return FS_COL[k]; return 'var(--p7)'; };

// ---------- Aufgaben (Assistenten) ----------
const VERIFY = [['last', 'letzter Durchgang'], ['all', 'alle Durchgänge'], ['sample:10', 'Stichprobe 10 %'], ['none', 'keine']];
const CERT = [{ k: 'operator', type: 'text', label: 'Bearbeiter', opt: 1 }, { k: 'customer', type: 'text', label: 'Kunde / Auftrag', opt: 1 }, { k: 'asset', type: 'text', label: 'Inventarnummer', opt: 1 }, { k: 'report', type: 'text', label: 'An Zentrale melden', ph: 'fpts://… (aus „Zentrale für Flottenlöschung“)', opt: 1 },
  { k: 'computer', type: 'check', label: 'Rechnerdaten ins Zertifikat (Laufwerk ist in diesem Rechner eingebaut)' }, { k: 'label', type: 'check', label: 'Etikett mit QR-Code erzeugen' }];
const certArgs = v => { const a = ['--cert-dir', v.certdir || S.info.certDir]; if (v.operator) a.push('--operator', v.operator); if (v.customer) a.push('--customer', v.customer); if (v.report) a.push('--report', v.report); if (v.asset) a.push('--asset', v.asset); if (v.computer) a.push('--computer'); if (v.label) a.push('--label'); return a; };
const CATS = [
  ['wipe', 'Sicher löschen', 'trash'], ['rescue', 'Datenrettung', 'life'], ['crypt', 'Verschlüsselung', 'lock'], ['case', 'Fallakte', 'shield'], ['raid', 'RAID & NAS', 'raid'],
  ['image', 'Klonen & Images', 'copy'], ['backup', 'Sichern', 'archive'], ['part', 'Partitionen', 'pie'], ['usb', 'USB & Start', 'boot'], ['diag', 'Diagnose', 'pulse'], ['net', 'Netzwerk', 'net'], ['vendor', 'Hersteller & Firmware', 'chip'],
];
// Fallakte, auf die sich ein Fallakten-Assistent bezieht: vorbelegt mit der aktiven Fallakte,
// ohne aktive Fallakte direkt hier auswählbar (wird damit aktiv).
const casesDir = () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Fallakten');
const CASE_FIELD = { k: 'fall', type: 'dir', label: 'Ordner der Fallakte', def: () => S.fall || casesDir(),
  help: () => S.fall ? '' : 'Keine Fallakte aktiv – Ordner einer vorhandenen Fallakte auswählen (enthält fall.json). Sie wird damit aktiv.' };
// Verschlüsseln: Verfahren je System, Dateisysteme, Feld für ein neues Kennwort
const encDefault = () => S.info.os === 'linux' ? 'luks' : 'veracrypt';
const encKinds = dev => { // was am besten zu diesem System passt, steht oben
  const os = S.info.os, vc = ['veracrypt', 'VeraCrypt – für Windows, macOS und Linux'], lx = ['luks', 'LUKS2 – für Linux'];
  const bl = dev && os === 'windows' ? [['bitlocker', 'BitLocker – für Windows, Daten bleiben erhalten'], ['bitlocker-neu', 'BitLocker – auch mit Windows Home']] : [['bitlocker-neu', 'BitLocker – für Windows']];
  return [...(os === 'linux' ? [lx, vc] : [vc]), ...bl, ...(dev && os === 'darwin' ? [['apfs', 'APFS – nur für den Mac']] : []), ...(os === 'linux' ? [] : [lx])];
};
const ENC_HELP = {
  veracrypt: 'Zum Öffnen braucht jeder Rechner das kostenlose Programm VeraCrypt. Windows will den Stick beim Anstecken formatieren – dort immer „Abbrechen“.',
  luks: 'Linux fragt beim Anstecken nach dem Kennwort, ohne Zusatzprogramm. Windows und macOS können es nicht öffnen.',
  bitlocker: 'Einrichten geht mit Windows Pro, Enterprise und Education, öffnen mit jedem Windows. Der Wiederherstellungsschlüssel wird im Ausgabeordner gespeichert.',
  'bitlocker-neu': 'Jedes Windows ab 10 fragt beim Anstecken nach dem Kennwort, auch Windows Home. Auch neuere Linux-Systeme öffnen es, macOS nicht.',
  apfs: 'Der Mac fragt beim Anstecken nach dem Kennwort. Windows und Linux können es nicht öffnen.',
};
const ENC_FILE_HELP = { // Containerdatei: nichts zum Anstecken
  veracrypt: 'Zum Öffnen braucht jeder Rechner das kostenlose Programm VeraCrypt oder fpt.',
  luks: 'Unter Linux öffnen es cryptsetup und fpt, unter Windows und macOS nur fpt.',
  'bitlocker-neu': 'In Windows ab 10 die Datei doppelklicken, dann fragt es nach dem Kennwort. Unter Linux und macOS öffnet sie fpt.',
};
const encBL = v => /^bitlocker/.test(v.kind);
const encFS = () => { const v = W.val; return [['exfat', 'exFAT (empfohlen)'], ['fat32', 'FAT32 (Dateien bis 4 GB, für alte Geräte)'],
  ...(encBL(v) ? [] : [...(S.info.os === 'linux' ? [['ext4', 'ext4 (nur für Linux)'], ['ntfs', 'NTFS']] : []), ['keins', 'keines – später selbst formatieren']])]; };
const encOwn = v => v.kind !== 'bitlocker' && v.kind !== 'apfs';
const encKeep = v => encOwn(v) && v.mode !== 'leeren';
const encMode = { k: 'mode', type: 'select', label: 'Dateien auf dem Laufwerk', def: 'behalten', options: () => [['behalten', 'behalten (empfohlen)'], ['leeren', 'löschen und Laufwerk neu anlegen']], show: encOwn,
  help: v => !encKeep(v) ? 'Alles auf dem Laufwerk geht verloren. Danach ist es leer und fertig formatiert.' : S.info.os === 'linux'
    ? 'Geht mit FAT32, exFAT, NTFS und ext4 (BitLocker: FAT32 und exFAT). Eine Unterbrechung oder ein Stromausfall lässt sich fortsetzen. Eine Sicherung wichtiger Dateien ist trotzdem ratsam.'
    : 'Geht mit FAT32 und exFAT, also fast allen USB-Sticks und Speicherkarten. Eine Unterbrechung oder ein Stromausfall lässt sich fortsetzen. Eine Sicherung wichtiger Dateien ist trotzdem ratsam.' };
const encJournal = { k: 'journal', type: 'disk', label: 'Zweiter USB-Stick für das Journal', removable: 1, show: v => !!S.info.live && (v.mode === undefined || encKeep(v)),
  help: 'Im Live-System verschwindet alles im Arbeitsspeicher bei einem Stromausfall. Auf diesem Stick merkt sich fpt den Stand, damit sich eine unterbrochene Verschlüsselung fortsetzen lässt. Der Stick wird nicht gelöscht.' };
const encJArgs = v => S.info.live && v.journal ? ['--journal', v.journal] : [];
// Verschlüsselungsverfahren je Art; das erste ist der Standard
const ENC_CIPHERS = {
  luks: [['aes', 'AES-256 (empfohlen, am schnellsten)'], ['serpent', 'Serpent-256'], ['twofish', 'Twofish-256'], ['camellia', 'Camellia-256']],
  veracrypt: [['AES', 'AES-256 (empfohlen, am schnellsten)'], ['Serpent', 'Serpent-256'], ['Twofish', 'Twofish-256'], ['Camellia', 'Camellia-256'], ['AES-Twofish', 'AES + Twofish (doppelt)'], ['Serpent-AES', 'Serpent + AES (doppelt)'],
    ['Twofish-Serpent', 'Twofish + Serpent (doppelt)'], ['AES-Twofish-Serpent', 'AES + Twofish + Serpent (dreifach, langsam)'], ['Serpent-Twofish-AES', 'Serpent + Twofish + AES (dreifach, langsam)']],
  'bitlocker-neu': [['xts-aes256', 'AES-256 XTS (empfohlen, ab Windows 10)'], ['xts-aes128', 'AES-128 XTS (ab Windows 10)'], ['aes256', 'AES-256 CBC (auch für ältere Windows)'], ['aes128', 'AES-128 CBC (auch für ältere Windows)']],
};
const encCipher = { k: 'cipher', type: 'select', label: 'Verschlüsselung', options: () => ENC_CIPHERS[W.val.kind] || [['', '']], show: v => encOwn(v), help: v => encBL(v) ? '' : 'Alle gelten als sicher. AES beschleunigt der Prozessor, die anderen sind deutlich langsamer.' };
const encKeyDir = { k: 'keydir', type: 'dir', label: 'Ordner für den Wiederherstellungsschlüssel', def: () => S.info.outDir, show: encBL, help: 'Damit kommst du an die Daten, wenn das Kennwort vergessen ist. Nicht auf dem verschlüsselten Laufwerk aufbewahren.' };
const encArgs = v => [...(encOwn(v) ? ['--fs', v.fs, '--cipher', v.cipher] : []), ...(encBL(v) ? ['--key-dir', v.keydir] : [])];
const isDevPath = p => S.disks.some(d => d.path === p) || /^(\/dev\/|\\\\[.?]\\)/.test(p || '');
const newKey = label => ({ k: 'key', type: 'password', env: 'FPT_KEY', min: 8, again: 1, label: label || 'Kennwort (mind. 8 Zeichen)' });
const TASKS = [
  // Sicher löschen
  { id: 'mobinfo', cat: 'wipe', icon: 'chip', title: 'Smartphone: Infos', desc: 'Angeschlossene Handys erkennen (Android per USB-Debugging, iPhone per „Vertrauen“) und Gerätedaten anzeigen.',
    fields: [{ k: 'id', type: 'text', label: 'Geräte-ID (leer = einziges Gerät)', opt: 1 }], target: 'none', args: v => ['mobile', 'info'].concat(v.id ? [v.id] : []) },
  { id: 'mobbackup', cat: 'wipe', icon: 'copy', title: 'Smartphone sichern', desc: 'Fotos, Videos und Dokumente vom Handy auf den Rechner holen (Dateiebene).',
    fields: [{ k: 'id', type: 'text', label: 'Geräte-ID (leer = einziges Gerät)', opt: 1 }, { k: 'out', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'handy-sicherung' }],
    target: 'none', args: v => ['mobile', 'backup'].concat(v.id ? [v.id] : []).concat(['--out', v.out]) },
  { id: 'mobwipe', cat: 'wipe', icon: 'trash', danger: 1, title: 'Smartphone löschen (Werksreset)', desc: 'Android/iPhone zurücksetzen – bei verschlüsselten Geräten (heute die Regel) eine Krypto-Löschung – mit Zertifikat. Vorher aus Google-/Apple-Konto abmelden!',
    fields: [{ k: 'id', type: 'text', label: 'Geräte-ID (leer = einziges Gerät)', opt: 1 }, ...CERT, { k: 'certdir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }],
    target: 'none', args: v => ['mobile', 'wipe'].concat(v.id ? [v.id] : []).concat(certArgs(v)) },
  { id: 'wipe', cat: 'wipe', icon: 'trash', danger: 1, title: 'Laufwerk sicher löschen', desc: 'Überschreiben nach Standard, Verifikation und signiertes Zertifikat.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'method', type: 'select', label: 'Verfahren', options: () => S.methods.map(m => [m.ID, !m.Passes || /Durchg/.test(m.Name) ? m.Name : `${m.Name} – ${m.Passes} ${m.Passes > 1 ? 'Durchgänge' : 'Durchgang'}`]), def: 'auto', help: v => (S.methods.find(m => m.ID === v.method) || {}).Description || '' },
      { k: 'verify', type: 'select', label: 'Verifikation', options: VERIFY, def: 'last' }, { k: 'hpa', type: 'check', label: 'Versteckte Bereiche (HPA) vorher entfernen', def: true },
      { k: 'part', type: 'number', label: 'Nur diese Partition löschen (leer = ganzes Laufwerk)', opt: 1 }, { k: 'proof', type: 'check', label: 'Gegenprobe: danach Carving, um die Löschung zu beweisen' },
      { k: 'sanf', type: 'check', label: 'Bei SSD zuerst Hardware-Löschung (Sanitize)', def: false, show: v => v.method !== 'auto' },
      { k: 'flash', type: 'check', label: 'Mehrfachdurchgänge auch auf SSD/USB-Stick (bringt keinen Gewinn, verschleißt den Flash-Speicher)', def: false, show: v => v.method !== 'auto' && ((S.methods.find(m => m.ID === v.method) || {}).Passes || 1) > 1 }, ...CERT, { k: 'certdir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }],
    args: v => { const a = ['wipe', v.dev, '--method', v.method, '--verify', v.verify]; if (v.hpa) a.push('--remove-hpa'); if (v.sanf && v.method !== 'auto') a.push('--sanitize-first'); if (v.flash && v.method !== 'auto') a.push('--flash-passes'); if (v.part) a.push('--part', String(v.part)); if (v.proof) a.push('--proof'); return a.concat(certArgs(v)); } },
  { id: 'sanitize', cat: 'wipe', icon: 'chip', danger: 1, title: 'Hardware-Löschung (SSD/NVMe)', desc: 'Sanitize, Secure Erase, Crypto Erase per Laufwerks-Firmware.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'method', type: 'select', label: 'Verfahren', def: 'auto', options: [['auto', 'automatisch (bestes verfügbares)'], ['nvme-sanitize-crypto', 'NVMe Sanitize Crypto'], ['nvme-sanitize-block', 'NVMe Sanitize Block'], ['nvme-format-crypto', 'NVMe Format Crypto'], ['nvme-format-erase', 'NVMe Format User Data'], ['ata-sanitize-crypto', 'ATA Sanitize Crypto'], ['ata-sanitize-block', 'ATA Sanitize Block'], ['ata-enhanced-erase', 'ATA Enhanced Secure Erase'], ['ata-secure-erase', 'ATA Secure Erase'], ['scsi-sanitize-crypto', 'SCSI Sanitize Crypto'], ['scsi-sanitize-block', 'SCSI Sanitize Block'], ['trim', 'TRIM (nur Freigabe)']] },
      { k: 'unfreeze', type: 'check', label: '„Frozen“-Zustand aufheben (Linux)' }, ...CERT],
    args: v => { const a = ['sanitize', v.dev, '--method', v.method]; if (v.unfreeze) a.push('--unfreeze'); return a.concat(certArgs(v)); } },
  { id: 'destroy', cat: 'wipe', icon: 'trash', title: 'Physische Vernichtung dokumentieren', desc: 'Signiertes Zertifikat nach DIN 66399 für Schreddern, Degaussen, Bohren – mit Fotos und Zeugen.',
    fields: [{ k: 'dev', type: 'disk', label: 'Datenträger (falls noch angeschlossen – sonst leer lassen)', opt: 1 }, { k: 'model', type: 'text', label: 'Modell', opt: 1 }, { k: 'serial', type: 'text', label: 'Seriennummer', opt: 1 },
      { k: 'media', type: 'select', label: 'Medienart', def: 'hdd', options: [['hdd', 'Festplatte (HDD)'], ['ssd', 'SSD / NVMe'], ['usb', 'USB-Stick'], ['sd', 'Speicherkarte'], ['tape', 'Band / Diskette'], ['optical', 'CD/DVD/Blu-ray']] },
      { k: 'method', type: 'select', label: 'Verfahren', def: 'shred', options: [['shred', 'Zerkleinern (Schreddern)'], ['degauss', 'Entmagnetisieren (nur HDD/Band)'], ['crush', 'Verformen/Lochen'], ['drill', 'Durchbohren'], ['incinerate', 'Verbrennen/Einschmelzen']] },
      { k: 'din', type: 'select', label: 'DIN 66399 Sicherheitsstufe', def: '', show: () => true, options: () => [['', 'keine Angabe']].concat(['1', '2', '3', '4', '5', '6', '7'].map(n => { const c = ({ hdd: 'H', ssd: 'E', usb: 'E', sd: 'E', tape: 'T', optical: 'O' })[W.val.media || 'hdd']; return [c + '-' + n, c + '-' + n]; })) },
      { k: 'particle', type: 'text', label: 'Erreichte Partikelgröße', ph: '≤ 320 mm²', opt: 1 }, { k: 'machine', type: 'text', label: 'Vernichtungsgerät', opt: 1 },
      { k: 'provider', type: 'text', label: 'Dienstleister', opt: 1 }, { k: 'witness', type: 'text', label: 'Zeuge (Vier-Augen-Prinzip)', opt: 1 },
      { k: 'photo', type: 'file', label: 'Foto der Vernichtung', opt: 1 }, { k: 'wcert', type: 'file', label: 'Vorheriges Löschzertifikat (.json)', opt: 1 },
      ...CERT, { k: 'certdir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }],
    args: v => { const a = ['destroy']; if (v.dev) a.push(v.dev); a.push('--method', v.method, '--media', v.media);
      for (const [k, f] of [['model', 'model'], ['serial', 'serial'], ['din', 'din'], ['particle', 'particle'], ['machine', 'machine'], ['provider', 'provider'], ['witness', 'witness'], ['photo', 'photo'], ['wcert', 'wipe-cert']]) if (v[k]) a.push('--' + f, v[k]);
      return a.concat(certArgs(v)); } },
  { id: 'fleet', cat: 'wipe', icon: 'net', title: 'Zentrale für Flottenlöschung', desc: 'Sammelt Löschzertifikate vieler Rechner (geprüft, Übersicht mit Filtern, CSV, Sammelbericht je Kunde) und startet Rechner per Netzwerk zum automatischen Löschen – auch mit Secure Boot.',
    fields: [{ k: 'dir', type: 'dir', label: 'Ordner der Zentrale', def: () => S.info.certDir.replace(/fpt-Zertifikate$/, 'fpt-Zentrale') },
      { k: 'iso', type: 'file', label: 'fpt-live.iso für den Netzwerkstart (leer = nur Zertifikate sammeln)', opt: 1 },
      { k: 'method', type: 'select', label: 'Verfahren der automatisch löschenden Rechner', def: 'auto', options: () => S.methods.map(m => [m.ID, m.Name]) },
      { k: 'countdown', type: 'number', label: 'Countdown vor dem Löschen (s)', def: 60 }, { k: 'poweroff', type: 'check', label: 'Rechner danach ausschalten', def: true }],
    args: v => { const a = ['fleet', 'server', '--dir', v.dir, '--method', v.method, '--countdown', String(v.countdown)]; if (v.iso) a.push('--iso', v.iso); if (v.poweroff) a.push('--poweroff'); return a; } },
  { id: 'clean', cat: 'wipe', icon: 'shield', danger: 1, title: 'Infizierte Platte sicher reinigen', desc: 'Für Datenträger mit Schadsoftware oder unbekanntem Inhalt: fpt hängt NICHTS ein und führt NICHTS aus, überschreibt das ganze Laufwerk (samt Bootsektoren und versteckten Bereichen) und legt danach eine frische Partition mit leerem Dateisystem an. Am sichersten über einen Schreibschutz-Adapter oder vom Live-System aus anschließen.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'fs', type: 'select', label: 'Neues Dateisystem', def: 'fat32', options: [['fat32', 'FAT32 (überall lesbar, ohne Zusatzwerkzeuge)'], ['exfat', 'exFAT (große Dateien)'], ['ntfs', 'NTFS (Windows)'], ['ext4', 'ext4 (Linux)']] }, { k: 'fslabel', type: 'text', label: 'Bezeichnung', opt: 1 }, { k: 'random', type: 'check', label: 'Mit Zufall überschreiben (statt Nullen)', def: false }, { k: 'proof', type: 'check', label: 'Gegenprobe: danach nach Dateiresten suchen', def: true }, ...CERT, { k: 'certdir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }],
    args: v => { const a = ['clean', v.dev, '--fs', v.fs]; if (v.fslabel) a.push('--fs-label', v.fslabel); if (v.random) a.push('--random'); if (v.proof) a.push('--proof'); return a.concat(certArgs(v)); } },
  { id: 'cerase', cat: 'wipe', icon: 'shield', danger: 1, title: 'Krypto-Löschung (LUKS, BitLocker)', desc: 'Verschlüsselte Laufwerke in Sekunden löschen: Die Schlüsselbereiche werden vernichtet, der Rest ist danach nur noch Zufall – auch mit Kennwort oder Wiederherstellungsschlüssel.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk oder Image', write: 1, allowFile: 1 }, { k: 'part', type: 'text', label: 'Partition (Nummer, leer = ganzes Laufwerk)', ph: 'z. B. 3', opt: 1 }, ...CERT, { k: 'certdir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }],
    args: v => ['crypto-erase', v.part ? v.dev + '#' + String(v.part).trim() : v.dev].concat(certArgs(v)) },
  { id: 'certreport', cat: 'wipe', icon: 'shield', title: 'Sammel-Löschbericht (PDF)', desc: 'Viele Zertifikate aus einem Ordner zu einem PDF-Nachweis zusammenfassen – mit Firmenlogo (fpt config logo).',
    fields: [{ k: 'dir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }, { k: 'out', type: 'save', label: 'Ziel-PDF', def: () => S.info.outDir + S.info.sep + 'loeschbericht.pdf' }],
    target: 'none', args: v => ['cert', 'report', v.dir, '--out', v.out] },
  { id: 'certexport', cat: 'wipe', icon: 'file', title: 'Zertifikatsliste (CSV/JSON)', desc: 'Alle Zertifikate eines Ordners als Tabelle für Excel, Inventar- oder Ticketsystem: Inventarnr., Seriennr., Ergebnis, Stufe – Signaturen geprüft.',
    fields: [{ k: 'dir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }, { k: 'out', type: 'save', label: 'Zieldatei (.csv für Excel, .json für Skripte)', def: () => S.info.outDir + S.info.sep + 'zertifikate.csv' }],
    target: 'none', args: v => ['cert', 'export', v.dir, '--out', v.out] },
  { id: 'certchain', cat: 'wipe', icon: 'shield', title: 'Prüfkette prüfen', desc: 'Alle Löschzertifikate eines Ordners als lückenlose Kette prüfen: Signaturen, laufende Nummern und Vorgänger-Hashes. Fehlt oder ändert sich ein Zertifikat, wird die Stelle gemeldet.',
    fields: [{ k: 'dir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }, { k: 'pub', type: 'text', label: 'Öffentlicher Schlüssel der Organisation (Hex, optional)', opt: 1 }],
    target: 'none', args: v => { const a = ['cert', 'chain', v.dir]; if (v.pub) a.push('--pubkey', v.pub); return a; } },
  { id: 'certts', cat: 'wipe', icon: 'shield', title: 'Zeitstempel für Zertifikat (RFC 3161)', desc: 'Ein Zeitstempeldienst bestätigt mit seiner Signatur, wann das Zertifikat existierte. Gesendet wird nur die Prüfsumme (SHA-256) – nie der Inhalt. Der Zeitstempel liegt als .tsr neben dem Zertifikat.',
    fields: [{ k: 'file', type: 'file', label: 'Zertifikat (.json)' }, { k: 'tsa', type: 'text', label: 'Zeitstempeldienst (URL, leer = aus den Einstellungen)', opt: 1 }],
    target: 'none', args: v => { const a = ['cert', 'timestamp', v.file]; if (v.tsa) a.push('--tsa', v.tsa); return a; } },
  { id: 'certsave', cat: 'wipe', icon: 'usb', title: 'Zertifikate auf USB-Stick sichern', desc: 'Kopiert alle Zertifikate auf einen USB-Stick, prüft jede Datei und die Prüfkette. Im Live-System unbedingt vor dem Ausschalten – es vergisst beim Ausschalten alles. Dort den Stick als Laufwerk wählen, sonst den Ordner des Sticks.',
    fields: [{ k: 'src', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }, { k: 'dev', type: 'disk', label: 'USB-Stick als Laufwerk (Linux und Live-System)', removable: 1, opt: 1 }, { k: 'to', type: 'dir', label: 'oder Ordner des USB-Sticks (z. B. E:\\ oder /Volumes/STICK)', opt: 1 }],
    target: 'none', args: v => ['cert', 'save', v.dev || v.to, '--dir', v.src] },
  { id: 'station', cat: 'wipe', icon: 'trash', danger: 1, title: 'Löschstation', desc: 'Jedes neu angeschlossene Laufwerk (Wechselrahmen, Dock, USB) wird automatisch gelöscht – mit Zertifikat und Etikett. Vorhandene Laufwerke bleiben unberührt; läuft, bis der Auftrag abgebrochen wird.',
    fields: [{ k: 'method', type: 'select', label: 'Verfahren', options: () => S.methods.map(m => [m.ID, m.Name]), def: 'auto' }, { k: 'settle', type: 'number', label: 'Wartezeit nach dem Anschließen (s) – entfernen bricht ab', def: 10 },
      { k: 'label', type: 'check', label: 'Etikett mit QR-Code erzeugen', def: true }, { k: 'operator', type: 'text', label: 'Bearbeiter', opt: 1 }, { k: 'customer', type: 'text', label: 'Kunde / Auftrag', opt: 1 },
      { k: 'report', type: 'text', label: 'An Zentrale melden', ph: 'fpts://… (aus „Zentrale für Flottenlöschung“)', opt: 1 }, { k: 'certdir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }],
    target: 'none', args: v => { const a = ['station', '--confirm-station', '--method', v.method, '--settle', String(v.settle), '--cert-dir', v.certdir || S.info.certDir]; if (!v.label) a.push('--label=false'); if (v.operator) a.push('--operator', v.operator); if (v.customer) a.push('--customer', v.customer); if (v.report) a.push('--report', v.report); return a; } },
  { id: 'labels', cat: 'wipe', icon: 'cert', title: 'Etiketten drucken', desc: 'Etiketten mit QR-Code für gelöschte Laufwerke – aus den Löschzertifikaten (A4-Bogen oder Etikettendrucker).',
    fields: [{ k: 'files', type: 'files', label: 'Löschzertifikate (.json)', ext: ['.json'] }, { k: 'format', type: 'select', label: 'Format', options: [['a4', 'A4-Bogen, 3 × 8 Etiketten 70 × 37 mm'], ['62x29', 'Etikettendrucker 62 × 29 mm']], def: 'a4' },
      { k: 'out', type: 'save', label: 'Etikettendatei', def: () => S.info.certDir + S.info.sep + 'fpt-etiketten.html' }],
    args: v => ['cert', 'label', ...v.files, '--format', v.format, '--out', v.out] },
  { id: 'fzugang', cat: 'wipe', icon: 'net', title: 'Zugänge der Zentrale', desc: 'Eigener Zugangsschlüssel je Mitarbeiter oder Standort – gilt sofort, einzeln widerrufbar. Ohne Namen: alle Zugänge anzeigen. Sammelbericht je Kunde: in der Übersicht der Zentrale.',
    fields: [{ k: 'dir', type: 'dir', label: 'Ordner der Zentrale', def: () => S.info.certDir.replace(/fpt-Zertifikate$/, 'fpt-Zentrale') },
      { k: 'name', type: 'text', label: 'Name des Zugangs (leer = alle anzeigen)', ph: 'z. B. Lager Wien', opt: 1 },
      { k: 'rm', type: 'check', label: 'Zugang widerrufen', show: v => !!v.name }, { k: 'host', type: 'text', label: 'IP-Adresse der Zentrale (leer = automatisch)', opt: 1 }],
    args: v => { const a = ['fleet', 'zugang', '--dir', v.dir]; if (v.host) a.push('--host', v.host); if (v.name) a.push(v.name); if (v.name && v.rm) a.push('--entfernen'); return a; } },
  { id: 'fbenutzer', cat: 'wipe', icon: 'net', title: 'Benutzer der Zentrale', desc: 'Benutzerkonten mit Rollen: Verwaltung (alles), Techniker (ansehen, melden, Aufträge), Lesen (ansehen, exportieren). Mit Kunden sieht der Benutzer nur deren Zertifikate. Anmeldung im Browser mit Kennwort, auf Wunsch zusätzlich mit Code-App. Ohne Namen: alle Benutzer anzeigen.',
    fields: [{ k: 'dir', type: 'dir', label: 'Ordner der Zentrale', def: () => S.info.certDir.replace(/fpt-Zertifikate$/, 'fpt-Zentrale') },
      { k: 'name', type: 'text', label: 'Benutzername (leer = alle anzeigen)', ph: 'z. B. Anna', opt: 1 },
      { k: 'role', type: 'select', label: 'Rolle', options: [['', 'unverändert'], ['verwaltung', 'Verwaltung'], ['techniker', 'Techniker'], ['lesen', 'nur lesen']], def: '', show: v => !!v.name },
      { k: 'cust', type: 'text', label: 'Nur diese Kunden (durch Komma getrennt, leer = unverändert)', ph: 'z. B. Kunde A, Kunde B', opt: 1, show: v => !!v.name },
      { k: 'pw', type: 'password', env: 'FPT_KENNWORT', min: 10, again: 1, label: 'Kennwort setzen (mind. 10 Zeichen, leer = unverändert)', opt: 1, show: v => !!v.name },
      { k: 'totp', type: 'check', label: 'Code-App (zweiter Faktor) einrichten – QR-Code erscheint in der Ausgabe', show: v => !!v.name },
      { k: 'api', type: 'check', label: 'Neuen API-Schlüssel für die Schnittstelle erzeugen', show: v => !!v.name },
      { k: 'rm', type: 'check', label: 'Benutzer löschen', show: v => !!v.name }],
    args: v => { const a = ['fleet', 'benutzer', '--dir', v.dir]; if (!v.name) return a; a.push(v.name); if (v.rm) { a.push('--entfernen'); return a; }
      if (v.role) a.push('--rolle', v.role); (v.cust || '').split(',').map(x => x.trim()).filter(Boolean).forEach(c => a.push('--kunde', c));
      if (v.pw) a.push('--kennwort'); if (v.totp) a.push('--zwei-faktor'); if (v.api) a.push('--api-schluessel'); return a; } },
  { id: 'fauftrag', cat: 'wipe', icon: 'net', title: 'Aufträge der Zentrale', desc: 'Auftrag anlegen (z. B. „Kunde A, 40 Laptops“) – fpt zeigt die Melde-Adresse des Auftrags; alle Löschungen darüber gehören zum Auftrag, mit Sammel-PDF je Auftrag. Ohne Kunde: alle Aufträge anzeigen.',
    fields: [{ k: 'dir', type: 'dir', label: 'Ordner der Zentrale', def: () => S.info.certDir.replace(/fpt-Zertifikate$/, 'fpt-Zentrale') },
      { k: 'cust', type: 'text', label: 'Kunde (leer = alle Aufträge anzeigen)', opt: 1 },
      { k: 'title', type: 'text', label: 'Bezeichnung', ph: 'z. B. 40 Laptops Filiale Nord', opt: 1, show: v => !!v.cust },
      { k: 'exp', type: 'text', label: 'Erwartete Anzahl Laufwerke (optional)', ph: 'z. B. 40', opt: 1, show: v => !!v.cust },
      { k: 'host', type: 'text', label: 'IP-Adresse der Zentrale (leer = automatisch)', opt: 1, show: v => !!v.cust }],
    args: v => { const a = ['fleet', 'auftrag', '--dir', v.dir]; if (!v.cust) return a; a.push('--kunde', v.cust); if (v.title) a.push('--bezeichnung', v.title);
      if (/^\d+$/.test(v.exp || '')) a.push('--erwartet', v.exp); if (v.host) a.push('--host', v.host); return a; } },
  { id: 'caps', cat: 'wipe', icon: 'info', title: 'Löschfähigkeiten anzeigen', desc: 'Welche Hardware-Löschverfahren das Laufwerk kann.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }], args: v => ['sanitize', v.dev, '--info'] },
  { id: 'quick', cat: 'wipe', icon: 'x', danger: 1, title: 'Schnell-Löschen', desc: 'Nur Partitionstabellen und Dateisystem-Signaturen entfernen.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }], args: v => ['wipe', v.dev, '--quick'] },
  { id: 'hpa', cat: 'wipe', icon: 'search', title: 'Versteckte Bereiche (HPA/DCO)', desc: 'Prüfen und optional entfernen.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }, { k: 'rm', type: 'check', label: 'HPA entfernen' }], danger: v => v.rm, args: v => v.rm ? ['hpa', v.dev, '--remove'] : ['hpa', v.dev] },
  { id: 'shred', cat: 'wipe', icon: 'file', danger: 1, title: 'Dateien/Ordner sicher löschen', desc: 'Inhalt, Namen und Reste überschreiben.', fields: [{ k: 'path', type: 'file', label: 'Datei oder Ordner', allowDir: 1 }, { k: 'verify', type: 'check', label: 'Verifizieren', def: true }, { k: 'certdir', type: 'dir', label: 'Zertifikatsordner', def: () => S.info.certDir }], args: v => { const a = ['shred', v.path, '--cert-dir', v.certdir]; if (v.verify) a.push('--verify'); return a; } },
  { id: 'wipefree', cat: 'wipe', icon: 'refresh', title: 'Freien Speicher überschreiben', desc: 'Reste bereits gelöschter Dateien beseitigen.', fields: [{ k: 'dir', type: 'dir', label: 'Laufwerk/Ordner' }, { k: 'random', type: 'check', label: 'Zufallsdaten statt Nullen' }], args: v => { const a = ['wipe-free', v.dir, '--cert-dir', S.info.certDir]; if (v.random) a.push('--random'); return a; } },
  // Datenrettung
  { id: 'undelete', cat: 'rescue', icon: 'search', title: 'Gelöschte Dateien suchen', desc: 'NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, ZFS, HFS+, APFS – Ergebnisse auswählen und retten.', kind: 'undelete-scan', json: 1,
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk, Partition oder Image', allowFile: 1 }, { k: 'part', type: 'number', label: 'Partitionsnummer (0 = alle)', def: 0, opt: 1 }, { k: 'all', type: 'check', label: 'Auch vorhandene Dateien anzeigen (komplette Kopie möglich)' }, { k: 'filter', type: 'text', label: 'Namensfilter', ph: 'z. B. *.jpg' , opt: 1 },
      { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei FileVault/BitLocker/LUKS)', opt: 1 }, { k: 'member', type: 'text', label: 'Weitere Mitglieder (btrfs-RAID, ZFS-Spiegel, optional)', ph: 'b.img, c.img', opt: 1 },
      { k: 'deep', type: 'check', label: 'Tiefensuche: formatierte/verlorene Dateisysteme im ganzen Laufwerk finden (langsam)' },
      { k: 'known', type: 'file', label: 'Bekannte Dateien ausblenden: Hashliste, z. B. NSRL (optional)', opt: 1 },
      { k: 'snapshot', type: 'text', label: 'APFS-Snapshot (Name oder Transaktion, optional – Liste: fpt undelete QUELLE --snapshots)', ph: 'com.apple.TimeMachine.2026-11-30-101500.local', opt: 1 },
      { k: 'apfsvol', type: 'text', label: 'APFS-Volume (Nummer oder Name, optional)', opt: 1 }],
    args: v => { const a = ['undelete', v.dev, '--json']; if (+v.part > 0) a.push('--part=' + v.part); if (v.sector) a.push('--sector-size=' + v.sector); if (v.all) a.push('--all'); if (v.filter) a.push('--filter', v.filter); if (v.member) a.push('--member', v.member); if (v.deep) a.push('--deep'); if (v.known) a.push('--known', v.known); if (v.snapshot) a.push('--snapshot', v.snapshot); if (v.apfsvol) a.push('--apfs-volume', v.apfsvol); return a; }, meta: v => ({ dev: v.dev, all: v.all ? '1' : '', filter: v.filter || '', member: v.member || '', part: String(v.part || ''), sector: v.sector || '', snapshot: v.snapshot || '', apfsvol: v.apfsvol || '' }) },
  { id: 'repair', cat: 'rescue', icon: 'refresh', title: 'Bilder/Videos reparieren', desc: 'Abgeschnittene oder beschädigte Aufnahmen und Archive wieder öffenbar machen (JPEG, PNG, MP4, ZIP/Office) – heile Teile bleiben unverändert.',
    fields: [{ k: 'src', type: 'file', label: 'Datei oder Ordner mit geretteten Medien' }, { k: 'out', type: 'dir', label: 'Zielordner für reparierte Dateien', def: () => S.info.outDir + S.info.sep + 'repariert' },
      { k: 'ref', type: 'file', label: 'Heile Referenzaufnahme desselben Geräts (für Videos ohne Index, optional)', opt: 1 }],
    args: v => ['repair', v.src, '--out', v.out].concat(v.ref ? ['--ref', v.ref] : []) },
  { id: 'vss', cat: 'rescue', icon: 'refresh', title: 'Frühere Versionen (Schattenkopien)', desc: 'Windows-Schattenkopien eines NTFS-Laufwerks auflisten. Danach als Quelle „vss:LAUFWERK#Nr“ in „Gelöschte Dateien suchen“ verwenden (Feld „Datei…“ bzw. eintippen).',
    fields: [{ k: 'dev', type: 'disk', label: 'NTFS-Laufwerk, Partition oder Image', allowFile: 1 }], args: v => ['vss', 'list', v.dev] },
  { id: 'photosort', cat: 'rescue', icon: 'file', title: 'Fotos nach Datum sortieren', desc: 'Gerettete Fotos nach Aufnahmedatum (EXIF) in Jahr/Monat-Ordner einsortieren, Duplikate überspringen.',
    fields: [{ k: 'src', type: 'dir', label: 'Quellordner (gerettete Fotos)' }, { k: 'dst', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'fotos-sortiert' }, { k: 'move', type: 'check', label: 'Verschieben statt kopieren' }],
    target: 'none', args: v => { const a = ['photos', 'sort', v.src, v.dst]; if (v.move) a.push('--move'); return a; } },
  { id: 'photodups', cat: 'rescue', icon: 'copy', title: 'Doppelte Dateien finden', desc: 'Inhaltsgleiche Dateien in einem Ordner finden und auf Wunsch löschen (je Gruppe eine behalten).',
    fields: [{ k: 'dir', type: 'dir', label: 'Ordner' }, { k: 'del', type: 'check', label: 'Duplikate löschen (je Gruppe die erste behalten)' }],
    target: 'none', args: v => { const a = ['photos', 'dups', v.dir]; if (v.del) a.push('--delete'); return a; } },
    { id: 'datamap', cat: 'rescue', icon: 'disk', title: 'Datenkarte', desc: 'Zeigt, wo auf dem Datenträger Text, Fotos/Videos/Archive, Verschlüsseltes und Leeres liegt – ohne Dateisystem, auch nach Formatieren oder Löschen. Hilft zu entscheiden, ob sich Carving lohnt, und findet verschlüsselte Bereiche. Liest nur.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk, Partition oder Abbild', allowFile: 1 }, { k: 'quick', type: 'check', label: 'Schnell: gleichmäßige Stichprobe (Minuten statt Stunden) – für die erste Übersicht', def: true },
      { k: 'out', type: 'save', label: 'Karte speichern (HTML)', def: () => S.info.outDir + S.info.sep + 'datenkarte.html' }],
    target: 'none', args: v => { const a = ['datamap', v.dev, '--html', v.out]; if (v.quick) a.push('--quick'); return a; } },
  { id: 'slack', cat: 'rescue', icon: 'search', title: 'Datei-Slack auswerten', desc: 'Hinter dem Ende jeder Datei bleibt der Rest ihres letzten Clusters ungenutzt – dort stehen oft noch Reste gelöschter, längst überschriebener Dateien (Text, Fotoanfänge). Findet, was undelete und Carving nicht mehr finden. Liest nur.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk, Partition oder Abbild', allowFile: 1 }, { k: 'part', type: 'number', label: 'Partitionsnummer (0 = alle)', def: 0, opt: 1 },
      { k: 'out', type: 'dir', label: 'Ergebnisse speichern in', def: () => S.info.outDir + S.info.sep + 'slack' }],
    target: 'none', args: v => { const a = ['slack', v.dev, '--out', v.out]; if (+v.part) a.push('--part', String(v.part)); return a; } },
  { id: 'search', cat: 'rescue', icon: 'search', title: 'Stichwortsuche im Laufwerk', desc: 'Nach Text oder einer Bytefolge in den Rohdaten suchen (auch in freiem Speicher) – forensische Suche.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk oder Image', allowFile: 1 }, { k: 'pat', type: 'text', label: 'Suchbegriff oder Hex-Folge' }, { k: 'hex', type: 'check', label: 'Als Hex-Folge (z. B. 504b0304)' }, { k: 'ic', type: 'check', label: 'Groß-/Kleinschreibung ignorieren' }, { k: 'u16', type: 'check', label: 'Auch als Windows-Text (UTF-16)' }],
    target: 'none', args: v => { const a = ['search', v.dev, v.pat]; if (v.hex) a.push('--hex'); if (v.ic) a.push('--ignore-case'); if (v.u16) a.push('--utf16'); return a; } },
    { id: 'dbrec', cat: 'rescue', icon: 'file', title: 'Datenbank retten (SQLite)', desc: 'Datensätze aus einer beschädigten SQLite-Datenbank auslesen, die ein normales Programm ablehnt (z. B. Chrome/Firefox-Verlauf, Handy-Apps).', fields: [{ k: 'file', type: 'file', label: 'SQLite-Datei' }, { k: 'out', type: 'save', label: 'Ergebnis als CSV', def: () => S.info.outDir + S.info.sep + 'datenbank.csv' }], target: 'none', args: v => ['dbrecover', v.file, '--out', v.out] },
  { id: 'advise', cat: 'rescue', icon: 'info', title: 'Rettungsberater', desc: 'Wie gehe ich vor? fpt wertet SMART, Laufwerksart, eine vorhandene Rettungskarte und Geräusche aus und empfiehlt die nächsten Schritte – samt passendem Befehl. Liest nur.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }, { k: 'map', type: 'file', label: 'Mapdatei einer Rettung (optional)', opt: 1 },
      { k: 'noise', type: 'select', label: 'Geräusch des Laufwerks', def: '', options: [['', 'nicht angegeben'], ['keins', 'normal / keins'], ['klicken', 'Klicken'], ['schleifen', 'Schleifen / Kratzen'], ['piepen', 'Piepen'], ['summen', 'Summen ohne Hochlaufen']] }],
    args: v => { const a = ['advise', v.dev]; if (v.map) a.push('--map', v.map); if (v.noise) a.push('--noise', v.noise); return a; } },
  { id: 'rescuereport', cat: 'rescue', icon: 'file', title: 'Kundenbericht (PDF)', desc: 'Nach einer Rettung: verständlicher Bericht für den Kunden – gelesener Anteil mit Übersicht, Datenträger, gerettete Dateien nach Art, vermutlich beschädigte Dateien. Mit Firmenlogo (fpt config logo).',
    fields: [{ k: 'map', type: 'file', label: 'Mapdatei der Rettung', opt: 1 }, { k: 'files', type: 'dir', label: 'Ordner mit den geretteten Dateien', opt: 1 },
      { k: 'dev', type: 'disk', label: 'Datenträger (falls noch angeschlossen)', opt: 1 }, { k: 'customer', type: 'text', label: 'Kunde', opt: 1 }, { k: 'order', type: 'text', label: 'Auftragsnummer', opt: 1 },
      { k: 'note', type: 'text', label: 'Anmerkung für den Kunden', opt: 1 }, { k: 'list', type: 'check', label: 'Liste aller geretteten Dateien anhängen', def: false },
      { k: 'out', type: 'save', label: 'Ziel-PDF', def: () => S.info.outDir + S.info.sep + 'datenrettungsbericht.pdf' }],
    target: 'none', args: v => { const a = ['rescue-report', '--out', v.out]; if (v.map) a.push('--map', v.map); if (v.files) a.push('--files', v.files); if (v.dev) a.push('--device', v.dev);
      if (v.customer) a.push('--customer', v.customer); if (v.order) a.push('--order', v.order); if (v.note) a.push('--note', v.note); if (v.list) a.push('--list'); return a; } },
  { id: 'thumbs', cat: 'rescue', icon: 'eye', title: 'Vorschaubilder retten (Windows/Linux)', desc: 'Windows und Linux merken sich von jedem angesehenen Foto, Video oder Dokument ein Vorschaubild. Es bleibt oft erhalten, wenn das Original längst gelöscht und überschrieben ist. Durchsucht das ganze Laufwerk – auch gelöschte Reste. Bei Linux steht sogar der Name des Originals dabei.', fields: [{ k: 'dev', type: 'disk', label: 'Quelle (Laufwerk, Abbild oder Vorschaubild-Datei)', allowFile: 1 }, { k: 'out', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'vorschaubilder' }], args: v => ['thumbs', v.dev, v.out] },
  { id: 'carve', cat: 'rescue', icon: 'file', title: 'Dateien per Signatur suchen', desc: 'Fotos, Videos, Dokumente ohne Dateisystem finden (Carving).', fields: [{ k: 'dev', type: 'disk', label: 'Quelle', allowFile: 1 }, { k: 'out', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'carving' }, { k: 'sig', type: 'file', label: 'Eigene Signaturen (Datei, optional)', opt: 1 },
    { k: 'types', type: 'select', label: 'Dateitypen', def: '', options: [['', 'alle'], ['bilder', 'Bilder'], ['video', 'Videos'], ['audio', 'Audio'], ['dokumente', 'Dokumente'], ['office', 'Office'], ['raw', 'Kamera-RAW']] },
      { k: 'deep', type: 'check', label: 'Gründliche Suche: an jeder Byte-Position (rund 5× langsamer, findet auch versetzte und eingebettete Dateien)', def: false },
      { k: 'known', type: 'file', label: 'Bekannte Dateien ausblenden: Hashliste, z. B. NSRL (optional)', opt: 1 }],
    args: v => { const a = ['carve', v.dev, v.out]; if (v.types) a.push('--types', v.types); if (v.sig) a.push('--signatures', v.sig); if (v.deep) a.push('--unaligned'); if (v.known) a.push('--known', v.known); return a; } },
  { id: 'rescue', cat: 'rescue', icon: 'life', title: 'Defektes Laufwerk sichern', desc: 'Schonendes Image mit Fehlerumgehung, fortsetzbar (Mapdatei).', fields: [{ k: 'dev', type: 'disk', label: 'Defektes Laufwerk', allowFile: 1 }, { k: 'dst', type: 'save', label: 'Ziel-Image', def: () => S.info.outDir + S.info.sep + 'rettung.img' },
    { k: 'map', type: 'save', label: 'Mapdatei', opt: 1 },
    { k: 'retries', type: 'number', label: 'Wiederholungen', def: 3 }, { k: 'fsfirst', type: 'check', label: 'Zuerst Dateisystem-Metadaten und belegte Daten retten (empfohlen)', def: true }, { k: 'direct', type: 'check', label: 'Direktmodus (ATA/NVMe, kurze Timeouts) – empfohlen für sterbende Platten' }, { k: 'slow', type: 'number', label: 'Langsame Bereiche zunächst überspringen (ms, 0 = aus)', def: 0 },
    { k: 'power', type: 'select', label: 'Hängt das Laufwerk: automatisch wiederbeleben', def: '', options: [['', 'nein'], ['auto', 'USB-Port am Hub aus-/einschalten (Linux)'], ['scsi-reattach', 'abmelden und neu erkennen (Linux)'], ['cmd', 'eigener Befehl (Relais, smarte Steckdose)']] },
    { k: 'pcmd', type: 'text', label: 'Befehl ({state} = off/on)', ph: 'curl -s "http://steckdose/cm?cmnd=Power%20{state}"', opt: 1, show: v => v.power === 'cmd' }, { k: 'wb', type: 'check', label: 'Laufwerk vorher schreibschützen (forensisch)' }],
    args: v => { const a = ['rescue', v.dev, v.dst, '--retries', String(v.retries)]; if (v.map) a.push('--map=' + v.map); if (v.wb) a.push('--write-block'); if (v.fsfirst) a.push('--fs-first'); if (v.direct) a.push('--direct'); if (+v.slow > 0) a.push('--slow-ms', String(v.slow));
      if (v.power === 'cmd' && v.pcmd) a.push('--power-cycle', 'cmd:' + v.pcmd); else if (v.power && v.power !== 'cmd') a.push('--power-cycle', v.power); return a; } },
  { id: 'pscan', cat: 'rescue', icon: 'pie', title: 'Verlorene Partitionen suchen', desc: 'Auch über Sicherungs-Bootsektoren; optional neue Tabelle schreiben.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', allowFile: 1 }, { k: 'deep', type: 'check', label: 'Tiefensuche (ganzes Laufwerk)' }, { k: 'write', type: 'select', label: 'Gefundene Partitionen schreiben', def: '', options: [['', 'nein, nur anzeigen'], ['gpt', 'als GPT'], ['mbr', 'als MBR']] }],
    danger: v => !!v.write, args: v => { const a = ['part', 'scan', v.dev]; if (v.deep) a.push('--deep'); if (v.write) a.push('--write', v.write); return a; } },
  { id: 'pfix', cat: 'rescue', icon: 'refresh', title: 'GPT reparieren', desc: 'Aus der Sicherungskopie; Sicherung ans Laufwerksende (nach Klonen).', danger: 1, fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }], args: v => ['part', 'fix', v.dev] },
  { id: 'bootfix', cat: 'rescue', icon: 'refresh', title: 'Bootsektor reparieren', desc: 'NTFS/FAT32/exFAT aus der Sicherung.', danger: 1, fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'n', type: 'number', label: 'Partitionsnummer', def: 1 }], args: v => ['part', 'bootfix', v.dev, String(v.n)] },
  // Verschlüsselung
  { id: 'crack', cat: 'crypt', icon: 'key', title: 'Vergessenes Kennwort suchen', desc: 'Eigenes LUKS-/BitLocker-Laufwerk mit Wortliste und Regeln durchprobieren. Nur für eigene Laufwerke! Starke Zufallskennwörter bleiben unknackbar.',
    fields: [{ k: 'dev', type: 'disk', label: 'Verschlüsseltes Laufwerk', allowFile: 1 }, { k: 'wl', type: 'file', label: 'Wortliste' }, { k: 'rules', type: 'check', label: 'Regeln anwenden (Jahr/Zahl anhängen, l33t …)', def: true }],
    target: 'none', args: v => { const a = ['crack', v.dev, '--wordlist', v.wl]; if (v.rules) a.push('--rules'); return a; } },
  { id: 'findkey', cat: 'crypt', icon: 'search', title: 'Schlüssel im Speicherabbild suchen', desc: 'AES-Schlüssel (z. B. BitLocker/LUKS eines laufenden Systems) in einem RAM-Abbild oder hiberfil.sys finden. Nur eigene Systeme.',
    fields: [{ k: 'file', type: 'file', label: 'Speicherabbild (RAM-Dump, hiberfil.sys)' }], target: 'none', args: v => ['findkey', v.file] },
  { id: 'decryptd', cat: 'crypt', icon: 'lock', danger: v => v.how !== 'keep' && isDevPath(v.out), target: 'out', title: 'Dauerhaft entschlüsseln', desc: 'Die Verschlüsselung entfernen oder das Laufwerk entschlüsselt an einen anderen Ort kopieren.',
    fields: [{ k: 'dev', type: 'disk', label: 'Verschlüsseltes Laufwerk', allowFile: 1 }, { k: 'how', type: 'select', label: 'Was soll passieren?', def: () => S.info.os === 'linux' ? 'copy' : 'keep', options: () => [...(S.info.os === 'windows' ? [['keep', 'Verschlüsselung entfernen, Daten bleiben (BitLocker)']] : S.info.os === 'darwin' ? [['keep', 'Verschlüsselung entfernen, Daten bleiben (FileVault)']] : []), ['copy', 'Entschlüsselt kopieren (Image oder anderes Laufwerk)']] },
      { k: 'out', show: v => v.how !== 'keep', type: 'save', label: 'Ziel (offenes Image oder Laufwerk)', def: () => S.info.outDir + S.info.sep + 'entschluesselt.img' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort' }],
    args: v => v.how === 'keep' ? ['unlock', v.dev, '--remove'] : ['decrypt', v.dev, v.out] },
  { id: 'encdev', cat: 'crypt', icon: 'lock', danger: v => v.kind !== 'bitlocker' && !encKeep(v), ask: v => encKeep(v) && 'Die Dateien bleiben erhalten. Bis alles fertig ist, lässt sich das Laufwerk nicht benutzen. Bitte nicht abstecken und den Rechner eingeschaltet lassen.', title: 'Laufwerk oder USB-Stick verschlüsseln', desc: 'Mit Kennwort schützen. Die Dateien bleiben auf Wunsch erhalten.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk/Partition', write: 1, parts: 1 }, { k: 'kind', type: 'select', label: 'Verfahren', def: () => encDefault(), options: () => encKinds(1), help: v => ENC_HELP[v.kind] },
      encMode, encCipher, { k: 'fs', type: 'select', label: 'Dateisystem', def: 'exfat', options: encFS, show: v => encOwn(v) && !encKeep(v) }, { k: 'name', type: 'text', label: 'Name des Laufwerks', opt: 1, show: v => v.kind !== 'bitlocker' && !encKeep(v) },
      { k: 'full', type: 'check', label: 'Alles überschreiben', help: 'Damit auch frühere Daten sicher weg sind. Dauert so lange, wie das Laufwerk zum Vollschreiben braucht.', show: v => v.kind !== 'apfs' && !encKeep(v) }, encJournal, encKeyDir, newKey()],
    args: v => { if (encKeep(v)) return ['encrypt', v.dev, '--keep', '--type', v.kind, '--cipher', v.cipher, ...(encBL(v) ? ['--key-dir', v.keydir] : []), ...encJArgs(v)]; const a = ['encrypt', v.dev, '--type', v.kind, ...encArgs(v)]; if (v.kind !== 'bitlocker' && v.name) a.push('--label', v.name); if (v.full && v.kind !== 'apfs') a.push('--full'); return a; } },
  { id: 'encresume', cat: 'crypt', icon: 'refresh', title: 'Unterbrochene Verschlüsselung fortsetzen', desc: 'Nach Abbruch, Stromausfall oder abgestecktem Laufwerk: am selben Rechner dort weitermachen, wo fpt aufgehört hat.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk/Partition', write: 1, parts: 1 }, encJournal, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort', help: 'Das Kennwort, das beim Verschlüsseln vergeben wurde.' }],
    args: v => ['encrypt', v.dev, '--resume', ...encJArgs(v)] },
  { id: 'enczip', cat: 'crypt', icon: 'file', title: 'Dateien oder Ordner verschlüsseln (ZIP)', desc: 'AES-256-ZIP zum Verschicken oder Ablegen. Öffnen mit 7-Zip, WinRAR, Keka oder fpt.',
    fields: [{ k: 'src', type: 'file', label: 'Datei oder Ordner', allowDir: 1 }, { k: 'out', type: 'save', label: 'Ziel (ZIP-Datei)', def: () => S.info.outDir + S.info.sep + 'verschluesselt.zip', help: 'Dateinamen und Größen bleiben ohne Kennwort sichtbar. Sollen auch sie geheim sein: Datei-Tresor nehmen.' }, newKey('Kennwort (mind. 8 Zeichen, ohne Umlaute)')],
    target: 'none', args: v => ['encrypt', v.src, '--zip', v.out] },
  { id: 'deczip', cat: 'crypt', icon: 'key', title: 'Verschlüsselte ZIP-Datei öffnen', desc: 'Entpackt AES-verschlüsselte ZIP-Dateien, auch von 7-Zip oder WinRAR. Vorhandene Dateien werden nicht überschrieben.',
    fields: [{ k: 'file', type: 'file', label: 'ZIP-Datei', ext: ['.zip'] }, { k: 'out', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'zip-inhalt' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort' }],
    target: 'none', args: v => ['decrypt', v.file, v.out] },
  { id: 'encfile', cat: 'crypt', icon: 'lock', title: 'Verschlüsselten Container anlegen', desc: 'Eine Datei, die sich wie ein verschlüsseltes Laufwerk öffnen lässt – fertig formatiert.',
    fields: [{ k: 'out', type: 'save', label: 'Ziel-Datei', def: () => S.info.outDir + S.info.sep + 'container', help: 'Die Endung (.luks, .hc oder .vhd) ergänzt fpt.' }, { k: 'size', type: 'text', label: 'Größe', ph: 'z. B. 2G' }, { k: 'kind', type: 'select', label: 'Verfahren', def: () => encDefault(), options: () => encKinds(0), help: v => ENC_FILE_HELP[v.kind] },
      encCipher, { k: 'fs', type: 'select', label: 'Dateisystem', def: 'exfat', options: encFS }, encKeyDir, newKey()],
    target: 'none', args: v => ['encrypt', v.out, '--type', v.kind, ...encArgs(v), '--size', v.size] },
  { id: 'vaultc', cat: 'crypt', icon: 'lock', title: 'Datei-Tresor anlegen', desc: 'Einen Ordner verschlüsselt in eine Tresordatei packen. Optional ein zweiter, verborgener Ordner mit eigenem Kennwort.',
    fields: [{ k: 'out', type: 'save', label: 'Tresordatei (.luks)', def: () => S.info.outDir + S.info.sep + 'tresor.luks' }, { k: 'dir', type: 'dir', label: 'Ordner (hineinpacken)' }, newKey(), { k: 'hidden', type: 'dir', label: 'Verborgener Ordner (optional)', opt: 1 }, { k: 'key2', type: 'password', env: 'FPT_KEY2', min: 8, again: 1, label: 'Kennwort für verborgenen Tresor', show: v => v.hidden }],
    target: 'none', args: v => { const a = ['vault', 'create', v.out, v.dir]; if (v.hidden) a.push('--hidden', v.hidden); return a; } },
  { id: 'vaulto', cat: 'crypt', icon: 'lock', title: 'Datei-Tresor öffnen', desc: 'Tresordatei entpacken. Das Kennwort entscheidet, welcher Inhalt (sichtbar oder verborgen) erscheint.',
    fields: [{ k: 'file', type: 'file', label: 'Tresordatei' }, { k: 'out', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'tresor-inhalt' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort' }],
    target: 'none', args: v => ['vault', 'open', v.file, v.out] },
  { id: 'keyshare', cat: 'crypt', icon: 'key', title: 'Schlüssel aufteilen (Shamir)', desc: 'Ein Kennwort in mehrere Teile aufteilen; eine Mindestzahl genügt zur Wiederherstellung. Teile getrennt aufbewahren.',
    fields: [{ k: 'secret', type: 'password', env: 'FPT_KEY', label: 'Kennwort/Schlüssel' }, { k: 'n', type: 'number', label: 'Anzahl Teile', def: 5 }, { k: 'k', type: 'number', label: 'Davon nötig', def: 3 }, { k: 'qr', type: 'check', label: 'QR-Codes ausgeben' }],
    target: 'none', args: v => { const a = ['keyshare', 'split', '-n', String(v.n), '-k', String(v.k)]; if (v.qr) a.push('--qr'); return a; } },
    { id: 'cinfo', cat: 'crypt', icon: 'search', title: 'Verschlüsselung erkennen', desc: 'BitLocker, LUKS, FileVault: Art und Schutzarten. VeraCrypt ist ohne Passwort nicht erkennbar – dafür direkt „Entschlüsseln“ verwenden.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk oder Image', allowFile: 1 }], args: v => ['unlock', v.dev, '--info'] },
  { id: 'unlock', cat: 'crypt', icon: 'key', title: 'Verschlüsseltes Laufwerk öffnen', desc: 'BitLocker, LUKS, VeraCrypt und FileVault. Die Art und die richtige Partition findet fpt selbst.',
    kind: v => v.how === 'list' ? 'undelete-scan' : '', json: v => v.how === 'list', meta: v => v.how === 'list' ? { dev: 'crypt:' + v.dev + (v.part ? '#' + v.part : ''), open: '1' } : {},
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk oder Image', allowFile: 1 }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort oder Wiederherstellungsschlüssel', opt: v => !!v.bek },
      { k: 'how', type: 'select', label: 'Was soll passieren?', def: 'list', options: () => [['list', 'Dateien ansehen und herausholen'], ['mount', 'Im Dateimanager öffnen'], ['files', 'Alle Dateien in einen Ordner kopieren'], ['image', 'Entschlüsseltes Image speichern'], ['check', 'Nur das Kennwort prüfen']],
        help: v => v.how === 'mount' ? { linux: 'Danach lässt es sich wie jedes andere Laufwerk benutzen. Braucht das Programm cryptsetup, das auf den meisten Systemen schon da ist.', windows: 'Geht unter Windows nur mit BitLocker. Bei LUKS und VeraCrypt die Dateien ansehen oder kopieren.', darwin: 'Geht am Mac nur mit FileVault. Bei BitLocker, LUKS und VeraCrypt die Dateien ansehen oder kopieren.' }[S.info.os] || '' : v.how === 'list' || v.how === 'files' ? 'Das Laufwerk wird dabei nur gelesen.' : '' },
      { k: 'files', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'entschluesselt', show: v => v.how === 'files' }, { k: 'out', type: 'save', label: 'Ziel (offenes Image)', def: () => S.info.outDir + S.info.sep + 'entschluesselt.img', show: v => v.how === 'image' },
      { k: 'ro', type: 'check', label: 'Nur lesen', show: v => v.how === 'mount' && S.info.os === 'linux' },
      { k: 'bek', type: 'file', env: 'FPT_KEYFILE', label: 'Schlüsseldatei von BitLocker (.BEK) statt des Kennworts', opt: 1 }, { k: 'part', type: 'number', label: 'Partition (leer = automatisch)', opt: 1 }],
    args: v => { const dev = 'crypt:' + v.dev + (v.part ? '#' + v.part : ''); if (v.how === 'list') return ['undelete', dev, '--existing', '--json']; const a = ['unlock', v.dev]; if (v.part) a.push('--part', String(v.part));
      if (v.how === 'mount') { a.push('--mount'); if (v.ro) a.push('--read-only'); } if (v.how === 'files') a.push('--files', v.files); if (v.how === 'image') a.push('--out', v.out); return a; } },
  { id: 'lockdev', cat: 'crypt', icon: 'lock', title: 'Geöffnetes Laufwerk schließen', desc: 'Ein mit fpt geöffnetes verschlüsseltes Laufwerk wieder sperren, bevor es abgesteckt wird.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk oder Image', allowFile: 1 }], args: v => ['unlock', v.dev, '--lock'] },
  { id: 'opal', cat: 'crypt', icon: 'shield', title: 'Selbstverschlüsselnde SSD (Opal)', desc: 'Status: gesperrt? Shadow-MBR? Profil.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }], args: v => ['opal', v.dev] },
  { id: 'opalu', cat: 'crypt', icon: 'key', title: 'Opal-SSD entsperren', desc: 'Mit Kennwort bis zum nächsten Ausschalten entsperren.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }, { k: 'pw', type: 'password', env: 'FPT_OPAL_PASSWORD', label: 'Opal-Kennwort' }, { k: 'user', type: 'select', label: 'Benutzer', options: [['Admin1', 'Admin1'], ['User1', 'User1']], def: 'Admin1' }, { k: 'range', type: 'text', label: 'Sperrbereiche', def: 'all' }],
    args: v => ['opal', v.dev, '--unlock', '--user', v.user, '--range', v.range] },
  { id: 'psid', cat: 'crypt', icon: 'trash', danger: 1, title: 'Opal-Werksreset (PSID)', desc: 'Gesperrtes Laufwerk ohne Kennwort: alle Daten werden kryptografisch gelöscht.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'psid', type: 'text', label: 'PSID vom Etikett (32 Zeichen)' }, ...CERT], args: v => ['opal', v.dev, '--psid-revert', v.psid].concat(certArgs(v)) },
  // RAID
  { id: 'lvm', cat: 'raid', icon: 'raid', title: 'LVM-Volumes anzeigen (Synology SHR, QNAP, Linux)', desc: 'Logische Volumes aus allen PVs der Gruppe zusammensetzen. Danach als Quelle „lvm:PV1+PV2#VOLUME“ in jedem Assistenten verwenden (Feld „Datei…“ bzw. eintippen).',
    fields: [{ k: 'pvs', type: 'disks', label: 'Physische Volumes (Partitionen, Images oder raid:…-Angabe)' }], args: v => ['lvm', 'show', ...v.pvs] },
  { id: 'spaces', cat: 'raid', icon: 'raid', title: 'Windows-Speicherplätze anzeigen (Storage Spaces)', desc: 'Pool und virtuelle Datenträger aus allen Platten des Speicherpools zusammensetzen (einfach, Spiegel, Parität). Danach als Quelle „spaces:PLATTE1+PLATTE2#NAME“ in jedem Assistenten verwenden. Nur lesend.',
    fields: [{ k: 'disks', type: 'disks', label: 'Platten des Speicherpools (Laufwerke oder Images)' }], args: v => ['spaces', 'show', ...v.disks] },
  { id: 'rauto', cat: 'raid', icon: 'raid', title: 'RAID/NAS automatisch zusammensetzen', desc: 'Mitglieder anhand ihrer Metadaten (md/Synology/QNAP) gruppieren, Reihenfolge und fehlende Platten bestimmen.', fields: [{ k: 'members', type: 'disks', label: 'Mitglieder (Partitionen/Images)' }], target: 'none', args: v => ['raid', 'auto'].concat(v.members.filter(x => x && x !== 'missing')) },
  { id: 'rdetect', cat: 'raid', icon: 'raid', title: 'RAID-Parameter ermitteln', desc: 'Ebene, Chunk, Layout, Reihenfolge – auch ohne Metadaten und mit fehlender Platte.', fields: [{ k: 'members', type: 'disks', label: 'Mitglieder (Laufwerke oder Images)' }, { k: 'levels', type: 'text', label: 'Nur Ebenen', ph: '5,6', opt: 1 }],
    args: v => { const a = ['raid', 'detect', ...v.members]; if (v.levels) a.push('--levels', v.levels); return a; } },
  { id: 'rimage', cat: 'raid', icon: 'copy', title: 'RAID als Image zusammensetzen', desc: 'Zusammengesetzten Verbund als Image speichern (danach normal retten).', fields: [{ k: 'spec', type: 'text', label: 'RAID-Angabe', ph: 'raid:md:a.img,b.img,c.img  oder  raid:5,64K,ls:a.img,missing,c.img' }, { k: 'dst', type: 'save', label: 'Ziel-Image', def: () => S.info.outDir + S.info.sep + 'raid.img.gz' }], args: v => ['image', 'create', v.spec, v.dst] },
  // Klonen & Images
  // Sichern
  { id: 'bkrun', cat: 'backup', icon: 'archive', title: 'Jetzt sichern', desc: 'Sichert ein Laufwerk in einen Sicherungsordner (z. B. auf einer externen Platte). Jeder Stand ist vollständig, gespeichert werden aber nur Änderungen – die zweite Sicherung braucht meist nur wenige Prozent Platz. Unter Windows im laufenden Betrieb über eine Schattenkopie.',
    fields: [{ k: 'src', type: 'disk', label: 'Was sichern?', allowFile: 1 }, { k: 'dir', type: 'dir', label: 'Sicherungsordner (auf einem ANDEREN Laufwerk)', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') },
      { k: 'note', type: 'text', label: 'Notiz zum Stand', ph: 'z. B. vor Windows-Update', opt: 1 }, { k: 'all', type: 'check', label: 'Auch freien Platz sichern (sonst nur belegte Bereiche bei NTFS, ext, FAT, exFAT)' },
      { k: 'enc', type: 'check', label: 'Verschlüsseln (nur beim ersten Mal wählbar – AES-256)' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort der Sicherung (bei verschlüsselten Sicherungen – ohne Kennwort keine Wiederherstellung!)', opt: 1 },
      { k: 'keep', type: 'number', label: 'Danach aufräumen: Stände der letzten N Tage behalten (leer = alle behalten)', opt: 1 }],
    target: 'none', args: v => { const a = ['backup', 'run', v.src, v.dir]; if (v.note) a.push('--note', v.note); if (v.all) a.push('--all'); if (v.enc) a.push('--encrypt'); if (v.keep) a.push('--keep-daily', String(v.keep), '--keep-weekly', '8', '--keep-monthly', '12'); return a; } },
  { id: 'bkplan', cat: 'backup', icon: 'clock', danger: 1, title: 'Sicherung planen', desc: 'Sichert automatisch nach Zeitplan – als Systemdienst, auch ohne Anmeldung (Windows: Aufgabenplanung, Linux: systemd, macOS: launchd). Alte Stände werden nach der Aufbewahrungsregel entfernt.',
    fields: [{ k: 'name', type: 'text', label: 'Name des Plans', def: 'nacht', ph: 'nur Buchstaben, Ziffern, - und _' }, { k: 'src', type: 'disk', label: 'Was sichern?', allowFile: 1 }, { k: 'dir', type: 'dir', label: 'Sicherungsordner (auf einem ANDEREN Laufwerk)', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') },
      { k: 'every', type: 'select', label: 'Wie oft?', def: 'täglich', options: [['täglich', 'täglich'], ['wöchentlich', 'wöchentlich'], ['stündlich', 'stündlich']] },
      { k: 'at', type: 'text', label: 'Uhrzeit', def: '02:30', ph: 'HH:MM' }, { k: 'day', type: 'select', label: 'Wochentag', def: 'mo', options: [['mo', 'Montag'], ['di', 'Dienstag'], ['mi', 'Mittwoch'], ['do', 'Donnerstag'], ['fr', 'Freitag'], ['sa', 'Samstag'], ['so', 'Sonntag']], show: v => v.every === 'wöchentlich' },
      { k: 'daily', type: 'number', label: 'Tägliche Stände behalten', def: 7 }, { k: 'weekly', type: 'number', label: 'Wöchentliche Stände behalten', def: 4 }, { k: 'monthly', type: 'number', label: 'Monatliche Stände behalten', def: 12 },
      { k: 'enc', type: 'check', label: 'Neuen Sicherungsordner verschlüsseln (Kennwort wird für die geplanten Läufe nur für Administratoren lesbar gespeichert)' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort der Sicherung', opt: 1 },
      { k: 'mail', type: 'text', label: 'Ergebnis per E-Mail an', ph: 'name@firma.at', opt: 1 }, { k: 'smtp', type: 'text', label: 'SMTP-Server', ph: 'smtp.firma.at:587', opt: 1, show: v => !!v.mail },
      { k: 'suser', type: 'text', env: 'FPT_SMTP_USER', label: 'SMTP-Benutzer', opt: 1, show: v => !!v.mail }, { k: 'spass', type: 'password', env: 'FPT_SMTP_PASSWORD', label: 'SMTP-Kennwort', opt: 1, show: v => !!v.mail }],
    target: 'none', args: v => { const a = ['backup', 'schedule', 'add', v.name, v.src, v.dir, '--every', v.every, '--at', v.at, '--day', v.day]; if (v.daily) a.push('--keep-daily', String(v.daily)); if (v.weekly) a.push('--keep-weekly', String(v.weekly)); if (v.monthly) a.push('--keep-monthly', String(v.monthly)); if (v.enc) a.push('--encrypt'); if (v.mail) a.push('--mail-to', v.mail, '--smtp', v.smtp); return a; } },
  { id: 'bkplans', cat: 'backup', icon: 'list', title: 'Geplante Sicherungen', desc: 'Zeigt alle Zeitpläne mit dem letzten Stand – oder entfernt einen Plan (der Sicherungsordner bleibt erhalten).',
    fields: [{ k: 'remove', type: 'text', label: 'Plan entfernen (Name, leer = nur anzeigen)', opt: 1 }],
    target: 'none', args: v => v.remove ? ['backup', 'schedule', 'remove', v.remove] : ['backup', 'schedule', 'list'] },
  { id: 'bklist', cat: 'backup', icon: 'list', title: 'Stände anzeigen', desc: 'Alle Stände eines Sicherungsordners mit Datum, Quelle, Notiz und Platzbedarf.',
    fields: [{ k: 'dir', type: 'dir', label: 'Sicherungsordner', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Sicherungen)', opt: 1 }],
    target: 'none', args: v => ['backup', 'list', v.dir] },
  { id: 'bkfiles', cat: 'backup', icon: 'folder', title: 'Dateien aus Sicherung holen', desc: 'Holt einzelne Dateien und Ordner aus einem Stand – auch solche, die es auf dem Laufwerk längst nicht mehr gibt. Die Sicherung bleibt unverändert.',
    fields: [{ k: 'dir', type: 'dir', label: 'Sicherungsordner', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') }, { k: 'stand', type: 'text', label: 'Stand (Nummer aus „Stände anzeigen“, leer = neuester)', opt: 1 },
      { k: 'out', type: 'dir', label: 'Hierhin kopieren', def: () => S.info.outDir + S.info.sep + 'aus-sicherung' }, { k: 'filter', type: 'text', label: 'Nur passende Dateien', ph: 'z. B. *.docx', opt: 1 },
      { k: 'part', type: 'number', label: 'Nur Partition Nr.', opt: 1 }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Sicherungen)', opt: 1 }],
    target: 'none', args: v => { const a = ['backup', 'files', v.dir + (v.stand ? '@' + v.stand : ''), '--out', v.out]; if (v.filter) a.push('--filter', v.filter); if (v.part) a.push('--part', String(v.part)); return a; } },
  { id: 'bkrestore', cat: 'backup', icon: 'copy', danger: 1, title: 'Laufwerk zurückspielen', desc: 'Spielt einen Stand vollständig auf ein Laufwerk zurück (z. B. nach einem Plattentausch). Freier Platz wird nicht geschrieben; ein etwas kleineres Ziel geht, wenn alles Belegte darauf passt.',
    fields: [{ k: 'dir', type: 'dir', label: 'Sicherungsordner', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') }, { k: 'stand', type: 'text', label: 'Stand (Nummer, leer = neuester)', opt: 1 },
      { k: 'dst', type: 'disk', label: 'Ziel (wird überschrieben)', write: 1, allowFile: 1, save: 1 }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Sicherungen)', opt: 1 }],
    target: 'dst', args: v => ['backup', 'restore', v.dir + (v.stand ? '@' + v.stand : ''), v.dst] },
  { id: 'bkcheck', cat: 'backup', icon: 'check', title: 'Sicherung prüfen', desc: 'Prüft, ob alle Stände vollständig wiederherstellbar sind. Gründlich: jeder Block wird gelesen und gegen seine Prüfsumme geprüft.',
    fields: [{ k: 'dir', type: 'dir', label: 'Sicherungsordner', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') }, { k: 'full', type: 'check', label: 'Gründlich (jeden Block lesen – dauert)', def: true }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Sicherungen)', opt: 1 }],
    target: 'none', args: v => { const a = ['backup', 'check', v.dir]; if (v.full) a.push('--full'); return a; } },
  { id: 'bkprune', cat: 'backup', icon: 'trash', title: 'Alte Stände aufräumen', desc: 'Entfernt alte Stände nach einer Regel (z. B. 7 tägliche, 4 wöchentliche, 12 monatliche) und gibt den Platz frei. Der neueste Stand bleibt immer.',
    fields: [{ k: 'dir', type: 'dir', label: 'Sicherungsordner', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') }, { k: 'daily', type: 'number', label: 'Tägliche Stände behalten', def: 7 }, { k: 'weekly', type: 'number', label: 'Wöchentliche Stände behalten', def: 4 }, { k: 'monthly', type: 'number', label: 'Monatliche Stände behalten', def: 12 },
      { k: 'dry', type: 'check', label: 'Nur anzeigen, was entfernt würde' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Sicherungen)', opt: 1 }],
    target: 'none', args: v => { const a = ['backup', 'prune', v.dir, '--keep-last', '1']; if (v.daily) a.push('--keep-daily', String(v.daily)); if (v.weekly) a.push('--keep-weekly', String(v.weekly)); if (v.monthly) a.push('--keep-monthly', String(v.monthly)); if (v.dry) a.push('--dry-run'); return a; } },
  { id: 'bkexport', cat: 'backup', icon: 'file', title: 'Stand als Image exportieren', desc: 'Macht aus einem Stand eine Image-Datei – z. B. VHDX, um den alten Rechner in Hyper-V oder VirtualBox zu starten.',
    fields: [{ k: 'dir', type: 'dir', label: 'Sicherungsordner', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Sicherung') }, { k: 'stand', type: 'text', label: 'Stand (Nummer, leer = neuester)', opt: 1 },
      { k: 'dst', type: 'save', label: 'Ziel-Datei (.vhdx, .vhd, .img, .img.gz, .E01)', def: () => S.info.outDir + S.info.sep + 'stand.vhdx' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Sicherungen)', opt: 1 }],
    args: v => ['backup', 'export', v.dir + (v.stand ? '@' + v.stand : ''), v.dst] },
  { id: 'clone', cat: 'image', icon: 'copy', danger: 1, title: 'Laufwerk klonen', desc: '1:1-Kopie mit SHA-256-Verifikation. Bricht es ab, geht es beim nächsten Start an derselben Stelle weiter.', fields: [{ k: 'src', type: 'disk', label: 'Quelle', allowFile: 1 }, { k: 'dst', type: 'disk', label: 'Ziel (wird überschrieben)', write: 1, allowFile: 1, save: 1 }, { k: 'skip', type: 'check', label: 'Lesefehler überspringen' }, { k: 'used', type: 'check', label: 'Nur belegte Bereiche (viel schneller; NTFS, ext, FAT, exFAT)', def: true }, { k: 'extend', type: 'check', label: 'Auf größerem Ziel die Hauptpartition ausdehnen (Partitionen dahinter wandern ans Ende)' }],
    target: 'dst', args: v => { const a = ['clone', v.src, v.dst, '--verify']; if (v.skip) a.push('--skip-errors'); if (v.used) a.push('--used-only'); if (v.extend) a.push('--extend'); return a; } },
  { id: 'imgc', cat: 'image', icon: 'file', title: 'Image erstellen / konvertieren', desc: 'Komprimiert (.img.gz), roh (.img), verschlüsselt (.luks) oder als VHD für Windows/Hyper-V.', fields: [{ k: 'src', type: 'disk', label: 'Quelle (auch VHDX, VMDK, QCOW2, E01, Ex01, DMG …)', allowFile: 1 }, { k: 'dst', type: 'save', label: 'Ziel-Datei', def: () => S.info.outDir + S.info.sep + 'sicherung.img.gz' }, { k: 'skip', type: 'check', label: 'Lesefehler überspringen' }, { k: 'used', type: 'check', label: 'Nur belegte Bereiche (viel schneller; NTFS, ext, FAT, exFAT)' }, { k: 'fixed', type: 'check', label: 'VHD mit fester Größe', show: v => /\.vhd$/i.test(v.dst || '') },
      { k: 'enc', type: 'check', label: 'Verschlüsseln (LUKS2, AES-256 – unter Linux auch mit cryptsetup lesbar)', show: v => !/\.(vhd|e01)$/i.test(v.dst || '') },
      { k: 'key', type: 'password', env: 'FPT_KEY', min: 8, again: 1, label: 'Kennwort für das Image (mindestens 8 Zeichen – ohne Kennwort keine Wiederherstellung!)', show: v => v.enc }],
    args: v => { const dst = v.enc ? v.dst.replace(/(\.img)?\.gz$/i, '.luks') : v.dst; const a = ['image', 'create', v.src, dst]; if (v.enc) a.push('--encrypt'); if (v.skip) a.push('--skip-errors'); if (v.fixed) a.push('--fixed'); if (v.used) a.push('--used-only'); return a; } },
  { id: 'e01', cat: 'image', icon: 'shield', title: 'Forensische Sicherung (E01)', desc: 'EnCase-kompatibles Abbild mit Fallangaben, MD5 und SHA-1 – lesbar in EnCase, X-Ways, FTK, Autopsy.',
    fields: [{ k: 'src', type: 'disk', label: 'Beweismittel (Laufwerk oder Image)', allowFile: 1 }, { k: 'dst', type: 'save', label: 'Ziel (.E01, auf einem ANDEREN Laufwerk)', def: () => S.info.outDir + S.info.sep + 'beweis.E01' },
      { k: 'case', type: 'text', label: 'Aktenzeichen / Fallnummer', opt: 1 }, { k: 'evidence', type: 'text', label: 'Beweismittelnummer', opt: 1 }, { k: 'examiner', type: 'text', label: 'Bearbeiter', opt: 1 },
      { k: 'descr', type: 'text', label: 'Beschreibung', ph: 'z. B. USB-Stick, blau, 32 GB', opt: 1 }, { k: 'notes', type: 'text', label: 'Notizen', opt: 1 },
      { k: 'seg', type: 'select', label: 'Segmentgröße', def: '1.4G', options: [['1.4G', '1,4 GiB (Standard)'], ['4G', '4 GiB'], ['640M', '640 MiB (CD)'], ['4000G', 'eine Datei']] },
      { k: 'skip', type: 'check', label: 'Lesefehler überspringen (unlesbare Bereiche werden im Abbild vermerkt)' }, { k: 'wb', type: 'check', label: 'Laufwerk vorher schreibschützen (forensisch)' }],
    args: v => { const a = ['image', 'create', v.src, v.dst, '--segment-size', v.seg]; if (v.wb) a.push('--write-block'); for (const [k, f] of [['case', 'case'], ['evidence', 'evidence'], ['examiner', 'examiner'], ['descr', 'description'], ['notes', 'notes']]) if (v[k]) a.push('--' + f, v[k]); if (v.skip) a.push('--skip-errors'); return a; } },
  { id: 'fneu', cat: 'case', icon: 'shield', title: 'Fallakte anlegen', desc: 'Ordner mit fälschungssicherem Protokoll (Hash-Kette) – danach werden alle Aufträge darin vermerkt.',
    fields: [{ k: 'dir', type: 'dir', label: 'Ordner der Fallakte', def: () => casesDir() + S.info.sep + 'Fall-' + new Date().toISOString().slice(0, 10) },
      { k: 'az', type: 'text', label: 'Aktenzeichen / Fallnummer' }, { k: 'titel', type: 'text', label: 'Titel', opt: 1 }, { k: 'bearb', type: 'text', label: 'Bearbeiter', opt: 1 },
      { k: 'org', type: 'text', label: 'Organisation', opt: 1 }, { k: 'beschr', type: 'text', label: 'Beschreibung', opt: 1 }],
    args: v => { const a = ['fall', 'neu', v.dir, '--az', v.az]; for (const [k, f] of [['titel', 'titel'], ['bearb', 'bearbeiter'], ['org', 'org'], ['beschr', 'beschreibung']]) if (v[k]) a.push('--' + f, v[k]); return a; },
    after: v => setCase(v.dir) },
  { id: 'foffen', cat: 'case', icon: 'folder', title: 'Fallakte öffnen', desc: 'Vorhandene Fallakte prüfen und aktivieren.', fields: [{ k: 'dir', type: 'dir', label: 'Ordner der Fallakte', def: () => casesDir() }],
    args: v => ['fall', 'zeigen', v.dir], after: v => setCase(v.dir) },
  { id: 'fbeweis', cat: 'case', icon: 'file', title: 'Beweismittel erfassen', desc: 'Nummer, Beschreibung, Seriennummer, Zustand.', needCase: 1,
    fields: [CASE_FIELD, { k: 'nr', type: 'text', label: 'Beweismittelnummer', ph: 'B-01' }, { k: 'beschr', type: 'text', label: 'Beschreibung', ph: 'USB-Stick, blau, 32 GB' },
      { k: 'sn', type: 'text', label: 'Seriennummer', opt: 1 }, { k: 'zust', type: 'text', label: 'Zustand', ph: 'versiegelt, unbeschädigt', opt: 1 }],
    args: v => { const a = ['fall', 'beweis', v.fall, '--nr', v.nr, '--beschreibung', v.beschr]; if (v.sn) a.push('--seriennr', v.sn); if (v.zust) a.push('--zustand', v.zust); return a; }, after: v => setCase(v.fall) },
  { id: 'fuebergabe', cat: 'case', icon: 'copy', title: 'Übergabe protokollieren', desc: 'Wer hat das Beweismittel wann an wen gegeben (Chain of Custody).', needCase: 1,
    fields: [CASE_FIELD, { k: 'nr', type: 'text', label: 'Beweismittelnummer', ph: 'B-01' }, { k: 'von', type: 'text', label: 'Übergeben von' }, { k: 'an', type: 'text', label: 'Übergeben an' },
      { k: 'grund', type: 'text', label: 'Anlass', opt: 1 }, { k: 'zust', type: 'text', label: 'Zustand', opt: 1 }],
    args: v => { const a = ['fall', 'uebergabe', v.fall, '--nr', v.nr, '--von', v.von, '--an', v.an]; if (v.grund) a.push('--grund', v.grund); if (v.zust) a.push('--zustand', v.zust); return a; }, after: v => setCase(v.fall) },
  { id: 'fnotiz', cat: 'case', icon: 'file', title: 'Vermerk', desc: 'Freier Eintrag ins Protokoll.', needCase: 1, fields: [CASE_FIELD, { k: 'text', type: 'text', label: 'Text' }], args: v => ['fall', 'notiz', v.fall, v.text], after: v => setCase(v.fall) },
  { id: 'fbericht', cat: 'case', icon: 'cert', title: 'Prüfen und Bericht', desc: 'Hash-Kette prüfen und druckbaren Bericht (bericht.html) erzeugen.', needCase: 1, fields: [CASE_FIELD], args: v => ['fall', 'bericht', v.fall], after: v => setCase(v.fall) },
  { id: 'ftl', cat: 'case', icon: 'list', title: 'Zeitachse erstellen', desc: 'Alle Zeitstempel (geändert, Zugriff, Metadaten, erstellt) als CSV und Bodyfile für mactime/Autopsy/Plaso.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk, Partition oder Image', allowFile: 1 }, { k: 'out', type: 'dir', label: 'Zielordner', def: () => S.info.outDir + S.info.sep + 'zeitachse' },
      { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei FileVault/BitLocker/LUKS)', opt: 1 }],
    args: v => ['undelete', v.dev, '--all', '--bodyfile', v.out + S.info.sep + 'bodyfile.txt', '--timeline', v.out + S.info.sep + 'zeitachse.csv', '--timeline-html', v.out + S.info.sep + 'zeitachse.html'] },
  { id: 'fende', cat: 'case', icon: 'lock', danger: 1, title: 'Fallakte abschließen', desc: 'Letzter Eintrag und digitale Signatur – danach unveränderlich.', needCase: 1, fields: [CASE_FIELD], target: 'fall',
    args: v => ['fall', 'abschliessen', v.fall], after: v => { if (v.fall === S.fall) setCase(''); } },
  { id: 'imgr', cat: 'image', icon: 'copy', danger: 1, title: 'Image zurückspielen', desc: 'Image auf ein Laufwerk schreiben, mit Verifikation.', fields: [{ k: 'file', type: 'file', label: 'Image-Datei' }, { k: 'dev', type: 'disk', label: 'Ziel-Laufwerk', write: 1 }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Images)', opt: 1 }], args: v => ['image', 'restore', v.file, v.dev, '--verify'] },
  { id: 'wblock', cat: 'image', icon: 'shield', title: 'Schreibschutz', desc: 'Laufwerk per Software schreibschützen, bevor es untersucht oder gesichert wird (Linux, Windows) – ersetzt keinen Hardware-Writeblocker. fpt prüft, dass der Schutz wirkt, und schreibt beim Aufheben ein signiertes Protokoll, ob das Laufwerk unverändert blieb.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }, { k: 'mode', type: 'select', label: 'Aktion', def: 'on', options: [['on', 'Schreibschutz setzen'], ['off', 'Schreibschutz aufheben (signiertes Protokoll: unverändert?)'], ['status', 'Status anzeigen']] },
      { k: 'full', type: 'check', label: 'Fingerabdruck über das ganze Laufwerk (statt 16 Stichproben – dauert, gilt auch beim Aufheben)', show: v => v.mode === 'on' }],
    args: v => { const a = ['writeblock', v.dev]; if (v.mode === 'off') a.push('--off'); if (v.mode === 'status') a.push('--status'); if (v.mode === 'on' && v.full) a.push('--full'); return a; } },
  { id: 'imgv', cat: 'image', icon: 'check', title: 'Image prüfen', desc: 'Prüfsumme gegen die Metadaten bzw. die im E01 gespeicherten Hashwerte kontrollieren.', fields: [{ k: 'file', type: 'file', label: 'Image-Datei' }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort (nur bei verschlüsselten Images)', opt: 1 }], args: v => ['image', 'verify', v.file] },
  // Partitionen
  { id: 'pedit', cat: 'part', icon: 'pie', danger: 1, umbau: 1, title: 'Partitionen bearbeiten', desc: 'Partitionen verschieben, verkleinern und vergrößern – samt Dateisystem (NTFS, ext2/3/4, btrfs, XFS nur größer, Swap). Balken ziehen oder Werte eingeben; fpt zeigt vorher jeden Schritt. Mit Journal: ein Stromausfall lässt sich fortsetzen. Vorher sichern!',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1, allowFile: 1 }, { k: 'wants', type: 'parted', label: 'Änderungen' }, ...journalFields()],
    args: v => ['part', 'umbau', v.dev, ...(v.wants || []), ...journalArgs(v)] },
  { id: 'pextend', cat: 'part', icon: 'pie', danger: 1, umbau: 1, title: 'C: vergrößern', desc: 'Die Hauptpartition (z. B. Windows C:) bis ans Ende ausdehnen. Partitionen dahinter – etwa die Windows-Wiederherstellung – wandern dafür ans Ende des Laufwerks. Typisch nach dem Klonen auf eine größere Platte.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1, allowFile: 1 }, { k: 'nr', type: 'number', label: 'Partitionsnummer', opt: 1, help: 'Leer lassen: fpt nimmt die größte Partition, die wachsen kann.' }, ...journalFields()],
    args: v => { const a = ['part', 'ausdehnen', v.dev]; if (v.nr !== '' && v.nr != null) a.push(String(v.nr)); return a.concat(journalArgs(v)); } },
  { id: 'pspace', cat: 'part', icon: 'pie', danger: 1, umbau: 1, title: 'Platz für Linux schaffen', desc: 'Eine Partition (z. B. Windows) verkleinern, sodass am Ende des Laufwerks freier Platz für ein weiteres System entsteht. Partitionen dahinter rücken nach.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1, allowFile: 1 }, { k: 'size', type: 'text', label: 'Freier Platz', ph: 'z. B. 50G' }, { k: 'nr', type: 'number', label: 'Partitionsnummer', opt: 1, help: 'Leer lassen: fpt nimmt die größte Partition, die schrumpfen kann.' }, ...journalFields()],
    args: v => { const a = ['part', 'platz', v.dev, v.size]; if (v.nr !== '' && v.nr != null) a.push(String(v.nr)); return a.concat(journalArgs(v)); } },
  { id: 'pshrink', cat: 'part', icon: 'pie', danger: 1, umbau: 1, title: 'Partition verkleinern', desc: 'Dateisystem und Partition verkleinern (NTFS, ext2/3/4, btrfs, Swap) – etwa als Vorstufe zum Klonen auf eine kleinere SSD. Vorher sichern!',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1, allowFile: 1 }, { k: 'nr', type: 'number', label: 'Partitionsnummer' }, { k: 'size', type: 'text', label: 'Neue Größe', ph: 'z. B. 200G' }, ...journalFields()],
    args: v => ['part', 'shrink', v.dev, String(v.nr), v.size, ...journalArgs(v)] },
  { id: 'presume', cat: 'part', icon: 'refresh', title: 'Unterbrochenen Umbau fortsetzen', desc: 'Nach Abbruch oder Stromausfall: am selben Rechner dort weitermachen, wo fpt aufgehört hat. Die Partitionen bis dahin nicht benutzen.', ask: () => 'fpt macht beim Umbau dort weiter, wo es aufgehört hat. Bitte den Rechner eingeschaltet lassen und das Laufwerk nicht abstecken.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1, allowFile: 1 }, journalFields()[0]],
    args: v => ['part', 'umbau', v.dev, '--resume', ...journalArgs(v)] },
  { id: 'bootrepair', cat: 'part', icon: 'refresh', title: 'Windows-Startreparatur', desc: 'EFI-Bootdateien wiederherstellen (z. B. nach Klonen oder MBR→GPT). Zuerst nur prüfen, dann mit „anwenden“.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'apply', type: 'check', label: 'Tatsächlich anwenden (Linux, root)' }],
    args: v => { const a = ['bootrepair', v.dev]; if (v.apply) a.push('--apply'); return a; } },
    { id: 'ptab', cat: 'part', icon: 'pie', danger: 1, title: 'Neue Partitionstabelle', desc: 'GPT oder MBR – vorhandene Partitionen gehen verloren.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'kind', type: 'select', label: 'Typ', options: [['gpt', 'GPT (empfohlen)'], ['mbr', 'MBR (alt, max. 2 TB)']], def: 'gpt' }], args: v => ['part', 'create-table', v.dev, v.kind] },
  { id: 'padd', cat: 'part', icon: 'pie', title: 'Partition anlegen', desc: 'Im freien Bereich, optional gleich formatieren.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'size', type: 'text', label: 'Größe (leer = gesamter freier Platz)', ph: '100G', opt: 1 },
    { k: 'fs', type: 'select', label: 'Dateisystem', def: '', options: [['', 'nicht formatieren'], ['fat32', 'FAT32'], ['exfat', 'exFAT'], ['ntfs', 'NTFS'], ['ext4', 'ext4'], ['xfs', 'XFS'], ['btrfs', 'btrfs']] }, { k: 'name', type: 'text', label: 'Name', opt: 1 }],
    args: v => { const a = ['part', 'add', v.dev]; if (v.size) a.push('--size', v.size); if (v.fs) a.push('--format', v.fs); if (v.name) a.push('--name', v.name, '--label', v.name); return a; } },
  { id: 'pconv', cat: 'part', icon: 'refresh', danger: 1, title: 'MBR ↔ GPT umwandeln', desc: 'Tabellenart wechseln, ohne Daten zu verlieren (z. B. GPT für Windows 11/UEFI). Vorher wird die alte Tabelle gesichert.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'to', type: 'select', label: 'Umwandeln in', options: [['gpt', 'GPT (UEFI, über 2 TB)'], ['mbr', 'MBR (BIOS, ältere Systeme)']], def: 'gpt' },
      { k: 'dry', type: 'check', label: 'Nur prüfen (nichts schreiben)', def: true }],
    danger: v => !v.dry, args: v => ['part', 'convert', v.dev, v.to].concat(v.dry ? ['--dry-run'] : []) },
  { id: 'pdel', cat: 'part', icon: 'trash', danger: 1, title: 'Partition löschen', desc: 'Entfernt eine Partition aus der Tabelle. Die Daten darin sind danach nicht mehr erreichbar (mit „Verlorene Partitionen suchen“ oft wiederherstellbar).', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'n', type: 'number', label: 'Partitionsnummer', def: 1 }], args: v => ['part', 'delete', v.dev, String(v.n)] },
  { id: 'pfmt', cat: 'part', icon: 'refresh', danger: 1, title: 'Partition formatieren', desc: 'Legt auf einer Partition ein neues, leeres Dateisystem an (FAT32 ohne Zusatzwerkzeuge; NTFS, exFAT, ext4 mit den Werkzeugen des Systems).', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'n', type: 'number', label: 'Partitionsnummer', def: 1 }, { k: 'fs', type: 'select', label: 'Dateisystem', options: [['fat32', 'FAT32'], ['exfat', 'exFAT'], ['ntfs', 'NTFS'], ['ext4', 'ext4'], ['xfs', 'XFS'], ['btrfs', 'btrfs']], def: 'exfat' }, { k: 'label', type: 'text', label: 'Name', opt: 1 }],
    args: v => { const a = ['part', 'format', v.dev, String(v.n), '--fs', v.fs]; if (v.label) a.push('--label', v.label); return a; } },
  { id: 'pbak', cat: 'part', icon: 'file', title: 'Partitionstabelle sichern', desc: 'Speichert die Partitionstabelle als Datei – vor jeder Änderung empfehlenswert.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }, { k: 'file', type: 'save', label: 'Datei', def: () => S.info.outDir + S.info.sep + 'partitionstabelle.json' }], args: v => ['part', 'backup', v.dev, v.file] },
  { id: 'prest', cat: 'part', icon: 'refresh', danger: 1, title: 'Partitionstabelle wiederherstellen', desc: 'Schreibt eine zuvor gesicherte Partitionstabelle zurück auf das Laufwerk.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'file', type: 'file', label: 'Sicherung (.json)' }], args: v => ['part', 'restore', v.dev, v.file] },
  // USB & Start
  { id: 'usblive', cat: 'usb', icon: 'boot', danger: 1, title: 'fpt-Live-Stick erstellen', desc: 'Bootfähiger USB-Stick, der jeden PC direkt in fpt startet – auch ohne Betriebssystem. Damit lassen sich das eingebaute Systemlaufwerk sicher löschen, Daten retten oder verschlüsselte Platten öffnen. Einfach den Stick wählen – liegt keine fpt-live.iso bereit, lädt fpt sie selbst (ca. 65 MB) und prüft die Prüfsumme.',
    fields: [{ k: 'iso', type: 'file', label: 'fpt-live.iso', ext: ['.iso'], opt: 1, def: () => S.info.liveIso || '', help: () => S.info.liveIso ? 'Automatisch gefunden – kann geändert werden.' : 'Leer lassen: fpt lädt die passende fpt-live.iso beim Start selbst herunter (ca. 65 MB, Prüfsumme wird geprüft). Ohne Internet: eine fertige ISO auswählen.' },
      { k: 'dev', type: 'disk', label: 'USB-Stick (alle Daten gehen verloren)', write: 1, removable: 1 }], target: 'dev', args: v => v.iso ? ['usb', 'live', v.dev, '--iso', v.iso] : ['usb', 'live', v.dev] },
  { id: 'usbupdate', cat: 'usb', icon: 'refresh', danger: 1, title: 'fpt-Live-Stick aktualisieren', desc: 'Bringt einen vorhandenen fpt-Live-Stick auf die neueste Version, ohne ihn neu zu erstellen: fpt lädt die aktuelle fpt-live.iso (Prüfsumme wird geprüft), schreibt nur die geänderten Bereiche und liest zur Kontrolle alles zurück. Andere Sticks werden nicht angetastet. Geht auch im Live-System selbst – die neue Version gilt dann ab dem nächsten Start.',
    fields: [{ k: 'dev', type: 'disk', label: 'fpt-Live-Stick', write: 1, removable: 1, def: () => (S.disks.find(d => d.fptLive) || {}).path || '', help: v => { const d = S.disks.find(d => d.path === v.dev); return d && d.fptLive ? tr('Erkannt: fpt-Live-Stick, Version') + ' ' + (d.fptLive === '?' ? tr('älter (vor 2.7.2)') : d.fptLive) : S.disks.some(d => d.fptLive) ? '' : tr('Kein fpt-Live-Stick erkannt – Stick anstecken und Laufwerke neu einlesen.'); } },
      { k: 'iso', type: 'file', label: 'fpt-live.iso', ext: ['.iso'], opt: 1, help: () => 'Leer lassen: fpt lädt die neueste fpt-live.iso selbst (Prüfsumme wird geprüft). Ohne Internet: eine fertige ISO auswählen.' }],
    target: 'dev', args: v => v.iso ? ['usb', 'update', v.dev, '--iso', v.iso] : ['usb', 'update', v.dev] },
  { id: 'usblinux', cat: 'usb', icon: 'boot', danger: 1, title: 'Linux-Stick erstellen', desc: 'Installations- oder Live-Stick für Ubuntu, Debian, Linux Mint, Fedora, openSUSE, Arch, Alpine, Kali – für PCs und für ARM (Raspberry Pi, ARM-Laptops). fpt sucht die aktuelle Version auf der offiziellen Seite, lädt sie, prüft die Prüfsumme, entpackt beim Schreiben, entfernt alte Partitionsreste und liest zur Kontrolle alles zurück.',
    fields: [{ k: 'distro', type: 'select', label: 'System', def: 'ubuntu', options: () => (S.info.linux || []).map(e => [e.id, ({ amd64: 'PC', arm64: 'ARM 64', armhf: 'ARM 32' })[e.arch] + ' · ' + tr(e.name) + ' – ' + tr(e.note)]) },
      { k: 'file', type: 'file', label: 'Oder eigene Datei statt Download', ext: ['.iso', '.img', '.xz', '.gz', '.zst', '.bz2', '.tar', '.tgz', '.raw'], opt: 1, help: () => 'Leer lassen: fpt lädt das gewählte System selbst. Eigene Datei: .iso, .img, auch gepackt (.img.xz, .gz, .zst, .bz2) oder .tar.gz.' },
      { k: 'dev', type: 'disk', label: 'USB-Stick oder SD-Karte (alle Daten gehen verloren)', write: 1, removable: 1 },
      { k: 'keep', type: 'check', label: 'Geladenes Abbild für weitere Sticks behalten', def: false }],
    target: 'dev', args: v => v.file ? ['usb', 'linux', v.file, v.dev] : ['usb', 'linux', v.distro, v.dev].concat(v.keep ? ['--behalten'] : []) },
  { id: 'usbreset', cat: 'usb', icon: 'refresh', danger: 1, title: 'Stick wieder normal nutzbar machen', desc: 'Nach einem Linux- oder Installationsstick zeigt Windows oft nur eine winzige Partition oder will den Stick nicht formatieren. Das löscht alle alten Reste (auch am Stick-Ende) und legt eine FAT32-Partition über den ganzen Stick an – lesbar unter Windows, macOS, Linux, am Fernseher und im Auto.',
    fields: [{ k: 'dev', type: 'disk', label: 'USB-Stick (alle Daten gehen verloren)', write: 1, removable: 1 }, { k: 'label', type: 'text', label: 'Name', def: 'USB-STICK' }],
    target: 'dev', args: v => ['usb', 'reset', v.dev, '--label', v.label] },
  { id: 'usbwin', cat: 'usb', icon: 'boot', danger: 1, title: 'Windows-Installationsstick', desc: 'Aus einem Windows-ISO: UEFI (Secure Boot) und BIOS, große install.wim wird geteilt.', fields: [{ k: 'iso', type: 'file', label: 'Windows-ISO', ext: ['.iso'] }, { k: 'dev', type: 'disk', label: 'USB-Stick', write: 1, removable: 1 }], target: 'dev', args: v => ['usb', 'windows', v.iso, v.dev] },
  { id: 'usbw', cat: 'usb', icon: 'usb', danger: 1, title: 'ISO/Image auf Stick schreiben', desc: 'Beliebiges ISO/Abbild 1:1 – auch gepackt (.img.xz, .gz, .zst, .bz2), mit Verifikation.', fields: [{ k: 'iso', type: 'file', label: 'ISO/IMG-Datei', ext: ['.iso', '.img', '.gz', '.xz', '.zst', '.bz2', '.raw'] }, { k: 'dev', type: 'disk', label: 'USB-Stick', write: 1, removable: 1 }], target: 'dev', args: v => ['usb', 'write', v.iso, v.dev] },
  { id: 'usbmb', cat: 'usb', icon: 'boot', danger: 1, title: 'Multiboot-Stick', desc: 'Viele ISOs auf einem Stick, Menü automatisch (BIOS, UEFI, Secure Boot).', fields: [{ k: 'dev', type: 'disk', label: 'USB-Stick', write: 1, removable: 1 }, { k: 'isos', type: 'files', label: 'ISO-Dateien gleich mitkopieren', ext: ['.iso'], opt: 1 }, { k: 'label', type: 'text', label: 'Name', def: 'FPT-BOOT' }],
    args: v => { const a = ['usb', 'multiboot', v.dev, '--label', v.label]; if (v.isos && v.isos.length) a.push('--iso', v.isos.join(',')); if (S.info.assets) a.push('--assets', S.info.assets); return a; } },
  { id: 'usbkit', cat: 'usb', icon: 'usb', danger: 1, title: 'fpt-Werkzeugstick', desc: 'Stick formatieren und fpt für alle Systeme draufkopieren.', fields: [{ k: 'dev', type: 'disk', label: 'USB-Stick', write: 1, removable: 1 }], args: v => ['usb', 'kit', v.dev] },
  // Diagnose
  { id: 'monitor', cat: 'diag', icon: 'pulse', title: 'Dauerüberwachung', desc: 'Temperatur, defekte Sektoren und Zustand fortlaufend überwachen, mit Verlauf und Warnung. Läuft bis „Abbrechen“.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk (leer = alle)', opt: 1 }, { k: 'interval', type: 'number', label: 'Messabstand (Sekunden)', def: 60 }, { k: 'maxtemp', type: 'number', label: 'Warnung ab Temperatur (°C)', def: 55 }],
    target: 'none', args: v => { const a = ['monitor']; if (v.dev) a.push(v.dev); a.push('--interval', String(v.interval), '--max-temp', String(v.maxtemp)); return a; } },
    { id: 'smart', cat: 'diag', icon: 'pulse', title: 'Gesundheit / SMART', desc: 'Zustand, Werte, Selbsttest starten.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }, { k: 'test', type: 'select', label: 'Selbsttest', def: '', options: [['', 'keiner – nur anzeigen'], ['short', 'kurz (ca. 2 min)'], ['long', 'lang (Stunden)'], ['abort', 'laufenden Test abbrechen']] }],
    args: v => v.test ? ['smart', v.dev, '--test', v.test] : ['smart', v.dev, '--log'] },
  { id: 'surface', cat: 'diag', icon: 'search', title: 'Oberflächentest', desc: 'Latenzen, defekte Bereiche, Auffrischen.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }, { k: 'mode', type: 'select', label: 'Modus', def: 'read', options: [['read', 'Lesen (sicher)'], ['verify', 'Verify (Firmware)'], ['refresh', 'Auffrischen (liest und schreibt gleiche Daten)'], ['remap', 'Defekte Sektoren neu zuweisen lassen'], ['write', 'Schreibtest (LÖSCHT ALLES)']] }, { k: 'direct', type: 'check', label: 'Direktmodus (ATA/NVMe)' }],
    danger: v => ['write', 'refresh', 'remap'].includes(v.mode), args: v => { const a = ['surface', v.dev, '--mode', v.mode]; if (v.direct) a.push('--direct'); return a; } },
  { id: 'bench', cat: 'diag', icon: 'pulse', title: 'Geschwindigkeit messen', desc: 'Sequentiell, 4K zufällig, IOPS, Zugriffszeit.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk oder Ordner', allowDir: 1 }], args: v => ['bench', v.dev] },
  { id: 'bootsec', cat: 'diag', icon: 'shield', title: 'Boot- & Firmware-Sicherheit', desc: 'Secure-Boot-Status und Firmware-Version dieses Rechners anzeigen; die EFI-Partition eines Datenträgers auf auffällige Bootloader (mögliche UEFI-Bootkits) prüfen; und die Tasten je Hersteller, um einen Laptop vom fpt-Stick zu booten.', fields: [{ k: 'dev', type: 'disk', label: 'Datenträger für die EFI-Prüfung (optional)', allowFile: 1, opt: 1 }, { k: 'keys', type: 'check', label: 'Nur die Boot-Tastentabelle zeigen', def: false }], args: v => v.keys ? ['bootsec', '--keys'] : (v.dev ? ['bootsec', v.dev] : ['bootsec']) },
  { id: 'hwtest', cat: 'diag', icon: 'chip', danger: v => !!v.destr, title: 'Hardware-Prüfung (Protokoll)', desc: 'Alle Laufwerksfunktionen testen und Prüfprotokoll schreiben – hilft, fpt auf weiterer Hardware zu bestätigen.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'destr', type: 'check', label: 'Auch schreibende Tests (LÖSCHT das Laufwerk: Schreiben, HPA, Hardware-Löschung)', def: false },
      { k: 'all', type: 'check', label: 'Mit schreibenden Tests: jedes Hardware-Löschverfahren prüfen', def: false }, { k: 'out', type: 'dir', label: 'Ordner für das Protokoll', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Hardwaretest') }],
    args: v => { const a = ['hwtest', v.dev, '--out', v.out]; if (v.destr) a.push('--destructive'); if (v.destr && v.all) a.push('--all-methods'); return a; } },
  { id: 'hwsubmit', cat: 'diag', icon: 'upload', title: 'Hardware-Bericht einreichen', desc: 'Zeigt den Bericht einer Hardware-Prüfung (Seriennummer gekürzt, keine Dateiinhalte) und öffnet ihn fertig ausgefüllt auf GitHub – dort nur noch absenden. Dafür braucht man ein kostenloses GitHub-Konto.',
    fields: [{ k: 'out', type: 'dir', label: 'Ordner mit den Prüfprotokollen (das neueste wird genommen)', def: () => S.info.outDir.replace(/fpt-Rettung$/, 'fpt-Hardwaretest') }],
    target: 'none', args: v => ['hwtest', 'submit', '--out', v.out] },
  { id: 'fake', cat: 'diag', icon: 'usb', title: 'Fälschungstest USB/SD', desc: 'Echte Kapazität prüfen (schnell und datenerhaltend).', fields: [{ k: 'dev', type: 'disk', label: 'Stick/Karte', removable: 1 }], args: v => ['fakecheck', v.dev] },
  { id: 'inventory', cat: 'diag', icon: 'chip', title: 'Rechner-Inventar', desc: 'Hersteller, Modell, Seriennummer, Prozessor, Arbeitsspeicher und Akku-Zustand dieses Rechners.', fields: [], args: () => ['inventory'] },
  { id: 'info', cat: 'diag', icon: 'info', title: 'Laufwerksdetails', desc: 'Identify, HPA/DCO, Löschfähigkeiten, Partitionen.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', allowFile: 1 }], args: v => ['info', v.dev] },
  { id: 'os', cat: 'diag', icon: 'info', title: 'Welches Betriebssystem ist drauf?', desc: 'Erkennt je Partition Windows, Linux, macOS und Android – mit Version, Edition, Rechnername und Startpartition. Nur lesend.',
    fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk oder Image', allowFile: 1 }, { k: 'key', type: 'password', env: 'FPT_KEY', label: 'Kennwort für verschlüsselte Partitionen (optional)', opt: 1 }], args: v => ['os', v.dev] },
  // Netzwerk
  { id: 'serve', cat: 'net', icon: 'net', title: 'Laufwerke im Netz freigeben', desc: 'Nur lesend, TLS-verschlüsselt – Rettung von einem anderen Rechner. Läuft bis „Abbrechen“.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk (leer = alle)', opt: 1 }, { k: 'listen', type: 'text', label: 'Adresse:Port', def: ':7777' }],
    args: v => v.dev ? ['serve', v.dev, '--listen', v.listen] : ['serve', '--all', '--listen', v.listen] },
  { id: 'remote', cat: 'net', icon: 'net', title: 'Entferntes Laufwerk sichern', desc: 'Freigabe eines anderen Rechners als Image retten.', fields: [{ k: 'url', type: 'text', label: 'Adresse aus „fpt serve“', ph: 'fpt://192.168.1.20:7777/0?fp=…' }, { k: 'tok', type: 'password', env: 'FPT_TOKEN', label: 'Zugangsschlüssel (Token)', opt: 1 }, { k: 'dst', type: 'save', label: 'Ziel-Image', def: () => S.info.outDir + S.info.sep + 'netz-sicherung.img' }, { k: 'map', type: 'save', label: 'Mapdatei', opt: 1 }],
    args: v => ['rescue', v.url, v.dst, ...(v.map ? ['--map=' + v.map] : [])] },
  // Hersteller
  { id: 'vendor', cat: 'vendor', icon: 'chip', title: 'Hersteller & Firmware', desc: 'Firmware-Stand, Slots, passende Hersteller-Werkzeuge.', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk' }], args: v => ['vendor', v.dev] },
  { id: 'fw', cat: 'vendor', icon: 'chip', danger: 1, title: 'Firmware-Update', desc: 'Nur mit offiziellem Image des Herstellers!', fields: [{ k: 'dev', type: 'disk', label: 'Laufwerk', write: 1 }, { k: 'file', type: 'file', label: 'Firmware-Datei' }, { k: 'act', type: 'check', label: 'Sofort aktivieren' }], args: v => { const a = ['firmware', v.dev, '--file', v.file]; if (v.act) a.push('--activate'); return a; } },
];

// Snapshot-Ketten: Liegt die Basis einer differenziellen Image-Datei (VHD/VHDX/VMDK/QCOW2/VDI) in einem
// anderen Ordner, kann sie hier ausdrücklich angegeben werden (wird als FPT_BASIS übergeben, nur lesend).
const CHILD_IMG = /\.(a?vhdx?|vmdk|qcow2?|vdi)$/i;
for (const t of TASKS) {
  if (t.fields.some(f => f.k === 'basis')) continue;
  const src = t.fields.find(f => f.type === 'disk' && f.allowFile && !f.write) || t.fields.find(f => f.type === 'file' && /^Image-Datei/.test(f.label));
  if (!src) continue;
  t.fields.splice(t.fields.indexOf(src) + 1, 0, { k: 'basis', type: 'file', env: 'FPT_BASIS', opt: 1, label: 'Basisdatei der Snapshot-Kette (nur nötig, wenn sie in einem anderen Ordner liegt)', show: v => CHILD_IMG.test(v[src.k] || '') && !(t.cat === 'crypt' && /\.vhd$/i.test(v[src.k])) });
}

// ---------- Navigation ----------
function navHTML() {
  let cur = location.hash || '#/';
  // Assistent → seine Kategorie markieren (Seitenleiste, Tabs, Titel)
  const tm = cur.match(/^#\/task\/([^?/]+)/);
  if (tm) { const tk = TASKS.find(x => x.id === tm[1]); if (tk) cur = '#/cat/' + tk.cat; }
  const running = S.jobs.filter(j => !j.done).length;
  const a = (h, icon, t, extra = '') => `<a href="${h}" ${(cur === h || (h !== '#/' && cur.startsWith(h))) ? 'class="on" aria-current="page"' : ''}>${ic(icon)}<span>${t}</span>${extra}</a>`;
  let h = a('#/', 'home', 'Übersicht') + '<h6>Aufgaben</h6>';
  for (const [id, t, icon] of CATS) h += a('#/cat/' + id, icon, t);
  h += '<h6>Verlauf</h6>' + a('#/jobs', 'list', 'Aufträge', running ? `<span class="badge">${running}</span>` : '') + a('#/certs', 'cert', 'Zertifikate') + a('#/about', 'info', 'Info & Hilfe');
  setHTML($('#nav'), h);
  // Handy: Tabs unten (häufigste Ziele) und Seitentitel oben
  const t = (hr, icon, label, extra = '') => `<a href="${hr}" ${(cur === hr || (hr !== '#/' && cur.startsWith(hr))) ? 'class="on" aria-current="page"' : ''}>${ic(icon, 24)}<span>${label}</span>${extra}</a>`;
  setHTML($('#tabbar'), t('#/', 'home', 'Übersicht') + t('#/cat/wipe', 'trash', 'Löschen') + t('#/cat/rescue', 'life', 'Retten')
    + t('#/jobs', 'list', 'Aufträge', running ? `<span class="badge">${running}</span>` : '') + `<button id="moreBtn" type="button" data-click="more">${ic('menu', 24)}<span>Mehr</span></button>`);
  const on = $('#nav a.on span');
  $('#topTitle').textContent = on && cur !== '#/' ? on.textContent : cur.startsWith('#/disk/') ? 'Laufwerk' : cur.startsWith('#/job/') ? 'Auftrag' : 'Festplatten-Toolkit';
}
function drawer(open) {
  document.body.classList.toggle('drawer', open);
  $('#menuBtn').setAttribute('aria-expanded', String(open));
  if (open) { const a = $('#nav a.on') || $('#nav a'); if (a) a.focus({ preventScroll: true }); }
}

// Jede Navigation zählt hoch. Seiten, die nachladen, prüfen danach, ob sie noch gezeigt werden –
// sonst überschriebe eine langsame Seite die inzwischen geöffnete (z. B. Übersicht über einem Assistenten,
// SMART-Werte von Laufwerk A im Kasten von Laufwerk B).
let routeGen = 0, routed = false;
const stillShown = g => g === routeGen;
async function route() {
  const g = ++routeGen, from = document.activeElement;
  if (shownJob) { shownJob.close(); shownJob = null; }
  S.pageDisk = null;
  navHTML();
  const h = location.hash || '#/';
  const v = $('#view');
  const [p] = h.slice(2).split('?');
  const parts = p.split('/');
  try {
    if (!p) await viewDashboard(v);
    else if (parts[0] === 'disk') await viewDisk(v, decodeURIComponent(parts.slice(1).join('/')));
    else if (parts[0] === 'cat') viewCategory(v, parts[1]);
    else if (parts[0] === 'task') viewTask(v, parts[1], qs(h));
    else if (parts[0] === 'jobs') viewJobs(v);
    else if (parts[0] === 'job') await viewJob(v, parts[1]);
    else if (parts[0] === 'certs') await viewCerts(v);
    else if (parts[0] === 'about') viewAbout(v);
    else v.innerHTML = '<div class="empty">Seite nicht gefunden</div>';
  } catch (e) { if (stillShown(g)) v.innerHTML = `<h1>Fehler</h1><div class="badbox">Fehler: ${esc(e.message)}</div>`; }
  if (stillShown(g)) { pageShown(routed && [from, document.body].includes(document.activeElement)); routed = true; }
}

// ---------- Übersicht ----------
function partBar(size, parts, big) {
  if (!parts || !parts.length || !size) return `<div class="pbar ${big ? 'big' : ''}"></div>`;
  let h = '', pos = 0;
  const sorted = parts.slice().sort((a, b) => a.start - b.start);
  for (const p of sorted) {
    if (p.start > pos + size * 0.002) h += `<div style="width:${(p.start - pos) / size * 100}%;background:transparent" title="frei: ${sz(p.start - pos)}"></div>`;
    const lbl = big ? `<b>${esc(p.label || p.name || ('#' + p.index))}</b><span>${esc(p.fs || p.type)} · ${sz(p.size)}</span>` : esc(p.fs || '');
    h += `<div style="width:${Math.max(p.size / size * 100, 0.6)}%;background:${fsCol(p.fs)}" title="#${p.index} ${esc(p.label || p.name || '')} – ${esc(p.fs || p.type)} – ${sz(p.size)}">${lbl}</div>`;
    pos = p.start + p.size;
  }
  return `<div class="pbar ${big ? 'big' : ''}">${h}</div>`;
}
// ---------- Partitionseditor ----------
// Journal für Umbauten: im Live-System auf einen zweiten USB-Stick (sonst geht es bei Stromausfall verloren).
function journalFields() {
  return [{ k: 'journal', type: 'disk', label: 'USB-Stick für das Journal', removable: 1, opt: 1, show: () => !!S.info.live, help: 'Im Live-System verschwindet alles im Arbeitsspeicher bei einem Stromausfall. Auf diesem Stick legt fpt das Journal ab, damit sich ein unterbrochener Umbau fortsetzen lässt. Der Stick wird nicht gelöscht.' },
    { k: 'nojournal', type: 'check', label: 'Ohne Journal (ein Abbruch kann dann nicht fortgesetzt werden)', show: () => !!S.info.live }];
}
function journalArgs(v) {
  if (!S.info.live) return [];
  if (v.journal) return ['--journal', v.journal];
  return v.nojournal ? ['--no-journal'] : [];
}
const MiB = 1 << 20;
const PE = { dev: '', key: '', lay: null, orig: {}, geo: {}, steps: [], warn: [], err: '', busy: false, seq: 0, timer: 0, onchange: null };
function peSS() { return PE.lay ? PE.lay.sector_size : 512; }
function peMount(dev, key, onchange) {
  PE.key = key; PE.onchange = onchange;
  if (!dev) { PE.dev = ''; PE.lay = null; peRender(); return; }
  if (PE.dev === dev && PE.lay) { peRender(); return; }
  PE.dev = dev; PE.lay = null; PE.err = ''; PE.steps = []; PE.warn = []; W.val[key] = [];
  peRender();
  const seq = ++PE.seq;
  post('/api/part-plan', { dev, env: { FPT_LANG: LANG } }).then(l => {
    if (seq !== PE.seq || PE.dev !== dev) return;
    PE.lay = l; PE.orig = {}; PE.geo = {};
    for (const p of l.partitions || []) { PE.orig[p.index] = { start: p.start, size: p.end - p.start + 1 }; PE.geo[p.index] = { ...PE.orig[p.index] }; }
    peRender();
  }).catch(e => { if (seq === PE.seq) { PE.lay = null; PE.err = e.message; peRender(); } });
}
function peWants() {
  const ss = peSS(), out = [];
  for (const k of Object.keys(PE.geo)) {
    const g = PE.geo[k], o = PE.orig[k];
    if (g.start === o.start && g.size === o.size) continue;
    out.push(`${k}:start=${g.start * ss},size=${g.size * ss}`);
  }
  return out;
}
function peSummary() {
  if (!PE.lay) return '';
  const ss = peSS(), parts = [];
  for (const p of PE.lay.partitions) {
    const g = PE.geo[p.index], o = PE.orig[p.index];
    if (g.size !== o.size) parts.push(`#${p.index}: ${sz(o.size * ss)} → ${sz(g.size * ss)}`);
    else if (g.start !== o.start) parts.push(`#${p.index}: ${tr('verschoben')}`);
  }
  return parts.join(', ');
}
// Grenzen einer Partition in der aktuellen Lage: frei zwischen Vorgänger und Nachfolger.
function peBounds(idx) {
  const l = PE.lay, me = PE.geo[idx];
  let lo = l.first_usable, hi = l.last_usable + 1;
  for (const k of Object.keys(PE.geo)) {
    if (+k === +idx) continue;
    const g = PE.geo[k];
    if (g.start + g.size <= me.start) lo = Math.max(lo, g.start + g.size);
    else if (g.start >= me.start + me.size) hi = Math.min(hi, g.start);
  }
  return [lo, hi];
}
function peAlign() { return Math.max(1, Math.round((PE.lay.align || 2048))); }
function peSet(idx, start, size) {
  const p = PE.lay.partitions.find(x => x.index === +idx), o = PE.orig[idx], cur = PE.geo[idx], a = peAlign();
  if (!p.move) start = cur.start;
  if (!p.shrink) size = Math.max(size, o.size);
  if (!p.grow) size = Math.min(size, o.size);
  if (start !== o.start) start = Math.round(start / a) * a; // neue Lagen auf 1 MiB ausrichten
  if (size !== o.size) size = Math.round(size / a) * a;
  const [lo, hi] = peBounds(idx);
  if (start < lo) start = Math.ceil(lo / a) * a;
  if (start + size > hi) {
    if (start !== cur.start && size === cur.size) start = Math.floor((hi - size) / a) * a; // beim Schieben am Nachbarn anhalten
    else size = Math.floor((hi - start) / a) * a;
  }
  if (start < lo || size < a || start + size > hi || (!p.shrink && size < o.size) || (!p.grow && size > o.size)) return;
  PE.geo[idx] = { start, size };
}
function peChanged() {
  W.val[PE.key] = peWants();
  peDraw();
  PE.onchange && PE.onchange();
  clearTimeout(PE.timer);
  const wants = W.val[PE.key];
  if (!wants.length) { PE.err = ''; PE.steps = []; PE.warn = []; PE.busy = false; pePlanBox(); return; }
  PE.busy = true; pePlanBox();
  PE.timer = setTimeout(() => {
    const seq = ++PE.seq, dev = PE.dev;
    post('/api/part-plan', { dev, wants, env: { FPT_LANG: LANG } }).then(r => {
      if (seq !== PE.seq || dev !== PE.dev) return;
      PE.busy = false; PE.err = r.error || ''; PE.steps = r.steps || []; PE.warn = (r.plan && r.plan.warnings) || [];
      pePlanBox();
    }).catch(e => { if (seq === PE.seq) { PE.busy = false; PE.err = e.message; PE.steps = []; pePlanBox(); } });
  }, 350);
}
function peRender() {
  const box = $('#pe');
  if (!box) return;
  if (!PE.dev) { box.innerHTML = `<h2 class="h3">${ic('pie')} Aufteilung</h2><div class="mut">Bitte zuerst oben ein Laufwerk wählen.</div>`; return; }
  if (!PE.lay) { box.innerHTML = `<h2 class="h3">${ic('pie')} Aufteilung</h2>` + (PE.err ? `<div class="badbox">${esc(PE.err)}</div>` : `<div class="mut">Partitionen werden gelesen …</div>`); return; }
  const l = PE.lay;
  let h = `<div class="row"><h2 class="h3" style="margin:0">${ic('pie')} Aufteilung</h2><span class="spacer"></span><button type="button" class="ghost" id="peReset">${ic('refresh')} Zurücksetzen</button></div>
    <div class="mut small">${esc(l.kind.toUpperCase())} · ${sz(l.sectors * l.sector_size)} · ${tr('Balken verschieben, am rechten Rand ziehen ändert die Größe. Graue Teile lassen sich nicht ändern.')}</div>
    ${l.tools === false && l.os === 'linux' ? '<p class="small warnbox">Es fehlen Werkzeuge für das Dateisystem – siehe Plan unten.</p>' : ''}
    <div class="pe-bar" id="peBar" aria-hidden="true"></div><div class="pe-scale mut small"><span>0</span><span>${sz(l.sectors * l.sector_size)}</span></div>
    <div class="pe-rows" id="peRows"></div><div id="pePlan" class="pe-plan" role="status"></div>`;
  box.innerHTML = h;
  $('#peReset').onclick = () => { for (const k of Object.keys(PE.orig)) PE.geo[k] = { ...PE.orig[k] }; peChanged(); };
  peDraw();
  pePlanBox();
  peWire();
}
function peDraw() {
  const bar = $('#peBar'), rows = $('#peRows');
  if (!bar || !PE.lay) return;
  const l = PE.lay, tot = l.sectors, ss = l.sector_size;
  let h = '';
  for (const p of l.partitions) {
    const g = PE.geo[p.index], o = PE.orig[p.index], ch = g.start !== o.start || g.size !== o.size;
    if (ch) h += `<div class="pe-ghost" style="left:${o.start / tot * 100}%;width:${o.size / tot * 100}%"></div>`;
    const fixed = !p.move && !p.shrink && !p.grow;
    h += `<div class="pe-part ${fixed ? 'fixed' : ''} ${p.move ? 'mov' : ''} ${ch ? 'chg' : ''}" data-i="${p.index}" style="left:${g.start / tot * 100}%;width:${Math.max(g.size / tot * 100, 0.8)}%;background:${fsCol(p.fs)}" title="#${p.index} ${esc(p.label || '')} ${esc(p.fs || p.type || '')} – ${sz(g.size * ss)}${p.why ? ' – ' + esc(p.why) : ''}">
      <b>#${p.index} ${esc(p.label || p.fs || '')}</b><span>${sz(g.size * ss)}</span>${p.shrink || p.grow ? `<i class="pe-h" data-i="${p.index}"></i>` : ''}</div>`;
  }
  bar.innerHTML = h;
  if (!rows) return;
  if (rows.firstChild) { // nur die Zahlen ändern: Beim Weitertabben darf das nächste Feld nicht verschwinden
    for (const el of $$('[data-pe]', rows)) { const g = PE.geo[el.dataset.i]; el.value = Math.round((el.dataset.pe === 'start' ? g.start : g.size) * ss / MiB); }
    return;
  }
  let r = `<div class="pe-row head"><span>Nr.</span><span>Dateisystem</span><span>Anfang (MiB)</span><span>Größe (MiB)</span><span></span></div>`;
  for (const p of l.partitions) {
    const g = PE.geo[p.index];
    r += `<div class="pe-row" data-i="${p.index}"><span><b>#${p.index}</b></span><span>${esc(p.fs || p.type || '–')}${p.label ? ' · ' + esc(p.label) : ''}${p.mounted && p.mounted.length ? `<br><span class="small" style="color:var(--bad)">${tr('eingehängt:')} ${esc(p.mounted.join(', '))}</span>` : ''}${p.why ? `<br><span class="small mut">${esc(p.why)}</span>` : ''}</span>
      <span><span class="pe-ml">Anfang (MiB)</span><input type="number" min="0" step="1" aria-label="#${p.index} ${tr('Anfang (MiB)')}" data-pe="start" data-i="${p.index}" value="${Math.round(g.start * ss / MiB)}" ${p.move ? '' : 'disabled'}></span>
      <span><span class="pe-ml">Größe (MiB)</span><input type="number" min="1" step="1" aria-label="#${p.index} ${tr('Größe (MiB)')}" data-pe="size" data-i="${p.index}" value="${Math.round(g.size * ss / MiB)}" ${p.shrink || p.grow ? '' : 'disabled'}></span>
      <span>${p.grow ? `<button type="button" class="ghost small" data-pe-max="${p.index}" aria-label="#${p.index} Max">Max</button>` : ''}</span></div>`;
  }
  rows.innerHTML = r;
}
function pePlanBox() {
  const b = $('#pePlan');
  if (!b) return;
  if (PE.busy) { b.innerHTML = `<div class="mut">${ic('refresh')} Plan wird berechnet …</div>`; return; }
  if (PE.err) { b.innerHTML = `<div class="badbox">${esc(PE.err)}</div>`; return; }
  if (!PE.steps.length) { b.innerHTML = `<div class="mut small">Noch keine Änderung.</div>`; return; }
  b.innerHTML = `<h3>${tr('Plan')} – ${PE.steps.length} ${tr(PE.steps.length === 1 ? 'Schritt' : 'Schritte')}</h3><ol class="pe-steps">${PE.steps.map(x => `<li>${esc(x)}</li>`).join('')}</ol>` +
    PE.warn.map(w => `<p class="small warnbox">${esc(w)}</p>`).join('') +
    `<p class="small mut">Vor dem Start prüft fpt alle betroffenen Dateisysteme und spielt den Plan – wenn möglich – erst auf einer Kopie durch. Die alte Partitionstabelle wird gesichert.</p>`;
}
function peWire() {
  const bar = $('#peBar'), rows = $('#peRows');
  rows.addEventListener('change', e => {
    const el = e.target;
    if (el.dataset.pe) {
      const i = el.dataset.i, ss = peSS(), g = PE.geo[i], val = Math.max(0, Math.round(+el.value * MiB / ss));
      if (el.dataset.pe === 'start') peSet(i, val, g.size); else peSet(i, g.start, val);
      peChanged();
    }
  });
  rows.addEventListener('click', e => {
    const el = e.target.closest('[data-pe-max]');
    if (!el) return;
    const i = el.dataset.peMax, [, hi] = peBounds(i);
    peSet(i, PE.geo[i].start, hi - PE.geo[i].start);
    peChanged();
  });
  let drag = null;
  bar.addEventListener('pointerdown', e => {
    const part = e.target.closest('.pe-part');
    if (!part) return;
    const i = part.dataset.i, p = PE.lay.partitions.find(x => x.index === +i);
    const resize = e.target.classList.contains('pe-h');
    if (!resize && !p.move) return;
    drag = { i, resize, x: e.clientX, w: bar.getBoundingClientRect().width, g: { ...PE.geo[i] } };
    bar.setPointerCapture(e.pointerId);
    e.preventDefault();
  });
  bar.addEventListener('pointermove', e => {
    if (!drag) return;
    const d = Math.round((e.clientX - drag.x) / drag.w * PE.lay.sectors);
    PE.geo[drag.i] = { ...drag.g };
    if (drag.resize) peSet(drag.i, drag.g.start, drag.g.size + d); else peSet(drag.i, drag.g.start + d, drag.g.size);
    peDraw();
  });
  const end = () => { if (drag) { drag = null; peChanged(); } };
  bar.addEventListener('pointerup', end);
  bar.addEventListener('pointercancel', end);
}
function healthChip(hv, temp) {
  if (!hv) return '';
  const k = hv === 'GUT' ? 'ok' : hv === 'VORSICHT' ? 'warn' : hv === 'SCHLECHT' ? 'bad' : '';
  return `<span class="chip ${k}">${esc(hv)}</span>` + (temp > 0 ? ` <span class="chip">${temp} °C</span>` : '');
}
function toggleVirtual(on) { const g = routeGen; S.showVirtual = on; S.diskSmart = false; loadDisks(false).then(() => { if (!stillShown(g)) return; renderDash($('#view')); loadDisks(true).then(() => { if (stillShown(g)) renderDash($('#view')); }).catch(() => { }); }); }
// „Aktualisieren“-Knöpfe: neu einlesen, aber nur zeichnen, wenn die Seite noch offen ist
function refreshDash() { const g = routeGen; loadDisks(true).then(() => { S.usage = {}; if (stillShown(g)) renderDash($('#view')); }); }
function refreshTaskDisks() { const g = routeGen; loadDisks(false).then(() => { if (stillShown(g)) renderTask($('#view')); }); }
async function viewDashboard(v) {
  v.innerHTML = `<h1>Übersicht</h1><p class="sub">Alle angeschlossenen Laufwerke. Klicken für Details und Aktionen.</p><div class="empty">Laufwerke werden gelesen …</div>`;
  const g = routeGen; // während die Laufwerke gelesen werden, kann schon eine andere Seite offen sein
  if (!S.disks.length || !S.diskSmart) { await loadDisks(false); if (!stillShown(g)) return; renderDash(v); loadDisks(true).then(() => { if (stillShown(g)) renderDash(v); }).catch(() => { }); }
  else renderDash(v);
}
// ---------- Laufwerk ----------
function renderSmart(box, x) {
  if (!box) return;
  const s = x.smart;
  if (!s) { box.innerHTML = `<span class="mut">Keine SMART-Daten: ${esc(x.smartError || 'nicht verfügbar')}</span>`; return; }
  const col = s.health === 'GUT' ? 'var(--ok)' : s.health === 'VORSICHT' ? 'var(--warn)' : s.health === 'SCHLECHT' ? 'var(--bad)' : 'var(--mut)';
  let h = `<div class="row" style="align-items:flex-start;gap:28px"><div><div class="health" style="color:${col}">${esc(s.health || '?')}</div>${s.health_percent ? `<div class="mut">Lebensdauer ${s.health_percent} %</div>` : ''}</div>
   <div class="kv">${s.temperature_c > 0 ? `<span>Temperatur</span><span>${s.temperature_c} °C</span>` : ''}${s.power_on_hours ? `<span>Betriebsstunden</span><span>${s.power_on_hours.toLocaleString('de-AT')} h</span>` : ''}${s.power_cycles ? `<span>Einschaltvorgänge</span><span>${s.power_cycles.toLocaleString('de-AT')}</span>` : ''}${s.bytes_written ? `<span>Geschrieben</span><span>${sz(s.bytes_written)}</span>` : ''}${s.family ? `<span>Modellfamilie</span><span>${esc(s.family)}</span>` : ''}${s.usb_bridge ? `<span>USB-Gehäuse</span><span>${esc(s.usb_bridge)}</span>` : ''}
    <span>Neu zugewiesen</span><span>${s.reallocated_sectors || 0}</span><span>Schwebend</span><span>${s.pending_sectors || 0}</span><span>Unkorrigierbar</span><span>${s.uncorrectable_sectors || 0}</span></div>
   <div style="flex:1">${(s.reasons || []).map(r => `<div class="warnbox" style="margin:0 0 6px">${esc(r)}</div>`).join('')}${s.note ? `<div class="mut small">${esc(s.note)}</div>` : ''}</div></div>`;
  if (s.attributes && s.attributes.length) {
    h += `<details style="margin-top:12px"><summary>Alle ${s.attributes.length} Attribute</summary><table style="margin-top:8px"><thead><tr><th>ID</th><th>Attribut</th><th>Wert</th><th>Schlechtester</th><th>Schwelle</th><th>Rohwert</th></tr></thead><tbody>`;
    for (const a of s.attributes) h += `<tr><td>${a.id}</td><td>${esc(a.name)}</td><td>${a.current}</td><td>${a.worst}</td><td>${a.threshold}</td><td class="mono">${esc(a.raw_text || a.raw)}</td></tr>`;
    h += '</tbody></table></details>';
  }
  if (s.nvme_errors && s.nvme_errors.length) {
    h += `<details style="margin-top:12px"><summary>Fehlerprotokoll (${s.nvme_errors.length})</summary><table style="margin-top:8px"><thead><tr><th>Nr.</th><th>Befehl</th><th>Fehler</th><th>Block</th></tr></thead><tbody>`;
    for (const e of s.nvme_errors.slice(0, 32)) h += `<tr><td>${e.count}</td><td>${e.queue ? 'Lesen/Schreiben' : 'Verwaltung'}</td><td${e.media_error ? ' class="bad"' : ''}>${esc(e.text)}</td><td class="mono">${e.media_error && e.lba ? e.lba : '–'}</td></tr>`;
    h += '</tbody></table><div class="mut small">Einträge zu Verwaltungsbefehlen („ungültiges Feld“) entstehen oft durch Abfragen des Systems und sind harmlos.</div></details>';
  }
  box.innerHTML = h;
}

// ---------- Kategorien ----------
function viewCategory(v, id) {
  const c = CATS.find(x => x[0] === id) || CATS[0];
  let h = `<h1>${c[1]}</h1><p class="sub">Aufgabe wählen – ein Assistent führt durch die Einstellungen.</p><div class="grid g2">`;
  for (const t of TASKS.filter(t => t.cat === c[0])) h += `<a class="card task ${t.danger === 1 ? 'danger' : ''}" href="#/task/${esc(t.id)}"><div class="ti">${ic(t.icon, 20)}</div><div><b>${esc(t.title)}</b>${t.desc ? `<p>${esc(t.desc)}</p>` : ''}</div></a>`;
  v.innerHTML = h + '</div>';
}

// ---------- Assistent ----------
let W = null; // aktueller Assistent: {task, v}
function defVal(f) { return typeof f.def === 'function' ? f.def() : f.def; }
function isRescueTask(id) { return id === 'rescue' || id === 'remote'; }
function viewTask(v, id, q) {
  const t = TASKS.find(x => x.id === id);
  if (!t) { v.innerHTML = '<div class="empty">Unbekannte Aufgabe</div>'; return; }
  const val = {};
  for (const f of t.fields) val[f.k] = q[f.k] != null ? q[f.k] : (f.type === 'disks' || f.type === 'files' || f.type === 'parted' ? [] : defVal(f) ?? (f.type === 'check' ? false : ''));
  if (q.dev && t.fields.find(f => f.k === 'src') && !t.fields.find(f => f.k === 'dev')) val.src = q.dev;
  if (id === 'undelete' && /^(512|1024|2048|4096)$/.test(q.sector)) val.sector = q.sector;
  const resumeOnly = isRescueTask(id) && q.resume === '1';
  if (resumeOnly && id === 'remote') val.tok = S.jobEnv[q.job]?.FPT_TOKEN || '';
  W = { t, val, resumeOnly };
  renderTask(v);
  if (resumeOnly && (id !== 'remote' || val.tok)) startTask();
}
function diskOptions(f, cur) {
  let o = `<option value="">– bitte wählen –</option>`;
  for (const d of S.disks) {
    if (f.removable && !d.removable && !/USB|SD/i.test(d.transport + d.media)) continue;
    const lock = f.write && d.system;
    o += `<option value="${esc(d.path)}" ${d.path === cur ? 'selected' : ''} ${lock ? 'disabled' : ''}>${esc(d.path)} – ${esc(d.model || '')} – ${sz(d.size)}${lock ? ' (Systemlaufwerk, gesperrt)' : ''}</option>`;
    if (f.parts && !lock) for (const p of d.partitions || []) { // Windows: mit Buchstaben („E:“), sonst /dev/sdb1
      const v = S.info.os === 'windows' ? (/^[A-Z]:$/i.test(p.name) ? p.name : '') : p.path;
      if (v) o += `<option value="${esc(v)}" ${v === cur ? 'selected' : ''}>  ↳ ${esc(v)}${p.size ? ' – ' + sz(p.size) : ''}</option>`;
    }
  }
  if (cur && !S.disks.find(d => d.path === cur) && !o.includes(`value="${esc(cur)}" selected`)) o += `<option value="${esc(cur)}" selected>${esc(cur)}</option>`;
  return o;
}
const diskListOptions = () => '<option value="">+ Laufwerk hinzufügen</option>' + S.disks.map(d => `<option value="${esc(d.path)}">${esc(d.path)} – ${esc(d.model || '')} – ${sz(d.size)}</option>`).join('');
function fieldHTML(f, val) {
  const v = val[f.k], id = 'f-' + f.k;
  const help = f.help ? (typeof f.help === 'function' ? f.help(val) : f.help) : '';
  const at = `id="${id}" data-k="${f.k}"${help ? ` aria-describedby="${id}-h"` : ''}`; // Beschriftung und Hilfetext gehören zum Feld
  const group = f.type === 'disks' || f.type === 'files';
  let inner = '';
  switch (f.type) {
    case 'disk':
      inner = `<div class="inline"><select ${at}>${diskOptions(f, v)}</select>${f.allowFile || f.allowDir ? `<button type="button" data-click="pickInto" data-key="${esc(f.k)}" data-mode="${f.save ? 'save' : f.allowDir ? 'dir' : 'file'}">${ic('folder')} Datei…</button>` : ''}<button type="button" class="ghost" title="Laufwerke neu einlesen" aria-label="Laufwerke neu einlesen" data-click="refreshTaskDisks">${ic('refresh')}</button></div>`; break;
    case 'disks':
      inner = (v.length ? v.map((x, i) => `<div class="inline" style="margin-bottom:6px"><input class="mono ${x === 'missing' ? 'missing' : ''}" value="${esc(x)}" readonly aria-label="${esc(tr(f.label))} ${i + 1}"><button type="button" data-click="listDel" data-key="${esc(f.k)}" data-i="${i}" title="Entfernen" aria-label="Entfernen">${ic('x')}</button></div>`).join('') : '<div class="mut small" style="margin-bottom:6px">Noch keine Mitglieder – in der richtigen Reihenfolge hinzufügen, falls bekannt.</div>') +
        `<div class="row"><select aria-label="+ Laufwerk hinzufügen" data-change="listAddSel" data-key="${esc(f.k)}">${diskListOptions()}</select><button type="button" data-click="listAddFile" data-key="${esc(f.k)}">${ic('folder')} Image…</button><button type="button" data-click="listAddMissing" data-key="${esc(f.k)}">fehlt (missing)</button></div>`; break;
    case 'files':
      inner = (v.length ? v.map((x, i) => `<div class="inline" style="margin-bottom:6px"><input class="mono" value="${esc(x)}" readonly aria-label="${esc(tr(f.label))} ${i + 1}"><button type="button" data-click="listDel" data-key="${esc(f.k)}" data-i="${i}" title="Entfernen" aria-label="Entfernen">${ic('x')}</button></div>`).join('') : '') +
        `<button type="button" data-click="listAddFile" data-key="${esc(f.k)}" data-ext="${esc(JSON.stringify(f.ext || []))}">${ic('folder')} Datei hinzufügen…</button>`; break;
    case 'file': case 'save': case 'dir':
      inner = `<div class="inline"><input ${at} class="mono" value="${esc(v)}" placeholder="${esc(f.ph || '')}"><button type="button" data-click="pickInto" data-key="${esc(f.k)}" data-mode="${f.type === 'file' && f.allowDir ? 'any' : esc(f.type)}" data-ext="${esc(JSON.stringify(f.ext || []))}">${ic('folder')} Auswählen…</button></div>`; break;
    case 'select': {
      const opts = typeof f.options === 'function' ? f.options() : f.options;
      inner = `<select ${at}>${opts.map(([a, b]) => `<option value="${esc(a)}" ${a === v ? 'selected' : ''}>${esc(b)}</option>`).join('')}</select>`; break;
    }
    case 'check': inner = `<label class="row ck"><input type="checkbox" ${at} ${v ? 'checked' : ''}> ${esc(f.label)}</label>`; break;
    case 'password': inner = `<input type="password" autocomplete="${f.again ? 'new-password' : 'off'}" ${at} value="${esc(v)}">` + // neues Kennwort: zweimal eingeben, ein Tippfehler sperrt sonst aus
      (f.again ? `<label class="f" for="${id}_2" style="margin-top:8px">Kennwort wiederholen</label><input type="password" autocomplete="new-password" id="${id}_2" data-k="${f.k}_2" value="${esc(val[f.k + '_2'] || '')}">` : ''); break;
    case 'number': inner = `<input type="number" ${at} value="${esc(v)}">`; break;
    default: inner = `<input ${at} value="${esc(v)}" placeholder="${esc(f.ph || '')}">`;
  }
  if (f.type === 'parted') return '';
  const lbl = esc(f.label) + (f.opt && typeof f.opt !== 'function' ? ' <span class="mut small">(optional)</span>' : '');
  return `<div class="field"${group ? ` role="group" aria-labelledby="${id}-l"` : ''}>${f.type === 'check' ? '' : group ? `<div class="f" id="${id}-l">${lbl}</div>` : `<label class="f" for="${id}">${lbl}</label>`}${inner}${help ? `<div class="help" id="${id}-h">${esc(help)}</div>` : ''}</div>`;
}
function readForm() {
  for (const el of $$('[data-k]', $('#view'))) W.val[el.dataset.k] = el.type === 'checkbox' ? el.checked : el.type === 'password' ? el.value : el.value.trim();
}
function taskArgs() {
  const v = { ...W.val };
  for (const f of W.t.fields) if (f.type === 'number' && v[f.k] !== '') v[f.k] = +v[f.k];
  const args = W.t.args(v);
  if (W.resumeOnly) args.push('--resume-only');
  return args;
}
function renderTask(v) {
  for (const f of W.t.fields) if (f.type === 'select') { // Auswahl hängt von anderen Feldern ab: was es nicht mehr gibt, wird zur ersten Möglichkeit
    const o = typeof f.options === 'function' ? f.options() : f.options;
    if (o.length && !o.some(x => x[0] === W.val[f.k])) W.val[f.k] = o[0][0];
  }
  const { t, val } = W;
  const danger = typeof t.danger === 'function' ? t.danger(val) : !!t.danger;
  let h = `<div class="row"><a href="#/cat/${t.cat}" class="btn ghost">← ${esc((CATS.find(c => c[0] === t.cat) || [])[1] || '')}</a></div>
   <div class="row" style="margin:8px 0 4px"><div class="dicon" style="${danger ? 'background:var(--badbg);color:var(--bad)' : ''}">${ic(t.icon, 22)}</div><div><h1>${esc(t.title)}</h1><div class="mut">${esc(t.desc || '')}</div></div></div>
   <div class="grid task-grid ${t.fields.some(f => f.type === 'parted') ? 'one' : ''}"><div class="card" id="form">`;
  for (const f of t.fields) if (!f.show || f.show(val)) h += fieldHTML(f, val);
  const pf = t.fields.find(f => f.type === 'parted');
  h += `</div>${pf ? '<div class="card pe" id="pe"></div>' : ''}<div class="card"><h2 class="h3">Zusammenfassung</h2><div id="sum"></div><div style="margin-top:14px" class="row"><button class="${danger ? 'danger' : 'primary'}" id="startBtn">${ic(isRescueTask(t.id) ? 'eye' : 'play')} ${isRescueTask(t.id) ? 'Vorschau' : danger ? 'Ausführen …' : 'Starten'}</button></div>
   ${danger ? `<p class="small" style="color:var(--bad);margin-top:10px">${t.umbau ? 'Achtung: Diese Aktion baut die Partitionen um. Vorher sichern!' : 'Achtung: Diese Aktion verändert bzw. löscht Daten unwiderruflich.'}</p>` : ''}${S.info.admin ? '' : '<p class="small warnbox" style="margin-top:10px">fpt läuft ohne Administrator-/Root-Rechte – Laufwerkszugriffe schlagen fehl.</p>'}</div></div>`;
  keepFocus(v, () => { v.innerHTML = h; });
  const upd = () => { readForm(); let txt; try { txt = 'fpt ' + taskArgs().map(a => /\s/.test(a) ? `"${a}"` : a).join(' '); } catch (e) { txt = '…'; } $('#sum').innerHTML = summaryHTML() + `<div class="cmd" style="margin-top:10px">${esc(txt)}</div>`; };
  $('#form').addEventListener('input', upd);
  W.rendered = JSON.stringify(W.val); // Stand beim Zeichnen: abhängige Felder/Hilfetexte neu zeichnen, wenn sich etwas geändert hat
  $('#form').addEventListener('change', e => { upd(); if (t.fields.some(f => f.show || typeof f.help === 'function') && W.rendered !== JSON.stringify(W.val) && e.target.tagName !== 'INPUT') renderTask(v); });
  $('#startBtn').onclick = startTask;
  upd();
  if (pf) peMount(val.dev, pf.k, upd);
}
function summaryHTML() {
  const t = W.t, v = W.val;
  let h = '<div class="kv">';
  for (const f of t.fields) {
    if (f.show && !f.show(v)) continue;
    let x = v[f.k];
    if (f.type === 'password') x = x ? '••••••' : '';
    else if (f.type === 'check') x = x ? 'ja' : 'nein';
    else if (f.type === 'parted') x = peSummary();
    else if (Array.isArray(x)) x = x.join(', ');
    else if (f.type === 'disk') { const d = S.disks.find(d => d.path === x); if (d) x = `${x} (${d.model || ''}, ${sz(d.size)})`; }
    else if (f.type === 'select') { const o = (typeof f.options === 'function' ? f.options() : f.options).find(o => o[0] === x); if (o) x = o[1]; }
    if (x === '' || x == null) continue;
    h += `<span>${esc(f.label)}</span><span>${esc(x)}</span>`;
  }
  h += '</div>';
  if (['undelete', 'carve'].includes(t.id)) { const d = S.disks.find(d => d.path === v.dev); if (d && /SSD/.test(d.media || '')) h += '<p class="small warnbox" style="margin-top:10px">SSD: Gelöschte Blöcke gibt das Betriebssystem per TRIM frei – dort liefert die SSD meist nur noch Nullen. Laufwerk nicht weiter benutzen; Papierkorb, Schattenkopien und Sicherungen zuerst prüfen.</p>'; }
  return h;
}
async function startTask() {
  readForm();
  const task = W, t = W.t, v = { ...W.val }, hash = location.hash, dropped = W.dropped;
  const stale = () => W !== task || W.dropped !== dropped || location.hash !== hash; // Seite verlassen oder Laufwerk abgesteckt
  for (const f of t.fields) {
    if ((typeof f.opt === 'function' ? f.opt(v) : f.opt) || f.type === 'check' || f.type === 'select' || (f.show && !f.show(v))) continue; // Auswahllisten haben immer eine gültige Wahl (auch „alle“/„nein“ = leer)
    if (f.type === 'parted') {
      if (PE.err) { toast(esc(PE.err), 'bad'); return; }
      if (!v[f.k].length) { toast('Im Editor ist noch nichts verändert – Balken ziehen oder Werte eingeben.', 'bad'); return; }
      if (PE.busy) { toast('Der Plan wird noch berechnet – bitte einen Moment.', 'bad'); return; }
      continue;
    }
    if (f.type === 'disks' ? v[f.k].length < 2 : (v[f.k] === '' || v[f.k] == null)) { toast(`Bitte „${esc(f.label)}“ angeben.`, 'bad'); const el = $('#f-' + f.k); if (el) { el.setAttribute('aria-invalid', 'true'); el.focus(); } return; }
  }
  for (const f of t.fields) { // neues Kennwort: Fehler hier zeigen, nicht erst nach dem Bestätigen im Auftrag
    if (f.type !== 'password' || !f.min || (f.show && !f.show(v)) || !v[f.k]) continue;
    const err = [...v[f.k]].length < f.min ? `${tr('Kennwort zu kurz – mindestens')} ${f.min} ${tr('Zeichen')}` : v[f.k].trim() !== v[f.k] ? tr('Das Kennwort darf nicht mit einem Leerzeichen beginnen oder enden.')
      : f.again && v[f.k] !== v[f.k + '_2'] ? tr('Die beiden Kennwörter stimmen nicht überein.') : '';
    if (err) { toast(esc(err), 'bad'); const el = $('#f-' + f.k + (err === tr('Die beiden Kennwörter stimmen nicht überein.') ? '_2' : '')); if (el) { el.setAttribute('aria-invalid', 'true'); el.focus(); } return; }
  }
  const args = taskArgs();
  if (t.needCase) { // gewählter Ordner muss eine Fallakte sein – sonst klare Meldung statt fehlgeschlagenem Auftrag
    const c = await api('/api/case?check=' + encodeURIComponent(v.fall)).catch(() => ({ ok: true }));
    if (!c.ok) { toast(`${tr('Im Ordner')} <span class="mono">${esc(v.fall)}</span> ${tr('liegt keine Fallakte (fall.json fehlt). Bitte den Ordner der Fallakte auswählen oder zuerst „Fallakte anlegen“.')}`, 'bad'); return; }
  }
  const danger = typeof t.danger === 'function' ? t.danger(v) : !!t.danger;
  // Bestätigt wird das Laufwerk, das jetzt gewählt ist. Steckt danach unter dem Namen ein anderes, verweigert
  // fpt das Schreiben (FPT_EXPECT) – deshalb hier merken und nicht nach dem Bestätigen neu nachschlagen.
  const picked = S.disks.find(d => d.path === (v[t.target || 'dev'] || v.dev));
  if (danger) {
    const target = t.cat === 'case' ? v.fall || S.fall : v[t.target || 'dev'] || v.dev || v.path || '';
    const d = S.disks.find(d => d.path === target);
    if (d && d.system) { toast('Systemlaufwerk – aus Sicherheitsgründen gesperrt.', 'bad'); return; }
    const ok = await confirmDanger(t.title, target, d, args[0] === 'wipe' ? args : null, args[0] === 'part' && t.umbau);
    if (!ok || stale()) return;
  }
  const ask = t.ask && t.ask(v);
  if (ask) {
    if (picked && picked.system) { toast('Systemlaufwerk – aus Sicherheitsgründen gesperrt.', 'bad'); return; }
    if (!await confirmAsk(t.title, v.dev, ask) || stale()) return;
  }
  const env = {};
  if ((danger || ask) && picked) env.FPT_EXPECT = `${picked.path}=${picked.serial || ''}:${picked.size}`; // fpt prüft vor dem ersten Schreiben, ob es noch dasselbe ist
  for (const f of t.fields) if (f.env && v[f.k]) env[f.env] = v[f.k];
  if (S.fall && args[0] !== 'fall') env.FPT_FALL = S.fall; // Fallakten-Befehle verwalten die Akte selbst
  try {
    if (isRescueTask(t.id)) {
      const start = $('#startBtn');
      start.disabled = true;
      try {
        if (t.id === 'remote') {
          const addr = new URL(v.url);
          const pastedToken = addr.searchParams.get('token');
          if (pastedToken) env.FPT_TOKEN = pastedToken;
          addr.searchParams.delete('token');
          args[1] = addr.toString();
        }
        const plan = await post('/api/rescue-plan', { source: args[1], target: v.dst, map_file: v.map, token: env.FPT_TOKEN, resume_only: task.resumeOnly, lang: LANG });
        if (stale() || !(await confirmRescue(plan, task.resumeOnly))) return;
      } finally {
        start.disabled = false;
      }
    }
    if (stale()) return;
    const r = await post('/api/run', { args, env, title: t.title + (v.dev ? ' – ' + base(v.dev) : v.src ? ' – ' + base(v.src) : ''), json: !!(typeof t.json === 'function' ? t.json(v) : t.json), kind: (typeof t.kind === 'function' ? t.kind(v) : t.kind) || '', meta: t.meta ? t.meta(v) : {} });
    S.jobEnv[r.id] = env; // nur im Speicher dieser Seite (z. B. Kennwort für die spätere Wiederherstellung)
    if (t.after) t.after(v);
    refreshJobs();
    location.hash = '#/job/' + r.id;
  } catch (e) { toast('Start fehlgeschlagen: ' + esc(e.message), 'bad'); }
}
// Öffnen gescheitert: den Grund groß anzeigen, mit dem Weg zurück zum Formular
function renderUnlockError(box, j) {
  const pick = re => (j.lines || []).filter(l => re.test(l)).map(l => l.replace(/^\s*[✖»⚠]\s*/, ''));
  const why = pick(/^\s*✖/).slice(-1)[0], tips = pick(/^\s*»/).slice(-2);
  box.innerHTML = `<div class="badbox" style="margin-top:12px"><b>Das Laufwerk ließ sich nicht öffnen.</b>${why ? `<p>${esc(why)}</p>` : ''}${tips.map(t => `<p class="small">${esc(t)}</p>`).join('')}
    <a class="btn" href="#/task/unlock?${esc(new URLSearchParams({ dev: ((j.meta || {}).dev || j.args[1] || '').replace(/^crypt:/, '').replace(/#\d+$/, '') }).toString())}">Noch einmal versuchen</a></div>`;
}
function confirmRescue(plan, resumeOnly) {
  return new Promise(resolve => {
    const status = plan.resume ? `${tr('Fortsetzung möglich')} · ${sz(plan.rescued_bytes)} ${tr('bereits gerettet')}` : tr('Neuer Rettungsvorgang');
    const overwrite = plan.target_device || (plan.target_exists && !plan.resume);
    openModal(`<header>${ic('eye')}<b>Rettungsvorschau</b></header><div class="mb">
      <div class="kv"><span>Quelle</span><span class="mono">${esc(plan.source)}</span>
      <span>Ziel</span><span class="mono">${esc(plan.target)}</span>
      <span>Benötigte Zielkapazität</span><span>${sz(plan.required_bytes)}</span>
      <span>Mapdatei</span><span class="mono">${esc(plan.map_file)}</span></div>
      <p>${esc(status)}</p>${overwrite ? '<p class="badbox">Daten auf dem Ziel werden überschrieben.</p>' : ''}
      </div><footer><button data-click="closeModal">Abbrechen</button><button id="rescueConfirm" class="${overwrite ? 'danger' : 'primary'}">${resumeOnly ? 'Rettung fortsetzen' : 'Rettung starten'}</button></footer>`);
    $('#modal').onclose = () => resolve(false);
    $('#rescueConfirm').onclick = () => { $('#modal').onclose = null; closeModal(); resolve(true); };
  });
}
// Einfache Rückfrage, wenn nichts gelöscht wird
function confirmAsk(title, target, text) {
  return new Promise(res => {
    openModal(`<header>${ic('lock')}<b>${esc(title)}</b></header><div class="mb"><div class="kv"><span>Ziel</span><span class="mono">${esc(target)}</span></div><p>${esc(text)}</p></div>
      <footer><button data-click="closeModal">Abbrechen</button><button class="primary" id="askOk">Starten</button></footer>`);
    $('#askOk').onclick = () => { $('#modal').onclose = null; closeModal(); res(true); };
    $('#modal').onclose = () => res(false);
  });
}
function confirmDanger(title, target, d, planArgs, umbau) {
  const word = umbau ? 'UMBAUEN' : 'LÖSCHEN';
  return new Promise(res => {
    openModal(`<header>${ic(umbau ? 'pie' : 'trash')}<b>${esc(title)}</b></header><div class="mb"><div class="badbox"><b>${umbau ? 'Partitionen werden umgebaut. Daten bleiben erhalten – bei einem Defekt des Laufwerks oder einem Fehler können sie trotzdem verloren gehen. Vorher sichern!' : 'Alle Daten auf dem Ziel gehen unwiderruflich verloren.'}</b></div>
      <div class="kv"><span>Ziel</span><span class="mono">${esc(target)}</span>${d ? `<span>Modell</span><span>${esc(d.model || '')}</span><span>Größe</span><span>${sz(d.size)}</span><span>Seriennummer</span><span class="mono">${esc(d.serial || '–')}</span>` : ''}</div>
      ${planArgs ? '<div id="confPlan" class="small" style="margin-top:8px">Vorgehen und Dauer werden ermittelt …</div>' : ''}
      <p><label for="confIn">Zum Bestätigen <b>${word}</b> eintippen:</label></p><input id="confIn" autocomplete="off"></div>
      <footer><button data-click="closeModal">Abbrechen</button><button class="danger" id="confOk" disabled>Ausführen</button></footer>`);
    const i = $('#confIn'), b = $('#confOk');
    if (planArgs) post('/api/wipe-plan', { args: planArgs, env: LANG !== 'de' ? { FPT_LANG: LANG } : {} }).then(r => {
      const el = $('#confPlan');
      if (el) el.innerHTML = (r.lines || []).map(l => `<div>${esc(l)}</div>`).join('');
    }).catch(() => { const el = $('#confPlan'); if (el) el.remove(); });
    i.focus();
    i.oninput = () => b.disabled = i.value.trim().toUpperCase() !== word;
    b.onclick = () => { $('#modal').onclose = null; closeModal(); res(true); };
    // preventDefault: Der Fokus springt beim Schließen auf „Starten“ zurück – sonst löst derselbe Tastendruck dort noch einmal aus.
    i.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); if (!b.disabled && !e.repeat) b.click(); } };
    $('#modal').onclose = () => res(false);
  });
}

// ---------- Modale Dialoge & Dateiauswahl ----------
// openModal, hideModal und closeModal: siehe a11y.js
async function pickInto(k, mode, ext) {
  readForm();
  const cur = W.val[k];
  const p = await pickFile({ mode, ext, start: cur });
  if (p) { W.val[k] = p; renderTask($('#view')); refocus('#f-' + k); }
}
function pickFile(o) {
  // o.mode: file | save | dir | any
  return new Promise(res => {
    let dir = '', sel = '', name = '', want = o.mode === 'dir' ? (o.start || '') : '';
    if (o.start) { const i = Math.max(o.start.lastIndexOf('/'), o.start.lastIndexOf('\\')); if (o.mode === 'dir') dir = o.start; else if (i > 0) { dir = o.start.slice(0, i) || '/'; name = o.start.slice(i + 1); } }
    let done = false;
    const finish = v => { if (done) return; done = true; $('#modal').onclose = null; hideModal(); res(v); };
    const load = async d => {
      let r;
      try { r = await api('/api/browse?dir=' + encodeURIComponent(d)); } catch (e) { toast(esc(e.message), 'bad'); return; }
      if (dir !== d) want = '';
      dir = r.dir;
      const ents = (r.entries || []).filter(e => e.dir || o.mode !== 'dir').filter(e => e.dir || !o.ext || !o.ext.length || o.ext.some(x => e.name.toLowerCase().endsWith(x)));
      const title = { file: 'Datei öffnen', save: 'Speichern unter', dir: 'Ordner wählen', any: 'Datei oder Ordner wählen' }[o.mode] || 'Auswählen';
      openModal(`<header>${ic('folder')}<b>${title}</b><span class="spacer"></span><button class="ghost sm" id="fbClose" aria-label="Schließen">${ic('x')}</button></header><div class="mb">
        <div class="row" style="margin-bottom:8px">${r.roots.map(x => `<button class="sm" data-go="${esc(x.path)}">${esc(x.name)}</button>`).join('')}</div>
        <div class="row" style="margin-bottom:8px"><button class="sm" data-go="${esc(r.parent)}">↑ Übergeordnet</button><span class="crumb">${esc(r.dir)}</span></div>
        ${r.error ? `<div class="badbox">${esc(r.error)}</div>` : ''}
        <div class="fb-list" role="listbox" tabindex="0" aria-label="Dateien und Ordner">${ents.map((e, i) => `<div class="fb-item" role="option" aria-selected="false" id="fb${i}" data-p="${esc(e.path)}" data-dir="${e.dir ? 1 : ''}">${ic(e.dir ? 'folder' : 'file')}<span class="n">${esc(e.name)}</span><span class="mut small">${e.dir ? '' : sz(e.size)}</span><span class="mut small">${fmtDate(e.mtime)}</span></div>`).join('') || '<div class="empty">leer</div>'}</div>
        ${o.mode === 'save' ? `<div class="field" style="margin-top:10px"><label class="f" for="fbName">Dateiname</label><input id="fbName" value="${esc(name)}"></div>` : ''}
        ${o.mode === 'dir' ? `<div class="field" style="margin-top:10px"><label class="f" for="fbDir">Ordner (auch neu – wird bei Bedarf angelegt)</label><input id="fbDir" class="mono" value="${esc(want || r.dir)}"></div>` : ''}
        </div><footer><span class="mut small" style="margin-right:auto" id="fbSel" role="status">${esc(sel)}</span><button id="fbCancel">Abbrechen</button><button class="primary" id="fbOk">${o.mode === 'dir' ? 'Diesen Ordner wählen' : o.mode === 'save' ? 'Speichern' : 'Auswählen'}</button></footer>`);
      $('#modal').onclose = () => finish(null);
      $('#fbClose').onclick = $('#fbCancel').onclick = () => finish(null);
      for (const b of $$('[data-go]')) b.onclick = () => load(b.dataset.go);
      const pick = it => { $$('.fb-item').forEach(x => { x.classList.toggle('sel', x === it); x.setAttribute('aria-selected', String(x === it)); }); sel = it.dataset.p; $('#fbSel').textContent = sel; if (o.mode === 'save' && !it.dataset.dir) $('#fbName').value = sel.split(/[\\/]/).pop(); if (o.mode === 'dir' && it.dataset.dir) $('#fbDir').value = sel; };
      const open = it => { if (it.dataset.dir) load(it.dataset.p); else if (o.mode !== 'dir') finish(it.dataset.p); };
      fileKeys($('.fb-list'), { pick, open, up: () => load(r.parent) });
      for (const i of [$('#fbName'), $('#fbDir')]) if (i) i.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); $('#fbOk').click(); } };
      $('#fbOk').onclick = () => {
        const sep = S.info.sep || '/';
        if (o.mode === 'dir') { const t = $('#fbDir').value.trim(); finish(t || dir); }
        else if (o.mode === 'save') { const n = $('#fbName').value.trim(); if (!n) return; finish(n.includes(sep) ? n : (dir.endsWith(sep) ? dir : dir + sep) + n); }
        else if (sel) finish(sel);
      };
    };
    load(dir);
  });
}

// ---------- Aufträge ----------
async function refreshJobs() {
  try { S.jobs = (await api('/api/jobs', { cache: 'no-store' })) || []; } catch (e) { return; }
  let anyDone = false; // gerade fertig geworden: Belegung und Zertifikate können sich geändert haben
  for (const j of S.jobs) {
    if (j.done && S.seenDone[j.id] === false) {
      anyDone = true;
      for (const d of S.disks) if ((j.args || []).some(a => String(a).startsWith(d.path))) (S.reread = S.reread || new Set()).add(d.path); // Inhalt kann neu sein
    }
    if (j.done && S.seenDone[j.id] === false) toast(`${j.code === 0 ? '✔' : '✖'} <b>${esc(j.title)}</b><br><span class="mut small">${j.code === 0 ? 'abgeschlossen' : 'beendet mit Fehler ' + j.code}</span>`, j.code === 0 ? 'ok' : 'bad', () => location.hash = '#/job/' + j.id);
    S.seenDone[j.id] = j.done;
  }
  if ((location.hash || '#/').split('?')[0] === '#/' && $('#dJobs')) {
    dashJobs();
    if (anyDone) { S.usage = {}; dashDisks(); dashUsage(); dashCerts(); dashTips(); }
  } else if (anyDone) S.usage = {};
  const finished = shownJob && S.jobs.find(j => j.id === shownJob.id && j.done);
  if (finished && shownJob.finish) shownJob.finish(finished);
  navHTML();
  if ((location.hash || '') === '#/jobs') viewJobs($('#view'));
}
function progHTML(items, done, code) {
  if (done) return `<div class="prog ${code === 0 ? 'ok' : 'bad'}" aria-hidden="true"><div style="width:100%"></div></div>`;
  if (!items || !items.length) return '<div class="prog ind" role="progressbar" aria-label="Fortschritt"><div></div></div>';
  return items.map(p => {
    const num = p.count ? n => String(n) : sz, amount = p.total > 0 && !(p.count && p.total === 100);
    const pct = p.total > 0 ? Math.min(100, p.done / p.total * 100) : -1;
    const info = [amount ? `${num(p.done)} von ${num(p.total)}` : p.done && !p.total ? String(p.done) : '',
      p.rate > 0 && p.total > 0 && !p.count ? `${sz(p.rate)}/s` : '', p.eta > 0 ? `noch ${dur(p.eta)}` : '', p.extra ? esc(p.extra) : ''];
    return `<div style="margin-bottom:8px"><div class="row small"><b>${esc(p.name ? p.name + ' · ' : '')}${esc(p.label || '')}</b><span class="spacer"></span>${pct >= 0 ? `<b>${pct.toFixed(1)} %</b>` : ''}</div>
      <div class="prog ${pct < 0 ? 'ind' : ''}" role="progressbar" aria-label="${esc(tr(p.label || 'Fortschritt'))}"${pct >= 0 ? ` aria-valuemin="0" aria-valuemax="100" aria-valuenow="${Math.round(pct)}"` : ''}><div style="width:${Math.max(pct, 0)}%"></div></div>
      <div class="row small mut">${info.filter(Boolean).join(' · ')}</div></div>`;
  }).join('');
}
function viewJobs(v) {
  let h = `<div class="row"><h1>Aufträge</h1><span class="spacer"></span></div><p class="sub">Laufende und abgeschlossene Vorgänge – frühere Aufträge bleiben im Verlauf (letzte 200).</p>`;
  if (!S.jobs.length) h += '<div class="card empty">Noch keine Aufträge.</div>';
  for (const j of S.jobs) h += `<a class="card job" href="#/job/${esc(j.id)}"><div class="row"><b>${esc(j.title)}</b>${j.meta && j.meta.verlauf ? ` <span class="chip" title="aus einer früheren Sitzung">${fmtDate(j.started)}</span>` : ''}<span class="spacer"></span>${j.done ? `<span class="chip ${j.code === 0 ? 'ok' : 'bad'}">${j.code === 0 ? 'fertig' : 'Fehler ' + j.code}</span>` : '<span class="chip acc">läuft</span>'}<span class="mut small">${fmtDate(j.started)}</span></div>
     <div style="margin-top:8px">${progHTML(j.progress, j.done, j.code)}</div>${!j.done && j.last ? `<div class="mono small mut" style="white-space:nowrap;overflow:hidden;text-overflow:ellipsis">${esc(j.last)}</div>` : ''}</a>`;
  if (!$('#jobList')) v.innerHTML = '<div id="jobList"></div>';
  setHTML($('#jobList'), h);
}
let shownJob = null;
async function viewJob(v, id) {
  const view = { id, close: () => {} };
  shownJob = view;
  const jobURL = '/api/job?id=' + encodeURIComponent(id);
  const j = await api(jobURL, { cache: 'no-store' }).catch(err => { if (shownJob === view) throw err; });
  if (shownJob !== view) return;
  v.innerHTML = `<div class="row"><a href="#/jobs" class="btn ghost">← Aufträge</a></div><div class="row" style="margin:8px 0 12px"><h1 style="margin:0">${esc(j.title)}</h1><span class="spacer"></span><span id="jstat" role="status"></span>
     <button class="danger" id="jstop">${ic('stop')} Abbrechen</button><button id="jforget" class="ghost">Aus Liste entfernen</button></div>
     <div class="cmd" style="margin-bottom:12px">fpt ${esc(j.args.join(' '))}</div><div class="card" id="jprog"></div><div id="jresult"></div><div id="jnext"></div><div id="jreport"></div>
     <h2>Ausgabe</h2><pre class="log" id="jlog" tabindex="0" aria-label="Ausgabe"></pre>`;
  const log = $('#jlog');
  log.textContent = '';
  const current = () => shownJob === view && $('#jlog') === log;
  const setState = (prog, done, code) => {
    if (!current()) return;
    $('#jprog').innerHTML = progHTML(prog, done, code);
    setHTML($('#jstat'), done ? `<span class="chip ${code === 0 ? 'ok' : 'bad'}">${code === 0 ? '✔ abgeschlossen' : '✖ Fehler ' + code}</span>` : '<span class="chip acc">läuft …</span>');
    $('#jstop').style.display = done ? 'none' : ''; $('#jforget').style.display = done ? '' : 'none';
  };
  setState(j.progress, j.done, j.code);
  $('#jstop').onclick = async () => { if (confirm('Vorgang abbrechen? Löschen, Rettung und Carving lassen sich später fortsetzen.')) await post('/api/stop?id=' + encodeURIComponent(id), {}); };
  $('#jforget').onclick = async () => { await post('/api/forget?id=' + encodeURIComponent(id), {}); await refreshJobs(); location.hash = '#/jobs'; };
  if (j.done) { log.textContent = (j.lines || []).join('\n'); onJobDone(j); return; }
  const stream = new EventSource('/api/stream?t=' + encodeURIComponent(T) + '&id=' + encodeURIComponent(id));
  view.close = () => stream.close();
  let done = false, loading = false, loaded = false;
  view.finish = async summary => {
    if (!current() || loaded || loading) return;
    done = true;
    stream.close();
    setState(summary.progress, true, summary.code);
    loading = true;
    try {
      const full = await api(jobURL, { cache: 'no-store' });
      if (!current()) return;
      log.textContent = (full.lines || []).join('\n');
      onJobDone(full);
      loaded = true;
    } catch (e) {
      // Bei einem Verbindungsfehler lädt die nächste Statusabfrage das Ergebnis erneut.
    } finally { loading = false; }
  };
  stream.addEventListener('open', () => { if (current() && !done) log.textContent = ''; });
  stream.addEventListener('line', e => { if (!current() || done) return; const atEnd = log.scrollTop + log.clientHeight >= log.scrollHeight - 30; log.textContent += JSON.parse(e.data) + '\n'; if (atEnd) log.scrollTop = log.scrollHeight; });
  stream.addEventListener('progress', e => { if (!done) setState(JSON.parse(e.data), false, 0); });
  stream.addEventListener('done', e => { view.finish({ code: +e.data }); refreshJobs(); });
}
function onJobDone(j) {
  renderNext($('#jnext'), j);
  if (j.args && j.args[0] === 'update' && j.args.includes('--install') && j.code === 0 && !(j.meta && j.meta.verlauf)) restartAfterUpdate($('#jresult'));
  if (j.args && j.args[0] === 'carve' && j.code !== 0 && (j.lines || []).some(l => !l.startsWith('$') && /--resume/.test(l))) renderCarveResume($('#jresult'), j);
  if (j.args && j.args[0] === 'datamap' && j.code === 0) {
    const src = '/api/datamap?t=' + encodeURIComponent(T) + '&id=' + encodeURIComponent(j.id);
    $('#jresult').innerHTML = `<div class="card" style="margin-top:12px;padding:0;overflow:hidden"><iframe src="${src}" title="Datenkarte" style="width:100%;height:760px;border:0;background:#fff"></iframe></div>
      <div class="row" style="margin-top:8px"><a class="btn ghost" href="${src}" target="_blank">In eigenem Fenster öffnen</a></div>`;
  }
  if (j.args && j.args[0] === 'hwtest') renderHWSubmit($('#jresult'), j);
  if (!$('#hwSubmit')) renderReport($('#jreport'), j);
  if (j.args && j.args[0] === 'unlock' && j.code !== 0) renderUnlockError($('#jresult'), j);
  if (j.kind === 'rescue') renderRescueResult($('#jresult'), j);
  else if (j.kind === 'undelete-scan' && j.code === 0) renderUndelete($('#jresult'), j);
  else if (j.kind === 'undelete-scan' && j.meta?.open) renderUnlockError($('#jresult'), j);
  else if (j.kind === 'undelete-scan') {
    // Gründe (✖ Fehler, ⚠ Hinweise je Partition) direkt anzeigen statt nur auf die Ausgabe zu verweisen
    const why = (j.lines || []).filter(l => /^\s*[✖⚠]/.test(l)).map(l => l.replace(/^\s*[✖⚠]\s*/, '')).slice(-8);
    $('#jresult').innerHTML = '<div class="badbox" style="margin-top:12px"><b>Die Suche ist fehlgeschlagen.</b>' +
      (why.length ? '<ul style="margin:6px 0 0 18px">' + why.map(w => `<li>${esc(w)}</li>`).join('') + '</ul>' : ' Details in der Ausgabe unten.') + '</div>';
  }
}

// Hardware-Prüfung: fertig ausgefüllten Bericht auf GitHub öffnen (am Handy über die Fernbedienung im Browser des Handys).
function renderHWSubmit(box, job) {
  const pre = 'Bericht einreichen: ';
  const line = (job.lines || []).find(l => l.startsWith(pre + 'https://github.com/FleXIT01/Festplatten/issues/new?'));
  if (!line) return;
  const link = line.slice(pre.length);
  box.innerHTML = `<div class="card ok" style="margin-top:12px"><div class="row"><h2 style="margin:0">${ic('upload')} Bericht einreichen</h2></div>
    <p class="small">Danke! Der Bericht hilft, fpt auf weiterer Hardware zu bestätigen. Übertragen wird nur, was in der Ausgabe unten unter „Das wird übertragen“ steht – die Seriennummer ist gekürzt. Auf GitHub (kostenloses Konto) nur noch „Submit new issue“ drücken; vorher lässt sich alles ändern.</p>
    <div class="row"><a class="btn primary" id="hwSubmit" target="_blank" rel="noopener">${ic('upload')} Auf GitHub einreichen</a><button class="btn" id="hwCopy">Bericht kopieren</button></div>
    <p class="small mut">${GH_HELP}</p>
    <textarea class="mono" id="hwText" readonly rows="8" style="width:100%" aria-label="Text des Berichts" hidden></textarea></div>`;
  box.querySelector('#hwSubmit').href = link;
  const text = new URL(link).searchParams.get('body') || '';
  box.querySelector('#hwCopy').onclick = () => copyText(text, box.querySelector('#hwText'));
}

// Nach dem Aktualisieren: fpt mit der neuen Fassung neu starten (gleiche Adresse) und die Seite neu laden.
async function restartAfterUpdate(box) {
  const old = S.info && S.info.version;
  box.innerHTML = `<div class="card ok" style="margin-top:12px"><b>${ic('refresh')} Aktualisiert – fpt startet neu …</b><p class="small mut" id="rsMsg" style="margin:6px 0 0">Das Fenster lädt gleich neu.</p></div>`;
  let r;
  try { r = await post('/api/restart', {}); } catch (e) { r = { error: e.message }; }
  if (r && r.error) {
    box.innerHTML = `<div class="card" style="margin-top:12px"><b>Aktualisiert.</b><p class="small" style="margin:6px 0">${esc(r.error)}</p><button class="primary" id="rsAgain">${ic('refresh')} Jetzt neu starten</button></div>`;
    $('#rsAgain').onclick = () => restartAfterUpdate(box);
    return;
  }
  for (let i = 0; i < 120; i++) {
    await new Promise(res => setTimeout(res, 500));
    try {
      const info = await api('/api/info');
      if (info && info.version && info.version !== old) { location.reload(); return; }
    } catch (e) { /* alte Fassung schon beendet, neue noch nicht bereit */ }
  }
  const m = $('#rsMsg');
  if (m) m.textContent = 'Die neue Fassung meldet sich nicht – bitte fpt von Hand neu starten.';
}

// Abgebrochenes Carving: dort weitermachen, wo es war (oder bewusst neu beginnen).
function renderCarveResume(box, job) {
  const fresh = (job.lines || []).some(l => !l.startsWith('$') && /--restart/.test(l));
  box.innerHTML = `<div class="card" style="margin-top:12px"><div class="row"><h2 style="margin:0">Suche nicht fertig</h2><span class="spacer"></span><span class="chip warn">fortsetzbar</span></div>
    <p class="small">Der Stand ist im Zielordner gesichert. „Fortsetzen“ macht dort weiter, wo die Suche aufgehört hat – die schon gefundenen Dateien bleiben. Gleiche Quelle anstecken (der Laufwerksname darf sich ändern).</p>
    <div class="row"><button class="primary" id="carveResume">${ic('play')} Carving fortsetzen</button>${fresh ? '<button id="carveRestart">Neu beginnen</button>' : ''}</div></div>`;
  const again = async flag => {
    const args = job.args.filter(a => a !== '--resume' && a !== '--restart').concat(flag);
    const r = await post('/api/run', { args, env: LANG !== 'de' ? { FPT_LANG: LANG } : {}, title: job.title, json: false, kind: job.kind || '', meta: job.meta || {} });
    await refreshJobs();
    location.hash = '#/job/' + r.id;
  };
  box.querySelector('#carveResume').onclick = () => again('--resume');
  if (fresh) box.querySelector('#carveRestart').onclick = () => { if (confirm('Den abgebrochenen Stand verwerfen und von vorne suchen?')) again('--restart'); };
}

function renderRescueResult(box, job) {
  const report = job.rescue;
  if (!report) {
    box.innerHTML = '<div class="card" style="margin-top:12px">Kein gespeicherter Rettungsstand verfügbar.</div>';
    return;
  }
  const remaining = report.bad_bytes > 0 || report.pending_bytes > 0;
  const remote = report.source.startsWith('fpt://');
  const resumeParams = new URLSearchParams({ [remote ? 'url' : 'dev']: report.source, dst: report.target, map: report.map_file, resume: '1', job: job.id });
  box.innerHTML = `<div class="card" style="margin-top:12px">
    <div class="row"><h2 style="margin:0">Rettungsergebnis</h2><span class="spacer"></span>
      <span class="chip ${remaining ? 'warn' : 'ok'}">${remaining ? 'Rettung unvollständig' : 'Vollständig gerettet'}</span></div>
    <div class="kv" style="margin-top:12px">
      <span>Gerettet</span><span>${sz(report.rescued_bytes)}</span>
      <span>Unlesbar</span><span>${sz(report.bad_bytes)}</span>
      <span>Offen</span><span>${sz(report.pending_bytes)}</span>
      <span>Quelle</span><span class="mono">${esc(report.source)}</span>
      <span>Ziel</span><span class="mono">${esc(report.target)}</span>
      <span>Mapdatei</span><span class="mono">${esc(report.map_file)}</span>
    </div>
    <div class="row" style="margin-top:12px">
      ${remaining ? `<a id="resumeRescue" class="btn primary" href="#/task/${remote ? 'remote' : 'rescue'}?${esc(resumeParams)}">Rettung fortsetzen</a>` : ''}
      ${!report.target_device ? '<button id="rescueImage">Dateien im geretteten Image suchen</button>' : ''}
      ${report.has_map ? '<button id="rescueMap">Rettungskarte</button>' : ''}
    </div>
  </div>`;
  if (box.querySelector('#rescueImage')) box.querySelector('#rescueImage').onclick = () => showRescueImage(job);
  if (box.querySelector('#rescueMap')) box.querySelector('#rescueMap').onclick = () => showRescueMap(job);
}

function rescueJobQuery(job, values = {}) {
  return new URLSearchParams({ id: job.id, lang: LANG, ...values });
}

async function showRescueImage(job) {
  openModal(`<header>${ic('search')}<b>Dateien im geretteten Image suchen</b></header>
    <div class="mb" id="rescueImageBody"><p>Partitionen werden gelesen …</p></div>
    <footer><button data-click="closeModal">Schließen</button></footer>`);
  const box = $('#rescueImageBody');
  try {
    const data = await api('/api/rescue-image?' + rescueJobQuery(job));
    const parts = data.parts.length ? data.parts : [{ index: 0 }];
    box.innerHTML = `<label class="f" for="rescuePart">Partition</label>
      <select id="rescuePart">${parts.map(p => {
        const label = p.index ? `${tr('Partition')} ${p.index} · ${p.fs || p.type} · ${sz(p.size)}${p.label ? ' · ' + p.label : ''}` : tr('Ganzes Image');
        return `<option value="${p.index}">${esc(label)}</option>`;
      }).join('')}</select>
      <div class="row" style="margin-top:12px">
        <button id="browseRescuedFiles" class="primary">Dateien suchen</button>
        ${job.rescue.has_map && (job.rescue.bad_bytes || job.rescue.pending_bytes) ? '<button id="checkAffected">Betroffene Dateien prüfen (NTFS)</button>' : ''}
      </div><div id="affectedFiles"></div>`;
    const select = box.querySelector('#rescuePart');
    const affected = box.querySelector('#checkAffected');
    const results = box.querySelector('#affectedFiles');
    box.querySelector('#browseRescuedFiles').onclick = () => {
      const query = new URLSearchParams({ dev: job.rescue.target, all: '1', part: select.value, sector: job.rescue.sector_size || '' });
      closeModal();
      location.hash = '#/task/undelete?' + query;
    };
    if (affected) {
      const update = () => {
        const part = parts.find(p => p.index === +select.value);
        affected.disabled = !!part.fs && part.fs !== 'NTFS';
        results.innerHTML = '';
      };
      select.onchange = update;
      affected.onclick = () => showAffectedFiles(job, select.value, results, affected);
      update();
    }
  } catch (e) { box.innerHTML = `<p class="badbox">${esc(e.message)}</p>`; }
}

async function showAffectedFiles(job, part, box, button) {
  const pending = document.createElement('p');
  pending.textContent = tr('NTFS-Metadaten werden geprüft …');
  box.replaceChildren(pending);
  button.disabled = true;
  try {
    const r = await api('/api/rescue-affected?' + rescueJobQuery(job, { part }));
    if (box.firstChild !== pending) return;
    const affected = r.files.filter(f => f.status !== 'unknown').length;
    const incomplete = r.metadata_incomplete || affected !== r.files.length;
    const labels = { unreadable: 'Unlesbare Bereiche', pending: 'Offene Bereiche', unknown: 'Zuordnung unklar' };
    let visible = 100;
    const draw = () => {
      box.innerHTML = `<p><b>${affected}</b> <span>möglicherweise betroffene Dateien</span></p>
        ${incomplete ? '<p class="warnbox">Zuordnung unklar. Teile der NTFS-Metadaten fehlen oder sind unvollständig.</p>' : ''}
        ${r.files.length ? `<div class="rescue-scroll"><table><thead><tr><th>Pfad</th><th>Status</th></tr></thead><tbody>
          ${r.files.slice(0, visible).map(f => `<tr><td class="mono">${esc(f.path)}</td><td>${esc(tr(labels[f.status]))}</td></tr>`).join('')}</tbody></table></div>` : ''}
        ${r.files.length > visible ? '<button id="affectedMore">Weitere Dateien anzeigen</button>' : ''}`;
      const more = box.querySelector('#affectedMore');
      if (more) more.onclick = () => { visible += 100; draw(); };
    };
    draw();
  } catch (e) {
    if (box.firstChild === pending) box.innerHTML = `<p class="badbox">${esc(e.message)}</p>`;
  } finally {
    if (box.firstChild === pending || box.childNodes.length) {
      const select = box.closest('.mb')?.querySelector('#rescuePart');
      if (select?.value === part) button.disabled = false;
    }
  }
}

async function showRescueMap(job) {
  openModal(`<header>${ic('eye')}<b>Rettungskarte</b></header><div class="mb" id="rescueMapBody"><p>Rettungskarte wird geladen …</p></div>
    <footer><button data-click="closeModal">Schließen</button></footer>`);
  const box = $('#rescueMapBody');
  const endpoint = '/api/rescue-map?';
  const labels = { rescued: 'Gerettet', unreadable: 'Unlesbar', pending: 'Offen' };
  const exact = n => BigInt(n).toLocaleString(LANG);
  try {
    const data = await api(endpoint + rescueJobQuery(job));
    box.innerHTML = `<div class="row rescue-legend">
      ${Object.entries(labels).map(([status, label]) => `<span><i class="map-${status}"></i>${esc(tr(label))}</span>`).join('')}
      <span class="spacer"></span><button id="exportRescueMap">Karte als CSV exportieren</button></div>
      <div class="rescue-grid">${data.cells.map((status, i) => {
        const label = tr('Abschnitt') + ' ' + (i + 1) + ' · ' + tr(labels[status]);
        return `<button class="map-${esc(status)}" data-map-cell="${i}" aria-label="${esc(label)}" title="${esc(label)}" aria-pressed="false"></button>`;
      }).join('')}</div>
      <div id="rescueMapDetails"></div>`;
    const cells = $$('[data-map-cell]', box);
    const details = box.querySelector('#rescueMapDetails');
    let selected;
    async function showCell(cell, from = 0) {
      selected = cell;
      for (const b of cells) b.setAttribute('aria-pressed', String(b === cell));
      details.textContent = tr('Bereiche werden geladen …');
      try {
        const r = await api(endpoint + rescueJobQuery(job, { cell: cell.dataset.mapCell, from }));
        if (selected !== cell) return;
        details.innerHTML = `<div class="rescue-scroll"><table><thead><tr><th>Startbyte</th><th>Länge (Bytes)</th><th>Status</th></tr></thead>
          <tbody>${r.rows.map(row => `<tr><td class="mono">${esc(exact(row.offset))}</td><td>${esc(exact(row.size))}</td><td>${esc(tr(labels[row.status]))}</td></tr>`).join('')}</tbody></table></div>
          <div class="row">${from > 0 ? '<button id="mapPrev">Vorherige Bereiche</button>' : ''}${r.more ? '<button id="mapNext">Weitere Bereiche</button>' : ''}</div>`;
        const prev = details.querySelector('#mapPrev'), next = details.querySelector('#mapNext');
        if (prev) prev.onclick = () => showCell(cell, Math.max(0, from - 128));
        if (next) next.onclick = () => showCell(cell, from + r.rows.length);
      } catch (e) {
        if (selected === cell) details.innerHTML = `<p class="badbox">${esc(e.message)}</p>`;
      }
    }
    for (const cell of cells) cell.onclick = () => showCell(cell);
    const first = data.cells.findIndex(status => status !== 'rescued');
    if (cells.length) showCell(cells[Math.max(first, 0)]);
    box.querySelector('#exportRescueMap').onclick = async () => {
      try {
        const csv = await api(endpoint + rescueJobQuery(job, { format: 'csv' }));
        saveBlob('rettung-' + job.id + '.csv', new Blob([csv], { type: 'text/csv' }));
      } catch (e) { toast(esc(e.message), 'bad'); }
    };
  } catch (e) { box.innerHTML = `<p class="badbox">${esc(e.message)}</p>`; }
}

// Datei aus dem Browser speichern; in der Android-App über deren Brücke (blob:-Adressen kann sie nicht laden).
function saveBlob(name, blob) {
  if (window.FptApp) {
    const r = new FileReader();
    r.onload = () => FptApp.saveBase64(name, blob.type || 'application/octet-stream', String(r.result).split(',')[1] || '');
    r.readAsDataURL(blob);
    return;
  }
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// ---------- Vorschau gefundener Dateien ----------
function fetchPreview(j, e) {
  const m = j.meta || {};
  return fetch('/api/preview', { method: 'POST', headers: { 'X-FPT-Token': T, 'Content-Type': 'application/json' }, body: JSON.stringify({ dev: m.dev, member: m.member || '', part: m.part || '', sector: m.sector || '', snapshot: m.snapshot || '', apfsvol: m.apfsvol || '', key: e.key, env: S.jobEnv[j.id] || {} }) });
}
async function previewFile(j, e) {
  if (!e) return;
  openModal(`<header>${ic('eye')}<b style="word-break:break-all">${esc(e.path)}</b></header><div class="mb" id="pv"><div class="empty">Vorschau wird geladen …</div></div><footer><button data-click="closeModal">Schließen</button></footer>`);
  let r;
  try {
    r = await fetchPreview(j, e);
  } catch (err) { r = null; }
  const box = $('#pv');
  if (!box) return;
  if (!r || !r.ok) { box.innerHTML = `<div class="badbox">${esc(r ? await r.text() : 'Vorschau nicht möglich')}</div>`; return; }
  const ct = (r.headers.get('content-type') || '').split(';')[0];
  const blob = await r.blob();
  const url = URL.createObjectURL(blob);
  const note = `<p class="mut small" style="margin-top:8px">${esc(ct)} · ${sz(blob.size)}${e.size > blob.size ? ` – nur der Anfang (${sz(blob.size)} von ${sz(e.size)})` : ''} · Original bleibt unverändert</p>`;
  if (/^image\//.test(ct)) box.innerHTML = `<img src="${url}" alt="" style="max-width:100%;max-height:64vh;display:block;margin:auto;background:#fff">` + note;
  else if (/^video\//.test(ct)) box.innerHTML = `<video controls src="${url}" style="max-width:100%;max-height:64vh;display:block;margin:auto"></video>` + note;
  else if (/^audio\//.test(ct)) box.innerHTML = `<audio controls src="${url}" style="width:100%"></audio>` + note;
  else if (/pdf/.test(ct)) box.innerHTML = `<iframe src="${url}" style="width:100%;height:64vh;border:0"></iframe>` + note;
  else {
    const buf = new Uint8Array(await blob.arrayBuffer());
    let ctrl = 0;
    for (const b of buf.slice(0, 4096)) if (b < 9 || (b > 13 && b < 32)) ctrl++;
    if (ctrl <= 4) {
      let txt;
      try { txt = new TextDecoder('utf-8', { fatal: true }).decode(buf.slice(0, 200000)); } catch (_) { txt = new TextDecoder('windows-1252').decode(buf.slice(0, 200000)); }
      box.innerHTML = `<pre class="log" style="max-height:62vh;white-space:pre-wrap">${esc(txt)}</pre>` + note;
    } else {
      let h = '';
      const n = Math.min(buf.length, 4096);
      for (let o = 0; o < n; o += 16) {
        const row = buf.slice(o, Math.min(o + 16, n));
        h += o.toString(16).padStart(8, '0') + '  ' + [...row].map(b => b.toString(16).padStart(2, '0')).join(' ').padEnd(48) + '  ' + [...row].map(b => b >= 32 && b < 127 ? String.fromCharCode(b) : '.').join('') + '\n';
      }
      box.innerHTML = `<p class="small mut">Keine Bild-, Text- oder Medienvorschau möglich – Anfang der Datei (Hex):</p><pre class="log" style="max-height:58vh">${esc(h)}</pre>` + note;
    }
  }
  const md = $('#modal');
  const prev = md.onclose;
  md.onclose = () => { URL.revokeObjectURL(url); prev && prev(); };
}

// ---------- Undelete-Ergebnisse ----------
async function loadThumb(j, el, e) {
  if (!e) return;
  try {
    const r = await fetchPreview(j, e);
    if (!r.ok) { el.innerHTML = '<span class="mut small">—</span>'; return; }
    const blob = await r.blob();
    if (!/^image\//.test((r.headers.get('content-type') || ''))) { el.innerHTML = '<span class="mut small">—</span>'; return; }
    const url = URL.createObjectURL(blob);
    el.innerHTML = `<img src="${url}" alt="" style="max-width:100%;max-height:110px;object-fit:cover">`;
  } catch (_) { el.innerHTML = '<span class="mut small">—</span>'; }
}
function fileKind(p) {
  const e = (p.split('.').pop() || '').toLowerCase();
  if (/^(jpg|jpeg|png|gif|bmp|tif|tiff|heic|webp|raw|nef|cr2|cr3|arw|dng|psd)$/.test(e)) return 'Bilder';
  if (/^(mp4|mov|mkv|avi|wmv|flv|m4v|3gp|webm)$/.test(e)) return 'Video';
  if (/^(mp3|flac|wav|ogg|aac|m4a|wma|aif|aiff)$/.test(e)) return 'Audio';
  if (/^(doc|docx|xls|xlsx|ppt|pptx|pdf|odt|ods|rtf|txt|csv)$/.test(e)) return 'Dokumente';
  if (/^(zip|rar|7z|tar|gz|bz2|xz|cab)$/.test(e)) return 'Archive';
  return 'Sonstige';
}
function isImg(p) { return /\.(jpg|jpeg|png|gif|bmp)$/i.test(p); }
function renderUndelete(box, j) {
  const list = Array.isArray(j.result) ? j.result : [];
  const st = { q: '', mode: j.meta?.open ? 'live' : j.meta?.all ? 'all' : 'del', sort: 'path', dir: 1, sel: new Set(), limit: 500, kind: '', minsz: 0, gallery: false };
  S.results[j.id] = st;
  const kinds = [...new Set(list.map(e => fileKind(e.path)))].sort();
  const draw = () => keepFocus(box, redraw);
  const redraw = () => {
    let rows = list.filter(e => (st.mode === 'all' || (st.mode === 'del' ? e.deleted : st.mode === 'good' ? e.deleted && /^gut/.test(e.chance) : !e.deleted)) && (!st.q || e.path.toLowerCase().includes(st.q))
      && (!st.kind || fileKind(e.path) === st.kind) && (!st.minsz || e.size >= st.minsz));
    rows.sort((a, b) => { const x = a[st.sort], y = b[st.sort]; return (x > y ? 1 : x < y ? -1 : 0) * st.dir; });
    const selSize = list.filter(e => st.sel.has(e.key)).reduce((a, e) => a + e.size, 0);
    const shown = rows.slice(0, st.limit);
    const th = (k, t) => `<th aria-sort="${st.sort === k ? (st.dir > 0 ? 'ascending' : 'descending') : 'none'}"><button type="button" class="sort" data-s="${k}">${t}${st.sort === k ? `<span aria-hidden="true">${st.dir > 0 ? ' ▲' : ' ▼'}</span>` : ''}</button></th>`;
    const top = $('#uscroll') ? $('#uscroll').scrollTop : 0;
    box.innerHTML = `<h2>${j.meta?.open ? 'Dateien auf dem Laufwerk' : 'Gefundene Dateien'} <span class="chip">${list.length}</span>${j.meta?.open ? '' : ` <span class="chip">${list.filter(e => e.deleted).length} gelöscht</span>`}</h2>
     <div class="card" style="padding:12px"><div class="row" style="margin-bottom:10px"><input id="uq" aria-label="Suchen (Pfad oder Name) …" placeholder="Suchen (Pfad oder Name) …" value="${esc(st.q)}" style="max-width:320px">
      <select id="um" aria-label="Anzeigen" style="max-width:220px"${j.meta?.open ? ' hidden' : ''}><option value="del">nur gelöschte</option><option value="good">gelöscht, gute Chance</option><option value="live">nur vorhandene</option><option value="all">alle</option></select>
      <select id="uk" aria-label="Dateityp" style="max-width:160px"><option value="">alle Typen</option>${kinds.map(k => `<option value="${k}">${k}</option>`).join('')}</select>
      <select id="usz" aria-label="Größe" style="max-width:160px"><option value="0">jede Größe</option><option value="10240">ab 10 KB</option><option value="102400">ab 100 KB</option><option value="1048576">ab 1 MB</option><option value="10485760">ab 10 MB</option></select>
      <button class="sm" id="uall">Alle sichtbaren wählen</button><button class="sm ghost" id="unone">Auswahl leeren</button><button class="sm" id="ugood"${j.meta?.open ? ' hidden' : ''} title="Alle gelöschten mit guter Chance">Gute Chance wählen</button>
      <button class="sm ghost" id="ugal">${st.gallery ? 'Liste' : 'Miniaturen'}</button><span class="spacer"></span>
      <span class="mut">${st.sel.size} ausgewählt · ${sz(selSize)}</span><button class="primary" id="urec" ${st.sel.size ? '' : 'disabled'}>${j.meta?.open ? ic('copy') + ' In Ordner kopieren …' : ic('life') + ' Wiederherstellen …'}</button></div>
      <div id="uscroll" tabindex="0" role="region" aria-label="Gefundene Dateien" style="max-height:56vh;overflow:auto;border:1px solid var(--line);border-radius:8px"><table><thead><tr><td></td>${th('path', 'Pfad')}${th('size', 'Größe')}${th('modified', 'Geändert')}${j.meta?.open ? '' : th('chance', 'Chance')}<td></td></tr></thead><tbody id="utbody">
      ${shown.map(e => `<tr><td><input type="checkbox" aria-label="${esc(e.path)}" data-key="${esc(e.key)}" ${st.sel.has(e.key) ? 'checked' : ''}></td><td class="mono small" style="word-break:break-all">${esc(e.path)}${e.note ? `<div class="mut">${esc(e.note)}</div>` : ''}</td><td>${sz(e.size)}</td><td class="small">${fmtDate(e.modified)}</td>
        ${j.meta?.open ? '' : `<td><span class="chip ${/^gut|^vorhanden/.test(e.chance) ? 'ok' : /^teil/.test(e.chance) ? 'warn' : /überschr|verloren/.test(e.chance) ? 'bad' : ''}">${esc(e.chance)}</span></td>`}
        <td>${e.size > 0 ? `<button class="sm ghost" data-pv="${esc(e.key)}" title="Vorschau" aria-label="${esc(tr('Vorschau'))}: ${esc(base(e.path))}">${ic('eye')}</button>` : ''}</td></tr>`).join('') || `<tr><td colspan="6" class="empty">${j.meta?.open && !list.length ? 'Das Kennwort stimmt. Auf dem Laufwerk liegen noch keine Dateien.' : 'Keine Treffer'}</td></tr>`}
      </tbody></table>${rows.length > shown.length ? `<div class="empty"><button id="umore">${rows.length - shown.length} weitere anzeigen</button></div>` : ''}</div></div>`;
    if (st.gallery) {
      const imgs = shown.filter(e => isImg(e.path));
      const tb = $('#utbody');
      if (tb) tb.closest('table').outerHTML = `<div id="ugrid" style="display:grid;grid-template-columns:repeat(auto-fill,minmax(130px,1fr));gap:8px">${
        imgs.map(e => `<div class="card" style="padding:6px;text-align:center"><button type="button" class="thumb" data-pv="${esc(e.key)}" aria-label="${esc(tr('Vorschau'))}: ${esc(base(e.path))}" style="height:110px;width:100%;padding:0;display:flex;align-items:center;justify-content:center;cursor:pointer;background:var(--bg2);border-radius:6px;overflow:hidden" title="${esc(e.path)}"><span class="mut small">${ic('eye')}</span></button>
        <label class="small" style="display:flex;gap:4px;align-items:center;justify-content:center;margin-top:4px"><input type="checkbox" data-key="${esc(e.key)}" ${st.sel.has(e.key) ? 'checked' : ''}>${esc(base(e.path))}</label></div>`).join('') || '<div class="empty">Keine Bilder unter den Treffern</div>'}</div>`;
      const io = new IntersectionObserver((ents, obs) => { for (const en of ents) if (en.isIntersecting) { obs.unobserve(en.target); loadThumb(j, en.target, imgs.find(x => x.key === en.target.dataset.pv)); } }, { rootMargin: '200px' });
      for (const t of $$('#ugrid .thumb')) io.observe(t);
    }
    if ($('#uscroll')) $('#uscroll').scrollTop = top; // sonst springt die Liste bei jedem Häkchen nach oben
    $('#um').value = st.mode;
    $('#uq').oninput = e => { st.q = e.target.value.toLowerCase(); const pos = e.target.selectionStart; draw(); const q = $('#uq'); q.focus(); q.setSelectionRange(pos, pos); };
    $('#um').onchange = e => { st.mode = e.target.value; draw(); };
    if ($('#uk')) { $('#uk').value = st.kind; $('#uk').onchange = e => { st.kind = e.target.value; draw(); }; }
    if ($('#usz')) { $('#usz').value = String(st.minsz); $('#usz').onchange = e => { st.minsz = +e.target.value; draw(); }; }
    $('#ugal').onclick = () => { st.gallery = !st.gallery; draw(); };
    $('#ugood').onclick = () => { list.forEach(e => { if (e.deleted && /^gut/.test(e.chance)) st.sel.add(e.key); }); draw(); };
    $('#uall').onclick = () => { rows.forEach(e => st.sel.add(e.key)); draw(); };
    $('#unone').onclick = () => { st.sel.clear(); draw(); };
    if ($('#umore')) $('#umore').onclick = () => { st.limit += 2000; draw(); };
    for (const c of $$('.sort', box)) c.onclick = () => { const k = c.dataset.s; st.dir = st.sort === k ? -st.dir : 1; st.sort = k; draw(); };
    for (const c of $$('input[data-key]', box)) c.onchange = () => { c.checked ? st.sel.add(c.dataset.key) : st.sel.delete(c.dataset.key); draw(); };
    for (const b of $$('[data-pv]', box)) b.onclick = () => previewFile(j, list.find(e => e.key === b.dataset.pv));
    $('#urec').onclick = async () => {
      const out = await pickFile({ mode: 'dir', start: S.info.outDir + (S.info.sep || '/') + base(j.meta && j.meta.dev).replace(/\.[^.]*$/, '') });
      if (!out) return;
      const m = j.meta || {};
      if (m.dev && out.startsWith(m.dev)) { toast('Bitte einen Zielordner auf einem anderen Laufwerk wählen.', 'bad'); return; }
      const f = await post('/api/tempfile', [...st.sel].join('\n'));
      const args = ['undelete', m.dev, '--all', '--select', f.path, '--out', out];
      if (m.member) args.push('--member', m.member);
      if (m.part) args.push('--part=' + m.part);
      if (m.sector) args.push('--sector-size=' + m.sector);
      if (m.snapshot) args.push('--snapshot', m.snapshot);
      if (m.apfsvol) args.push('--apfs-volume', m.apfsvol);
      const r = await post('/api/run', { args, env: S.jobEnv[j.id] || {}, title: `${m.open ? 'Kopieren' : 'Wiederherstellen'} (${st.sel.size} Dateien) – ${base(m.dev)}` });
      refreshJobs();
      location.hash = '#/job/' + r.id;
    };
  };
  draw();
}

// ---------- Zertifikate ----------
async function viewCerts(v, dir) {
  const g = routeGen;
  const r = await api('/api/certs' + (dir ? '?dir=' + encodeURIComponent(dir) : ''));
  if (!stillShown(g)) return;
  let h = `<div class="row"><h1>Zertifikate</h1><span class="spacer"></span><a class="btn" href="#/task/certchain?dir=${encodeURIComponent(r.dir)}">${ic('shield')} Prüfkette prüfen</a><button id="cdir">${ic('folder')} Ordner wählen …</button></div><p class="sub mono small">${esc(r.dir)}</p>`;
  if (!r.certs.length) h += '<div class="card empty">Keine Zertifikate in diesem Ordner. Sie entstehen beim sicheren Löschen.</div>';
  else {
    if (r.chainLen > 0) {
      h += r.chainIntact
        ? `<div class="card ok" style="padding:10px 14px">${ic('shield')} <span>Prüfkette lückenlos und unverändert.</span> <span class="mut small">(${r.chainLen})</span></div>`
        : `<div class="card bad" style="padding:10px 14px">${ic('shield')} <span>Prüfkette unterbrochen oder verändert.</span> <span class="mut small">(${r.chainLen})</span></div>`;
    }
    h += `<div class="card" style="padding:0;overflow:auto"><table><thead><tr><th>Nr.</th><th>Datum</th><th>Gerät</th><th>Seriennummer</th><th>Verfahren</th><th>Ergebnis</th><th>Signatur</th><th></th></tr></thead><tbody>`;
    for (const c of r.certs) {
      const seq = c.seq ? (c.chain_err ? `<span class="chip bad" title="${esc(c.chain_err)}">${c.seq} ⚠</span>` : `<span class="chip ok">${c.seq}</span>`) : '';
      const det = [];
      if (c.level) det.push(`NIST 800-88 Rev. 2 / IEEE 2883: ${esc(c.level)}`);
      if (c.confidence) det.push(`Konfidenz: ${esc(c.confidence)}`);
      if (c.timestamp) det.push(c.ts_bad ? `<span class="bad">RFC 3161: ${esc(c.timestamp)}</span>` : `RFC 3161: ${esc(c.timestamp)}`);
      if (c.smart) det.push(`SMART: ${esc(c.smart)}`);
      if (c.hpa) det.push(`HPA: ${esc(c.hpa)}`);
      if (c.dco) det.push(`DCO: ${esc(c.dco)}`);
      h += `<tr><td>${seq}</td><td class="small">${fmtDate(c.created)}</td><td>${esc(c.device || c.kind)}</td><td class="mono small">${esc(c.serial || '')}</td><td class="small">${esc(c.standard)}</td>
      <td><span class="chip ${/ERFOLG/.test(c.result) ? 'ok' : 'bad'}">${esc(c.result)}</span></td><td><span class="chip ${c.valid ? 'ok' : 'bad'}">${c.valid ? 'gültig' : 'ungültig'}</span></td>
      <td class="row">${c.html ? `<button class="sm" data-open="${esc(c.html)}">Anzeigen / Drucken</button>` : ''}${c.pdf ? `<button class="sm" data-open="${esc(c.pdf)}">PDF ⭳</button>` : ''}<button class="sm ghost" data-open="${esc(c.file)}">JSON</button></td></tr>`;
      if (det.length) h += `<tr class="sub"><td></td><td colspan="7" class="small mut">${det.join(' · ')}</td></tr>`;
    }
    h += '</tbody></table></div>';
  }
  v.innerHTML = h;
  $('#cdir').onclick = async () => { const d = await pickFile({ mode: 'dir', start: r.dir }); if (d) viewCerts(v, d); };
  for (const b of $$('[data-open]')) b.onclick = () => openCert(b.dataset.open);
}
// Zertifikat anzeigen bzw. (PDF) speichern
async function openCert(p) {
  const url = '/api/certfile?t=' + encodeURIComponent(T) + '&path=' + encodeURIComponent(p);
  if (!/\.pdf$/i.test(p)) { window.open(url, '_blank'); return; }
  if (S.info.local) {
    // Lokal legt fpt das PDF selbst im Download-Ordner ab – das App-Fenster hat keine Download-Leiste
    // und würde dafür ein Zusatzfenster bzw. einen Speichern-Dialog öffnen.
    try {
      const r = await api('/api/certsave?path=' + encodeURIComponent(p), { method: 'POST' });
      certSaved(r.path, r.dir);
    } catch (e) { toast('PDF konnte nicht gespeichert werden: ' + esc(e.message), 'bad'); }
    return;
  }
  const name = p.split(/[\\/]/).pop();
  if (window.FptApp) { FptApp.download(new URL(url, location.href).href, name); return; } // Android-App: in Downloads
  const a = document.createElement('a'); a.href = url; a.download = name; document.body.appendChild(a); a.click(); a.remove();
}

// Hinweis nach dem Speichern eines Zertifikat-PDFs, mit „Öffnen“ und „Ordner öffnen“.
function certSaved(path, dir) { savedToast('PDF gespeichert in Downloads:', path, dir, true); }

// Hinweis nach dem Speichern im Download-Ordner; „Öffnen“ nur für Dateien, die fpt öffnen darf.
function savedToast(msg, path, dir, canOpen) {
  const open = q => api('/api/open?path=' + encodeURIComponent(q), { method: 'POST' }).catch(e => toast(esc(e.message), 'bad'));
  const t = document.createElement('div');
  t.className = 'toast ok';
  t.innerHTML = `<div>${esc(msg)}<br><span class="mono small">${esc(path)}</span></div>
    <div class="row" style="margin-top:8px">${canOpen ? '<button class="sm" data-a="file">Öffnen</button>' : ''}<button class="sm ghost" data-a="dir">Ordner öffnen</button></div>`;
  if (canOpen) $('[data-a=file]', t).onclick = e => { e.stopPropagation(); open(path); t.remove(); };
  $('[data-a=dir]', t).onclick = e => { e.stopPropagation(); open(dir); t.remove(); };
  toastKeys(t, 15000);
}

// ---------- Info ----------
function viewAbout(v) {
  const i = S.info;
  v.innerHTML = `<h1>Info & Hilfe</h1><p class="sub">Festplatten-Toolkit ${esc(i.version)} – sicher löschen, retten, entschlüsseln, klonen, diagnostizieren. Freie Software unter der Apache-Lizenz 2.0.</p>
   <div class="grid g2"><div class="card"><h2 class="h3">Diese Sitzung</h2><div class="kv"><span>Rechner</span><span>${esc(i.host)}</span><span>System</span><span>${esc(i.os)} / ${esc(i.arch)}</span>
    <span>Rechte</span><span>${i.admin ? '<span class="chip ok">Administrator/Root</span>' : '<span class="chip warn">eingeschränkt</span>'}</span><span>Zertifikate</span><span class="mono small">${esc(i.certDir)}</span><span>Rettungsziel</span><span class="mono small">${esc(i.outDir)}</span>
    <span>Bootbausteine</span><span class="mono small">${esc(i.assets || 'nicht vorhanden – werden bei Bedarf automatisch geladen (Multiboot/BIOS-Start)')}</span></div></div>
   <div class="card"><h2 class="h3">Version & Aktualisierung</h2><p class="mut">Installiert: <b>${esc(i.version)}</b></p><div class="row" style="margin:6px 0"><button class="btn" id="updBtn">${ic('refresh')} Auf neue Version prüfen</button></div><div id="updRes" class="small mut">Die Prüfung fragt nur die Veröffentlichungen des Projekts ab – es werden keine persönlichen Daten gesendet.</div></div>
   <div class="card"><h2 class="h3">Sicherheit</h2><ul style="margin:0;padding-left:18px"><li>Das Systemlaufwerk ist gegen Schreiben gesperrt.</li><li>Zerstörerische Aktionen verlangen das Eintippen von „LÖSCHEN“.</li><li>Rettungsfunktionen lesen nur von der Quelle.</li><li>Kennwörter werden nicht in Befehlszeilen übergeben.</li><li>Die Oberfläche ist nur von diesem Rechner aus erreichbar.</li></ul></div>
   <div class="card"><h2 class="h3">Tipps</h2><ul style="margin:0;padding-left:18px"><li>Gelöschte Dateien nie auf dasselbe Laufwerk retten.</li><li>Defekte Platten zuerst als Image sichern („Defektes Laufwerk sichern“), dann am Image arbeiten.</li><li>SSDs: Hardware-Löschung (Sanitize) ist schneller und gründlicher als Überschreiben.</li><li>Schritt-für-Schritt-Anleitung und Handbuch: siehe „Erste Schritte“.</li></ul></div>
   <div class="card"><h2 class="h3">Am Handy</h2><ul style="margin:0 0 10px;padding-left:18px"><li><b>Android-App</b> – installieren, dann den QR-Code mit der Kamera scannen und „Mit fpt öffnen“ wählen. Ohne Zertifikatswarnung, merkt sich das Live-System.</li><li><b>Web-App</b> (Android und iPhone) – im Browsermenü „Zum Startbildschirm hinzufügen“ (iPhone: Teilen → „Zum Home-Bildschirm“). Nach einem Neustart von fpt den QR-Code neu scannen.</li></ul>
    <a class="btn" href="https://github.com/FleXIT01/Festplatten/releases/latest" target="_blank" rel="noopener">Android-App laden</a></div>
   <div class="card"><h2 class="h3">Problem melden</h2><p class="mut">Etwas funktioniert nicht (z. B. Netzwerk, WLAN, ein Laufwerk wird nicht erkannt)? Die Diagnose sammelt Netzwerkkarten mit Treiber und Zustand, Geräte ohne Treiber, Kernel-Meldungen, Laufwerke und Boot-Modus in einer ZIP-Datei – ohne Kennwörter, Schlüssel oder Dateiinhalte. Einfach mitschicken.</p>
    <div class="row" style="margin:6px 0"><button class="btn" id="diagBtn">${ic('download')} Diagnose ${i.local ? 'speichern' : 'herunterladen'}</button></div><div id="diagRes" class="small mut"></div><p class="small mut">Die ZIP-Datei kannst du auf GitHub einfach in das Textfeld ziehen.</p><div id="aboutReport"></div></div>
   <div class="card"><h2 class="h3">Kommandozeile</h2><p class="mut">Jeder Assistent zeigt den entsprechenden Befehl – für Skripte und Wiederholung. Alle Befehle: <span class="mono">fpt help</span></p></div>
   <div class="card"><h2 class="h3">Erste Schritte</h2><ol style="margin:0 0 10px;padding-left:20px"><li><b>Übersicht</b>: alle Laufwerke mit Größe und Gesundheit – ein Klick zeigt Details und Aktionen.</li><li><b>Aufgabe wählen</b> (links), z. B. „Sicher löschen“ oder „Datenrettung“.</li><li><b>Assistent ausfüllen</b> – rechts steht, was passieren wird; „Ausführen“ startet.</li><li><b>Fortschritt</b> unter „Aufträge“; fpt meldet, wenn etwas fertig ist.</li></ol>
    <a class="btn" href="https://github.com/FleXIT01/Festplatten/blob/main/docs/ANLEITUNG.md" target="_blank" rel="noopener">Anleitung öffnen</a> <a class="btn ghost" href="https://github.com/FleXIT01/Festplatten/blob/main/docs/HANDBUCH.md" target="_blank" rel="noopener">Handbuch</a></div>
   <div class="card"><h2 class="h3">Einrichten</h2>${i.os === 'darwin'
      ? '<p class="mut">„Festplatten-Toolkit.app“ in den Ordner „Programme“ ziehen – dann startet fpt per Klick aus dem Launchpad.</p>'
      : `<p class="mut">${i.os === 'windows' ? 'Verknüpfung im Startmenü und auf dem Desktop anlegen' : 'Eintrag „Festplatten-Toolkit“ im Anwendungsmenü anlegen'} – danach startet fpt per Klick, ohne Terminal.</p><button class="btn" id="instBtn">Einrichten</button>`}</div></div>`;
  const ib = $('#instBtn');
  if (ib) ib.onclick = async () => {
    const r = await post('/api/run', { args: ['install-desktop'], title: 'Einrichten (Startmenü/Verknüpfung)' });
    refreshJobs();
    location.hash = '#/job/' + r.id;
  };
  renderReport($('#aboutReport'));
  const db = $('#diagBtn');
  if (db) db.onclick = async () => {
    db.disabled = true; $('#diagRes').textContent = 'Sammle …';
    try {
      if (i.local) {
        const r = await api('/api/support', { method: 'POST' });
        $('#diagRes').innerHTML = `Gespeichert in Downloads: <span class="mono">${esc(r.path)}</span>`;
        savedToast('Diagnose gespeichert in Downloads:', r.path, r.dir, false);
      } else {
        const url = '/api/support?t=' + encodeURIComponent(T), name = 'fpt-diagnose.zip';
        if (window.FptApp) FptApp.download(new URL(url, location.href).href, name);
        else { const a = document.createElement('a'); a.href = url; a.download = ''; document.body.appendChild(a); a.click(); a.remove(); }
        $('#diagRes').textContent = 'Die Datei wird auf dieses Gerät heruntergeladen (Ordner „Downloads“).';
      }
    } catch (e) { $('#diagRes').textContent = ''; toast('Diagnose nicht möglich: ' + esc(e.message), 'bad'); }
    db.disabled = false;
  };
  const ub = $('#updBtn'), ur = $('#updRes');
  if (ub) ub.onclick = async () => {
    ub.disabled = true; ur.className = 'small mut'; ur.textContent = 'Prüfe …';
    try {
      const r = await api('/api/update');
      if (r.error) { ur.className = 'small'; ur.innerHTML = `Prüfung nicht möglich: ${esc(r.error)}`; }
      else if (r.newer) {
        ur.className = 'small';
        const page = r.url ? `<a href="${esc(r.url)}" target="_blank" rel="noopener">Seite der Veröffentlichung</a>` : '';
        ur.innerHTML = `<div class="card ok" style="padding:10px 14px;margin-top:6px">${ic('shield')} <b>Neue Version ${esc(r.latest)} verfügbar</b> (installiert: ${esc(r.current)}).
          ${r.install ? `<div class="row" style="margin-top:8px"><button class="primary" id="updInstall">${ic('refresh')} Jetzt aktualisieren</button></div><p class="small mut" style="margin:6px 0 0">Lädt ${esc(r.asset)}, prüft die Prüfsumme, testet die neue Fassung und startet fpt neu. ${page}</p>`
            : `<p class="small" style="margin:6px 0 0">${esc(r.installProblem || '')} ${page}</p>`}</div>${r.notes ? `<details style="margin-top:8px"><summary>Neuerungen</summary><pre class="mono small" style="white-space:pre-wrap;margin:6px 0">${esc(r.notes)}</pre></details>` : ''}`;
        const ib2 = $('#updInstall');
        if (ib2) ib2.onclick = async () => {
          ib2.disabled = true;
          try {
            const j = await post('/api/run', { args: ['update', '--install'], title: 'fpt aktualisieren' });
            refreshJobs();
            location.hash = '#/job/' + j.id;
          } catch (e) { ib2.disabled = false; toast('Aktualisieren nicht möglich: ' + e.message); }
        };
      } else if (!r.latest) { ur.className = 'small ok'; ur.innerHTML = `${ic('shield')} Keine Veröffentlichung gefunden – die installierte Fassung (${esc(r.current)}) ist die neueste bekannte.`; }
      else { ur.className = 'small ok'; ur.innerHTML = `${ic('shield')} fpt ist aktuell (${esc(r.current)}).`; }
    } catch (e) { ur.className = 'small'; ur.textContent = 'Prüfung fehlgeschlagen (keine Verbindung?).'; }
    ub.disabled = false;
  };
}

// ---------- Fallakte ----------
function setCase(dir) {
  S.fall = dir || '';
  if (S.fall) localStorage.setItem('fptFall', S.fall); else localStorage.removeItem('fptFall');
  post('/api/case', { dir: S.fall }).catch(() => { }); // in fpt gespeichert: bleibt über Neustarts aktiv (neuer Port = neuer Browser-Speicher)
  renderBanner();
}
function renderBanner() {
  let h = '';
  if (!S.info.admin) h += '<div class="warnbox">fpt läuft ohne Administrator-/Root-Rechte – Laufwerke können nicht gelesen oder geschrieben werden. Unter Windows „Als Administrator ausführen“, sonst mit <span class="mono">sudo fpt gui</span> starten.</div>';
  if (S.info.oldOS) h += `<div class="warnbox" id="oldOS"><b>${esc(S.info.oldOS)}</b> <span>bekommt keine Sicherheitsupdates mehr. Am besten vom Internet trennen oder den fpt-Live-Stick verwenden. Die Fernbedienung ist hier gesperrt.</span></div>`;
  if (S.fall) h += `<div class="infobox" style="display:flex;gap:10px;align-items:center">${ic('shield')}<span>Aktive Fallakte: <b class="mono">${esc(S.fall)}</b> – alle Aufträge werden dort protokolliert.</span><span class="spacer"></span><button class="sm ghost" data-click="setCase">Schließen</button></div>`;
  $('#banner').innerHTML = h;
}

// ---------- Start ----------
function applyTheme() { const t = S.theme || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'); document.documentElement.dataset.theme = t; }
$('#themeBtn').onclick = () => { S.theme = (document.documentElement.dataset.theme === 'dark') ? 'light' : 'dark'; localStorage.setItem('fptTheme', S.theme); post('/api/prefs', { theme: S.theme }).catch(() => { }); applyTheme(); };
$('#quitBtn').onclick = async () => { const n = S.jobs.filter(j => !j.done).length; if (!confirm(n ? `Es laufen noch ${n} Aufträge – sie werden abgebrochen. Beenden?` : 'fpt beenden?')) return; await post('/api/quit', {}); document.body.innerHTML = '<div class="empty" style="padding-top:30vh">fpt wurde beendet. Dieses Fenster kann geschlossen werden.</div>'; setTimeout(() => window.close(), 400); };
async function livePower(what) {
  const n = S.jobs.filter(j => !j.done).length;
  const q = (what === 'reboot' ? 'Rechner jetzt neu starten?' : 'Rechner jetzt ausschalten?');
  const warn = 'Das Live-System vergisst dabei alles – Zertifikate vorher sichern.';
  if (!confirm(tr(q) + '\n\n' + tr(warn) + (n ? '\n' + tr('Laufende Aufträge werden abgebrochen:') + ' ' + n : ''))) return;
  try { await post('/api/power', { what }); } catch (e) { alert(e.message); return; }
  document.body.innerHTML = `<div class="empty" style="padding-top:30vh">${esc(what === 'reboot' ? 'Der Rechner startet neu.' : 'Der Rechner wird ausgeschaltet.')}</div>`;
}
$('#rebootBtn').onclick = () => livePower('reboot');
$('#poweroffBtn').onclick = () => livePower('poweroff');
window.addEventListener('beforeunload', e => { if (S.jobs.some(j => !j.done)) { e.preventDefault(); e.returnValue = ''; } });
window.addEventListener('hashchange', route);
$('#menuBtn').onclick = () => drawer(true);
$('#scrim').onclick = () => drawer(false);
$('#nav').addEventListener('click', e => { if (e.target.closest('a')) drawer(false); });
window.addEventListener('hashchange', () => drawer(false));
(async () => {
  applyTheme();
  let c = null, g;
  try {
    [S.info, S.methods, c] = await Promise.all([api('/api/info'), api('/api/methods'), api('/api/case').catch(() => null)]); S.methods = S.methods || [];
    g = routeGen;
  } catch (e) { $('#view').innerHTML = `<div class="badbox">Verbindung zu fpt fehlgeschlagen: ${esc(e.message)}</div>`; return; }
  if (S.info.live && S.info.rights !== 'lesen' && S.info.rights !== 'retten') { $('#rebootBtn').hidden = false; $('#poweroffBtn').hidden = false; }
  if (c) { S.fall = c.dir || ''; if (S.fall) localStorage.setItem('fptFall', S.fall); else localStorage.removeItem('fptFall'); } // aktive Fallakte aus fpt (gilt über Neustarts)
  post('/api/heartbeat', {}).catch(() => { }); // sofort melden: Fenster ist geladen
  setInterval(() => post('/api/heartbeat', {}).catch(() => { }), 20000);
  // Fenster wird geschlossen (oder neu geladen): fpt Bescheid geben. Unter Windows übergibt Edge das
  // Fenster einem eigenen Prozess – fpt erkennt das Schließen dann nur an dieser Meldung.
  window.addEventListener('pagehide', () => { try { navigator.sendBeacon('/api/bye?t=' + encodeURIComponent(T), ''); } catch (e) { } });
  renderBanner();
  await refreshJobs();
  S.mark = (await api('/api/disk-mark').catch(() => ({}))).mark; // vor der Liste: was danach angesteckt wird, fällt auf
  await loadDisks(false).catch(() => { });
  // Inzwischen schon einen Assistenten geöffnet? Nur die Laufwerke nachtragen, sonst wären Eingaben weg und ein
  // gerade geklickter Start bräche ab.
  if (routeGen !== g && location.hash.startsWith('#/task/') && $('#form')) showDisks([]);
  else route();
  setInterval(refreshJobs, 2000);
  setInterval(watchDisks, 2000);
  document.addEventListener('visibilitychange', watchDisks);
})();
