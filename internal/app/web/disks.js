'use strict';
// Laufwerksliste: einlesen und Änderungen (an- und abgesteckt) von selbst erkennen.

// Dasselbe Laufwerk? Der Gerätename allein genügt nicht – nach dem Umstecken kann ein anderes so heißen.
// instance ändert sich bei jedem Anstecken; die Seriennummer kommt unter Linux manchmal erst einen Moment später.
const sameDisk = (a, b) => a.path === b.path && a.size === b.size && (a.model || '') === (b.model || '') && (a.instance || '') === (b.instance || '') && (!!a.instance || (a.serial || '') === (b.serial || ''));
// Laufwerk zu einem Pfad; bei einer Partition das Laufwerk, auf dem sie liegt, mit ihrer Größe
function diskOf(path) {
  for (const d of S.disks) {
    if (d.path === path) return d;
    const p = path && (d.partitions || []).find(p => p.path === path || p.name === path);
    if (p) return { ...d, size: p.size || d.size };
  }
}
// Bestätigte Identität für fpt (FPT_EXPECT)
function expectOf(path) {
  const d = diskOf(path);
  return d ? `${path}=${d.serial || ''}:${d.size}${d.instance ? '@' + d.instance : ''}` : '';
}
const partSig = d => JSON.stringify((d.partitions || []).map(p => [p.path, p.start, p.size]));
const allParam = () => S.showVirtual ? '&all=1' : '';

// Neue Liste übernehmen: schon Bekanntes (Zustand, Temperatur) behalten, Verschwundenes überall entfernen.
function takeDisks(next) {
  const gone = S.disks.filter(o => !next.some(n => sameDisk(o, n)));
  for (const n of next) {
    const o = !n.health && S.disks.find(o => sameDisk(o, n));
    if (o) { n.health = o.health; n.temp = o.temp; }
  }
  S.disks = next;
  for (const d of gone) if (S.usage) delete S.usage[d.path];
  if (gone.length) dropPicked(gone);
}
async function loadDisks(smart) {
  const n = S.loadN = (S.loadN || 0) + 1;
  const list = (await api('/api/disks?' + (smart ? 'smart=1' : '') + allParam())) || [];
  if (n === S.loadN) takeDisks(list);
  else for (const d of S.disks) { // inzwischen gibt es eine neuere Liste: nur den Zustand ergänzen
    const l = list.find(l => sameDisk(l, d));
    if (l && l.health && !d.health) { d.health = l.health; d.temp = l.temp; }
  }
  if (smart) { await loadChanges(); S.diskSmart = true; }
  return S.disks;
}

// Ein im Assistenten gewähltes Laufwerk ist weg oder ein anderes heißt jetzt so: Auswahl aufheben.
// Sonst zeigte sie still auf das falsche Laufwerk – beim Löschen wäre das fatal.
function dropPicked(gone) {
  if (!W || !(location.hash || '').startsWith('#/task/') || !$('#form')) return;
  readForm();
  const paths = new Set(gone.flatMap(d => [d.path, ...(d.partitions || []).flatMap(p => [p.path, p.name]), ...((d.table && d.table.parts) || []).map(p => p.path)]));
  let hit = false;
  for (const f of W.t.fields) {
    const v = W.val[f.k];
    if (Array.isArray(v) && f.type === 'disks') { const l = v.filter(x => !paths.has(x)); if (l.length !== v.length) { W.val[f.k] = l; hit = true; } }
    else if (f.type === 'disk' && paths.has(v)) { W.val[f.k] = ''; hit = true; }
  }
  if (!hit) return;
  W.dropped = (W.dropped || 0) + 1; // ein gerade startender Auftrag bricht damit ab
  if ($('#confOk') || $('#rescueConfirm')) closeModal();
  renderTask($('#view'));
  toast('Das gewählte Laufwerk ist nicht mehr da. Bitte neu auswählen.', 'bad');
}

