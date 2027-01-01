package app

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	crand "crypto/rand"
	"encoding/json"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fleet"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/updsign"
)

// testRelPriv signiert die nachgebauten Veröffentlichungen der Tests. Seit in internal/updsign/keys.txt
// der echte Schlüssel steht, nimmt fpt nur noch signierte Veröffentlichungen an – die Tests bauen dafür
// einen eigenen Schlüssel ein (der echte geheime Schlüssel liegt nur im GitHub-Secret).
var testRelPriv ed25519.PrivateKey

// testRelSign liefert den Inhalt von SHA256SUMS.txt.sig für sums.
func testRelSign(sums []byte) []byte { return updsign.Sign(testRelPriv, sums) }

func TestMain(m *testing.M) {
	if os.Getenv("FPT_TEST_MAIN") == "1" { // Testprogramm als fpt (für Unteraufträge, z. B. Löschstation)
		os.Exit(Run(os.Args[1:]))
	}
	ata.SanitizeInitialWait, ata.SanitizePollInterval = time.Millisecond, time.Millisecond
	if _, ok := os.LookupEnv("FPT_LANG"); !ok {
		os.Setenv("FPT_LANG", "") // Tests erwarten Deutsch, unabhängig von der Sprache des Testrechners
	}
	pub, priv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		panic(err)
	}
	testRelPriv = priv
	updsign.UseTestKey(pub)
	// Signaturschlüssel der Tests nicht im echten Benutzerordner ablegen
	dir, _ := os.MkdirTemp("", "fpt-testkey-")
	os.Setenv("FPT_KEY_DIR", dir)
	// Auftragsverlauf der Oberfläche in Tests nicht im Benutzerprofil speichern
	if _, ok := os.LookupEnv("FPT_HISTORY"); !ok {
		os.Setenv("FPT_HISTORY", "")
	}
	// Berichte über Aufträge ebenso; Tests, die sie prüfen, schalten sie selbst ein
	os.Setenv("FPT_KEIN_BERICHT", "1")
	os.Setenv("FPT_BERICHTE", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// runFpt führt einen Befehl wie auf der Kommandozeile aus und liefert Exit-Code und Ausgabe.
// simTracked: Tests, deren simulierte Laufwerke am Testende freigegeben werden. Jedes belegt 64 MB –
// alle zusammen sprengen sonst den Adressraum des 32-Bit-Testlaufs.
var simTracked = map[*testing.T]bool{}

// releaseSimsAfter gibt am Testende alle simulierten Laufwerke frei, die der Test neu angelegt hat
// (Tests laufen hier nicht parallel – t.Setenv verbietet das).
func releaseSimsAfter(t *testing.T) {
	if simTracked[t] {
		return
	}
	simTracked[t] = true
	simMu.Lock()
	before := make(map[string]bool, len(simDrives))
	for k := range simDrives {
		before[k] = true
	}
	simMu.Unlock()
	t.Cleanup(func() {
		delete(simTracked, t)
		simMu.Lock()
		defer simMu.Unlock()
		for k, s := range simDrives {
			if !before[k] {
				s.Close()
				delete(simDrives, k)
			}
		}
	})
}

func runFpt(t *testing.T, args ...string) (int, string) {
	t.Helper()
	t.Setenv("FPT_SIM", "1")
	releaseSimsAfter(t)
	r, w, _ := os.Pipe()
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	code := Run(append([]string{"--yes", "--no-color"}, args...))
	w.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out := <-done
	return code, out
}

func mustOK(t *testing.T, args ...string) string {
	t.Helper()
	code, out := runFpt(t, args...)
	if code != 0 {
		t.Fatalf("fpt %s → Exit %d\n%s", strings.Join(args, " "), code, out)
	}
	return out
}

func randomFile(t *testing.T, name string, size int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	b := make([]byte, size)
	_, _ = rand.Read(b)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func certs(t *testing.T, dir string) []map[string]interface{} {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var out []map[string]interface{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		var env map[string]interface{}
		if json.Unmarshal(b, &env) == nil {
			env["_file"] = f
			out = append(out, env)
		}
	}
	return out
}

func certResult(t *testing.T, dir string) string {
	t.Helper()
	cs := certs(t, dir)
	if len(cs) != 1 {
		t.Fatalf("%d Zertifikate statt 1", len(cs))
	}
	b, _ := json.Marshal(cs[0])
	for _, r := range []string{"ERFOLGREICH", "FEHLGESCHLAGEN"} {
		if strings.Contains(string(b), `"result":"`+r+`"`) {
			return r
		}
	}
	t.Fatalf("kein Ergebnis im Zertifikat: %s", b)
	return ""
}

func TestBasics(t *testing.T) {
	if out := mustOK(t, "version"); !strings.Contains(out, "Apache-2.0") {
		t.Errorf("Version ohne Lizenzangabe: %s", out)
	}
	mustOK(t, "help")
	mustOK(t, "help", "wipe")
	if code, _ := runFpt(t, "gibt-es-nicht"); code == 0 {
		t.Error("unbekannter Befehl mit Exit 0")
	}
}

func TestSanitizeSimulated(t *testing.T) {
	for _, dev := range []string{"sim:ata", "sim:nvme", "sim:ata:nosan"} {
		dir := t.TempDir()
		out := mustOK(t, "sanitize", dev+":"+filepath.Base(dir), "--cert-dir", dir)
		if !strings.Contains(out, "abgeschlossen") {
			t.Errorf("%s: %s", dev, out)
		}
		if r := certResult(t, dir); r != "ERFOLGREICH" {
			t.Errorf("%s: Zertifikat %s", dev, r)
		}
	}
}

func TestSanitizeLyingFirmwareFails(t *testing.T) {
	dir := t.TempDir()
	code, out := runFpt(t, "sanitize", "sim:ata:lie:"+filepath.Base(dir), "--cert-dir", dir)
	if code == 0 || !strings.Contains(out, "NICHT gelöscht") {
		t.Fatalf("lügende Firmware nicht erkannt (Exit %d):\n%s", code, out)
	}
	if r := certResult(t, dir); r != "FEHLGESCHLAGEN" {
		t.Fatalf("Zertifikat meldet %s", r)
	}
}

func TestSanitizeFrozenRefused(t *testing.T) {
	dir := t.TempDir()
	code, out := runFpt(t, "sanitize", "sim:ata:frozen:nosan:"+filepath.Base(dir), "--cert-dir", dir)
	if code == 0 {
		t.Fatalf("frozen-Laufwerk gelöscht?\n%s", out)
	}
}

func TestHPARemoveSimulated(t *testing.T) {
	dev := "sim:ata:hpa:" + t.Name()
	out := mustOK(t, "hpa", dev)
	if !strings.Contains(out, "AKTIV") {
		t.Fatalf("HPA nicht angezeigt:\n%s", out)
	}
	mustOK(t, "hpa", dev, "--remove")
	if out := mustOK(t, "hpa", dev); strings.Contains(out, "AKTIV") {
		t.Fatalf("HPA nach --remove noch aktiv:\n%s", out)
	}
}

func TestWipeImageWithCertificate(t *testing.T) {
	img := randomFile(t, "platte.img", 4<<20)
	dir := t.TempDir()
	mustOK(t, "wipe", img, "--method", "zero", "--verify", "all", "--cert-dir", dir)
	b, _ := os.ReadFile(img)
	if !bytes.Equal(b, make([]byte, len(b))) {
		t.Fatal("Image nicht genullt")
	}
	if r := certResult(t, dir); r != "ERFOLGREICH" {
		t.Fatalf("Zertifikat %s", r)
	}
	f := certs(t, dir)[0]["_file"].(string)
	mustOK(t, "cert", "verify", f)
	// manipuliertes Zertifikat muss abgewiesen werden
	raw, _ := os.ReadFile(f)
	bad := bytes.Replace(raw, []byte("ERFOLGREICH"), []byte("ERFOLGREICX"), 1)
	badF := filepath.Join(t.TempDir(), "manipuliert.json")
	os.WriteFile(badF, bad, 0o644)
	if code, out := runFpt(t, "cert", "verify", badF); code == 0 {
		t.Fatalf("manipuliertes Zertifikat akzeptiert:\n%s", out)
	}
}

func TestPartitionAndImageRoundTrip(t *testing.T) {
	img := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(img, make([]byte, 64<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "part", "create-table", img, "gpt")
	mustOK(t, "part", "add", img, "--size", "48M", "--format", "fat32", "--label", "TEST")
	if out := mustOK(t, "part", "show", img); !strings.Contains(out, "TEST") || !strings.Contains(strings.ToUpper(out), "FAT32") {
		t.Fatalf("Partition fehlt:\n%s", out)
	}
	gz := filepath.Join(t.TempDir(), "sicherung.img.gz")
	mustOK(t, "image", "create", img, gz)
	mustOK(t, "image", "verify", gz)
	f, _ := os.Open(gz)
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	f.Close()
	want, _ := os.ReadFile(img)
	if !bytes.Equal(got, want) {
		t.Fatal("Image weicht vom Original ab")
	}
	back := filepath.Join(t.TempDir(), "zurueck.img")
	os.WriteFile(back, make([]byte, 64<<20), 0o644)
	mustOK(t, "image", "restore", gz, back)
	if b, _ := os.ReadFile(back); !bytes.Equal(b, want) {
		t.Fatal("zurückgespieltes Image weicht ab")
	}
}

func TestUndeleteJSONAndRestore(t *testing.T) {
	gzb, err := os.ReadFile("../fsx/testdata/fat16.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(gzb))
	raw, _ := io.ReadAll(zr)
	img := filepath.Join(t.TempDir(), "stick.img")
	os.WriteFile(img, raw, 0o644)
	out := mustOK(t, "undelete", img, "--json")
	var entries []map[string]interface{}
	if err := json.Unmarshal([]byte(out[strings.Index(out, "["):]), &entries); err != nil || len(entries) == 0 {
		t.Fatalf("keine JSON-Liste (%v):\n%s", err, out)
	}
	dst := t.TempDir()
	mustOK(t, "undelete", img, "--out", dst)
	n := 0
	filepath.Walk(dst, func(p string, i os.FileInfo, e error) error {
		if e == nil && !i.IsDir() {
			n++
		}
		return nil
	})
	if n != len(entries) {
		t.Fatalf("%d Dateien gerettet, %d gefunden", n, len(entries))
	}
}

func TestShred(t *testing.T) {
	f := randomFile(t, "geheim.txt", 100000)
	mustOK(t, "shred", f, "--cert-dir", "")
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatal("Datei nach shred noch vorhanden")
	}
}

func TestSimRequiresOptIn(t *testing.T) {
	t.Setenv("FPT_SIM", "")
	if simEnabled("sim:ata") {
		t.Fatal("Simulation ohne FPT_SIM aktiv")
	}
}

func TestHWTestSimulated(t *testing.T) {
	out := t.TempDir()
	o := mustOK(t, "hwtest", "sim:ata:hw1", "--destructive", "--all-methods", "--out", out)
	for _, want := range []string{"Identifikation", "HPA setzen und wieder entfernen", "ata-secure-erase", "Prüfprotokoll"} {
		if !strings.Contains(o, want) {
			t.Errorf("fehlt %q:\n%s", want, o)
		}
	}
	files, _ := filepath.Glob(filepath.Join(out, "*.json"))
	if len(files) != 1 {
		t.Fatalf("%d Protokolle", len(files))
	}
	var rep hwReport
	b, _ := os.ReadFile(files[0])
	if err := json.Unmarshal(b, &rep); err != nil || len(rep.Steps) < 8 {
		t.Fatalf("Protokoll unvollständig: %v %d", err, len(rep.Steps))
	}
	for _, s := range rep.Steps {
		if s.Status == "FEHLER" {
			t.Errorf("Schritt %s: %s", s.Name, s.Detail)
		}
	}
	// lügende Firmware: hwtest muss fehlschlagen
	if code, o := runFpt(t, "hwtest", "sim:nvme:lie:hw2", "--destructive", "--out", t.TempDir()); code == 0 || !strings.Contains(o, "NICHT gelöscht") {
		t.Fatalf("lügende Firmware nicht erkannt (Exit %d):\n%s", code, o)
	}
}

func TestE01CreateVerifyTamper(t *testing.T) {
	src := randomFile(t, "beweis.raw", 3<<20)
	e01 := filepath.Join(t.TempDir(), "fall.E01")
	out := mustOK(t, "image", "create", src, e01, "--case", "AZ 1/26", "--examiner", "Test", "--segment-size", "1M")
	if !strings.Contains(out, "MD5:") || !strings.Contains(out, "unversehrt") {
		t.Fatalf("Ausgabe:\n%s", out)
	}
	segs, _ := filepath.Glob(strings.TrimSuffix(e01, ".E01") + ".E0*")
	if len(segs) < 3 {
		t.Fatalf("erwartet mehrere Segmente: %v", segs)
	}
	mustOK(t, "image", "verify", e01)
	// ein Byte im zweiten Segment verändern → Prüfung muss scheitern. Das Byte wird invertiert, damit die
	// Änderung immer greift (ein fester Wert wäre dort zufällig schon vorhanden gewesen und hätte nichts geändert).
	f, _ := os.OpenFile(segs[1], os.O_RDWR, 0)
	old := make([]byte, 1)
	if _, err := f.ReadAt(old, 400000); err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte{old[0] ^ 0xFF}, 400000)
	f.Close()
	if code, o := runFpt(t, "image", "verify", e01); code == 0 {
		t.Fatalf("Manipulation nicht erkannt:\n%s", o)
	}
}

func TestCaseFileChainOfCustody(t *testing.T) {
	akte := filepath.Join(t.TempDir(), "akte")
	mustOK(t, "fall", "neu", akte, "--az", "AZ 99/26", "--titel", "Test", "--bearbeiter", "Prüfer")
	mustOK(t, "fall", "beweis", akte, "--nr", "B-01", "--beschreibung", "USB-Stick", "--zustand", "versiegelt")
	mustOK(t, "fall", "uebergabe", akte, "--nr", "B-01", "--von", "Polizei", "--an", "Labor")
	// Befehle mit aktiver Fallakte werden protokolliert, Ergebnisse mit Hashwerten
	src := randomFile(t, "b01.raw", 2<<20)
	e01 := filepath.Join(t.TempDir(), "b01.E01")
	mustOK(t, "--fall", akte, "image", "create", src, e01, "--case", "AZ 99/26")
	gzb, _ := os.ReadFile("../fsx/testdata/fat16.img.gz")
	zr, _ := gzip.NewReader(bytes.NewReader(gzb))
	raw, _ := io.ReadAll(zr)
	img := filepath.Join(t.TempDir(), "stick.img")
	os.WriteFile(img, raw, 0o644)
	mustOK(t, "--fall", akte, "undelete", img, "--out", t.TempDir())
	mustOK(t, "fall", "notiz", akte, "Sichtprüfung", "ohne", "Befund")
	out := mustOK(t, "fall", "zeigen", akte)
	for _, w := range []string{"E01-Abbild erstellt", "Hashliste", "Befehl beendet: fpt image", "übergeben von Polizei an Labor", "unversehrt"} {
		if !strings.Contains(out, w) {
			t.Errorf("Protokoll ohne %q:\n%s", w, out)
		}
	}
	mustOK(t, "fall", "bericht", akte)
	if b, _ := os.ReadFile(filepath.Join(akte, "bericht.html")); !strings.Contains(string(b), "UNVERSEHRT") {
		t.Fatal("Bericht ohne Prüfergebnis")
	}
	mustOK(t, "fall", "abschliessen", akte)
	if code, _ := runFpt(t, "fall", "notiz", akte, "zu spät"); code == 0 {
		t.Fatal("Eintrag nach Abschluss möglich")
	}
	mustOK(t, "fall", "pruefen", akte)
	// Manipulation: einen Eintrag ändern
	p := filepath.Join(akte, "protokoll.jsonl")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, bytes.Replace(b, []byte("Polizei"), []byte("Polizey"), 1), 0o644)
	if code, o := runFpt(t, "fall", "pruefen", akte); code == 0 || !strings.Contains(o, "verändert") {
		t.Fatalf("Manipulation nicht erkannt:\n%s", o)
	}
}

func TestTimelineExport(t *testing.T) {
	// Die TSK-Referenz unten wurde mit TZ=UTC erzeugt; fls deutet FAT-Zeiten (ohne Zeitzone) in der Zeitzone
	// des Auswerters – genau wie fpt. Damit der Test überall gilt (z. B. in Wien), läuft er in UTC.
	oldLocal := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = oldLocal })
	gzb, _ := os.ReadFile("../fsx/testdata/fat16.img.gz")
	zr, _ := gzip.NewReader(bytes.NewReader(gzb))
	raw, _ := io.ReadAll(zr)
	dir := t.TempDir()
	img := filepath.Join(dir, "fat.img")
	os.WriteFile(img, raw, 0o644)
	body, csv := filepath.Join(dir, "body.txt"), filepath.Join(dir, "zeit.csv")
	mustOK(t, "undelete", img, "--all", "--bodyfile", body, "--timeline", csv)
	b, _ := os.ReadFile(body)
	// Referenz aus The Sleuth Kit (fls -m): /bleibt.txt mit a/m/c/b-Zeitstempeln
	if !strings.Contains(string(b), "|/bleibt.txt|7|r/r---------|0|0|15|1795478400|1795519586|0|1795519586\n") {
		t.Fatalf("Bodyfile weicht von der TSK-Referenz ab:\n%s", b)
	}
	if !strings.Contains(string(b), "(deleted)") {
		t.Fatal("gelöschte Einträge nicht markiert")
	}
	c, _ := os.ReadFile(csv)
	if !strings.Contains(string(c), "Zeit;MACB;") || strings.Count(string(c), "\n") < 4 {
		t.Fatalf("Zeitachse:\n%s", c)
	}
}

