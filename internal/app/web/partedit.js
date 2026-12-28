'use strict';
// Partitionseditor. Wird vor tasks.js geladen: Die Assistenten brauchen journalFields schon beim Laden.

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
    if (!(l.partitions || []).length) { // leeres Laufwerk: Der Editor hätte nichts zu zeichnen
      PE.err = tr(l.kind === 'none' ? 'Auf diesem Laufwerk ist keine Partitionstabelle – es gibt nichts zu bearbeiten. Eine neue legt „Neue Partitionstabelle“ an.'
        : 'Auf diesem Laufwerk sind keine Partitionen – es gibt nichts zu bearbeiten.');
      peRender();
      return;
    }
    PE.lay = l; PE.orig = {}; PE.geo = {};
    for (const p of l.partitions) { PE.orig[p.index] = { start: p.start, size: p.end - p.start + 1 }; PE.geo[p.index] = { ...PE.orig[p.index] }; }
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
function toggleVirtual(on) { S.showVirtual = on; S.diskSmart = false; S.dashList = null; viewDashboard($('#view')); }
// „Aktualisieren“-Knöpfe: neu einlesen, aber nur zeichnen, wenn die Seite noch offen ist
function refreshDash() { const g = routeGen; loadDisks(true).then(() => { S.usage = {}; if (stillShown(g)) renderDash($('#view')); }); }
function refreshTaskDisks() { const g = routeGen; loadDisks(false).then(() => { if (stillShown(g)) renderTask($('#view')); }); }
// Laufwerke für die Übersicht einlesen; kehrt zurück, sobald die Liste da ist. Gelesen wird im Hintergrund weiter.
function readDashDisks() {
  if (!S.dashList) S.dashList = new Promise(listed => loadDisks(true, listed).catch(() => { }).finally(() => { listed(); S.dashList = null; }));
  return S.dashList;
}
async function viewDashboard(v) {
  v.innerHTML = `<h1>Übersicht</h1><p class="sub">Alle angeschlossenen Laufwerke. Klicken für Details und Aktionen.</p><div class="empty">Laufwerke werden gelesen …</div>`;
  const g = routeGen; // während die Laufwerke gelesen werden, kann schon eine andere Seite offen sein
  if (!S.disks.length || !S.diskSmart) { await readDashDisks(); if (!stillShown(g)) return; }
  renderDash(v);
}
