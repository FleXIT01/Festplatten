'use strict';
// Info, Fallakte und Start; wird als Letztes geladen

// ---------- Info ----------
function viewAbout(v) {
  const i = S.info;
  v.innerHTML = `<h1>Info & Hilfe</h1><p class="sub">Festplatten-Toolkit ${esc(i.version)} – sicher löschen, retten, entschlüsseln, klonen, diagnostizieren. Freie Software unter der Apache-Lizenz 2.0.</p>
   <div class="grid g2"><div class="card"><h2 class="h3">Diese Sitzung</h2><div class="kv"><span>Rechner</span><span>${esc(i.host)}</span><span>System</span><span>${esc(i.os)} / ${esc(i.arch)}</span>
    <span>Rechte</span><span>${i.admin ? '<span class="chip ok">Administrator/Root</span>' : '<span class="chip warn">eingeschränkt</span>'}</span><span>Zertifikate</span><span class="mono small">${esc(i.certDir)}</span><span>Rettungsziel</span><span class="mono small">${esc(i.outDir)}</span>
    <span>Bootbausteine</span><span class="mono small">${esc(i.assets || tr('nicht vorhanden – werden bei Bedarf automatisch geladen (Multiboot/BIOS-Start)'))}</span></div></div>
   <div class="card"><h2 class="h3">Version & Aktualisierung</h2><p class="mut">Installiert: <b>${esc(i.version)}</b></p><div class="row" style="margin:6px 0"><button class="btn" id="updBtn">${ic('refresh')} Auf neue Version prüfen</button></div><div id="updRes" class="small mut">Die Prüfung fragt nur die Veröffentlichungen des Projekts ab – es werden keine persönlichen Daten gesendet.</div></div>
   ${i.local ? `<div class="card"><h2 class="h3">Browser für Links</h2><p class="mut">Damit öffnet fpt Seiten im Internet, zum Beispiel zum Melden auf GitHub.</p><div class="row" style="margin:6px 0"><select id="brSel" aria-label="Browser für Links" disabled></select><a class="btn" href="https://github.com/FleXIT01/Festplatten/issues" target="_blank" rel="noopener">Ausprobieren</a></div></div>` : ''}
   <div class="card"><h2 class="h3">Sicherheit</h2><ul style="margin:0;padding-left:18px"><li>Das Systemlaufwerk ist gegen Schreiben gesperrt.</li><li>Zerstörerische Aktionen verlangen das Eintippen von „LÖSCHEN“.</li><li>Rettungsfunktionen lesen nur von der Quelle.</li><li>Kennwörter werden nicht in Befehlszeilen übergeben.</li><li>Die Oberfläche ist nur von diesem Rechner aus erreichbar.</li></ul></div>
   <div class="card"><h2 class="h3">Tipps</h2><ul style="margin:0;padding-left:18px"><li>Gelöschte Dateien nie auf dasselbe Laufwerk retten.</li><li>Defekte Platten zuerst als Image sichern („Defektes Laufwerk sichern“), dann am Image arbeiten.</li><li>SSDs: Hardware-Löschung (Sanitize) ist schneller und gründlicher als Überschreiben.</li><li>Schritt-für-Schritt-Anleitung und Handbuch: siehe „Erste Schritte“.</li></ul></div>
   <div class="card"><h2 class="h3">Am Handy</h2><ul style="margin:0 0 10px;padding-left:18px"><li><b>Android-App</b> – installieren, dann den QR-Code mit der Kamera scannen und „Mit fpt öffnen“ wählen. Ohne Zertifikatswarnung, merkt sich das Live-System.</li><li><b>Web-App</b> (Android und iPhone) – im Browsermenü „Zum Startbildschirm hinzufügen“ (iPhone: Teilen → „Zum Home-Bildschirm“). Nach einem Neustart von fpt den QR-Code neu scannen.</li></ul>
    <a class="btn" href="https://github.com/FleXIT01/Festplatten/releases/latest" target="_blank" rel="noopener">Android-App laden</a></div>
   <div class="card"><h2 class="h3">Problem melden</h2><p class="mut">Etwas funktioniert nicht (z. B. Netzwerk, WLAN, ein Laufwerk wird nicht erkannt)? Die Diagnose sammelt Netzwerkkarten mit Treiber und Zustand, Geräte ohne Treiber, Kernel-Meldungen, Laufwerke und Boot-Modus in einer ZIP-Datei – ohne Kennwörter, Schlüssel oder Dateiinhalte. Einfach mitschicken.</p>
    <div class="row" style="margin:6px 0"><button class="btn" id="diagBtn">${ic('download')} Diagnose ${i.local ? 'speichern' : 'herunterladen'}</button></div><div id="diagRes" class="small mut"></div><p class="small mut">Die ZIP-Datei kannst du auf GitHub einfach in das Textfeld ziehen.</p><div id="aboutReport"></div></div>
   <div class="card"><h2 class="h3">Kommandozeile</h2><p class="mut">Jeder Assistent zeigt den entsprechenden Befehl – für Skripte und Wiederholung. Alle Befehle: <span class="mono">fpt help</span></p></div>
   <div class="card"><h2 class="h3">Erste Schritte</h2><ol style="margin:0 0 10px;padding-left:20px"><li><b>Übersicht</b>: alle Laufwerke mit Größe und Gesundheit – ein Klick zeigt Details und Aktionen.</li><li><b>Aufgabe wählen</b> (links), z. B. „Sicher löschen“ oder „Datenrettung“.</li><li><b>Assistent ausfüllen</b> – rechts steht, was passieren wird; „Ausführen“ startet.</li><li><b>Fortschritt</b> unter „Aufträge“; fpt meldet, wenn etwas fertig ist.</li></ol>
    <a class="btn" href="https://github.com/FleXIT01/Festplatten/blob/main/docs/ANLEITUNG.md" target="_blank" rel="noopener">Anleitung öffnen</a> <a class="btn ghost" href="https://github.com/FleXIT01/Festplatten/blob/main/docs/HANDBUCH.md" target="_blank" rel="noopener">Handbuch</a></div>
   <div class="card"><h2 class="h3">Einrichten</h2>${i.os === 'darwin'
      ? '<p class="mut">„Festplatten-Toolkit.app“ in den Ordner „Programme“ ziehen – dann startet fpt per Klick aus dem Launchpad.</p>'
      : `<p class="mut">${i.os === 'windows' ? 'Verknüpfung im Startmenü und auf dem Desktop anlegen' : 'Eintrag „Festplatten-Toolkit“ im Anwendungsmenü anlegen'} – danach startet fpt per Klick, ohne Terminal.</p><button class="btn" id="instBtn">Einrichten</button>`}</div></div>`;
  const ib = $('#instBtn');
  if (ib) ib.onclick = async () => {
    const r = await post('/api/run', { args: ['install-desktop'], title: 'Einrichten (Startmenü/Verknüpfung)' });
    refreshJobs();
    location.hash = '#/job/' + r.id;
  };
  renderReport($('#aboutReport'));
  browserChoice($('#brSel'));
  const db = $('#diagBtn');
  if (db) db.onclick = async () => {
    db.disabled = true; $('#diagRes').textContent = 'Sammle …';
    try {
      if (i.local) {
        const r = await api('/api/support', { method: 'POST' });
        $('#diagRes').innerHTML = `Gespeichert in Downloads: <span class="mono">${esc(r.path)}</span>`;
        savedToast('Diagnose gespeichert in Downloads:', r.path, r.dir, false);
      } else {
        const url = '/api/support?t=' + encodeURIComponent(T), name = 'fpt-diagnose.zip';
        if (window.FptApp) FptApp.download(new URL(url, location.href).href, name);
        else { const a = document.createElement('a'); a.href = url; a.download = ''; document.body.appendChild(a); a.click(); a.remove(); }
        $('#diagRes').textContent = 'Die Datei wird auf dieses Gerät heruntergeladen (Ordner „Downloads“).';
      }
    } catch (e) { $('#diagRes').textContent = ''; toast('Diagnose nicht möglich: ' + esc(e.message), 'bad'); }
    db.disabled = false;
  };
  const ub = $('#updBtn'), ur = $('#updRes');
  if (ub) ub.onclick = async () => {
    ub.disabled = true; ur.className = 'small mut'; ur.textContent = 'Prüfe …';
    try {
      const r = await api('/api/update');
      if (r.error) { ur.className = 'small'; ur.innerHTML = `Prüfung nicht möglich: ${esc(r.error)}`; }
      else if (r.newer) {
        ur.className = 'small';
        const page = r.url ? `<a href="${esc(r.url)}" target="_blank" rel="noopener">Seite der Veröffentlichung</a>` : '';
        ur.innerHTML = `<div class="card ok" style="padding:10px 14px;margin-top:6px">${ic('shield')} <b>Neue Version ${esc(r.latest)} verfügbar</b> (installiert: ${esc(r.current)}).
          ${r.install ? `<div class="row" style="margin-top:8px"><button class="primary" id="updInstall">${ic('refresh')} Jetzt aktualisieren</button></div><p class="small mut" style="margin:6px 0 0">Lädt ${esc(r.asset)}, prüft die Prüfsumme, testet die neue Fassung und startet fpt neu. ${page}</p>`
            : `<p class="small" style="margin:6px 0 0">${esc(r.installProblem || '')} ${page}</p>`}</div>${r.notes ? `<details style="margin-top:8px"><summary>Neuerungen</summary><pre class="mono small" style="white-space:pre-wrap;margin:6px 0">${esc(r.notes)}</pre></details>` : ''}`;
        const ib2 = $('#updInstall');
        if (ib2) ib2.onclick = async () => {
          ib2.disabled = true;
          try {
            const j = await post('/api/run', { args: ['update', '--install'], title: 'fpt aktualisieren' });
            refreshJobs();
            location.hash = '#/job/' + j.id;
          } catch (e) { ib2.disabled = false; toast('Aktualisieren nicht möglich: ' + e.message); }
        };
      } else if (!r.latest) { ur.className = 'small ok'; ur.innerHTML = `${ic('shield')} Keine Veröffentlichung gefunden – die installierte Fassung (${esc(r.current)}) ist die neueste bekannte.`; }
      else { ur.className = 'small ok'; ur.innerHTML = `${ic('shield')} fpt ist aktuell (${esc(r.current)}).`; }
    } catch (e) { ur.className = 'small'; ur.textContent = 'Prüfung fehlgeschlagen (keine Verbindung?).'; }
    ub.disabled = false;
  };
}

