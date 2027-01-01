'use strict';
// Berichte: erledigte Aufträge ansehen und melden, auch später von einem angesteckten fpt-Stick.
async function loadReports() {
  const r = await api('/api/reports');
  S.reports = r.reports || [];
  return S.reports;
}
const openOnStick = () => (S.reports || []).filter(r => r.stick && !r.sent);

async function viewReports(v, all) {
  const g = routeGen;
  const list = await loadReports();
  if (!stillShown(g)) return;
  const shown = list.filter(r => all || !r.sent), sent = list.filter(r => r.sent).length;
  const row = (r, i) => `<section class="card" style="margin-top:10px"><div class="row"><span class="chip ${r.ok ? 'ok' : 'bad'}">${r.ok ? '✔' : '✖'}</span><b>${esc(r.title)}</b><span>${esc(r.drive || '')}</span><span class="small mut">${fmtDate(r.time)}</span>
    ${r.stick ? `<span class="chip acc">${ic('usb')} ${esc(r.stick)}</span>` : ''}<span class="spacer"></span>${r.sent ? '<span class="chip ok">gemeldet</span>' : `<button class="sm ghost" data-done="${i}">Abhaken</button>`}</div><div data-rep="${i}"></div></section>`;
  v.innerHTML = `<div class="row"><h1>Berichte</h1><span class="spacer"></span>${sent ? `<button id="repAll" class="ghost">${all ? 'Gemeldete ausblenden' : 'Gemeldete anzeigen'}</button>` : ''}</div>
    <p class="sub">fpt schreibt nach jedem Auftrag einen Bericht, ohne Namen, Seriennummern, Dateinamen und Kennwörter. Abgeschickt wird nur, was du selbst meldest.</p>
    ${shown.length ? shown.map(row).join('') : '<div class="card empty">Keine offenen Berichte. Sie entstehen nach jedem Auftrag.</div>'}`;
  const ab = $('#repAll');
  if (ab) ab.onclick = () => viewReports(v, !all);
  const bad = e => toast(esc(e.message), 'bad');
  const mark = async r => { await post('/api/reports', { file: r.file }); r.sent = true; };
  for (const b of $$('[data-rep]', v)) { const r = shown[+b.dataset.rep]; renderReport(b, null, r, () => { const k = $(`[data-done="${b.dataset.rep}"]`, v); if (k) { k.classList.add('primary'); k.classList.remove('ghost'); toast('Auf GitHub abgeschickt? Dann den Bericht hier abhaken.'); } }); }
  for (const b of $$('[data-done]', v)) b.onclick = () => mark(shown[+b.dataset.done]).then(() => viewReports(v, all)).catch(bad);
}

// Übersicht: Auf einem angesteckten Stick liegen Berichte, die noch niemand gemeldet hat.
async function stickReportsHint(box) {
  if (!box) return;
  try { await loadReports(); } catch (e) { return; }
  const n = openOnStick().length;
  if (n && box.isConnected) box.innerHTML = `<div class="card" style="margin-bottom:12px"><div class="row">${ic('usb')} <b>Berichte am Stick, noch nicht gemeldet:</b> <b>${n}</b><span class="spacer"></span><a class="btn primary" href="#/reports">Berichte ansehen</a></div></div>`;
}

// Nachweis als PDF nach einem fertigen Auftrag
function renderWorkCert(box, j) {
  const m = box && (j.lines || []).join('\n').match(/[^,\n]*fpt-nachweis-[^,\n]*\.pdf/);
  if (!m) return;
  const d = document.createElement('div');
  d.className = 'row'; d.style.marginTop = '12px';
  d.innerHTML = `<button type="button" class="btn" id="workPdf">${ic('cert')} Nachweis als PDF</button><span class="small mut">Signiert, mit Seriennummer des Laufwerks. Für dich oder deine Kunden, nicht für GitHub.</span>`;
  box.append(d);
  $('#workPdf', d).onclick = () => openCert(m[0].trim());
}

// Schalter für Arbeitsnachweise, gilt für alle künftigen Aufträge
async function workSwitch(box) {
  if (!box) return;
  try { const c = await api('/api/workcert'); box.checked = c.on; box.disabled = !!c.fixed; } catch (e) { return; }
  box.onchange = async () => {
    try { box.checked = (await post('/api/workcert', { on: box.checked })).on; toast('Gespeichert.', 'ok'); } catch (e) { box.checked = !box.checked; toast(esc(e.message), 'bad'); }
  };
}
