'use strict';
// Laufwerksseite, Kategorien, Ablauf eines Assistenten, Dialoge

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
    h += `<details style="margin-top:12px"><summary>Alle Attribute (${s.attributes.length})</summary><table style="margin-top:8px"><thead><tr><th>ID</th><th>Attribut</th><th>Wert</th><th>Schlechtester</th><th>Schwelle</th><th>Rohwert</th></tr></thead><tbody>`;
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
  for (const f of t.fields) val[f.k] = q[f.k] != null ? q[f.k] : (['disks', 'files', 'picks', 'parted'].includes(f.type) ? [] : defVal(f) ?? (f.type === 'check' ? false : ''));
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
    // Vorgewählte Laufwerke (Link aus „Wie geht's weiter?“) bleiben immer in der Liste; SD-Karten im eingebauten Leser heißen „mmc“
    if (f.removable && d.path !== cur && !d.removable && !/USB|SD|MMC/i.test(d.transport + d.media)) continue;
    const lock = (typeof f.write === 'function' ? f.write(W.val) : f.write) && d.system; // Hardware-Prüfung: nur lesend ist auch das Systemlaufwerk wählbar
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
  const group = ['disks', 'files', 'picks'].includes(f.type);
  let inner = '';
  switch (f.type) {
    case 'disk':
      inner = `<div class="inline"><select ${at}>${diskOptions(f, v)}</select>${f.allowFile || f.allowDir ? `<button type="button" data-click="pickInto" data-key="${esc(f.k)}" data-mode="${f.save ? 'save' : f.allowDir ? 'dir' : 'file'}">${ic('folder')} Datei…</button>` : ''}<button type="button" class="ghost" title="Laufwerke neu einlesen" aria-label="Laufwerke neu einlesen" data-click="refreshTaskDisks">${ic('refresh')}</button></div>`; break;
    case 'disks':
      inner = (v.length ? v.map((x, i) => `<div class="inline" style="margin-bottom:6px"><input class="mono ${x === 'missing' ? 'missing' : ''}" value="${esc(x)}" readonly aria-label="${esc(tr(f.label))} ${i + 1}"><button type="button" data-click="listDel" data-key="${esc(f.k)}" data-i="${i}" title="Entfernen" aria-label="Entfernen">${ic('x')}</button></div>`).join('') : '<div class="mut small" style="margin-bottom:6px">Noch keine Mitglieder – in der richtigen Reihenfolge hinzufügen, falls bekannt.</div>') +
        `<div class="row"><select aria-label="+ Laufwerk hinzufügen" data-change="listAddSel" data-key="${esc(f.k)}">${diskListOptions()}</select><button type="button" data-click="listAddFile" data-key="${esc(f.k)}">${ic('folder')} Image…</button><button type="button" data-click="listAddMissing" data-key="${esc(f.k)}">fehlt (missing)</button></div>`; break;
    case 'picks': { // mehrere Einträge aus einer Liste
      const o = f.options(), name = x => (o.find(y => y[0] === x) || [x, x])[1];
      inner = v.map((x, i) => `<div class="inline" style="margin-bottom:6px"><input value="${esc(name(x))}" readonly aria-label="${esc(tr(f.label))} ${i + 1}"><button type="button" data-click="listDel" data-key="${esc(f.k)}" data-i="${i}" title="Entfernen" aria-label="Entfernen">✕</button></div>`).join('') +
        `<select aria-label="${esc(tr(f.add))}" data-change="listAddSel" data-key="${esc(f.k)}"><option value="">${esc(f.add)}</option>${o.filter(x => !v.includes(x[0])).map(([a, b]) => `<option value="${esc(a)}">${esc(b)}</option>`).join('')}</select>`; break;
    }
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
  const danger = typeof t.danger === 'function' ? t.danger(val) : !!t.danger, stop = t.stop ? t.stop(val) : '';
  let h = `<div class="row"><a href="#/cat/${t.cat}" class="btn ghost">← ${esc((CATS.find(c => c[0] === t.cat) || [])[1] || '')}</a></div>
   <div class="row" style="margin:8px 0 4px"><div class="dicon" style="${danger ? 'background:var(--badbg);color:var(--bad)' : ''}">${ic(t.icon, 22)}</div><div><h1>${esc(t.title)}</h1><div class="mut">${esc(t.desc || '')}</div></div></div>
   <div class="grid task-grid ${t.fields.some(f => f.type === 'parted') ? 'one' : ''}"><div class="card" id="form">`;
  for (const f of t.fields) if (!f.show || f.show(val)) h += fieldHTML(f, val);
  const pf = t.fields.find(f => f.type === 'parted');
  h += `</div>${pf ? '<div class="card pe" id="pe"></div>' : ''}<div class="card"><h2 class="h3">Zusammenfassung</h2><div id="sum"></div>${stop ? `<div style="margin-top:14px">${stop}</div>` : ''}<div style="margin-top:14px" class="row"${stop ? ' hidden' : ''}><button class="${danger ? 'danger' : 'primary'}" id="startBtn">${ic(isRescueTask(t.id) ? 'eye' : 'play')} ${isRescueTask(t.id) ? 'Vorschau' : danger ? 'Ausführen …' : t.go || 'Starten'}</button>${t.undo ? '<button id="undoBtn">Letzte Reparatur zurücknehmen</button>' : ''}</div>
   ${danger ? `<p class="small" style="color:var(--bad);margin-top:10px">${t.umbau ? 'Achtung: Diese Aktion baut die Partitionen um. Vorher sichern!' : 'Achtung: Diese Aktion verändert bzw. löscht Daten unwiderruflich.'}</p>` : ''}${S.info.admin ? '' : '<p class="small warnbox" style="margin-top:10px">fpt läuft ohne Administrator-/Root-Rechte – Laufwerkszugriffe schlagen fehl.</p>'}</div></div>`;
  keepFocus(v, () => { v.innerHTML = h; });
  const upd = () => { readForm(); let txt; try { txt = 'fpt ' + taskArgs().map(a => /\s/.test(a) ? `"${a}"` : a).join(' '); } catch (e) { txt = '…'; } $('#sum').innerHTML = stop ? '' : summaryHTML() + `<div class="cmd" style="margin-top:10px">${esc(txt)}</div>`; };
  $('#form').addEventListener('input', upd);
  W.rendered = JSON.stringify(W.val); // Stand beim Zeichnen: abhängige Felder/Hilfetexte neu zeichnen, wenn sich etwas geändert hat
  $('#form').addEventListener('change', e => { upd(); // Häkchen, das die Laufwerksauswahl sperrt, zeichnet ebenfalls neu
    const typed = e.target.tagName === 'INPUT' && e.target.type !== 'checkbox'; // neu zeichnen würde den nächsten Klick verschlucken
    const redraw = t.fields.some(f => typeof f.write === 'function') && !typed || (t.stop || t.fields.some(f => f.show || typeof f.help === 'function')) && e.target.tagName !== 'INPUT';
    if (redraw && W.rendered !== JSON.stringify(W.val)) renderTask(v); });
  $('#startBtn').onclick = startTask;
  if ($('#undoBtn')) $('#undoBtn').onclick = undoFromForm;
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
    else if (f.type === 'picks') x = f.options().filter(o => x.includes(o[0])).map(o => o[1]).join(', ');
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
  const key = (typeof t.target === 'function' ? t.target(v) : t.target) || 'dev'; // das Feld, in das geschrieben wird
  const picked = diskOf(v[key] || v.dev), expect = expectOf(v[key] || v.dev);
  if (danger) {
    const target = t.cat === 'case' ? v.fall || S.fall : v[key] || v.dev || v.path || '';
    const d = diskOf(target);
    if (d && d.system) { toast('Systemlaufwerk – aus Sicherheitsgründen gesperrt.', 'bad'); return; }
    const ok = await confirmDanger(t.title, target, d, args[0] === 'wipe' ? args : null, args[0] === 'part' && t.umbau);
    if (!ok || stale()) return;
  }
  const risky = t.risky && t.risky(v);
  if (risky) { // schreibt, löscht aber nichts: dieselbe Rückfrage wie in der Befehlszeile
    if (picked && picked.system) { toast('Systemlaufwerk – aus Sicherheitsgründen gesperrt.', 'bad'); return; }
    if (!await confirmRisky(t.title, v.dev, picked, typeof risky === 'string' ? risky : '') || stale()) return;
  }
  const ask = t.ask && t.ask(v);
  if (ask) {
    if (picked && picked.system) { toast('Systemlaufwerk – aus Sicherheitsgründen gesperrt.', 'bad'); return; }
    if (!await confirmAsk(t.title, v.dev, ask) || stale()) return;
  }
  const env = {};
  if (expect) env.FPT_EXPECT = expect; // fpt prüft vor dem ersten Schreiben, ob es noch dasselbe ist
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
  if (j.args.includes('--remove')) { renderRemoveError(box, j); return; }
  const pick = re => (j.lines || []).filter(l => re.test(l)).map(l => l.replace(/^\s*[✖»⚠]\s*/, ''));
  const why = pick(/^\s*✖/).slice(-1)[0], tips = pick(/^\s*»/).slice(-2);
  box.innerHTML = `<div class="badbox" style="margin-top:12px"><b>Das Laufwerk ließ sich nicht öffnen.</b>${why ? `<p>${esc(why)}</p>` : ''}${tips.map(t => `<p class="small">${esc(t)}</p>`).join('')}
    <a class="btn" href="#/task/unlock?${esc(new URLSearchParams({ dev: ((j.meta || {}).dev || j.args[1] || '').replace(/^crypt:/, '').replace(/#\d+$/, '') }).toString())}">Noch einmal versuchen</a></div>`;
}
// Entschlüsseln an Ort und Stelle: unterbrochen heißt fortsetzen, niemals formatieren. Nur die Fehlermeldung zählt
// (ab dem letzten „✖“) – den Befehl nennt fpt als Hinweis schon vor dem Start.
const decInterrupted = j => {
  const lines = j.lines || [], at = lines.map(l => /^\s*✖/.test(l)).lastIndexOf(true);
  return at >= 0 && lines.slice(at).some(l => /fpt unlock .*--remove/.test(l));
};
function renderRemoveError(box, j) {
  const why = (j.lines || []).filter(l => /^\s*✖/.test(l)).map(l => l.replace(/^\s*✖\s*/, '')).slice(-1)[0], stopped = decInterrupted(j);
  const href = '#/task/' + (stopped ? 'decresume' : 'decryptd') + '?' + new URLSearchParams(stopped ? { dev: j.args[1] } : { dev: j.args[1], how: 'keep' });
  box.innerHTML = `<div class="badbox" style="margin-top:12px"><b>${stopped ? 'Die Entschlüsselung ist unterbrochen. NICHT formatieren!' : 'Die Verschlüsselung wurde nicht entfernt.'}</b>
    ${stopped ? '<p>Die Dateien sind nicht verloren, aber bis zum Ende nicht lesbar.</p>' : ''}${why ? `<p class="small">${esc(why)}</p>` : ''}
    <a class="btn" id="${stopped ? 'decResume' : 'decBack'}" href="${esc(href)}">${stopped ? 'Fortsetzen' : 'Noch einmal versuchen'}</a></div>`;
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
// Bestätigungswort [löschen, umbauen] je Sprache. Das deutsche Wort gilt immer auch, Akzente dürfen fehlen.
const CONFIRM = { de: ['LÖSCHEN', 'UMBAUEN'], en: ['ERASE', 'CHANGE'], es: ['BORRAR', 'CAMBIAR'], fr: ['EFFACER', 'MODIFIER'],
  it: ['CANCELLA', 'MODIFICA'], nl: ['WISSEN', 'WIJZIGEN'], pl: ['WYMAŻ', 'ZMIEŃ'] };
const foldWord = s => s.trim().toUpperCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '');
function confirmDanger(title, target, d, planArgs, umbau) {
  const german = CONFIRM.de[umbau ? 1 : 0], word = (CONFIRM[LANG] || CONFIRM.en)[umbau ? 1 : 0];
  const valid = [foldWord(word), foldWord(german), german.replace('Ö', 'OE')];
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
    i.oninput = () => b.disabled = !valid.includes(foldWord(i.value));
    b.onclick = () => { $('#modal').onclose = null; closeModal(); res(true); };
    // preventDefault: Der Fokus springt beim Schließen auf „Starten“ zurück – sonst löst derselbe Tastendruck dort noch einmal aus.
    i.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); if (!b.disabled && !e.repeat) b.click(); } };
    $('#modal').onclose = () => res(false);
  });
}