// ---------- Fallakte ----------
function setCase(dir) {
  S.fall = dir || '';
  if (S.fall) localStorage.setItem('fptFall', S.fall); else localStorage.removeItem('fptFall');
  post('/api/case', { dir: S.fall }).catch(() => { }); // in fpt gespeichert: bleibt über Neustarts aktiv (neuer Port = neuer Browser-Speicher)
  renderBanner();
}
function renderBanner() {
  let h = '';
  if (!S.info.admin) h += `<div class="warnbox" id="noAdmin">${ADMIN_HINT}</div>`;
  if (S.info.oldOS) h += `<div class="warnbox" id="oldOS"><b>${esc(S.info.oldOS)}</b> <span>bekommt keine Sicherheitsupdates mehr. Am besten vom Internet trennen oder den fpt-Live-Stick verwenden. Die Fernbedienung ist hier gesperrt.</span></div>`;
  if (S.fall) h += `<div class="infobox" style="display:flex;gap:10px;align-items:center">${ic('shield')}<span>Aktive Fallakte: <b class="mono">${esc(S.fall)}</b> – alle Aufträge werden dort protokolliert.</span><span class="spacer"></span><button class="sm ghost" data-click="setCase">Schließen</button></div>`;
  $('#banner').innerHTML = h;
}

