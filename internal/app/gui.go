package app

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "gui", aliases: []string{"web", "oberflaeche"}, group: "Werkzeuge",
		short: "Grafische Oberfläche im Browser (lokal, mit Zugangsschlüssel)", usage: "gui [--port 0] [--no-browser]", run: cmdGUI})
}

type job struct {
	mu    sync.Mutex
	lines []string
	cur   string
	done  bool
	code  int
	cmd   *exec.Cmd
	subs  []chan struct{}
}

func (j *job) notify() {
	for _, c := range j.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

type guiServer struct {
	token string
	mu    sync.Mutex
	jobs  map[string]*job
	host  string
}

func cmdGUI(args []string) error {
	c := find("gui")
	fs := flags(c)
	port := fs.Int("port", 0, "Port (0 = zufällig)")
	noBrowser := fs.Bool("no-browser", false, "Browser nicht automatisch öffnen")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	s := &guiServer{token: hex.EncodeToString(b), jobs: map[string]*job{}}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	s.host = ln.Addr().String()
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.auth(s.index))
	mux.HandleFunc("/api/disks", s.auth(s.disks))
	mux.HandleFunc("/api/run", s.auth(s.run))
	mux.HandleFunc("/api/stream", s.auth(s.stream))
	mux.HandleFunc("/api/stop", s.auth(s.stop))
	url := fmt.Sprintf("http://%s/?t=%s", s.host, s.token)
	ui.OK("Oberfläche läuft: %s", url)
	ui.Info("Nur von diesem Rechner erreichbar. Beenden mit Strg+C.")
	if !*noBrowser {
		openBrowser(url)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		for !stopped() {
			time.Sleep(300 * time.Millisecond)
		}
		srv.Close()
	}()
	err = srv.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func (s *guiServer) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.host && !strings.HasPrefix(r.Host, "localhost:") {
			http.Error(w, "ungültiger Host", http.StatusForbidden) // Schutz vor DNS-Rebinding
			return
		}
		t := r.URL.Query().Get("t")
		if t == "" {
			t = r.Header.Get("X-FPT-Token")
		}
		if t != s.token {
			http.Error(w, "Zugangsschlüssel fehlt oder falsch – Link aus dem Terminal verwenden", http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline'")
		h(w, r)
	}
}

func (s *guiServer) index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page := strings.Replace(guiHTML, "{{VERSION}}", fpt.Version, -1)
	page = strings.Replace(page, "{{ADMIN}}", fmt.Sprint(isAdmin()), -1)
	io.WriteString(w, page)
}