// Rückfrage vor einem Eingriff, bei dem Daten verloren gehen können – mit demselben Wort wie in der Befehlszeile.
const YES = { de: 'JA', en: 'YES', es: 'SÍ', fr: 'OUI', it: 'SÌ', nl: 'JA', pl: 'TAK' };
function confirmRisky(title, target, d, more) {
  const word = YES[LANG] || YES.en, valid = [foldWord(word), 'JA'];
  return new Promise(res => {
    openModal(`<header>${ic('refresh')}<b>${esc(title)}</b></header><div class="mb"><div class="badbox"><b>Geht dabei etwas schief, können Daten verloren gehen – Wichtiges vorher sichern.</b></div>${more ? `<p>${esc(more)}</p>` : ''}
      <div class="kv"><span>Ziel</span><span class="mono">${esc(target)}</span>${d ? `<span>Modell</span><span>${esc(d.model || '')}</span><span>Größe</span><span>${sz(d.size)}</span><span>Seriennummer</span><span class="mono">${esc(d.serial || '–')}</span>` : ''}</div>
      <p><label for="confIn">Zum Bestätigen <b>${word}</b> eintippen:</label></p><input id="confIn" autocomplete="off"></div>
      <footer><button data-click="closeModal">Abbrechen</button><button class="danger" id="confOk" disabled>Ausführen</button></footer>`);
    const i = $('#confIn'), b = $('#confOk');
    i.focus();
    i.oninput = () => b.disabled = !valid.includes(foldWord(i.value));
    b.onclick = () => { $('#modal').onclose = null; closeModal(); res(true); };
    i.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); if (!b.disabled && !e.repeat) b.click(); } };
    $('#modal').onclose = () => res(false);
  });
}
function undoFromForm() {
  readForm();
  const v = W.val, f = W.t.fields[0];
  if (!v.dev) { toast(`Bitte „${esc(f.label)}“ angeben.`, 'bad'); $('#f-dev').focus(); return; }
  startSysRepair('--undo', v.dev, v.part, { ...(v.key ? { FPT_KEY: v.key } : {}), ...(S.fall ? { FPT_FALL: S.fall } : {}) });
}

