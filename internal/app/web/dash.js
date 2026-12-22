'use strict';
// Übersicht (Startseite) und Suche. Wird vor app.js geladen: hier stehen nur Funktionen,
// die beim Start noch nichts ausführen; Hilfen ($, esc, ic, S …) kommen aus app.js.

// Schnellaktionen: [Ziel, Symbol, Farbe, Titel, Beschreibung]
const QUICK = [
  ['#/task/wipe', 'trash', 'q-red', 'Löschen', 'Laufwerk sicher löschen'],
  ['#/cat/rescue', 'life', 'q-green', 'Retten', 'Verlorene Daten holen'],
  ['#/task/clone', 'copy', 'q-blue', 'Klonen', 'Laufwerk 1:1 übertragen'],
  ['#/task/bkrun', 'archive', 'q-violet', 'Sichern', 'Laufwerk sichern'],
  ['#/task/smart', 'pulse', 'q-cyan', 'Prüfen', 'Gesundheit ansehen'],
  ['#/cat/usb', 'usb', 'q-amber', 'Stick erstellen', 'Live-, Linux- und Windows-Stick'],
];
const DISK_FILTERS = [['all', 'Alle'], ['ssd', 'SSD'], ['hdd', 'HDD'], ['ext', 'Extern']];

const diskURL = p => '#/disk/' + encodeURIComponent(p);
const isExternal = d => !!d.removable || /^(usb|mmc)$/i.test(d.transport || '');
function diskMatches(d, f) {
  if (f === 'ext') return isExternal(d);
  if (f === 'ssd') return /SSD/.test(d.media || '');
  if (f === 'hdd') return d.media === 'HDD';
  return true;
}
const realDisks = () => S.disks.filter(d => d.media !== 'virtuell');

function renderDash(v) {
  if (!S.usage) S.usage = {};
  v.innerHTML = `<div class="row dash-head"><div><h1>Übersicht</h1><p class="sub">Alle angeschlossenen Laufwerke. Klicken für Details und Aktionen.</p></div><span class="spacer"></span>
    <button data-click="openSearch" class="searchbtn">${ic('search')} <span>Suchen …</span> <kbd class="mono">${/Mac|iPhone|iPad/.test(navigator.platform) ? '⌘ K' : LANG === 'de' ? 'Strg K' : 'Ctrl K'}</kbd></button>
    <button data-click="refreshDash">${ic('refresh')} <span>Aktualisieren</span></button></div>
  <section class="quick" aria-label="Schnellaktionen">${QUICK.map(([href, icon, col, t, d]) => `<a class="card" href="${href}"><i class="qi ${col}">${ic(icon, 22)}</i><span class="qt"><b>${t}</b><small>${d}</small></span></a>`).join('')}</section>
  <div class="grid g4 dstats" id="dStats"></div>
  <div class="dash">
    <div class="dcol">
      <section class="card d-disks" aria-labelledby="hDisks"><div class="dh"><h2 id="hDisks">Laufwerke</h2><span class="spacer"></span><div class="seg" role="group" aria-label="Laufwerke filtern">${DISK_FILTERS.map(([k, t]) => `<button type="button" data-click="diskFilter" data-f="${k}" aria-pressed="${(S.diskFilter || 'all') === k}">${t}</button>`).join('')}</div></div>
        <div id="dDisks"></div>
        <label class="small mut virt" title="Loop-/Snap-Geräte und eingehängte Abbilder (DMG/VHD) mitanzeigen"><input type="checkbox" ${S.showVirtual ? 'checked' : ''} data-change="toggleVirtual"> Virtuelle Laufwerke</label></section>
      <section class="card d-trend" aria-labelledby="hTrend"><div class="dh"><h2 id="hTrend">SMART-Verlauf</h2><span class="spacer"></span><span id="dTrendCtl" class="row"></span></div><div id="dTrend"></div></section>
      <section class="card d-recent" aria-labelledby="hRecent"><div class="dh"><h2 id="hRecent">Letzte Aktionen</h2><span class="spacer"></span><a href="#/jobs">Alle anzeigen</a></div><div id="dRecent"></div></section>
    </div>
    <div class="dcol">
      <section class="card d-jobs" aria-labelledby="hJobs"><div class="dh"><h2 id="hJobs">Aktive Aufträge</h2><span class="spacer"></span><a href="#/jobs">Alle anzeigen</a></div><div id="dJobs"></div></section>
      <section class="card d-tips" aria-labelledby="hTips"><div class="dh"><h2 id="hTips">Empfehlungen</h2></div><div id="dTips"></div></section>
      <section class="card d-certs" aria-labelledby="hCerts"><div class="dh"><h2 id="hCerts">Zertifikate</h2><span class="spacer"></span><a href="#/certs">Alle anzeigen</a></div><div id="dCerts"></div></section>
    </div>
  </div>`;
  dashStats(); dashDisks(); dashJobs(); dashTips(); dashCerts(); dashTrendCtl(); dashTrend(); dashUsage();
}