func (s *guiServer) disks(w http.ResponseWriter, r *http.Request) {
	list, err := disk.List()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	type row struct {
		disk.Info
		Media  string `json:"media"`
		Health string `json:"health"`
		Temp   int    `json:"temp"`
	}
	out := make([]row, 0, len(list))
	for _, d := range list {
		rw := row{Info: d, Media: d.MediaType(), Temp: -1}
		if r.URL.Query().Get("smart") == "1" {
			if dev, err := openRead(d.Path, false); err == nil {
				if rep, err := smart.Read(dev); err == nil {
					rw.Health, rw.Temp = rep.Health, rep.TemperatureC
				}
				dev.Close()
			}
		}
		out = append(out, rw)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *guiServer) run(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	var req struct {
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"` // Geheimnisse (Kennwort, Token) – nie in der Befehlszeile
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil || len(req.Args) == 0 {
		http.Error(w, "ungültige Anfrage", 400)
		return
	}
	if c := find(req.Args[0]); c == nil || c.name == "gui" || c.name == "menu" {
		http.Error(w, "Befehl nicht erlaubt", 400)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	args := append([]string{"--no-color", "--yes"}, req.Args...)
	cmd := exec.Command(exe, args...)
	cmd.Env = os.Environ()
	for k, v := range req.Env {
		switch k {
		case "FPT_KEY", "FPT_KEYFILE", "FPT_TOKEN", "FPT_OPAL_PASSWORD":
			if v != "" {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
		default:
			http.Error(w, "Variable nicht erlaubt: "+k, 400)
			return
		}
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	j := &job{cmd: cmd}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	s.mu.Lock()
	s.jobs[id] = j
	s.mu.Unlock()
	if err := cmd.Start(); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	j.lines = append(j.lines, "$ fpt "+strings.Join(req.Args, " "))
	go func() {
		br := bufio.NewReader(pr)
		var cur strings.Builder
		for {
			c, err := br.ReadByte()
			if err != nil {
				break
			}
			j.mu.Lock()
			switch c {
			case '\n':
				j.lines = append(j.lines, cur.String())
				cur.Reset()
				j.cur = ""
			case '\r':
				j.cur = cur.String()
				cur.Reset()
			default:
				cur.WriteByte(c)
				if cur.Len()%64 == 0 {
					j.cur = cur.String()
				}
			}
			j.notify()
			j.mu.Unlock()
		}
	}()
	go func() {
		err := cmd.Wait()
		pw.Close()
		j.mu.Lock()
		j.done = true
		if err != nil {
			j.code = 1
			if ee, ok := err.(*exec.ExitError); ok {
				j.code = ee.ExitCode()
			}
		}
		j.notify()
		j.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
}

func (s *guiServer) stream(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	j := s.jobs[r.URL.Query().Get("id")]
	s.mu.Unlock()
	if j == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming nicht unterstützt", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan struct{}, 1)
	j.mu.Lock()
	j.subs = append(j.subs, ch)
	j.mu.Unlock()
	sent := 0
	for {
		j.mu.Lock()
		lines := j.lines[sent:]
		sent = len(j.lines)
		cur, done, code := j.cur, j.done, j.code
		j.mu.Unlock()
		for _, l := range lines {
			b, _ := json.Marshal(l)
			fmt.Fprintf(w, "event: line\ndata: %s\n\n", b)
		}
		b, _ := json.Marshal(cur)
		fmt.Fprintf(w, "event: progress\ndata: %s\n\n", b)
		if done {
			fmt.Fprintf(w, "event: done\ndata: %d\n\n", code)
			fl.Flush()
			return
		}
		fl.Flush()
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (s *guiServer) stop(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	j := s.jobs[r.URL.Query().Get("id")]
	s.mu.Unlock()
	if j == nil || j.cmd.Process == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	if runtime.GOOS == "windows" {
		_ = j.cmd.Process.Kill()
	} else {
		_ = j.cmd.Process.Signal(os.Interrupt)
	}
	io.WriteString(w, "ok")
}

const guiHTML = `<!DOCTYPE html>
<html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Festplatten-Toolkit</title>
<style>
:root{--bg:#f6f8fa;--fg:#1f2328;--card:#fff;--line:#d0d7de;--acc:#0969da;--red:#cf222e;--green:#1a7f37;--yellow:#9a6700;--mut:#57606a}
@media (prefers-color-scheme:dark){:root{--bg:#0d1117;--fg:#e6edf3;--card:#161b22;--line:#30363d;--acc:#4493f8;--red:#f85149;--green:#3fb950;--yellow:#d29922;--mut:#8d96a0}}
*{box-sizing:border-box}body{margin:0;font-family:Segoe UI,system-ui,sans-serif;background:var(--bg);color:var(--fg)}
header{display:flex;align-items:center;gap:1em;padding:.8em 1.2em;background:var(--card);border-bottom:1px solid var(--line)}
header h1{font-size:1.15em;margin:0}header .v{color:var(--mut);font-size:.85em}
main{display:grid;grid-template-columns:260px 1fr;gap:1em;padding:1em;max-width:1400px;margin:auto}
nav{position:sticky;top:0;align-self:start;max-height:calc(100vh - 2em);overflow:auto}nav button{display:block;width:100%;text-align:left;padding:.55em .8em;margin:2px 0;border:0;border-radius:6px;background:none;color:var(--fg);cursor:pointer;font-size:.95em}
nav button:hover,nav button.on{background:var(--acc);color:#fff}nav h4{margin:1em .8em .3em;color:var(--mut);font-size:.75em;text-transform:uppercase;letter-spacing:.05em}
.card{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:1em;margin-bottom:1em}
table{width:100%;border-collapse:collapse;font-size:.9em}th,td{text-align:left;padding:.4em .5em;border-bottom:1px solid var(--line)}
tr.sel{background:color-mix(in srgb,var(--acc) 18%,transparent)}tbody tr{cursor:pointer}
.b{display:inline-block;padding:.1em .5em;border-radius:4px;font-size:.8em;font-weight:600;color:#fff}
.GUT{background:var(--green)}.VORSICHT{background:var(--yellow)}.SCHLECHT,.SYS{background:var(--red)}
label{display:block;margin:.6em 0 .2em;font-size:.88em;color:var(--mut)}input,select{width:100%;padding:.45em;border:1px solid var(--line);border-radius:6px;background:var(--bg);color:var(--fg)}
.row{display:grid;grid-template-columns:1fr 1fr;gap:.8em}
button.go{margin-top:1em;padding:.6em 1.3em;border:0;border-radius:6px;background:var(--acc);color:#fff;font-weight:600;cursor:pointer}
button.danger{background:var(--red)}button.sec{background:var(--mut)}
pre{background:#0d1117;color:#e6edf3;padding:.8em;border-radius:6px;max-height:55vh;overflow:auto;font-size:.82em;white-space:pre-wrap}
#prog{font-family:Consolas,monospace;font-size:.85em;color:var(--acc);min-height:1.3em}
.warn{color:var(--red);font-weight:600}.mut{color:var(--mut);font-size:.85em}
dialog{border:1px solid var(--line);border-radius:8px;background:var(--card);color:var(--fg);max-width:480px}
</style></head><body>
<header><h1>💽 Festplatten-Toolkit</h1><span class="v">Version {{VERSION}}</span><span id="adm" class="mut"></span></header>
<main><nav id="nav"></nav><section>
<div class="card"><div style="display:flex;justify-content:space-between;align-items:center"><b>Laufwerke</b>
<span><button class="go sec" style="margin:0" onclick="loadDisks(true)">Gesundheit prüfen</button> <button class="go sec" style="margin:0" onclick="loadDisks(false)">Aktualisieren</button></span></div>
<table><thead><tr><th>Gerät</th><th>Größe</th><th>Typ</th><th>Bus</th><th>Modell</th><th>Seriennr.</th><th>Zustand</th><th></th></tr></thead><tbody id="disks"></tbody></table></div>
<div class="card" id="form"></div>
<div class="card"><b>Ausgabe</b> <button class="go sec" style="margin:0 0 0 1em;padding:.3em .8em" onclick="stopJob()">Abbrechen</button><div id="prog"></div><pre id="out">Bereit.</pre></div>
</section></main>
<dialog id="dlg"><p id="dlgText" class="warn"></p><p>Zum Bestätigen <b>LÖSCHEN</b> eintippen:</p><input id="dlgIn"><p><button class="go danger" id="dlgOk">Ausführen</button> <button class="go sec" onclick="dlg.close()">Abbrechen</button></p></dialog>
<script>
const T=new URLSearchParams(location.search).get('t');let disks=[],sel=null,job=null;
document.getElementById('adm').textContent={{ADMIN}}?'':'⚠ ohne Administrator-/Root-Rechte – Laufwerkszugriff nicht möglich';
const A=[
{g:'Laufwerke',id:'info',n:'Details anzeigen',f:[],a:d=>['info',d]},
{g:'Laufwerke',id:'smart',n:'SMART / Gesundheit',f:[{k:'test',n:'Selbsttest',o:['','short','long','abort']}],a:(d,v)=>v.test?['smart',d,'--test',v.test]:['smart',d,'--log']},
{g:'Sicher löschen',id:'wipe',n:'Überschreiben + Zertifikat',danger:1,f:[{k:'method',n:'Verfahren',o:['fpt-secure','nist-clear','nist-random','zero','random','dod-3','dod-7','bsi-vsitr','bsi-gs','gutmann','schneier','hmg-is5-base','hmg-is5-enh','rcmp-tssit','csec-itsg06','afssi-5020','ar380-19','navso-5239','nato','gost','pfitzner','ism-au','nzsit-402','vsitr-random']},{k:'verify',n:'Verifikation',o:['last','all','sample:10','none']},{k:'operator',n:'Bearbeiter'},{k:'customer',n:'Kunde/Auftrag'},{k:'asset',n:'Inventarnr.'},{k:'sanf',n:'Erst Hardware-Sanitize (SSD)',o:['nein','ja']}],
 a:(d,v)=>{let r=['wipe',d,'--method',v.method,'--verify',v.verify,'--remove-hpa'];if(v.operator)r.push('--operator',v.operator);if(v.customer)r.push('--customer',v.customer);if(v.asset)r.push('--asset',v.asset);if(v.sanf=='ja')r.push('--sanitize-first');return r}},
{g:'Sicher löschen',id:'sanitize',n:'Hardware-Löschung (Sanitize)',danger:1,f:[{k:'method',n:'Verfahren',o:['auto','nvme-sanitize-crypto','nvme-sanitize-block','nvme-format-crypto','nvme-format-erase','ata-sanitize-crypto','ata-sanitize-block','ata-enhanced-erase','ata-secure-erase','scsi-sanitize-crypto','scsi-sanitize-block','trim']}],a:(d,v)=>['sanitize',d,'--method',v.method]},
{g:'Sicher löschen',id:'caps',n:'Löschfähigkeiten anzeigen',f:[],a:d=>['sanitize',d,'--info']},
{g:'Sicher löschen',id:'hpa',n:'HPA/DCO prüfen',f:[{k:'rm',n:'HPA entfernen',o:['nein','ja']}],a:(d,v)=>v.rm=='ja'?['hpa',d,'--remove']:['hpa',d]},
{g:'Sicher löschen',id:'quick',n:'Schnell-Löschen (nur Strukturen)',danger:1,f:[],a:d=>['wipe',d,'--quick']},
{g:'Datenrettung',id:'undelete',n:'Gelöschte Dateien (mit Namen)',f:[{k:'filter',n:'Filter (z. B. *.jpg)'},{k:'out',n:'Zielordner (leer = nur anzeigen)'},{k:'part',n:'Partition (0 = alle)',v:'0'},{k:'mode',n:'Umfang',o:['nur gelöschte','alle Dateien','nur gute Chancen']}],h:'NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, HFS+, APFS. Quelle darf auch Image, RAID (raid:…), entschlüsselt (crypt:…) oder Netzwerk (fpt://…) sein.',a:(d,v)=>{let r=['undelete',d,'--part',v.part||'0'];if(v.filter)r.push('--filter',v.filter);if(v.out)r.push('--out',v.out);if(v.mode=='alle Dateien')r.push('--all');if(v.mode=='nur gute Chancen')r.push('--only-good');return r}},
{g:'Datenrettung',id:'carve',n:'Carving (Signatursuche)',f:[{k:'out',n:'Zielordner',v:'fpt-carve'},{k:'types',n:'Typen (leer = alle)'}],a:(d,v)=>{let r=['carve',d,v.out];if(v.types)r.push('--types',v.types);return r}},
{g:'Datenrettung',id:'rescue',n:'Defektes Laufwerk sichern',f:[{k:'dst',n:'Ziel-Image',v:'rettung.img'},{k:'retries',n:'Wiederholungen',v:'3'},{k:'direct',n:'Direktmodus (ATA/NVMe, kurze Timeouts)',o:['nein','ja']},{k:'tmo',n:'Timeout je Befehl (ms)',v:'3000'}],h:'Mapdatei wird mitgeschrieben – Abbrechen und Fortsetzen jederzeit möglich.',a:(d,v)=>{let r=['rescue',d,v.dst,'--retries',v.retries];if(v.direct=='ja')r.push('--direct','--timeout-ms',v.tmo);return r}},
{g:'Datenrettung',id:'unlock',n:'BitLocker / LUKS entschlüsseln',f:[{k:'key',n:'Kennwort / Wiederherstellungsschlüssel',pw:1,env:'FPT_KEY'},{k:'bek',n:'oder .BEK-Schlüsseldatei',env:'FPT_KEYFILE'},{k:'part',n:'Partition (leer = automatisch)'},{k:'out',n:'Entschlüsseltes Image (leer = nur prüfen)'}],h:'Der Schlüssel wird nicht in der Befehlszeile übergeben. Ohne Image: Schlüssel prüfen und Volume-Infos zeigen. Danach z. B. Datenrettung mit Quelle crypt:GERÄT#N.',a:(d,v)=>{let r=['unlock',d];if(v.part)r.push('--part',v.part);if(v.out)r.push('--out',v.out);return r}},
{g:'Datenrettung',id:'cinfo',n:'Verschlüsselung erkennen',f:[],a:d=>['unlock',d,'--info']},
{g:'RAID',id:'rdetect',n:'RAID-Parameter ermitteln',f:[{k:'levels',n:'nur Ebenen (z. B. 5,6)'},{k:'chunks',n:'nur Chunkgrößen (z. B. 64K)'}],h:'Mitglieder im Feld oben mit Leerzeichen trennen, fehlendes Laufwerk als missing. Funktioniert auch ohne RAID-Metadaten.',a:(d,v)=>{let r=['raid','detect'].concat(d.split(/[\s,]+/).filter(x=>x));if(v.levels)r.push('--levels',v.levels);if(v.chunks)r.push('--chunks',v.chunks);return r}},
{g:'RAID',id:'rshow',n:'RAID prüfen (Spezifikation)',f:[],h:'z. B. raid:5,64K,ls:/dev/sdb,missing,/dev/sdd oder raid:md:/dev/sdb,/dev/sdc',a:d=>['raid','show',d]},

{g:'Datenrettung',id:'scan',n:'Verlorene Partitionen suchen',f:[{k:'deep',n:'Tiefensuche',o:['nein','ja']}],a:(d,v)=>v.deep=='ja'?['part','scan',d,'--deep']:['part','scan',d]},
{g:'Klonen & Images',id:'clone',n:'Klonen',danger:1,f:[{k:'dst',n:'Ziel (Gerät oder Datei)'}],a:(d,v)=>['clone',d,v.dst]},
{g:'Klonen & Images',id:'imgc',n:'Image erstellen',f:[{k:'file',n:'Datei (.img, .img.gz oder .vhd)',v:'sicherung.img.gz'},{k:'fixed',n:'VHD feste Größe',o:['nein','ja']},{k:'skip',n:'Lesefehler überspringen',o:['nein','ja']}],h:'Quelle darf auch VHD, VHDX, VMDK, QCOW2, VDI, E01, DMG sein (Konvertierung). .vhd lässt sich direkt in Windows/Hyper-V einbinden.',a:(d,v)=>{let r=['image','create',d,v.file];if(v.fixed=='ja')r.push('--fixed');if(v.skip=='ja')r.push('--skip-errors');return r}},
{g:'Klonen & Images',id:'imgv',n:'Image prüfen',f:[],a:d=>['image','verify',d]},
{g:'Klonen & Images',id:'imgr',n:'Image zurückspielen',danger:1,f:[{k:'file',n:'Image-Datei'}],a:(d,v)=>['image','restore',v.file,d]},
{g:'Partitionen',id:'pshow',n:'Partitionen anzeigen',f:[],a:d=>['part','show',d]},
{g:'Partitionen',id:'ptab',n:'Neue Tabelle',danger:1,f:[{k:'k',n:'Typ',o:['gpt','mbr']}],a:(d,v)=>['part','create-table',d,v.k]},
{g:'Partitionen',id:'padd',n:'Partition anlegen',f:[{k:'size',n:'Größe (leer = Rest)'},{k:'fs',n:'Dateisystem',o:['','fat32','ntfs','exfat','ext4','xfs','btrfs']},{k:'label',n:'Name'}],a:(d,v)=>{let r=['part','add',d];if(v.size)r.push('--size',v.size);if(v.fs)r.push('--format',v.fs);if(v.label)r.push('--label',v.label);return r}},
{g:'Partitionen',id:'pdel',n:'Partition löschen',danger:1,f:[{k:'n',n:'Nummer'}],a:(d,v)=>['part','delete',d,v.n]},
{g:'Partitionen',id:'pfmt',n:'Formatieren',danger:1,f:[{k:'n',n:'Nummer',v:'1'},{k:'fs',n:'Dateisystem',o:['fat32','ntfs','exfat','ext4','xfs','btrfs']},{k:'label',n:'Name'}],a:(d,v)=>['part','format',d,v.n,'--fs',v.fs,'--label',v.label]},
{g:'Partitionen',id:'pfix',n:'GPT reparieren',f:[],a:d=>['part','fix',d]},
{g:'Diagnose',id:'surface',n:'Oberflächentest',f:[{k:'mode',n:'Modus',o:['read','verify','refresh','remap','write']},{k:'direct',n:'Direktmodus (ATA/NVMe)',o:['nein','ja']}],a:(d,v)=>{let r=['surface',d,'--mode',v.mode];if(v.direct=='ja')r.push('--direct');return r}},
{g:'Diagnose',id:'bench',n:'Benchmark (lesend)',f:[],a:d=>['bench',d]},
{g:'Diagnose',id:'fake',n:'Fälschungstest USB/SD',f:[],a:d=>['fakecheck',d]},
{g:'USB & Hersteller',id:'usbw',n:'ISO auf Stick schreiben',danger:1,f:[{k:'iso',n:'ISO/IMG-Datei'}],a:(d,v)=>['usb','write',v.iso,d]},
{g:'USB & Hersteller',id:'usbwin',n:'Windows-Installationsstick',danger:1,f:[{k:'iso',n:'Windows-ISO'}],h:'UEFI (Secure Boot bleibt möglich) und BIOS. install.wim über 4 GiB wird automatisch verlustfrei geteilt.',a:(d,v)=>['usb','windows',v.iso,d]},
{g:'USB & Hersteller',id:'usbmb',n:'Multiboot-Stick erstellen',danger:1,f:[{k:'iso',n:'ISO-Dateien (Komma-getrennt, optional)'},{k:'assets',n:'Bootbausteine-Ordner (leer = automatisch)'},{k:'label',n:'Name',v:'FPT-BOOT'}],h:'BIOS + UEFI. Weitere ISOs später einfach in den Ordner iso kopieren.',a:(d,v)=>{let r=['usb','multiboot',d,'--label',v.label||'FPT-BOOT'];if(v.iso)r.push('--iso',v.iso);if(v.assets)r.push('--assets',v.assets);return r}},
{g:'USB & Hersteller',id:'usbkit',n:'fpt-Werkzeugstick',f:[{k:'label',n:'Name',v:'FPT'}],h:'Kopiert fpt für alle Systeme auf einen Stick/Ordner.',a:(d,v)=>['usb','kit',d,'--label',v.label]},
{g:'USB & Hersteller',id:'vendor',n:'Hersteller & Firmware',f:[],a:d=>['vendor',d]},
{g:'Verschlüsselte Laufwerke',id:'opal',n:'Opal/SED-Status',f:[],h:'TCG Opal, Opal Lite, Pyrite, Ruby, Enterprise: gesperrt? Shadow-MBR? Sperrbereiche.',a:d=>['opal',d]},
{g:'Verschlüsselte Laufwerke',id:'opalu',n:'Opal entsperren',f:[{k:'pw',n:'Opal-Kennwort',pw:1,env:'FPT_OPAL_PASSWORD'},{k:'user',n:'Benutzer',o:['Admin1','User1']},{k:'range',n:'Sperrbereich (0 = global, all = alle)',v:'all'}],a:(d,v)=>['opal',d,'--unlock','--user',v.user,'--range',v.range]},
{g:'Verschlüsselte Laufwerke',id:'psid',n:'PSID-Werksreset',danger:1,f:[{k:'psid',n:'PSID vom Etikett (32 Zeichen)'},{k:'operator',n:'Bearbeiter'},{k:'customer',n:'Kunde/Auftrag'}],h:'Löscht ALLE Daten kryptografisch und entfernt alle Kennwörter. Zertifikat wird erstellt.',a:(d,v)=>{let r=['opal',d,'--psid-revert',v.psid];if(v.operator)r.push('--operator',v.operator);if(v.customer)r.push('--customer',v.customer);return r}},
{g:'Netzwerk',id:'serve',n:'Laufwerk im Netz freigeben',f:[{k:'listen',n:'Adresse:Port',v:':7777'}],h:'Nur lesend, TLS-verschlüsselt mit Zugangsschlüssel. Feld oben leer lassen = alle Laufwerke. Läuft bis Abbrechen.',opt:1,a:(d,v)=>d?['serve',d,'--listen',v.listen]:['serve','--all','--listen',v.listen]},
{g:'Netzwerk',id:'remote',n:'Entferntes Laufwerk sichern',f:[{k:'tok',n:'Zugangsschlüssel (Token)',pw:1,env:'FPT_TOKEN'},{k:'dst',n:'Ziel-Image',v:'netz-sicherung.img'}],h:'Oben die fpt://…-Adresse aus "fpt serve" eintragen.',a:(d,v)=>['rescue',d,v.dst]},
];
let cur=A[0];
function nav(){let h='',g='';for(const a of A){if(a.g!=g){g=a.g;h+='<h4>'+g+'</h4>'}h+='<button id="n_'+a.id+'" onclick="show(\''+a.id+'\')">'+a.n+'</button>'}document.getElementById('nav').innerHTML=h;show(cur.id)}
function sz(n){const u=['B','kB','MB','GB','TB','PB'];let i=0;while(n>=1000&&i<u.length-1){n/=1000;i++}return (i?n.toFixed(n<10?2:1):n)+' '+u[i]}
function esc(s){return String(s==null?'':s).replace(/[&<>"]/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]))}
function show(id){cur=A.find(a=>a.id==id);document.querySelectorAll('nav button').forEach(b=>b.classList.toggle('on',b.id=='n_'+id));
let h='<b>'+esc(cur.n)+'</b><div class="mut">Ziel: <span id="tgt">'+(sel?esc(sel):'Laufwerk oben auswählen oder Pfad eingeben')+'</span></div><label>Gerät / Datei</label><input id="dev" value="'+esc(sel||'')+'"><div class="row">';
for(const f of cur.f){h+='<div><label>'+esc(f.n)+'</label>';if(f.pw){h+='<input type="password" autocomplete="off" id="f_'+f.k+'">'}else if(f.o){h+='<select id="f_'+f.k+'">'+f.o.map(o=>'<option>'+esc(o)+'</option>').join('')+'</select>'}else{h+='<input id="f_'+f.k+'" value="'+esc(f.v||'')+'">'}h+='</div>'}
h+='</div>'+(cur.h?'<p class="mut">'+esc(cur.h)+'</p>':'')+'<button class="go'+(cur.danger?' danger':'')+'" onclick="go()">Ausführen</button>';document.getElementById('form').innerHTML=h}
async function loadDisks(sm){const r=await fetch('/api/disks?t='+T+(sm?'&smart=1':''));disks=await r.json();let h='';
for(const d of disks){h+='<tr class="'+(d.path==sel?'sel':'')+'" onclick="pick(\''+d.path.replace(/\\/g,'\\\\')+'\')"><td>'+esc(d.path)+'</td><td>'+sz(d.size)+'</td><td>'+esc(d.media)+'</td><td>'+esc(d.transport)+'</td><td>'+esc(d.model)+'</td><td>'+esc(d.serial)+'</td><td>'+(d.health?'<span class="b '+d.health+'">'+d.health+'</span>':'')+(d.temp>=0?' '+d.temp+' °C':'')+'</td><td>'+(d.system?'<span class="b SYS">SYSTEM</span>':'')+'</td></tr>'}
document.getElementById('disks').innerHTML=h||'<tr><td colspan=8 class="mut">keine Laufwerke (Rechte?)</td></tr>'}
function pick(p){sel=p;loadDisks(false);show(cur.id)}
function vals(){let v={};for(const f of cur.f)v[f.k]=document.getElementById('f_'+f.k).value;return v}
function go(){const d=document.getElementById('dev').value.trim();if(!d&&!cur.opt){alert('Bitte Ziel wählen');return}const v=vals(),env={};for(const f of cur.f)if(f.env){env[f.env]=v[f.k];delete v[f.k]}const args=cur.a(d,v);
if(cur.danger){const dk=disks.find(x=>x.path==d);if(dk&&dk.system){alert('Systemlaufwerk – aus Sicherheitsgründen gesperrt.');return}
document.getElementById('dlgText').textContent='ACHTUNG: "'+cur.n+'" auf '+d+' – Daten gehen unwiderruflich verloren!';document.getElementById('dlgIn').value='';
document.getElementById('dlgOk').onclick=()=>{if(document.getElementById('dlgIn').value=='LÖSCHEN'){dlg.close();start(args,env)}};dlg.showModal();return}start(args,env)}
async function start(args,env){const o=document.getElementById('out');o.textContent='';document.getElementById('prog').textContent='';
const r=await fetch('/api/run?t='+T,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({args,env})});if(!r.ok){o.textContent=await r.text();return}
job=(await r.json()).id;const es=new EventSource('/api/stream?t='+T+'&id='+job);
es.addEventListener('line',e=>{o.textContent+=JSON.parse(e.data)+'\n';o.scrollTop=o.scrollHeight});
es.addEventListener('progress',e=>{document.getElementById('prog').textContent=JSON.parse(e.data)});
es.addEventListener('done',e=>{es.close();document.getElementById('prog').textContent=e.data=='0'?'✔ fertig':'✖ beendet mit Code '+e.data;loadDisks(false)})}
async function stopJob(){if(job)await fetch('/api/stop?t='+T+'&id='+job)}
nav();loadDisks(false);
</script></body></html>`
