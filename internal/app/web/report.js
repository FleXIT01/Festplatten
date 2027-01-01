'use strict';
// „Auf GitHub melden“: für jeden fertigen Auftrag und unter Info & Hilfe. Der Text ist vorher sichtbar und änderbar.
const GH_NEW = 'https://github.com/FleXIT01/Festplatten/issues/new?';
// Wer nicht angemeldet ist, kommt über die Anmeldeseite zurück zum Formular – nur wenn die Adresse kurz genug ist (siehe hwLoginMax).
function ghLink(title, body) {
  const mk = b => GH_NEW + new URLSearchParams({ title, body: b });
  const fits = b => encodeURIComponent(mk(b)).length <= 7400;
  if (fits(body)) return mk(body);
  let n = body.length, b;
  do { n = Math.floor(n * 0.92); b = body.slice(0, n); b += (b.split('```').length % 2 ? '' : '\n```') + (LANG === 'de' ? '\n… (gekürzt)' : '\n… (shortened)'); } while (!fits(b) && n > 50);
  return mk(b);
}
async function copyText(text, ta) {
  try { await navigator.clipboard.writeText(text); toast('Bericht kopiert.', 'ok'); } catch (e) { // ohne Zwischenablage: Text zum Markieren zeigen
    if (ta.value !== text) ta.value = text;
    ta.hidden = false; ta.focus(); ta.select();
  }
}
const GH_HELP = 'Zeigt GitHub einen Fehler oder ein leeres Formular? Dort zuerst anmelden und dann hier noch einmal klicken. Klappt es nicht: „Bericht kopieren“ und den Text auf GitHub in ein neues Issue einfügen.';
const GH_OPEN = 'https://github.com/FleXIT01/Festplatten/issues?q=is%3Aissue+is%3Aopen';
// rec: gespeicherter Bericht (Seite „Berichte“); onSent läuft, wenn das Formular geöffnet wurde.
function renderReport(box, job, rec, onSent) {
  if (!box) return;
  // Nach einem Erfolg nur eine kleine Zeile: die meisten haben dann nichts zu melden.
  const bad = job && job.code !== 0, good = job && job.code === 0;
  const head = bad ? '<b>Hat etwas nicht geklappt? Auf GitHub melden</b>' : good ? '<span class="small mut">Etwas Unerwartetes bemerkt?</span>' : '<b>Auf GitHub melden</b>';
  box.innerHTML = `<section class="${good ? 'repsmall' : 'card'}" style="margin-top:12px"><details class="report"><summary>${head}</summary>
    <p class="small"><span>Gibt es das schon?</span> <a href="${GH_OPEN}" target="_blank" rel="noopener">Offene Meldungen ansehen</a></p>
    <label>Was wolltest du tun?<textarea class="rwant" rows="2" maxlength="600" style="width:100%"></textarea></label>
    <label style="display:block;margin-top:8px">Was ist stattdessen passiert?<textarea class="rgot" rows="3" maxlength="600" style="width:100%"></textarea></label>
    <p class="small mut">Bitte keine Kennwörter oder Schlüssel hineinschreiben.</p>
    <p class="small">So sieht die Meldung aus. Du kannst alles ändern oder löschen. Sie ist öffentlich – Pfade, Namen und Seriennummern hat fpt entfernt, bitte trotzdem kurz durchlesen. Abgeschickt wird erst auf GitHub (kostenloses Konto).</p>
    <label>Titel<input class="rtitle" maxlength="120"></label>
    <label style="display:block;margin-top:8px">Text des Berichts<textarea class="mono rbody" rows="12" style="width:100%"></textarea></label>
    <p class="infobox rask" role="status" hidden>Magst du noch kurz dazuschreiben, was du wolltest und was passiert ist? Ein Satz reicht. Noch ein Klick schickt es auch so.</p>
    <div class="row" style="margin-top:8px"><a class="btn primary rgo" target="_blank" rel="noopener">${ic('upload')} Auf GitHub öffnen</a><button type="button" class="btn rcopy">Bericht kopieren</button></div>
    <p class="small mut">${GH_HELP}</p></details></section>`;
  wireReport(box, job, rec, onSent);
}
function wireReport(box, job, rec, onSent) {
  const d = $('details', box), t = $('.rtitle', box), b = $('.rbody', box), go = $('.rgo', box), w = $('.rwant', box), g = $('.rgot', box);
  const q = () => '/api/report?' + new URLSearchParams(job ? { id: job.id, lang: LANG } : rec ? { file: rec.file, lang: LANG } : { lang: LANG });
  const upd = () => { go.href = ghLink(t.value, b.value); };
  t.oninput = b.oninput = upd; upd();
  // Die Antworten filtert fpt selbst (Pfade, Namen, Seriennummern), dann stehen sie oben im Text.
  const key = () => JSON.stringify([w.value.trim(), g.value.trim()]);
  let loaded = false, head = '', applied = key(), asked = false, timer = 0, queue = Promise.resolve();
  const then = f => { queue = queue.then(f).catch(e => toast(esc(e.message), 'bad')); return queue; };
  const load = async () => {
    if (loaded) return;
    const r = await api(q());
    t.value = r.title; b.value = r.body; head = r.head; loaded = true; upd();
  };
  const note = async () => {
    const k = key();
    if (!loaded || k === applied) return;
    const [want, got] = JSON.parse(k);
    const r = await post(q(), { want, got });
    const at = b.value.indexOf(head); // eigene Änderungen am Text bleiben stehen
    b.value = at < 0 ? r.head + b.value : b.value.slice(0, at) + r.head + b.value.slice(at + head.length);
    head = r.head; applied = k; upd();
  };
  d.addEventListener('toggle', () => { if (d.open) then(load); });
  w.oninput = g.oninput = () => { $('.rask', box).hidden = true; clearTimeout(timer); timer = setTimeout(() => then(note), 400); };
  // Erst wenn die Antworten im Text stehen, geht er hinaus.
  const fresh = f => { if (key() === applied) f(); else then(load).then(() => then(note)).then(() => { if (key() === applied) f(); }); };
  const ask = () => { // beide leer: einmal nachfragen, beim nächsten Klick trotzdem abschicken
    if (asked || w.value.trim() || g.value.trim()) return false;
    asked = true; $('.rask', box).hidden = false; w.focus(); return true;
  };
  go.onclick = e => {
    const stale = key() !== applied;
    if (!stale && !ask()) { if (onSent) onSent(); return; }
    e.preventDefault(); e.stopPropagation();
    if (stale) fresh(() => go.click());
  };
  $('.rcopy', box).onclick = () => fresh(() => { if (!ask()) copyText(b.value, b); });
}
// Projektseiten im normalen Browser des Benutzers öffnen: das App-Fenster hat ein eigenes Profil ohne GitHub-Anmeldung.
document.addEventListener('click', async e => {
  const a = e.target.closest && e.target.closest('a[target="_blank"]');
  if (!a || !a.href.startsWith('https://github.com/FleXIT01/Festplatten/') || !S.info || !S.info.local) return;
  e.preventDefault();
  const href = a.href;
  try { await post('/api/extern', { url: href }); toast('Im Browser geöffnet.', 'ok'); } catch (err) { window.open(href, '_blank', 'noopener'); }
});
// Auswahl unter „Info & Hilfe“: welcher Browser diese Seiten öffnet.
async function browserChoice(sel) {
  if (!sel) return;
  const show = r => { sel.innerHTML = `<option value="">Standardbrowser des Systems</option>` + (r.browsers || []).map(b => `<option value="${esc(b.id)}">${esc(b.name)}</option>`).join(''); sel.value = r.selected || ''; sel.disabled = false; };
  try { show(await api('/api/browser')); } catch (e) { return; }
  sel.onchange = async () => {
    try { show(await post('/api/browser', { id: sel.value })); toast('Gespeichert.', 'ok'); } catch (e) { toast(esc(e.message), 'bad'); }
  };
}