func TestDestructionCertificate(t *testing.T) {
	dir := t.TempDir()
	photo := randomFile(t, "foto.jpg", 5000)
	out := mustOK(t, "destroy", "--method", "shred", "--din", "H-5", "--model", "WDC WD20EZAZ", "--serial", "WD-123",
		"--media", "hdd", "--capacity", "2T", "--machine", "Intimus 1000", "--witness", "B. Zeuge", "--photo", photo, "--cert-dir", dir)
	if !strings.Contains(out, "DIN 66399") {
		t.Fatalf("Ausgabe:\n%s", out)
	}
	cs := certs(t, dir)
	if len(cs) != 1 {
		t.Fatalf("%d Zertifikate", len(cs))
	}
	f := cs[0]["_file"].(string)
	mustOK(t, "cert", "verify", f)
	html, _ := os.ReadFile(strings.TrimSuffix(f, ".json") + ".html")
	for _, w := range []string{"Physische Vernichtung", "H-5", "Partikel ≤ 320 mm²", "Intimus 1000", "foto.jpg"} {
		if !strings.Contains(string(html), w) {
			t.Errorf("Zertifikat ohne %q", w)
		}
	}
	// unsinnige Kombinationen werden abgewiesen
	for _, bad := range [][]string{
		{"--method", "degauss", "--media", "ssd", "--model", "X", "--serial", "1"},               // Degausser wirkt nicht auf Flash
		{"--method", "shred", "--din", "E-4", "--media", "hdd", "--model", "X", "--serial", "1"}, // falsche Klasse
		{"--method", "shred", "--din", "H-9", "--model", "X", "--serial", "1"},
		{"--method", "zaubern", "--model", "X", "--serial", "1"},
	} {
		if code, o := runFpt(t, append([]string{"destroy", "--cert-dir", t.TempDir()}, bad...)...); code == 0 {
			t.Errorf("akzeptiert: %v\n%s", bad, o)
		}
	}
	// Verknüpfung mit Löschzertifikat
	img := randomFile(t, "p.img", 1<<20)
	wd := t.TempDir()
	mustOK(t, "wipe", img, "--method", "zero", "--cert-dir", wd)
	wc := certs(t, wd)[0]["_file"].(string)
	dd := t.TempDir()
	mustOK(t, "destroy", "--method", "drill", "--model", "Stick", "--serial", "", "--media", "usb", "--wipe-cert", wc, "--cert-dir", dd)
	b, _ := os.ReadFile(certs(t, dd)[0]["_file"].(string))
	if !strings.Contains(string(b), "Vorherige Löschung") {
		t.Fatal("Löschzertifikat nicht verknüpft")
	}
}

