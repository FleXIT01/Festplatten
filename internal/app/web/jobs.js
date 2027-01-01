'use strict';
// Aufträge: Fortschritt, Ergebnis, Fortsetzen

// ---------- Aufträge ----------
async function refreshJobs() {
  try { S.jobs = (await apiAlive('/api/jobs')) || []; } catch (e) { return; }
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
  if (j.args && (j.args[0] === 'hwtest' || j.args[0] === 'sysrepair')) renderHWSubmit($('#jresult'), j);
  if (!$('#hwSubmit')) renderReport($('#jreport'), j);
  renderWorkCert($('#jreport'), j);
  if (j.args && j.args[0] === 'unlock' && j.code !== 0) renderUnlockError($('#jresult'), j);
  if (j.args && j.args[0] === 'sysrepair') { const rep = $('#hwSubmit') && $('#jresult').firstElementChild; renderSysRepair($('#jresult'), j); if (rep) $('#jresult').append(rep); }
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
  S.restarting = true; // fpt ist kurz weg – keine Meldung „läuft nicht mehr“
  box.innerHTML = `<div class="card ok" style="margin-top:12px"><b>${ic('refresh')} Aktualisiert – fpt startet neu …</b><p class="small mut" id="rsMsg" style="margin:6px 0 0">Das Fenster lädt gleich neu.</p></div>`;
  let r;
  try { r = await post('/api/restart', {}); } catch (e) { r = { error: e.message }; }
  if (r && r.error) {
    S.restarting = false;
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
  S.restarting = false;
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