// Nur schreiben, wenn sich etwas geändert hat – sonst gingen Fokus und Textauswahl alle 2 s verloren.
function dashStats() {
  const total = realDisks().reduce((a, d) => a + d.size, 0);
  const bad = S.disks.filter(d => d.health === 'SCHLECHT' || d.health === 'VORSICHT').length;
  const known = S.disks.some(d => d.health === 'GUT') || bad;
  const health = !S.diskSmart ? '…' : bad ? `<span class="t-warn">${bad} auffällig</span>` : known ? '<span class="t-ok">alles gut</span>' : '<span>unbekannt</span>';
  const stat = (icon, col, label, val, id = '') => `<div class="card stat dstat"><i class="qi ${col}">${ic(icon, 20)}</i><div><span>${label}</span><b${id ? ` id="${id}"` : ''}>${val}</b></div></div>`;
  setHTML($('#dStats'), `${stat('hdd', 'q-blue', 'Laufwerke', realDisks().length)}${stat('pie', 'q-violet', 'Gesamtkapazität', sz(total))}${stat('pulse', bad ? 'q-amber' : known ? 'q-green' : 'q-blue', 'Gesundheit', health)}${stat('list', 'q-cyan', 'Laufende Aufträge', S.jobs.filter(j => !j.done).length, 'dRunning')}`);
}
function setHTML(el, h) { if (el && el.dataset.h !== h) { el.dataset.h = h; el.innerHTML = h; } }

// ---------- Laufwerke ----------
function usageCell(d) {
  const u = S.usage[d.path];
  if (!u) return '<span class="mut small">…</span>';
  if (!u.known) return `<span class="mut small" title="${esc((u.reasons || []).filter(Boolean).join(', ') || 'verschlüsselt, leer oder unbekanntes Dateisystem')}">unbekannt</span>`;
  const pct = Math.min(100, u.used / u.known * 100);
  const cls = pct >= 95 ? 'bad' : pct >= 85 ? 'warn' : '';
  return `<div class="use" title="${esc(tr(`${sz(u.used)} von ${sz(u.known)}`))}"><div class="meter ${cls}"><i style="width:${pct.toFixed(1)}%"></i></div><b class="small">${pct < 1 && u.used > 0 ? '&lt; 1' : pct.toFixed(0)} %</b></div>${u.unknown > u.known / 50 ? '<span class="mut small">teils unbekannt</span>' : ''}`;
}
function dashDisks() {
  const f = S.diskFilter || 'all';
  const list = S.disks.filter(d => diskMatches(d, f));
  let h;
  if (!S.disks.length) h = `<div class="empty"><span>Keine Laufwerke gefunden${S.info.admin ? '' : ' – fpt läuft ohne Administrator-/Root-Rechte'}.</span><br><br><a class="btn" href="#/task/undelete">Mit einer Image-Datei arbeiten</a></div>`;
  else if (!list.length) h = '<div class="empty">Kein Laufwerk passt zu diesem Filter.</div>';
  else h = `<table class="disks"><thead><tr><th>Laufwerk</th><th>Typ</th><th>Größe</th><th>Zustand</th><th>Belegt</th></tr></thead><tbody>` + list.map(d => `<tr data-click="nav" data-href="${esc(diskURL(d.path))}">
      <td class="c-name"><div class="dname"><i class="qi ${isExternal(d) ? 'q-amber' : /SSD/.test(d.media) ? 'q-blue' : 'q-violet'}">${ic(mediaIcon(d), 20)}</i><div><a href="${esc(diskURL(d.path))}"><b>${esc(d.model || d.name || d.path)}</b></a><span class="mut small mono">${esc(d.path)}</span></div></div></td>
      <td class="c-type"><span>${esc(d.media)}</span>${d.transport && d.transport !== 'nvme' ? `<span class="mut small mono">${esc(d.transport.toUpperCase())}</span>` : ''}${d.system ? '<span class="chip acc" title="Das laufende System – zum Löschen gesperrt">System</span>' : ''}</td>
      <td class="c-size">${sz(d.size)}</td><td class="c-health">${healthChip(d.health, d.temp) || (S.diskSmart && !d.pending ? '<span class="mut small">unbekannt</span>' : '<span class="mut small">…</span>')}</td>
      <td class="c-use" data-use="${esc(d.path)}">${usageCell(d)}</td></tr>`).join('') + '</tbody></table>';
  setHTML($('#dDisks'), h);
}
function setDiskFilter(el) {
  S.diskFilter = el.dataset.f;
  for (const b of $$('.seg [data-f]')) b.setAttribute('aria-pressed', String(b === el));
  dashDisks();
}
// Belegung nacheinander nachladen (nur lesend). Sterbende Laufwerke werden dafür nicht angefasst.
async function dashUsage() {
  const g = routeGen;
  if (!$('#dDisks')) return;
  // Es liest immer nur ein Durchgang. Kommt währenddessen ein neuer Wunsch (Seite verlassen und wieder
  // geöffnet, neu eingelesen), beginnt danach ein weiterer – sonst bliebe „…“ stehen.
  if (S.usageBusy) { S.usageAgain = true; return; }
  S.usageBusy = true;
  try {
    for (const d of [...S.disks]) {
      if (S.usage[d.path] || d.pending) continue;
      if (!S.diskSmart || !stillShown(g)) break; // erst den Zustand kennen, dann lesen
      let u = { used: 0, known: 0, unknown: d.size };
      if (d.health !== 'SCHLECHT') u = await api('/api/usage?path=' + encodeURIComponent(d.path)).catch(() => u);
      if (!S.disks.some(x => sameDisk(x, d))) continue; // inzwischen abgesteckt
      S.usage[d.path] = u;
      if (!stillShown(g)) break;
      dashDisks();
      dashTips();
    }
  } finally { S.usageBusy = false; }
  if (S.usageAgain) { S.usageAgain = false; dashUsage(); }
}

