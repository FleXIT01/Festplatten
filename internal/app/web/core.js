'use strict';
// Festplatten-Toolkit – Oberfläche (ohne Fremdbibliotheken)
// Grundlagen: Zustand, Server, Texte, Meldungen, Symbole

const T = new URLSearchParams(location.search).get('t') || sessionStorage.getItem('fptT') || '';
sessionStorage.setItem('fptT', T);
const S = { fall: localStorage.getItem('fptFall') || '', info: {}, disks: [], diskSmart: false, methods: [], jobs: [], seenDone: {}, results: {}, jobEnv: {}, theme: (window.FPT_PREFS && FPT_PREFS.theme) || localStorage.getItem('fptTheme') || '' };

// ---------- Hilfen ----------
async function api(path, opts = {}) {
  opts.headers = Object.assign({ 'X-FPT-Token': T }, opts.headers || {});
  const r = await fetch(path, opts);
  if (!r.ok) throw Object.assign(new Error((await r.text()) || r.statusText), { reason: r.headers.get('X-FPT-Grund') || '' });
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
// Was bei fehlenden Rechten hilft – für das Banner und die Seite eines Laufwerks.
const ADMIN_HINT = 'fpt läuft ohne Administrator-/Root-Rechte – Laufwerke können nicht gelesen oder geschrieben werden. Unter Windows „Als Administrator ausführen“, sonst mit <span class="mono">sudo fpt gui</span> starten.';

// Klicks/Änderungen in erzeugtem HTML laufen über data-click/data-change und diese Tabelle –
// so kommt die Oberfläche ohne Inline-Skripte aus (CSP ohne 'unsafe-inline' für Skripte).
const ACTS = {
  retry: () => route(),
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
