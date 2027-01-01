'use strict';
// „Wie geht's weiter?“ – passende nächste Schritte nach einem fertigen Auftrag.

// So nennen die Ausgaben einen Lesefehler (de, en, es, fr, it, nl, pl und die Meldung des Systems)
const READ_ERROR = /Lesefehler|unlesbar|(read|input\/output) error|unreadable|error de lectura|erreur de lecture|errore di lettura|leesfout|błąd odczytu|ilegible|illisible|illeggibil|onleesba|nieczyteln/i;

// Mit diesem Satz zeigt der Laufwerks-Check auf den Fälschungstest (de, en, es, fr, it, nl, pl)
const FAKE_ADVICE = /Sicherheit gibt erst der Fälschungstest|Only the fake capacity test gives certainty|Solo la prueba de falsificación da certeza|Seul le test de contrefaçon donne une certitude|Solo il test di contraffazione dà certezza|Pas de vervalsingstest geeft zekerheid|Pewność daje dopiero test podróbek/;
// So steht der Bericht des Fälschungstests in der Ausgabe
const FAKE_REPORT = /: (.*fpt-kapazitaetsbericht-[^\/\\]*\.pdf)\s*$/;

// Schritt: {icon, col, title, text, href} oder {…, cert} (Zertifikat öffnen)
function nextSteps(j) {
  const a = j.args || [], [cmd, sub] = a, out = [];
  if (!j.done || a.includes('--dry-run')) return out;
  const link = (id, q) => '#/task/' + id + '?' + new URLSearchParams(q);
  const add = (icon, col, title, text, href) => out.push({ icon, col, title, text, href });
  const disk = p => S.disks.find(d => d.path === p);
  const isDev = p => !!disk(p) || /^(\/dev\/|\\\\[.?]\\)/.test(p || '');
  // Nach dem Check zuerst: Verdacht, oder ein Stick, bei dem Lesen allein nichts beweist
  if (cmd === 'check' && isDev(sub) && (j.lines || []).some(l => FAKE_ADVICE.test(l))) add('usb', 'q-amber', 'Zum Fälschungstest', 'Prüft, ob wirklich so viel Speicher da ist. Schreibt kurz auf das Laufwerk.', link('fake', { dev: sub }));
  const boot = dev => add('refresh', 'q-blue', 'Windows startet davon nicht?', 'Die Startreparatur prüft zuerst nur und ändert nichts.', link('bootrepair', { dev }));
  if (j.code !== 0) {
    const report = cmd === 'fakecheck' && (j.lines || []).map(l => FAKE_REPORT.exec(l)).find(Boolean);
    if (report) out.push({ icon: 'cert', col: 'q-green', title: 'Bericht für den Händler öffnen', text: 'Als PDF, zum Ausdrucken oder Mitschicken.', open: report[1] });
    // Lesefehler: nicht noch einmal mit Gewalt, sondern schonend. Nur wenn die Ausgabe wirklich davon spricht.
    const src = cmd === 'clone' ? sub : cmd === 'image' && sub === 'create' ? a[2] : '';
    if (src && isDev(src) && (j.lines || []).some(l => READ_ERROR.test(l))) add('life', 'q-red', 'Laufwerk hat Lesefehler', 'Jetzt schonend sichern: überspringt defekte Stellen und lässt sich fortsetzen.', link('rescue', { dev: src }));
    // Der Strich über dem Ergebnis steht nur da, wenn es ein Ergebnis gibt (nicht bei „abgebrochen“ oder fehlenden Rechten)
    if ((cmd === 'check' || (cmd === 'smart' && a.includes('--wait'))) && isDev(sub) && (j.lines || []).some(l => l.startsWith('──'))) add('life', 'q-red', 'Daten jetzt sichern', 'Schonend: überspringt defekte Stellen und lässt sich fortsetzen.', link('rescue', { dev: sub }));
    if (cmd === 'encrypt' && (a.includes('--keep') || a.includes('--resume')) && (j.lines || []).some(l => l.includes('--resume') && !/^\s*»/.test(l))) add('refresh', 'q-blue', 'Verschlüsselung fortsetzen', 'fpt macht dort weiter, wo es aufgehört hat. Bis dahin nicht formatieren.', link('encresume', { dev: sub }));
    if (cmd === 'unlock' && a.includes('--remove') && decInterrupted(j)) add('refresh', 'q-blue', 'Entschlüsselung fortsetzen', 'NICHT formatieren! fpt macht dort weiter, wo es aufgehört hat.', link('decresume', { dev: sub }));
    if (cmd === 'part' && (j.lines || []).some(l => l.includes('--resume') && !/^\s*»/.test(l))) add('refresh', 'q-blue', 'Umbau fortsetzen', 'fpt macht dort weiter, wo es aufgehört hat. Bis dahin die Partitionen nicht benutzen.', link('presume', { dev: a[2] }));
    return out;
  }
  if (['wipe', 'sanitize', 'crypto-erase'].includes(cmd)) {
    const quick = a.includes('--quick'), part = a.some(x => /^--part(=|$)/.test(x)) || (cmd === 'crypto-erase' && /#\d+$/.test(sub));
    if (!quick) out.push({ icon: 'cert', col: 'q-green', title: 'Zertifikat öffnen', text: 'Der Nachweis über die Löschung als PDF.', cert: true });
    if (!quick && S.info.live && !(j.lines || []).some(l => l.includes('FPT-DATEN'))) add('usb', 'q-amber', 'Zertifikat auf USB-Stick sichern', 'Das Live-System vergisst es beim Ausschalten.', link('certsave', {}));
    if (!part && isDev(sub)) add('pie', 'q-violet', 'Laufwerk wieder benutzen', 'Neue Partitionstabelle anlegen, danach eine Partition.', link('ptab', { dev: sub }));
  } else if (cmd === 'clone') {
    const s = disk(sub), d = disk(a[2]);
    if (d && s && d.size > s.size * 1.01 && !a.includes('--extend')) add('pie', 'q-violet', 'Partition vergrößern', 'Das neue Laufwerk ist größer – den zusätzlichen Platz nutzen.', link('pextend', { dev: d.path }));
    if (isDev(a[2])) {
      add('copy', 'q-amber', 'Vor dem Neustart ein Laufwerk abstecken', 'Zwei gleiche Laufwerke bringen das System durcheinander.');
      boot(a[2]);
    }
  } else if (cmd === 'image' && sub === 'create' && a[3]) {
    add('check', 'q-green', 'Image prüfen', 'Vergleicht die gespeicherte Prüfsumme.', link('imgv', { file: a[3] }));
    add('search', 'q-blue', 'Dateien darin suchen', 'Auch gelöschte – das Laufwerk bleibt dabei unberührt.', link('undelete', { dev: a[3] }));
  } else if ((cmd === 'image' && sub === 'restore') || (cmd === 'backup' && sub === 'restore')) {
    if (isDev(a[3])) { add('pie', 'q-violet', 'Partition vergrößern', 'Falls das Laufwerk größer ist als das alte.', link('pextend', { dev: a[3] })); boot(a[3]); }
  } else if (cmd === 'backup' && sub === 'run') {
    add('check', 'q-green', 'Sicherung prüfen', 'Sicher ist sie erst, wenn sie sich lesen lässt.', link('bkcheck', { dir: a[3] }));
    if (!S.info.live) add('clock', 'q-blue', 'Automatisch sichern', 'Ab jetzt nach Zeitplan, ohne daran zu denken.', link('bkplan', { src: a[2], dir: a[3] }));
  } else if ((cmd === 'carve' && a[2]) || (cmd === 'undelete' && a.includes('--select') && a.includes('--out'))) {
    const dir = cmd === 'carve' ? a[2] : a[a.indexOf('--out') + 1];
    add('file', 'q-blue', 'Fotos nach Datum sortieren', 'Gefundene Fotos in Ordner nach Jahr und Monat.', link('photosort', { src: dir }));
    add('copy', 'q-violet', 'Doppelte Dateien finden', 'Beim Retten entstehen oft Kopien.', link('photodups', { dir }));
    add('refresh', 'q-green', 'Bilder/Videos reparieren', 'Für Dateien, die sich nicht öffnen lassen.', link('repair', { src: dir }));
  } else if (cmd === 'usb' && ['linux', 'live', 'windows', 'write', 'multiboot'].includes(sub)) {
    const dev = ['live', 'multiboot'].includes(sub) ? a[2] : a[3];
    add('boot', 'q-green', 'Vom Stick starten', 'Stick auswerfen, am Ziel-PC anstecken und beim Einschalten F12, F8, F11 oder Esc drücken.');
    if (isDev(dev)) add('refresh', 'q-blue', 'Später wieder als normaler Stick', 'Windows zeigt ihn danach oft viel zu klein an – das behebt fpt.', link('usbreset', { dev }));
  } else if (cmd === 'unlock' && a.includes('--mount')) {
    const m = (j.lines || []).map(l => /^✔ .*: (\/media\/fpt-\S+|\/Volumes\/.+|[A-Z]:\\?)$/.exec(l.trim())).find(Boolean);
    if (m) out.push({ icon: 'folder', col: 'q-blue', title: 'Im Dateimanager öffnen', text: m[1], path: m[1] });
    add('lock', 'q-amber', 'Wieder schließen', 'Vor dem Abstecken, damit nichts verloren geht.', link('lockdev', { dev: sub }));
  } else if (cmd === 'unlock' && (a.length === 2 || (a.length === 4 && a[2] === '--part'))) {
    const q = { dev: sub, ...(a[3] ? { part: a[3] } : {}) };
    add('search', 'q-blue', 'Dateien ansehen und herausholen', 'Das Laufwerk wird dabei nur gelesen.', link('unlock', { ...q, how: 'list' }));
    add('folder', 'q-green', 'Im Dateimanager öffnen', 'Danach wie jedes andere Laufwerk benutzen.', link('unlock', { ...q, how: 'mount' }));
  } else if (cmd === 'encrypt' && !a.includes('--zip')) {
    const kind = a[a.indexOf('--type') + 1];
    const made = ((j.lines || []).join('\n').match(new RegExp(sub.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\.(luks|hc|vhd)')) || [sub])[0];
    if (kind !== 'apfs') add('archive', 'q-amber', 'Notfall-Datei anlegen', 'Wird der Anfang des Laufwerks beschädigt, rettet nur diese Datei die Daten. Auf einem anderen Laufwerk aufbewahren.', link('hdrsave', { dev: made }));
    if (kind !== 'apfs' && kind !== 'bitlocker') add('key', 'q-green', 'Gleich öffnen', 'Kennwort eingeben und das Laufwerk benutzen.', link('unlock', { dev: made, how: S.info.os === 'linux' ? 'mount' : 'list' }));
  } else if (cmd === 'part' && sub === 'create-table') {
    add('pie', 'q-violet', 'Partition anlegen', 'Erst mit einer Partition lässt sich das Laufwerk benutzen.', link('padd', { dev: a[2] }));
  } else if (cmd === 'part' && ['shrink', 'platz'].includes(sub)) {
    add('pie', 'q-violet', 'Partition anlegen', 'Im frei gewordenen Platz.', link('padd', { dev: a[2] }));
  } else if (cmd === 'check') {
    add('pulse', 'q-cyan', 'Kurzen Selbsttest starten', 'Das Laufwerk prüft sich selbst, rund 2 Minuten.', link('smart', { dev: sub, test: 'short' }));
    add('search', 'q-blue', 'Ganze Oberfläche prüfen', 'Liest jede Stelle, je nach Größe mehrere Stunden.', link('surface', { dev: sub }));
  } else if (cmd === 'smart' && a.includes('--test') && !a.includes('--wait') && !a.includes('abort')) {
    add('pulse', 'q-cyan', 'Fortschritt und Ergebnis ansehen', 'Der Selbsttest läuft im Laufwerk weiter, auch wenn du fpt schließt. Der lange Test dauert mehrere Stunden.', link('smart', { dev: sub, test: 'wait' }));
  }
  return out;
}
async function renderNext(box, j) {
  if (!box) return;
  const g = routeGen;
  let steps = nextSteps(j);
  if (steps.some(s => s.cert)) {
    // Nur anbieten, was dieser Auftrag wirklich geschrieben hat: Der Dateiname steht in seiner Ausgabe.
    const r = await api('/api/certs').catch(() => null);
    if (!stillShown(g) || !box.isConnected) return;
    const text = (j.lines || []).join('\n'), c = r && (r.certs || []).find(c => c.file && text.includes(base(c.file)));
    steps = steps.flatMap(s => !s.cert ? [s] : c ? [{ ...s, open: c.pdf || c.file }] : []);
  }
  if (!steps.length) return;
  box.innerHTML = `<section class="card next" aria-labelledby="hNext"><h2 id="hNext">Wie geht’s weiter?</h2><div class="nexts">${steps.map(s => {
    const inner = `<i class="qi ${s.col}">${ic(s.icon, 18)}</i><span class="qt"><b>${s.title}</b><small>${s.text}</small></span>`;
    return s.href ? `<a class="dtip" href="${esc(s.href)}">${inner}</a>` : s.open ? `<button type="button" class="dtip" data-click="openCert" data-file="${esc(s.open)}">${inner}</button>` : s.path ? `<button type="button" class="dtip" data-click="openPath" data-file="${esc(s.path)}">${inner}</button>` : `<div class="dtip">${inner}</div>`;
  }).join('')}</div></section>`;
}