// ---------- Modale Dialoge & Dateiauswahl ----------
// openModal, hideModal und closeModal: siehe a11y.js
async function pickInto(k, mode, ext) {
  readForm();
  const cur = W.val[k];
  const f = W.t.fields.find(x => x.k === k) || {};
  const p = await pickFile({ mode, ext, start: cur, dir: f.start && f.start() }); // f.start: Ordner, in dem die Auswahl beginnt
  if (p) { W.val[k] = p; renderTask($('#view')); refocus('#f-' + k); }
}
function pickFile(o) {
  // o.mode: file | save | dir | any
  return new Promise(res => {
    const startAt = o.start || '';
    let dir = o.dir || S.lastDir || '', sel = '', name = '', all = false, want = o.mode === 'dir' ? startAt : '';
    if (startAt) { const i = Math.max(startAt.lastIndexOf('/'), startAt.lastIndexOf('\\')); if (o.mode === 'dir') dir = startAt; else if (i > 0) { dir = startAt.slice(0, i) || '/'; name = startAt.slice(i + 1); } }
    let done = false;
    const finish = v => { if (done) return; done = true; $('#modal').onclose = null; hideModal(); if (v) { const i = Math.max(v.lastIndexOf('/'), v.lastIndexOf('\\')); S.lastDir = o.mode === 'dir' ? v : (i > 0 ? v.slice(0, i) : dir); } res(v); };
    const load = async d => {
      let r;
      try { r = await api('/api/browse?dir=' + encodeURIComponent(d)); } catch (e) { toast(esc(e.message), 'bad'); return; }
      if (dir !== d) want = '';
      dir = r.dir;
      const ents = (r.entries || []).filter(e => e.dir || o.mode !== 'dir').filter(e => e.dir || all || !o.ext || !o.ext.length || o.ext.some(x => e.name.toLowerCase().endsWith(x)));
      const title = { file: 'Datei öffnen', save: 'Speichern unter', dir: 'Ordner wählen', any: 'Datei oder Ordner wählen' }[o.mode] || 'Auswählen';
      openModal(`<header>${ic('folder')}<b>${title}</b><span class="spacer"></span><button class="ghost sm" id="fbClose" aria-label="Schließen">${ic('x')}</button></header><div class="mb">
        <div class="row" style="margin-bottom:8px">${r.roots.map(x => `<button class="sm" data-go="${esc(x.path)}">${esc(x.name)}</button>`).join('')}</div>
        <div class="row" style="margin-bottom:8px"><button class="sm" data-go="${esc(r.parent)}">↑ Übergeordnet</button><span class="crumb">${esc(r.dir)}</span></div>
        ${r.error ? `<div class="badbox">${esc(r.error)}</div>` : ''}
        <div class="fb-list" role="listbox" tabindex="0" aria-label="Dateien und Ordner">${ents.map((e, i) => `<div class="fb-item" role="option" aria-selected="false" id="fb${i}" data-p="${esc(e.path)}" data-dir="${e.dir ? 1 : ''}">${ic(e.dir ? 'folder' : 'file')}<span class="n">${esc(e.name)}</span><span class="mut small">${e.dir ? '' : sz(e.size)}</span><span class="mut small">${fmtDate(e.mtime)}</span></div>`).join('') || '<div class="empty">leer</div>'}</div>
        ${o.ext && o.ext.length && o.mode !== 'dir' ? `<label class="row ck" style="margin-top:8px"><input type="checkbox" id="fbAll"${all ? ' checked' : ''}> <span>Alle Dateien anzeigen</span></label>` : ''}
        ${o.mode === 'save' ? `<div class="field" style="margin-top:10px"><label class="f" for="fbName">Dateiname</label><input id="fbName" value="${esc(name)}"></div>` : ''}
        ${o.mode === 'dir' ? `<div class="field" style="margin-top:10px"><label class="f" for="fbDir">Ordner (auch neu – wird bei Bedarf angelegt)</label><input id="fbDir" class="mono" value="${esc(want || r.dir)}"></div>` : ''}
        </div><footer><span class="mut small" style="margin-right:auto" id="fbSel" role="status">${esc(sel)}</span><button id="fbCancel">Abbrechen</button><button class="primary" id="fbOk">${o.mode === 'dir' ? 'Diesen Ordner wählen' : o.mode === 'save' ? 'Speichern' : 'Auswählen'}</button></footer>`);
      $('#modal').onclose = () => finish(null);
      $('#fbClose').onclick = $('#fbCancel').onclick = () => finish(null);
      if ($('#fbAll')) $('#fbAll').onchange = e => { all = e.target.checked; load(dir); };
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