func TestFleetAgentWipesAllAndReports(t *testing.T) {
	srv, err := fleet.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go srv.ServeTLS(ln)
	old := agentDisks
	defer func() { agentDisks = old }()
	agentDisks = func() ([]disk.Info, error) { // nur simulierte Laufwerke – nie echte
		return []disk.Info{{Path: "sim:ata:fl1", Size: 64 << 20, Model: "Sim A"}, {Path: "sim:nvme:fl2", Size: 64 << 20, Model: "Sim B"},
			{Path: "sim:ata:fl3", Size: 64 << 20, Model: "eingehängt", Mounts: []string{"/daten"}}}, nil
	}
	// ohne Bestätigung außerhalb des Live-Systems: Abbruch
	if code, _ := runFpt(t, "fleet", "agent", "--countdown", "0"); code == 0 {
		t.Fatal("Agent lief ohne fpt.auto=wipe/--confirm-all")
	}
	out := mustOK(t, "fleet", "agent", "--confirm-all", "--countdown", "1", "--method", "zero", "--report", srv.ReportURL(ln.Addr().String()))
	if !strings.Contains(out, "bleibt (eingehängt") || !strings.Contains(out, "an die Zentrale gemeldet") {
		t.Fatalf("Ausgabe:\n%s", out)
	}
	recs := srv.Records()
	if len(recs) != 2 {
		t.Fatalf("%d Meldungen statt 2", len(recs))
	}
	for _, r := range recs {
		if r.Result != "ERFOLGREICH" {
			t.Errorf("%s: %s", r.Model, r.Result)
		}
	}
	// Live-Ansicht: beide Löschungen gemeldet und als fertig markiert
	live := srv.Live(&fleet.Principal{Role: fleet.RoleAdmin})
	fertig := 0
	for _, l := range live {
		if l.State == "fertig" && l.Total > 0 && l.Done == l.Total {
			fertig++
		}
	}
	if fertig != 2 {
		t.Fatalf("Live-Ansicht: %+v", live)
	}
	// Auftrag: Meldung über die Auftrags-Adresse wird zugeordnet, Kunde kommt aus dem Auftrag
	j, err := srv.AddJob("Kunde Z", "Test", "", 1, "test")
	if err != nil {
		t.Fatal(err)
	}
	img := randomFile(t, "job.img", 1<<20)
	mustOK(t, "wipe", img, "--method", "zero", "--cert-dir", t.TempDir(), "--report", srv.JobReportURL(ln.Addr().String(), j.ID))
	js := srv.Jobs()
	if len(js) != 1 || js[0].Done != 1 || srv.Records()[0].Customer != "Kunde Z" {
		t.Fatalf("Auftrag: %+v", js)
	}
	os.RemoveAll("fpt-zertifikate")
}

