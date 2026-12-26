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
function renderReport(box, job) {
  if (!box) return;
  const bad = job && job.code !== 0;
  box.innerHTML = `<section class="card" style="margin-top:12px"><details class="report"><summary><b>${bad ? 'Hat etwas nicht geklappt? Auf GitHub melden' : 'Auf GitHub melden'}</b></summary>
    <p class="small">So sieht die Meldung aus. Du kannst alles ändern oder löschen. Sie ist öffentlich – Pfade, Namen und Seriennummern hat fpt entfernt, bitte trotzdem kurz durchlesen. Abgeschickt wird erst auf GitHub (kostenloses Konto).</p>
    <label>Titel<input class="rtitle" maxlength="120"></label>
    <label style="display:block;margin-top:8px">Text des Berichts<textarea class="mono rbody" rows="12" style="width:100%"></textarea></label>
    <div class="row" style="margin-top:8px"><a class="btn primary rgo" target="_blank" rel="noopener">${ic('upload')} Auf GitHub öffnen</a><button type="button" class="btn rcopy">Bericht kopieren</button></div>
    <p class="small mut">${GH_HELP}</p></details></section>`;
  const d = $('details', box), t = $('.rtitle', box), b = $('.rbody', box), go = $('.rgo', box);
  const upd = () => { go.href = ghLink(t.value, b.value); };
  t.oninput = b.oninput = upd; upd();
  $('.rcopy', box).onclick = () => copyText(b.value, b);
  let loaded = false;
  d.addEventListener('toggle', async () => {
    if (!d.open || loaded) return;
    loaded = true;
    try {
      const r = await api('/api/report?' + new URLSearchParams(job ? { id: job.id, lang: LANG } : { lang: LANG }));
      t.value = r.title; b.value = r.body; upd();
    } catch (e) { loaded = false; toast(esc(e.message), 'bad'); }
  });
}
// Projektseiten im normalen Browser des Benutzers öffnen: das App-Fenster hat ein eigenes Profil ohne GitHub-Anmeldung.
document.addEventListener('click', async e => {
  const a = e.target.closest && e.target.closest('a[target="_blank"]');
  if (!a || !a.href.startsWith('https://github.com/FleXIT01/Festplatten/') || !S.info || !S.info.local) return;
  e.preventDefault();
  const href = a.href;
  try { await post('/api/extern', { url: href }); toast('Im Browser geöffnet.', 'ok'); } catch (err) { window.open(href, '_blank', 'noopener'); }
});
