'use strict';
// „System startet nicht“: untersuchen, reparieren, zurücknehmen (fpt sysrepair)

// Wann es von hier aus nicht geht: Dann braucht es den fpt-Live-Stick.
function sysRepairStop(v) {
  const d = diskOf(v.dev), other = S.info.os !== 'linux';
  if (!other && !(d && d.system)) return '';
  if (S.info.live) return '<div class="warnbox">Das ist der Stick, von dem fpt gerade läuft. Bitte das Laufwerk mit dem kaputten System wählen.</div>';
  return `<div class="warnbox">${other ? 'Diese Reparatur läuft nur unter Linux. Dafür braucht es den fpt-Live-Stick: hier erstellen und den kaputten Rechner damit starten.'
    : 'Auf diesem Laufwerk läuft gerade das System. Es kann sich nicht selbst reparieren. Dafür braucht es den fpt-Live-Stick: erstellen und den Rechner damit starten.'}</div>
    <div class="row" style="margin-top:10px"><a class="btn primary" href="#/task/usblive">fpt-Live-Stick erstellen</a></div>${other ? `
    <p class="small mut" style="margin:14px 0 8px">Sind bei Windows Systemdateien zerstört oder hängt ein Update, hilft der Windows-Reparatur-Stick.</p>
    <div class="row"><a class="btn" href="#/task/usbrepair">Windows-Reparatur-Stick erstellen</a></div>` : ''}`;
}

const sysRepairArgs = (dev, part, flag) => ['sysrepair', dev, ...(flag ? [flag] : []), ...(part ? ['--part', String(part)] : [])];

// Reparieren und Zurücknehmen schreiben: dieselbe Rückfrage wie in der Befehlszeile.
async function startSysRepair(flag, dev, part, env) {
  const d = diskOf(dev), hash = location.hash, expect = expectOf(dev);
  if (d && d.system) { toast('Systemlaufwerk – aus Sicherheitsgründen gesperrt.', 'bad'); return; }
  const title = flag === '--undo' ? 'Letzte Reparatur zurücknehmen' : 'System reparieren';
  if (!await confirmRisky(title, dev, d) || location.hash !== hash) return;
  const e = { ...(expect ? { FPT_EXPECT: expect } : {}), ...env }; // was schon beim Untersuchen galt, gilt weiter
  try {
    const r = await post('/api/run', { args: sysRepairArgs(dev, part, flag), env: e, title: title + ' – ' + base(dev), json: false, kind: '', meta: {} });
    S.jobEnv[r.id] = e; // Kennwort nur im Speicher dieser Seite
    refreshJobs();
    location.hash = '#/job/' + r.id;
  } catch (err) { toast('Start fehlgeschlagen: ' + esc(err.message), 'bad'); }
}

const SR_STATE = { fine: ['ok', 'In Ordnung'], faults: ['warn', 'Fehler gefunden'], stuck: ['bad', 'fpt kann das nicht reparieren'], repaired: ['ok', 'Repariert'], partly: ['warn', 'Noch nicht ganz in Ordnung'], undone: ['ok', 'Zurückgenommen'] };

function sysRepairSystem(r) {
  const [col, chip] = SR_STATE[r.state] || ['warn', ''];
  const list = (head, items) => items && items.length ? `<p class="small" style="margin-bottom:4px"><b>${head}</b></p><ul style="margin:0;padding-left:18px">${items.map(f => `<li>${esc(f)}</li>`).join('')}</ul>` : '';
  let text = '';
  if (r.state === 'fine') text = `<p>${r.kind === 'windows' ? 'Die Startdateien sind in Ordnung.' : 'Kernel, Startdateien und Programme sind in Ordnung.'}</p><p class="small mut">Startet es trotzdem nicht, liegt es eher an der Hardware, am BIOS/UEFI oder an der Grafik.</p>`;
  if (r.state === 'repaired') text = `<p>Alles ist noch einmal geprüft und stimmt jetzt.</p><p class="small">${S.info.live ? 'Jetzt den Stick abstecken und den Rechner neu starten.' : 'Jetzt von diesem Laufwerk starten.'}</p>`;
  if (r.state === 'undone') text = '<p>Die letzte Reparatur ist zurückgenommen.</p>';
  return `<div class="card sr" data-state="${esc(r.state || '')}" style="margin-top:12px"><div class="row"><h2 style="margin:0">${r.name ? `<span class="mono">${esc(r.name)}</span>` : 'Ergebnis'}</h2><span class="spacer"></span><span class="chip ${col}">${chip}</span></div>
    ${text}${list(r.state === 'partly' ? 'Noch offen:' : 'Gefunden:', r.faults)}${list('Das kann fpt nicht ersetzen:', r.stuck)}</div>`;
}