// ---------- Aufträge ----------
function dashJobs() {
  const act = S.jobs.filter(j => !j.done), done = S.jobs.filter(j => j.done).slice(0, 5);
  const n = $('#dRunning');
  if (n && n.textContent !== String(act.length)) n.textContent = act.length;
  setHTML($('#dJobs'), act.length ? act.slice(0, 4).map(j => `<a class="djob" href="#/job/${esc(j.id)}"><b>${esc(j.title)}</b>${progHTML(j.progress, false, 0)}</a>`).join('') : '<p class="mut dnone">Gerade läuft nichts.</p>');
  setHTML($('#dRecent'), done.length ? '<ul class="dlist">' + done.map(j => `<li><i class="qi sm ${j.code === 0 ? 'q-green' : 'q-red'}">${ic(j.code === 0 ? 'check' : 'x', 14)}</i><a href="#/job/${esc(j.id)}">${esc(j.title)}</a><span class="mut small">${j.code === 0 ? 'fertig' : 'Fehler ' + j.code}</span><time class="mut small">${fmtDate(j.ended || j.started)}</time></li>`).join('') + '</ul>' : '<p class="mut dnone">Noch keine Aufträge.</p>');
}

// ---------- Empfehlungen ----------
function dashAdvice() {
  const out = [];
  const add = (kind, icon, title, dev, text, href) => out.push({ kind, icon, title, dev, text, href });
  const q = p => encodeURIComponent(p);
  for (const d of S.disks) {
    const name = d.model || d.path, u = S.usage[d.path];
    if (d.health === 'SCHLECHT') add('bad', 'life', 'Laufwerk fällt aus', name, 'Jetzt Daten retten, bevor es ganz ausfällt.', '#/task/rescue?dev=' + q(d.path));
    else if (d.health === 'VORSICHT') add('warn', 'archive', 'SMART-Warnung', name, 'Jetzt sichern und das Laufwerk beobachten.', '#/task/bkrun?src=' + q(d.path));
    if (d.temp >= (d.media === 'HDD' ? 55 : 70)) add('warn', 'pulse', 'Laufwerk ist sehr warm', name, 'Kühlung und Lüfter prüfen.', diskURL(d.path));
    if (u && u.known && u.used / u.known >= .95 && !isExternal(d)) add('warn', 'pie', 'Laufwerk ist fast voll', name, 'Platz schaffen oder auf ein größeres klonen.', '#/task/clone?src=' + q(d.path));
  }
  if (S.info.live && S.dashCerts && S.dashCerts.length) add('acc', 'cert', 'Zertifikate sichern', '', 'Das Live-System vergisst sie beim Ausschalten.', '#/task/certsave');
  if (!S.info.live && S.disks.length && !S.jobs.some(j => j.args && j.args[0] === 'backup')) add('acc', 'archive', 'Noch keine Sicherung mit fpt', '', 'Ein paar Klicks, und alles ist doppelt da.', '#/task/bkrun');
  const rank = { bad: 0, warn: 1, acc: 2 };
  return out.sort((a, b) => rank[a.kind] - rank[b.kind]).slice(0, 5);
}
function dashTips() {
  const col = { bad: 'q-red', warn: 'q-amber', acc: 'q-blue' };
  const l = dashAdvice();
  setHTML($('#dTips'), l.length ? l.map(a => `<a class="dtip" href="${esc(a.href)}"><i class="qi ${col[a.kind]}">${ic(a.icon, 18)}</i><span class="qt"><b>${a.title}</b>${a.dev ? `<span class="small mono">${esc(a.dev)}</span>` : ''}<small>${a.text}</small></span></a>`).join('') : `<p class="mut dnone">${S.diskSmart ? 'Alles in Ordnung – nichts zu tun.' : 'Laufwerke werden geprüft …'}</p>`);
}

