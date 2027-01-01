'use strict';
// Navigation und Seitenwechsel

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
  h += '<h6>Verlauf</h6>' + a('#/jobs', 'list', 'Aufträge', running ? `<span class="badge">${running}</span>` : '') + a('#/certs', 'cert', 'Zertifikate') + a('#/reports', 'upload', 'Berichte') + a('#/about', 'info', 'Info & Hilfe');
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
    else if (parts[0] === 'reports') await viewReports(v);
    else if (parts[0] === 'about') viewAbout(v);
    else v.innerHTML = '<div class="empty">Seite nicht gefunden</div>';
  } catch (e) { if (stillShown(g)) v.innerHTML = `<h1>Fehler</h1><div class="badbox">${tr('Fehler')}: ${esc(e.message)}</div>`; }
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
