// Bedienung nur mit der Tastatur und mit Screenreadern: Fokus behalten, wenn sich Teile der Seite neu zeichnen,
// Dialoge, die den Fokus festhalten und danach zurückgeben, Ansage beim Seitenwechsel, Datei-Auswahl mit Pfeiltasten.
'use strict';

// Ein Element nach dem Neuzeichnen wiederfinden: über die id oder über seine Kennzeichen (data-…, href).
function focusKey(el) {
  if (!el || el === document.body || el === document.documentElement) return '';
  if (el.id) return '#' + CSS.escape(el.id);
  let s = el.tagName.toLowerCase(), n = 0;
  for (const a of el.attributes) if (/^(data-(?!h$)|href$)/.test(a.name)) { s += `[${a.name}="${CSS.escape(a.value)}"]`; n++; }
  return n ? s : '';
}
function refocus(key) {
  const el = key && document.querySelector(key);
  if (el && el !== document.activeElement) el.focus({ preventScroll: true });
  return !!el;
}
// draw() zeichnet neu; der Fokus bleibt auf dem gleichen Knopf bzw. Feld.
function keepFocus(root, draw) {
  const a = document.activeElement, key = root && root.contains(a) ? focusKey(a) : '';
  draw();
  if (key && !(a.isConnected && document.activeElement === a)) refocus(key);
}
// Nur neu zeichnen, wenn sich wirklich etwas geändert hat (die Seite fragt alle 2 s nach).
function setHTML(el, h) {
  if (!el || el.dataset.h === h) return;
  keepFocus(el, () => { el.dataset.h = h; el.innerHTML = h; });
}

// ---------- Dialoge ----------
const behindModal = () => ['#skip', '#topbar', '#app', '#tabbar'].map(s => $(s)).filter(Boolean);
let modalBack = null; // hierhin geht der Fokus nach dem Schließen zurück
function openModal(html) {
  const m = $('#modal'), box = $('#modalBox');
  if (m.classList.contains('hidden')) { const a = document.activeElement; modalBack = { el: a, key: focusKey(a) }; }
  box.innerHTML = html;
  m.classList.remove('hidden');
  const t = $('header b', box);
  if (t) { t.id = 'modalTitle'; box.setAttribute('aria-labelledby', 'modalTitle'); box.removeAttribute('aria-label'); }
  else { box.removeAttribute('aria-labelledby'); box.setAttribute('aria-label', tr('Suchen')); }
  for (const el of behindModal()) el.inert = true; // Tab bleibt im Dialog, Screenreader lesen nur ihn vor
  box.focus({ preventScroll: true });
}
function hideModal() {
  const m = $('#modal'), b = modalBack;
  if (m.classList.contains('hidden')) return;
  m.classList.add('hidden');
  for (const el of behindModal()) el.inert = false;
  modalBack = null;
  if (b && b.el && b.el !== document.body && b.el.isConnected) b.el.focus({ preventScroll: true });
  else if (b) refocus(b.key);
}
function closeModal() { hideModal(); const m = $('#modal'), f = m.onclose; m.onclose = null; f && f(); }
document.addEventListener('keydown', e => {
  if (e.key !== 'Escape') return;
  if (!$('#modal').classList.contains('hidden')) closeModal();
  else if (document.body.classList.contains('drawer')) { drawer(false); $('#menuBtn').focus(); }
});

// ---------- Seitenwechsel ----------
// Nach jedem Wechsel steht der Fokus auf der Überschrift: Screenreader lesen sie vor, Tab geht im Inhalt weiter.
function pageShown(focus) {
  const v = $('#view'), h = $('h1', v);
  document.title = (h && location.hash.length > 2 ? tr(h.textContent) + ' – ' : '') + 'Festplatten-Toolkit';
  if (!focus || v.contains(document.activeElement) || !$('#modal').classList.contains('hidden')) return;
  focusContent();
}
function focusContent() {
  const t = $('#view h1') || $('#view');
  t.tabIndex = -1;
  t.focus({ preventScroll: true });
}

// ---------- Datei-Auswahl ----------
// Liste mit Pfeiltasten, Pos1/Ende, Bild auf/ab und Anfangsbuchstaben; Eingabe öffnet, Rücktaste geht einen Ordner hoch.
function fileKeys(list, { pick, open, up }) {
  const items = $$('.fb-item', list);
  let cur = -1, typed = '', timer = 0;
  const go = i => {
    if (!items.length) return;
    cur = Math.max(0, Math.min(items.length - 1, i));
    list.setAttribute('aria-activedescendant', items[cur].id);
    items[cur].scrollIntoView({ block: 'nearest' });
    pick(items[cur]);
  };
  items.forEach((it, i) => {
    it.onclick = () => { cur = i; list.setAttribute('aria-activedescendant', it.id); pick(it); };
    it.ondblclick = () => open(it);
  });
  list.addEventListener('keydown', e => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const page = Math.max(1, Math.floor(list.clientHeight / (items.length ? items[0].offsetHeight || 1 : 1)) - 1);
    const to = { ArrowDown: cur + 1, ArrowUp: cur < 0 ? items.length - 1 : cur - 1, Home: 0, End: items.length - 1, PageDown: cur + page, PageUp: cur - page }[e.key];
    if (to !== undefined) { e.preventDefault(); go(to); }
    else if (e.key === 'Enter') { e.preventDefault(); if (cur >= 0) open(items[cur]); }
    else if (e.key === 'Backspace') { e.preventDefault(); up(); }
    else if (e.key.length === 1) {
      e.preventDefault();
      clearTimeout(timer); timer = setTimeout(() => { typed = ''; }, 800);
      typed += e.key.toLowerCase();
      const from = typed.length > 1 ? Math.max(cur, 0) : cur + 1;
      for (let n = 0; n < items.length; n++) { const i = (from + n) % items.length; if ($('.n', items[i]).textContent.toLowerCase().startsWith(typed)) { go(i); break; } }
    }
  });
  list.focus({ preventScroll: true });
}