// ---------- Zertifikate ----------
function drawCerts() {
  const l = S.dashCerts;
  setHTML($('#dCerts'), !l ? '<p class="mut dnone">…</p>' : l.length ? '<ul class="dlist">' + l.map(c => { const ok = c.valid && /ERFOLG/.test(c.result); return `<li><i class="qi sm ${ok ? 'q-green' : 'q-red'}">${ic(ok ? 'check' : 'x', 14)}</i><span class="two"><span>${esc(c.device || c.kind)}</span><time class="mut small">${fmtDate(c.created)}</time></span>${c.pdf ? `<button class="sm ghost" data-click="openCert" data-file="${esc(c.pdf)}">PDF ⭳</button>` : ''}</li>`; }).join('') + '</ul>' : '<p class="mut dnone">Noch keine Zertifikate. Sie entstehen beim sicheren Löschen.</p>');
}
function dashCerts() {
  const g = routeGen;
  drawCerts();
  api('/api/certs?limit=5').then(r => { S.dashCerts = r.certs || []; if (stillShown(g)) { drawCerts(); dashTips(); } }).catch(() => { });
}

// ---------- SMART-Verlauf ----------
const trendDisks = () => S.disks.filter(d => d.serial && d.media !== 'virtuell');
function dashTrendCtl() {
  const l = trendDisks();
  if (!l.some(d => d.path === S.trendDev)) S.trendDev = (l.find(d => d.health === 'SCHLECHT' || d.health === 'VORSICHT') || l[0] || {}).path;
  const m = S.trendMetric || 'temp';
  setHTML($('#dTrendCtl'), !l.length ? '' : `<select data-change="trendDev" aria-label="Laufwerk">${l.map(d => `<option class="mono" value="${esc(d.path)}" ${d.path === S.trendDev ? 'selected' : ''}>${esc(d.model || d.path)}</option>`).join('')}</select>
    <div class="seg" role="group" aria-label="Messwert"><button type="button" data-click="trendMetric" data-m="temp" aria-pressed="${m === 'temp'}">Temperatur</button><button type="button" data-click="trendMetric" data-m="health" aria-pressed="${m === 'health'}">Lebensdauer</button></div>`);
}
async function dashTrend() {
  const box = $('#dTrend'), g = routeGen, dev = S.trendDev;
  const d = S.disks.find(x => x.path === dev);
  if (!box) return;
  if (!d) { box.innerHTML = '<p class="mut dnone">Kein Laufwerk mit Seriennummer gefunden.</p>'; return; }
  const l = await api('/api/smart-history?model=' + encodeURIComponent(d.model || '') + '&serial=' + encodeURIComponent(d.serial)).catch(() => []);
  if (!stillShown(g) || S.trendDev !== dev || !box.isConnected) return;
  drawTrend(box, l || [], S.trendMetric || 'temp');
}
function drawTrend(box, samples, metric) {
  const temp = metric === 'temp', unit = temp ? ' °C' : ' %';
  const pts = samples.map(s => ({ t: +new Date(s.time), v: temp ? s.temperature_c : s.health_percent })).filter(p => p.t && p.v != null && (temp ? p.v > 0 : p.v >= 0));
  if (pts.length < 2 || pts[pts.length - 1].t <= pts[0].t) {
    box.innerHTML = `<div class="dnone"><p class="mut"><b>Noch zu wenig Daten</b></p><p class="mut small">fpt merkt sich beim Öffnen der Übersicht höchstens zweimal am Tag die Messwerte. Ab der zweiten Messung steht hier der Verlauf.</p></div>`;
    return;
  }
  const W0 = Math.max(280, box.clientWidth || 600), H = 170, L = 44, R = 14, T0 = 12, B = 24;
  let lo = 0, hi = 100;
  if (temp) { lo = Math.floor((Math.min(...pts.map(p => p.v)) - 3) / 5) * 5; hi = Math.ceil((Math.max(...pts.map(p => p.v)) + 3) / 5) * 5; if ((hi - lo) % 10) hi += 5; }
  const t0 = pts[0].t, t1 = pts[pts.length - 1].t;
  const x = t => L + (t - t0) / (t1 - t0) * (W0 - L - R), y = v => T0 + (hi - v) / (hi - lo) * (H - T0 - B);
  const day = t => new Date(t).toLocaleDateString('de-AT', { day: '2-digit', month: '2-digit' });
  const ticks = [lo, (lo + hi) / 2, hi];
  const last = pts[pts.length - 1];
  box.innerHTML = `<div class="trend"><svg viewBox="0 0 ${W0} ${H}" width="100%" height="${H}" role="img" tabindex="0" aria-label="${temp ? 'Temperatur' : 'Lebensdauer'}">
      ${ticks.map(v => `<line class="gl" x1="${L}" x2="${W0 - R}" y1="${y(v)}" y2="${y(v)}"/><text x="${L - 8}" y="${y(v) + 4}" text-anchor="end">${v}${unit}</text>`).join('')}
      <text x="${L}" y="${H - 6}">${day(t0)}</text><text x="${W0 - R}" y="${H - 6}" text-anchor="end">${day(t1)}</text>
      <polyline points="${pts.map(p => x(p.t).toFixed(1) + ',' + y(p.v).toFixed(1)).join(' ')}"/>
      <line class="ch" y1="${T0}" y2="${H - B}" hidden/><circle r="4.5" cx="${x(last.t)}" cy="${y(last.v)}"/></svg><div class="tip" hidden><b></b> <span class="mut small"></span></div></div>
    <details class="small"><summary>Werte als Tabelle</summary><div class="trend-tab"><table><tbody>${[...pts].reverse().map(p => `<tr><td>${fmtDate(new Date(p.t).toISOString())}</td><td><b>${p.v}${unit}</b></td></tr>`).join('')}</tbody></table></div></details>`;
  const svg = $('svg', box), ch = $('.ch', box), dot = $('circle', box), tip = $('.tip', box);
  let cur = pts.length - 1;
  const show = i => {
    cur = Math.max(0, Math.min(pts.length - 1, i));
    const p = pts[cur], px = x(p.t), f = svg.clientWidth / W0;
    ch.removeAttribute('hidden'); ch.setAttribute('x1', px); ch.setAttribute('x2', px);
    dot.setAttribute('cx', px); dot.setAttribute('cy', y(p.v));
    tip.hidden = false; $('b', tip).textContent = p.v + unit; $('span', tip).textContent = fmtDate(new Date(p.t).toISOString());
    tip.style.left = Math.min(Math.max(px * f, 70), svg.clientWidth - 70) + 'px';
  };
  const hide = () => { ch.setAttribute('hidden', ''); tip.hidden = true; dot.setAttribute('cx', x(last.t)); dot.setAttribute('cy', y(last.v)); };
  svg.addEventListener('pointermove', e => { const px = (e.clientX - svg.getBoundingClientRect().left) * W0 / svg.clientWidth; let b = 0; pts.forEach((p, i) => { if (Math.abs(x(p.t) - px) < Math.abs(x(pts[b].t) - px)) b = i; }); show(b); });
  svg.addEventListener('pointerleave', hide);
  svg.addEventListener('focus', () => show(cur));
  svg.addEventListener('blur', hide);
  svg.addEventListener('keydown', e => { if (e.key === 'ArrowLeft') { e.preventDefault(); show(cur - 1); } if (e.key === 'ArrowRight') { e.preventDefault(); show(cur + 1); } });
}