// Was schiefging, in einfachen Worten. rescue: ob der Weg zur Datenrettung dazugehört.
const SR_ERROR = {
  sealed: { rescue: 1, text: 'Dieses System hat einen schreibgeschützten Kern (wie Silverblue, Bazzite oder SteamOS). fpt repariert es nicht. Im Startmenü den vorherigen Stand auswählen – oder die Daten retten und neu installieren.' },
  unknown: { rescue: 1, text: 'Diese Linux-Art kann fpt noch nicht reparieren. Zuerst die Daten retten.' },
  offline: { text: 'Das Internet fehlt. Zum Reparieren holt fpt die Originalpakete aus dem Netz. Netzwerkkabel anstecken oder WLAN verbinden – im Live-System im Menü „Netzwerk & WLAN“. Danach noch einmal reparieren.' },
  busy: { live: 1, text: 'Auf diesem Laufwerk läuft gerade ein System. Es kann sich nicht selbst reparieren. Dafür den fpt-Live-Stick starten.' },
  locked: { again: 1, text: 'Das System ist verschlüsselt. Ohne das richtige Kennwort kann fpt dort nichts reparieren.' },
  several: { text: 'Auf diesem Laufwerk liegen mehrere Systeme. Welches soll untersucht werden?' },
  none: { rescue: 1, text: 'Auf diesem Laufwerk hat fpt weder Linux noch Windows gefunden.' },
  sick: { rescue: 1, text: 'Das Laufwerk selbst ist krank. Zuerst die Daten sichern.' },
};

function renderSysRepair(box, j) {
  if (j.args.includes('--submit')) return;
  const all = j.repair || [], dev = j.args[1], i = j.args.indexOf('--part'), part = i > 0 ? j.args[i + 1] : '';
  const applied = j.args.includes('--apply'), scan = !applied && !j.args.includes('--undo'), env = S.jobEnv[j.id] || {};
  const systems = [...new Map(all.filter(r => r.state).map(r => [r.kind + r.name, r])).values()]; // der letzte Stand je System zählt
  const errors = [...new Set(all.map(r => r.error).filter(Boolean))].filter(e => SR_ERROR[e]);
  const sick = systems.some(r => r.sick) || errors.includes('sick');
  const why = (j.lines || []).filter(l => /^\s*✖/.test(l)).map(l => l.replace(/^\s*✖\s*/, '')).slice(-1)[0];
  const href = (id, q) => '#/task/' + id + '?' + esc(new URLSearchParams(q).toString());
  let h = systems.map(sysRepairSystem).join('');
  for (const e of errors) {
    const x = SR_ERROR[e];
    h += `<div class="badbox sr-error" data-error="${e}" style="margin-top:12px"><p style="margin:0">${x.text}</p>`;
    if (e === 'several') h += all.filter(r => r.kind === 'choice').map(r => `<div class="row" style="margin-top:8px"><a class="btn" href="${href('sysrepair', { dev, part: r.part })}">Untersuchen</a><span class="mono">${esc(r.name || '?')} · ${r.part}</span></div>`).join('');
    if (x.live) h += '<div class="row" style="margin-top:8px"><a class="btn" href="#/task/usblive">fpt-Live-Stick erstellen</a></div>';
    if (x.again) h += `<div class="row" style="margin-top:8px"><a class="btn" href="${href('sysrepair', { dev })}">Noch einmal versuchen</a></div>`;
    h += '</div>';
  }
  if (j.code !== 0 && !errors.length && why) h += `<div class="badbox sr-error" style="margin-top:12px"><b>${applied ? 'Die Reparatur ist nicht fertig geworden.' : 'Das hat nicht geklappt.'}</b><p>${esc(why)}</p></div>`;
  // Zerstörte Systemdateien von Windows ersetzt nicht dieser Weg, sondern der Reparatur-Stick. Bei krankem Laufwerk zuerst retten.
  if (!sick && systems.some(r => r.files)) h += `<div class="warnbox sr-winstick" style="margin-top:12px"><p style="margin:0">Systemdateien von Windows sind zerstört. Dafür gibt es den Windows-Reparatur-Stick: Er ersetzt sie mit Microsofts eigenen Werkzeugen aus deiner Windows-ISO. Zuerst die eigenen Dateien sichern.</p><div class="row" style="margin-top:8px"><a class="btn" href="#/task/usbrepair">Windows-Reparatur-Stick erstellen</a></div></div>`;
  if (sick) h += `<div class="warnbox sr-sick" style="margin-top:12px"><p style="margin:0">Das Laufwerk selbst ist krank. Zuerst die Daten sichern. Hier wird deshalb nicht repariert. Nach dem Sichern geht es nur über die Befehlszeile:</p><div class="cmd" style="margin-top:8px">fpt ${esc(sysRepairArgs(dev, part, '--apply').join(' '))} --force</div></div>`;
  const fix = !sick && (scan && systems.some(r => r.state === 'faults') || errors.includes('offline'));
  const undo = applied && !sick && !errors.some(e => e === 'sealed' || e === 'unknown');
  const rescue = sick || errors.some(e => SR_ERROR[e].rescue) || systems.some(r => r.state === 'stuck' || r.state === 'partly') || applied && j.code !== 0 && !errors.includes('offline');
  if (fix || undo || rescue) {
    h += '<div class="row" style="margin-top:12px">';
    if (fix) h += `<button class="primary" id="sysFix">${ic('refresh')} Reparieren</button>`;
    if (rescue) h += `<a class="btn ${fix ? '' : 'primary'}" id="sysRescue" href="${href('rescue', { dev })}">Daten retten</a>`;
    if (undo) h += '<button id="sysUndo">Letzte Reparatur zurücknehmen</button>';
    h += '</div>';
    if (fix) h += '<p class="small mut">Zum Reparieren braucht fpt meist das Internet. Was fpt ersetzt, hebt es auf – zurücknehmen geht jederzeit.</p>';
  }
  box.innerHTML = h;
  if ($('#sysFix')) $('#sysFix').onclick = () => startSysRepair('--apply', dev, part, env);
  if ($('#sysUndo')) $('#sysUndo').onclick = () => startSysRepair('--undo', dev, part, env);
}
