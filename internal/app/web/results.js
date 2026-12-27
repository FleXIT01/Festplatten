'use strict';
// Gefundene Dateien: Vorschau und Auswahl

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
      const r = await post('/api/run', { args, env: S.jobEnv[j.id] || {}, title: `${m.open ? 'Kopieren' : 'Wiederherstellen'} (Dateien: ${st.sel.size}) – ${base(m.dev)}` });
      refreshJobs();
      location.hash = '#/job/' + r.id;
    };
  };
  draw();
}