// ---------- Start ----------
function applyTheme() { const t = S.theme || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'); document.documentElement.dataset.theme = t; }
$('#themeBtn').onclick = () => { S.theme = (document.documentElement.dataset.theme === 'dark') ? 'light' : 'dark'; localStorage.setItem('fptTheme', S.theme); post('/api/prefs', { theme: S.theme }).catch(() => { }); applyTheme(); };
$('#quitBtn').onclick = async () => { const n = S.jobs.filter(j => !j.done).length; if (!confirm(n ? `Noch laufende Aufträge: ${n}. Sie werden abgebrochen. Beenden?` : 'fpt beenden?')) return; await post('/api/quit', {}); S.quit = true; document.body.innerHTML = '<div class="empty" style="padding-top:30vh">fpt wurde beendet. Dieses Fenster kann geschlossen werden.</div>'; setTimeout(() => window.close(), 400); };
async function livePower(what) {
  const n = S.jobs.filter(j => !j.done).length;
  const q = (what === 'reboot' ? 'Rechner jetzt neu starten?' : 'Rechner jetzt ausschalten?');
  const saved = (await api('/api/info').catch(() => ({}))).saved;
  const warn = saved ? 'Zertifikate, Nachweise und Berichte sind auf dem fpt-Stick gesichert.' : 'Das Live-System vergisst dabei alles – Zertifikate vorher sichern.';
  if (!confirm(tr(q) + '\n\n' + tr(warn) + (n ? '\n' + tr('Laufende Aufträge werden abgebrochen:') + ' ' + n : ''))) return;
  try { await post('/api/power', { what }); } catch (e) { alert(e.message); return; }
  document.body.innerHTML = `<div class="empty" style="padding-top:30vh">${esc(what === 'reboot' ? 'Der Rechner startet neu.' : 'Der Rechner wird ausgeschaltet.')}</div>`;
}
$('#rebootBtn').onclick = () => livePower('reboot');
$('#poweroffBtn').onclick = () => livePower('poweroff');
window.addEventListener('beforeunload', e => { if (S.jobs.some(j => !j.done)) { e.preventDefault(); e.returnValue = ''; } });
window.addEventListener('hashchange', route);
$('#menuBtn').onclick = () => drawer(true);
$('#scrim').onclick = () => drawer(false);
$('#nav').addEventListener('click', e => { if (e.target.closest('a')) drawer(false); });
window.addEventListener('hashchange', () => drawer(false));
(async () => {
  applyTheme();
  const beat = () => post('/api/heartbeat', {}).catch(() => { });
  beat(); // sofort melden, vor allem anderen: Ein träges Laufwerk kann die nächsten Anfragen aufhalten
  let c = null, g;
  try {
    [S.info, S.methods, c] = await Promise.all([api('/api/info'), api('/api/methods'), api('/api/case').catch(() => null)]); S.methods = S.methods || [];
    g = routeGen;
  } catch (e) { $('#view').innerHTML = `<div class="badbox">Verbindung zu fpt fehlgeschlagen: ${esc(e.message)}</div>`; return; }
  if (S.info.live && S.info.rights !== 'lesen' && S.info.rights !== 'retten') { $('#rebootBtn').hidden = false; $('#poweroffBtn').hidden = false; }
  if (c) { S.fall = c.dir || ''; if (S.fall) localStorage.setItem('fptFall', S.fall); else localStorage.removeItem('fptFall'); } // aktive Fallakte aus fpt (gilt über Neustarts)
  setInterval(beat, 20000);
  // Edge und Chrome lassen Fenster im Hintergrund einschlafen: vorher Bescheid geben, beim Aufwachen wieder melden
  document.addEventListener('freeze', () => { try { navigator.sendBeacon('/api/sleep?t=' + encodeURIComponent(T), ''); } catch (e) { } });
  document.addEventListener('resume', beat);
  // Fenster wird geschlossen (oder neu geladen): fpt Bescheid geben. Unter Windows übergibt Edge das
  // Fenster einem eigenen Prozess – fpt erkennt das Schließen dann nur an dieser Meldung.
  window.addEventListener('pagehide', () => { try { navigator.sendBeacon('/api/bye?t=' + encodeURIComponent(T), ''); } catch (e) { } });
  renderBanner();
  await refreshJobs();
  S.mark = (await api('/api/disk-mark').catch(() => ({}))).mark; // vor der Liste: was danach angesteckt wird, fällt auf
  // Die Übersicht liest selbst ein (Laufwerk für Laufwerk); jede andere Seite braucht die Laufwerke vorher.
  if ((location.hash || '#/').slice(2).split('?')[0]) await loadDisks(false).catch(() => { });
  // Inzwischen schon einen Assistenten geöffnet? Nur die Laufwerke nachtragen, sonst wären Eingaben weg und ein
  // gerade geklickter Start bräche ab.
  if (routeGen !== g && location.hash.startsWith('#/task/') && $('#form')) showDisks([]);
  else route();
  setInterval(refreshJobs, 2000);
  setInterval(watchDisks, 2000);
  document.addEventListener('visibilitychange', watchDisks);
})();