// Alle 2 Sekunden: fpt meldet nur eine kurze Kennung der angeschlossenen Laufwerke (weckt keine Platte auf).
// Hat sie sich geändert, wird die Liste geholt und nur das neue Laufwerk gelesen.
async function watchDisks() {
  if (document.hidden || S.watching) return;
  S.watching = true;
  try {
    const { mark } = await api('/api/disk-mark', { cache: 'no-store' });
    const reread = S.reread;
    if (mark === S.mark && !(reread && reread.size)) return;
    const n = S.loadN = (S.loadN || 0) + 1;
    const list = (await api('/api/disks?brief=1' + allParam())) || [];
    if (n !== S.loadN) return; // gerade wird von Hand neu eingelesen – beim nächsten Mal
    const old = S.disks;
    const fresh = [];
    const next = list.map(d => {
      const o = old.find(o => sameDisk(o, d));
      if (o && partSig(o) === partSig(d) && !(reread && reread.has(d.path))) return { ...d, table: o.table, fptLive: o.fptLive, health: o.health, temp: o.temp, pending: o.pending };
      fresh.push(d.path);
      return { ...d, table: o && o.table, pending: true };
    });
    takeDisks(next);
    S.mark = mark; S.reread = null;
    // Die Seriennummer kommt unter Linux manchmal einen Moment später: kein zweiter Hinweis dafür
    const like = (a, b) => a.path === b.path && a.size === b.size && (a.model || '') === (b.model || '') && (!a.serial || !b.serial || a.serial === b.serial || !!a.instance && a.instance === b.instance);
    const say = (d, title, kind, go) => { if (!d.virtual && d.size > 0) toast(`<b>${title}</b><br><span class="small">${esc(d.model || d.path)}</span> <span class="mut small">· ${sz(d.size)}</span>`, kind, go); };
    for (const d of next) if (!old.some(o => like(o, d))) say(d, 'Laufwerk angesteckt', 'ok', () => { location.hash = diskURL(d.path); });
    for (const d of old) if (!next.some(o => like(d, o))) say(d, 'Laufwerk entfernt', '');
    showDisks(fresh);
    if (fresh.length) readFresh(fresh);
  } catch (e) { /* fpt beendet oder startet gerade neu */ } finally { S.watching = false; }
}
async function readFresh(paths) {
  const list = await api('/api/disks?smart=1' + allParam() + paths.map(p => '&only=' + encodeURIComponent(p)).join('')).catch(() => []) || [];
  S.disks = S.disks.map(d => {
    if (!paths.includes(d.path)) return d;
    const l = list.find(l => sameDisk(l, d));
    return l || { ...d, pending: false };
  });
  for (const p of paths) if (S.usage) delete S.usage[p];
  await loadChanges();
  showDisks(paths);
}
// Offene Seite nachziehen, ohne sie neu zu zeichnen: Eingaben, Fokus und Bildlauf bleiben.
function showDisks(changed) {
  const h = (location.hash || '#/').split('?')[0];
  if (h === '#/' && $('#dDisks')) { dashStats(); dashDisks(); dashTips(); const t = S.trendDev; dashTrendCtl(); if (t !== S.trendDev) dashTrend(); dashUsage(); }
  else if (h.startsWith('#/task/') && $('#form')) refreshDiskFields();
  else if (h.startsWith('#/disk/')) {
    const p = decodeURIComponent(h.slice(7)), d = S.disks.find(d => d.path === p);
    if (!d) { if (S.shownDisk === p) { S.shownDisk = ''; $('#view').innerHTML = `<div class="empty">Dieses Laufwerk ist nicht mehr angeschlossen.<br><br><a class="btn" href="#/">Zur Übersicht</a></div>`; } }
    else if (changed.includes(p) && !d.pending) route();
  }
}
function refreshDiskFields() {
  for (const el of $$('#form select')) {
    const key = el.dataset.k || el.dataset.key, f = W.t.fields.find(f => f.k === key);
    if (!f || (f.type !== 'disk' && f.type !== 'disks')) continue;
    const cur = el.value, tmp = document.createElement('select');
    tmp.innerHTML = f.type === 'disk' ? diskOptions(f, cur) : diskListOptions();
    if (tmp.innerHTML === el.dataset.h) continue;
    el.dataset.h = tmp.innerHTML;
    el.innerHTML = tmp.innerHTML;
    el.value = cur;
  }
}