// ---------- Suche (Strg+K) ----------
function searchIndex() {
  const l = [];
  for (const [h, t, i] of [['#/', 'Übersicht', 'home'], ['#/jobs', 'Aufträge', 'list'], ['#/certs', 'Zertifikate', 'cert'], ['#/about', 'Info & Hilfe', 'info']]) l.push({ h, t, i, d: '', w: 1 });
  for (const [id, t, i] of CATS) l.push({ h: '#/cat/' + id, t, i, d: '', w: 1 });
  for (const t of TASKS) l.push({ h: '#/task/' + t.id, t: t.title, i: t.icon, d: t.desc || '', w: 0 });
  for (const d of S.disks) l.push({ h: diskURL(d.path), t: d.model || d.path, i: mediaIcon(d), d: [d.path, d.serial, sz(d.size)].filter(Boolean).join(' · '), w: 1, raw: 1 });
  // Gesucht wird in der angezeigten Sprache und zusätzlich auf Deutsch; Schnellaktionen auch unter ihrem Kurznamen, und zuerst
  return l.map(e => { const t = e.raw ? e.t : tr(e.t), d = e.raw ? e.d : tr(e.d), k = QUICK.find(k => k[0] === e.h), also = k ? '\n' + k.filter(x => /^[A-ZÄÖÜ]/.test(x)).map(x => tr(x) + '\n' + x).join('\n') : ''; return { ...e, w: k ? 2 : e.w, st: (t + '\n' + e.t + also).toLowerCase(), sd: (d + '\n' + e.d).toLowerCase() }; });
}
function searchHits(idx, q) {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return idx.filter(e => QUICK.some(k => k[0] === e.h) || e.raw).slice(0, 12);
  const out = [];
  for (const e of idx) {
    let s = e.w;
    for (const w of words) {
      const i = e.st.indexOf(w);
      const p = i === 0 || (i > 0 && /[\s\n/(–-]/.test(e.st[i - 1])) ? 10 : i > 0 ? 6 : e.sd.includes(w) ? 2 : 0;
      if (!p) { s = 0; break; }
      s += p;
    }
    if (s > e.w) out.push([s, e]);
  }
  return out.sort((a, b) => b[0] - a[0]).slice(0, 12).map(x => x[1]);
}
function openSearch() {
  if (!$('#modal').classList.contains('hidden')) return; // offene Dialoge nicht ersetzen
  const back = document.activeElement, idx = searchIndex();
  openModal(`<div class="sbox"><div class="sin">${ic('search', 20)}<input id="sq" type="text" role="combobox" aria-expanded="true" aria-controls="sres" aria-autocomplete="list" aria-label="Suchen" placeholder="Funktion oder Laufwerk suchen …" autocomplete="off" spellcheck="false"><button class="ghost sm" data-click="closeModal" aria-label="Schließen">${ic('x')}</button></div><div id="sres" role="listbox" aria-label="Treffer"></div></div>`);
  const inp = $('#sq'), res = $('#sres');
  let hits = [], sel = 0;
  const mark = () => { $$('[role=option]', res).forEach((o, i) => { o.setAttribute('aria-selected', String(i === sel)); if (i === sel) { inp.setAttribute('aria-activedescendant', o.id); o.scrollIntoView({ block: 'nearest' }); } }); };
  const draw = () => {
    hits = searchHits(idx, inp.value); sel = 0;
    res.innerHTML = hits.length ? hits.map((e, i) => `<a class="shit" role="option" id="sh${i}" tabindex="-1" href="${esc(e.h)}">${ic(e.i, 18)}<span><b>${esc(e.t)}</b>${e.d ? `<small>${esc(e.d)}</small>` : ''}</span></a>`).join('') : '<p class="mut dnone">Nichts gefunden.</p>';
    inp.removeAttribute('aria-activedescendant');
    mark();
  };
  $('#modal').onclose = () => { if (back && back.isConnected) back.focus(); };
  inp.addEventListener('input', draw);
  inp.addEventListener('keydown', e => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); if (hits.length) { sel = (sel + (e.key === 'ArrowDown' ? 1 : hits.length - 1)) % hits.length; mark(); } }
    if (e.key === 'Enter' && hits[sel]) { e.preventDefault(); closeModal(); location.hash = hits[sel].h; }
  });
  res.addEventListener('click', e => { if (e.target.closest('a')) closeModal(); });
  draw();
  inp.focus();
}
document.addEventListener('keydown', e => { if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'k') { e.preventDefault(); openSearch(); } });
