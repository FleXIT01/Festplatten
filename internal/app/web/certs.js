'use strict';
// Zertifikate

// ---------- Zertifikate ----------
async function viewCerts(v, dir) {
  const g = routeGen;
  const r = await api('/api/certs' + (dir ? '?dir=' + encodeURIComponent(dir) : ''));
  if (!stillShown(g)) return;
  const work = r.dir === S.info.workDir;
  let h = `<div class="row"><h1>${work ? 'Arbeitsnachweise' : 'Zertifikate'}</h1><button id="cwork" class="ghost">${work ? 'Löschzertifikate' : 'Arbeitsnachweise'}</button><span class="spacer"></span><a class="btn" href="#/task/certchain?dir=${encodeURIComponent(r.dir)}">${ic('shield')} Prüfkette prüfen</a><a class="btn" href="#/task/certverify">${ic('shield')} Einzelnes Zertifikat prüfen</a><button id="cdir">${ic('folder')} Ordner wählen …</button></div><p class="sub mono small">${esc(r.dir)}</p>`;
  if (work) h += '<label class="small" style="display:block;margin:8px 0"><input type="checkbox" id="cworkOn" disabled> <span>Nach jedem passenden Auftrag automatisch erstellen</span></label>';
  if (!r.certs.length) h += work ? '<div class="card empty">Noch keine Arbeitsnachweise. Sie entstehen nach Aufträgen wie Klonen, Retten oder Prüfen.</div>' : '<div class="card empty">Keine Zertifikate in diesem Ordner. Sie entstehen beim sicheren Löschen.</div>';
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
  workSwitch($('#cworkOn'));
  $('#cwork').onclick = () => viewCerts(v, work ? '' : S.info.workDir);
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