func TestFleetBenutzerAuftragWebhookProtokoll(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FPT_KENNWORT", "sehr-geheimes-kw")
	out := mustOK(t, "fleet", "benutzer", "Anna", "--rolle", "verwaltung", "--zwei-faktor", "--api-schluessel", "--dir", dir)
	if !strings.Contains(out, "angelegt") || !strings.Contains(out, "fptk_") {
		t.Fatalf("Benutzer anlegen:\n%s", out)
	}
	mustOK(t, "fleet", "benutzer", "Tom", "--rolle", "techniker", "--kunde", "Kunde A", "--dir", dir)
	if code, _ := runFpt(t, "fleet", "benutzer", "Eve", "--rolle", "chef", "--dir", dir); code == 0 {
		t.Fatal("unbekannte Rolle angenommen")
	}
	out = mustOK(t, "fleet", "benutzer", "--dir", dir)
	if !strings.Contains(out, "Tom") || !strings.Contains(out, "Kunde A") || !strings.Contains(out, "Code-App") {
		t.Fatalf("Liste:\n%s", out)
	}
	out = mustOK(t, "fleet", "auftrag", "--kunde", "Kunde A", "--bezeichnung", "Laptops", "--erwartet", "3", "--host", "127.0.0.1", "--dir", dir)
	if !strings.Contains(out, "Melde-Adresse des Auftrags") || !strings.Contains(out, "fpts://127.0.0.1:8443/") {
		t.Fatalf("Auftrag:\n%s", out)
	}
	if out = mustOK(t, "fleet", "auftrag", "--dir", dir); !strings.Contains(out, "Laptops") {
		t.Fatalf("Auftragsliste:\n%s", out)
	}
	out = mustOK(t, "fleet", "webhook", "https://erp.example/fpt", "--dir", dir)
	if !strings.Contains(out, "Geheimnis") {
		t.Fatalf("Webhook:\n%s", out)
	}
	mustOK(t, "fleet", "benutzer", "Tom", "--entfernen", "--dir", dir)
	out = mustOK(t, "fleet", "protokoll", "--pruefen", "--dir", dir)
	for _, w := range []string{"benutzer.angelegt", "auftrag.angelegt", "webhook.angelegt", "benutzer.entfernt", "Hash-Kette intakt", "Kontrollwert"} {
		if !strings.Contains(out, w) {
			t.Errorf("Protokoll ohne %q:\n%s", w, out)
		}
	}
	// manipuliertes Protokoll wird erkannt
	p := filepath.Join(dir, "protokoll.jsonl")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "Laptops", "Tablets", 1)), 0o600)
	if code, out := runFpt(t, "fleet", "protokoll", "--pruefen", "--dir", dir); code == 0 || !strings.Contains(out, "verändert") {
		t.Fatalf("Manipulation nicht erkannt:\n%s", out)
	}
}
