package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/usb"
)

// distroClient ist austauschbar (Tests lenken die Quellen auf einen lokalen Server um).
var distroClient = func() *distro.Client {
	c := distro.NewClient()
	c.Stop = stopped
	return c
}

type linuxOpts struct {
	arch     string
	sha      string
	direct   bool
	keep     bool
	noVerify bool
	label    string
	json     bool
	pi       usb.PiSetup
	persist  string // Größe des Datenspeichers, „max“ oder leer
}

// linuxCacheDir: hier landen geladene Abbilder (wiederverwendbar, Fortsetzen nach Abbruch).
func linuxCacheDir() string { return filepath.Join(fptCacheDir(), "linux") }

// cmdUSBLinux: fpt usb linux liste | laden QUELLE | QUELLE GERÄT
func cmdUSBLinux(pos []string, o linuxOpts) error {
	if len(pos) == 0 || pos[0] == "liste" || pos[0] == "list" {
		if o.json {
			want := ""
			if strings.TrimSpace(o.arch) != "" {
				want = distro.NormArch(o.arch)
			}
			var out []map[string]string
			for _, e := range linuxCatalogJSON() {
				if want == "" || e["arch"] == want {
					out = append(out, e)
				}
			}
			b, _ := json.Marshal(out)
			ui.Printf("%s\n", b)
			return nil
		}
		return linuxList(o.arch)
	}
	if pos[0] == "laden" || pos[0] == "fetch" || pos[0] == "download" {
		if len(pos) < 2 {
			return fmt.Errorf("fpt usb linux laden DISTRIBUTION [--arch arm64]")
		}
		rel, e, err := linuxResolve(pos[1], o)
		if err != nil {
			return err
		}
		dest := filepath.Join(linuxCacheDir(), rel.File)
		if err := distroClient().Download(rel, dest); err != nil {
			return err
		}
		ui.OK("%s liegt bereit: %s", linuxTitle(e, rel), dest)
		ui.Info("Auf einen Stick schreiben: fpt usb linux %s GERÄT", dest)
		return nil
	}
	if len(pos) < 2 {
		return fmt.Errorf("fpt usb linux DISTRIBUTION|DATEI|URL GERÄT – Liste der Distributionen: fpt usb linux liste")
	}
	return linuxWrite(pos[0], pos[1], o)
}

func linuxTitle(e *distro.Entry, rel distro.Release) string {
	if e == nil {
		return rel.File
	}
	v := rel.Version
	if strings.HasSuffix(v, ".iso") || v == "" { // openSUSE: Version steckt im Dateinamen
		return e.Name
	}
	return e.Name + " " + v
}

func linuxList(arch string) error {
	want := ""
	if strings.TrimSpace(arch) != "" {
		want = distro.NormArch(arch)
	}
	cat := distro.Catalog()
	archs := []string{"amd64", "arm64", "armhf"}
	for _, a := range archs {
		if want != "" && a != want {
			continue
		}
		ui.Header(distro.Archs[a])
		for _, e := range cat {
			if e.Arch != a {
				continue
			}
			id := e.ID
			if a != "amd64" && !onlyArch(cat, e.ID, a) {
				id += ":" + a
			}
			kind := map[string]string{"iso": "ISO", "img": "Abbild", "tar": "Dateien"}[e.Kind]
			ui.Printf("  %-22s %-40s %-8s %s\n", id, e.Name, kind, e.Note)
		}
	}
	ui.Info("Schreiben: fpt usb linux NAME GERÄT  (z. B. fpt usb linux ubuntu /dev/sdb, fpt usb linux raspios-lite E:)")
	ui.Info("Eigene Datei (.iso, .img, .img.xz/.gz/.zst/.bz2, .tar.gz) oder URL mit --sha256 geht ebenso.")
	return nil
}

// onlyArch: gibt es id nur in dieser Architektur (dann ohne „:arch“ eindeutig)?
func onlyArch(cat []*distro.Entry, id, arch string) bool {
	for _, e := range cat {
		if e.ID == id && e.Arch != arch {
			return false
		}
	}
	return true
}

func linuxResolve(src string, o linuxOpts) (distro.Release, *distro.Entry, error) {
	if strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "http://") {
		sha := strings.ToLower(strings.TrimSpace(o.sha))
		if len(sha) != 64 {
			return distro.Release{}, nil, fmt.Errorf("für eine eigene Adresse bitte die offizielle SHA-256 angeben: --sha256 PRÜFSUMME (steht auf der Download-Seite)")
		}
		return distro.Release{URL: src, File: filepath.Base(strings.SplitN(src, "?", 2)[0]), SHA256: sha}, nil, nil
	}
	e, err := distro.Find(src, o.arch)
	if err != nil {
		return distro.Release{}, nil, err
	}
	ui.Info("Suche aktuelle Version von %s (%s) bei %s …", e.Name, e.Arch, e.Source)
	rel, err := e.Resolve(distroClient())
	if err != nil {
		return rel, e, fmt.Errorf("%v\n  Ohne Internet oder bei geänderter Download-Seite: Abbild selbst laden und angeben – fpt usb linux DATEI GERÄT", err)
	}
	ui.OK("%s: %s (SHA-256 %s)", linuxTitle(e, rel), rel.URL, rel.SHA256)
	return rel, e, nil
}

// isArchiveName: Dateisammlungen, die auf FAT32 entpackt werden (statt 1:1 geschrieben).
func isArchiveName(n string) bool {
	n = strings.ToLower(n)
	for _, s := range []string{".tar", ".tar.gz", ".tgz", ".tar.xz", ".txz", ".tar.zst", ".tar.bz2"} {
		if strings.HasSuffix(n, s) {
			return true
		}
	}
	return false
}

// piPresets: Systeme der Liste, die Voreinstellungen vom Stick lesen (cloud-init).
var piPresets = map[string]bool{"raspios": true, "raspios-lite": true, "ubuntu-server-rpi": true}

func linuxWrite(src, dev string, o linuxOpts) error {
	j := &linuxJob{o: o}
	if st, err := os.Stat(src); err == nil && !st.IsDir() {
		j.local, j.name = src, filepath.Base(src)
	} else {
		if j.rel, j.e, err = linuxResolve(src, o); err != nil {
			return err
		}
		j.name = j.rel.File
	}
	if !o.pi.Empty() && j.e != nil && !piPresets[j.e.ID] {
		return fmt.Errorf("Voreinstellungen gehen nur bei Raspberry Pi OS und Ubuntu Server für Raspberry Pi. %s richtest du beim ersten Start ein", j.e.Name)
	}
	archive := isArchiveName(j.name) || (j.e != nil && j.e.Kind == "tar")
	// Abbilder direkt (am Cache vorbei, ausgerichtete Blöcke); Dateien auf FAT32 gepuffert.
	d, inf, err := openForWrite(dev, false, !archive)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := j.checkSize(d.Size()); err != nil {
		return err
	}
	what := j.name
	if j.e != nil {
		what = linuxTitle(j.e, j.rel)
	}
	if !ui.ConfirmDestructive("JA", "%s wird zum Linux-Stick: %s", describe(inf), what) {
		return fmt.Errorf("abgebrochen")
	}
	in, err := j.open()
	if err != nil {
		return err
	}
	if err := j.checkPersist(d.Size()); err != nil {
		in.Close()
		return err
	}
	defer in.Close()
	dec, kind, err := imaging.Decompress(in)
	if err != nil {
		return fmt.Errorf("Abbild entpacken: %v", err)
	}
	defer dec.Close()
	if kind != "" {
		ui.Info("Abbild ist %s-komprimiert – wird beim Schreiben entpackt.", kind)
	}
	if archive {
		err = j.writeFiles(dec, d)
	} else {
		err = j.writeImage(dec, d, kind != "")
	}
	if err == nil && o.persist != "" {
		err = j.addPersist(d)
	}
	if err == nil && !o.pi.Empty() {
		if err = usb.ApplyPiSetup(d, o.pi); err == nil {
			ui.OK("Voreinstellungen gespeichert. Der Raspberry Pi übernimmt sie beim ersten Start.")
		}
	}
	if err == nil {
		err = linuxBootCheck(d, j.e)
	}
	if err != nil {
		return err
	}
	in.Close() // vor dem Löschen: Windows löscht keine geöffneten Dateien
	linuxFinish(j.e, j.cached, o.keep)
	return nil
}

// linuxJob ist ein Linux-Stick aus einer lokalen Datei (local) oder einem Eintrag der Liste (e, rel).
type linuxJob struct {
	o      linuxOpts
	local  string
	name   string
	rel    distro.Release
	e      *distro.Entry
	stream *distro.HashedStream // direkt aus dem Netz
	cached string               // geladene Datei im Zwischenspeicher

	written int64 // Länge des geschriebenen Abbilds
}

// persistSize ist die gewünschte Größe des Datenspeichers, 0 = der ganze Rest des Sticks.
func (j *linuxJob) persistSize() (int64, error) {
	if strings.EqualFold(j.o.persist, "max") {
		return 0, nil
	}
	n, err := ui.ParseSize(j.o.persist)
	if err == nil && n < usb.MinPersistence {
		err = fmt.Errorf("Der Datenspeicher braucht mindestens 1 GB")
	}
	return n, err
}

// checkPersist sagt vor dem Löschen des Sticks, ob der Datenspeicher geht. Beim direkten Laden ist das ISO noch nicht da.
func (j *linuxJob) checkPersist(stick int64) error {
	if j.o.persist == "" {
		return nil
	}
	want, err := j.persistSize()
	if err != nil {
		return err
	}
	file := j.local
	if file == "" {
		file = j.cached
	}
	if file == "" {
		return nil
	}
	iso, err := disk.Open(file, disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer iso.Close()
	if err := usb.CheckPersistence(iso); err != nil {
		return err
	}
	if want == 0 {
		want = usb.MinPersistence
	}
	if iso.Size()+want+4<<20 > stick {
		return fmt.Errorf("Auf dem Stick ist zu wenig Platz: Das System braucht %s, der Datenspeicher %s, der Stick hat %s", ui.SI(iso.Size()), ui.SI(want), ui.SI(stick))
	}
	return nil
}

func (j *linuxJob) addPersist(d disk.Device) error {
	want, err := j.persistSize()
	if err != nil {
		return err
	}
	ui.Info("Datenspeicher wird angelegt …")
	got, err := usb.AddPersistence(d, j.written, want)
	if err != nil {
		return fmt.Errorf("Datenspeicher: %w. Das System auf dem Stick startet trotzdem, merkt sich aber nichts", err)
	}
	ui.OK("Datenspeicher angelegt (%s). Das System behält jetzt Dateien, Programme und Einstellungen.", ui.SI(got))
	ui.Info("Fahr das System immer richtig herunter, bevor du den Stick abziehst.")
	return nil
}

func (j *linuxJob) checkSize(stick int64) error {
	need := j.rel.ExtractSize
	if j.local != "" && !isArchiveName(j.local) {
		need, _ = imaging.UncompressedSize(j.local)
	}
	if need > stick {
		return fmt.Errorf("%s braucht %s, der Stick hat nur %s", j.name, ui.SI(need), ui.SI(stick))
	}
	return nil
}

// open öffnet die Quelle: lokale Datei, geladene Datei im Zwischenspeicher oder direkter Datenstrom.
func (j *linuxJob) open() (io.ReadCloser, error) {
	if j.local != "" {
		return os.Open(j.local)
	}
	if j.o.direct || os.Getenv("FPT_LIVE") == "1" {
		if !j.o.direct {
			ui.Info("Live-System: das Abbild wird direkt auf den Stick geladen (kein Platz für eine Zwischendatei).")
		}
		s, err := distroClient().Stream(j.rel)
		if err != nil {
			return nil, err
		}
		j.stream = s
		return s, nil
	}
	j.cached = filepath.Join(linuxCacheDir(), j.rel.File)
	if err := distroClient().Download(j.rel, j.cached); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no space") || strings.Contains(err.Error(), "nicht genügend") {
			return nil, fmt.Errorf("%v\n  Zu wenig Platz für die Zwischendatei – mit --direkt wird ohne Zwischendatei direkt auf den Stick geladen", err)
		}
		return nil, err
	}
	return os.Open(j.cached)
}

// streamOK meldet nach einem direkten Download, dass die offizielle Prüfsumme stimmt.
func (j *linuxJob) streamOK() {
	if j.stream != nil {
		ui.OK("Download stimmt mit der offiziellen Prüfsumme überein (SHA-256 %s)", j.rel.SHA256)
	}
}

func (j *linuxJob) writeFiles(r io.Reader, d disk.Device) error {
	label := j.o.label
	if label == "" || label == "FPT-BOOT" {
		label = "LINUX"
	}
	p := ui.NewProgress("Dateien kopieren", j.rel.ExtractSize)
	files, skipped, err := usb.WriteArchive(stopReader{r}, d, label, p)
	p.Finish()
	if err == nil && j.stream != nil {
		err = j.stream.Verify()
	}
	if err != nil {
		return err
	}
	j.streamOK()
	ui.OK("Stick fertig: FAT32 „%s“, Dateien: %d", label, files)
	if skipped > 0 {
		ui.Warn("Übersprungen, weil FAT32 sie nicht kennt (Verknüpfungen/Sonderdateien): %d", skipped)
	}
	return nil
}

// stopReader bricht beim Anhalten ab.
type stopReader struct{ r io.Reader }

func (s stopReader) Read(p []byte) (int, error) {
	if stopped() {
		return 0, fmt.Errorf("abgebrochen")
	}
	return s.r.Read(p)
}

// imageSize ist die Größe des entpackten Abbilds, 0 = unbekannt.
func (j *linuxJob) imageSize(compressed bool) int64 {
	file := j.local
	if file == "" {
		file = j.cached
	}
	switch {
	case j.rel.ExtractSize > 0:
		return j.rel.ExtractSize
	case file != "":
		n, _ := imaging.UncompressedSize(file)
		return n
	case !compressed && j.stream != nil && j.stream.Size > 0:
		return j.stream.Size
	}
	return 0
}

func (j *linuxJob) writeImage(r io.Reader, d disk.Device, compressed bool) error {
	wo := usb.WriteOptions{Verify: !j.o.noVerify, WantSHA256: j.rel.ExtractSHA256, Size: j.imageSize(compressed),
		Stop: &Stop}
	wo.Progress = ui.NewProgress("Schreibe Abbild", wo.Size)
	res, err := usb.WriteStream(r, d, wo)
	if err == nil && j.stream != nil {
		if verr := j.stream.Verify(); verr != nil {
			err = fmt.Errorf("%v – der Stick ist NICHT brauchbar, bitte erneut schreiben", verr)
		}
	}
	if err != nil {
		return err
	}
	j.written = res.Bytes
	ui.OK("Stick geschrieben: %s in %s, SHA-256 %s", ui.SI(res.Bytes), ui.Duration(res.Elapsed), res.SHA256)
	j.streamOK()
	if j.rel.ExtractSHA256 != "" {
		ui.OK("Entpacktes Abbild stimmt mit der veröffentlichten Prüfsumme überein")
	}
	if res.Verified {
		ui.OK("Verifikation erfolgreich – alles zurückgelesen und verglichen")
	}
	ui.Info("Alte Partitionsreste am Stick-Ende wurden entfernt; der Stick wird überall sauber erkannt.")
	return nil
}

// linuxBootCheck liest den fertigen Stick zurück und prüft, ob die Startdateien für das Zielgerät
// da sind (UEFI-Startdatei, BIOS-Startcode, Raspberry-Pi-Firmware). Fehlen sie, ist das ein Fehler.
func linuxBootCheck(d disk.Device, e *distro.Entry) error {
	// eigener, gepufferter Lesezugang: der Schreibzugang umgeht den Seitencache und erlaubt nur
	// ausgerichtete Zugriffe, die Dateisystem-Leser lesen aber kleine Stücke
	src := d
	if dd, ok := d.(interface{ Direct() bool }); ok && dd.Direct() {
		if rd, err := disk.Open(d.Path(), disk.OpenOptions{}); err == nil {
			defer rd.Close()
			src = rd
		}
	}
	r, err := usb.CheckBoot(src)
	if err != nil {
		ui.Warn("Startfähigkeit nicht prüfbar: %v", err)
		return nil
	}
	arch, kind := "amd64", "iso"
	if e != nil {
		arch, kind = e.Arch, e.Kind
	} else if r.PiBootable() { // eigenes Abbild für den Raspberry Pi: nicht nach PC-Startdateien fragen
		arch, kind = "arm64", "img"
	}
	lines, ok := r.Summary(arch, kind)
	if e == nil && !ok { // eigene Datei: Zielgerät unbekannt – jede Startart zählt
		for _, a := range []string{"arm64", "armhf"} {
			if r.HasEFI(a) {
				lines, ok = r.Summary(a, kind)
			}
		}
		if r.PiBootable() || r.BIOSCode {
			ok = true
		}
	}
	for _, l := range lines {
		ui.Info("  %s", l)
	}
	if !ok {
		return fmt.Errorf("auf dem Stick fehlen die Startdateien – das Abbild ist für dieses Gerät nicht startfähig (falsches Abbild oder defekter Stick?)")
	}
	ui.OK("Startfähigkeit geprüft: der Stick enthält alles zum Starten")
	return nil
}

func linuxFinish(e *distro.Entry, cached string, keep bool) {
	if cached != "" {
		if keep {
			ui.Info("Abbild behalten: %s (nochmal schreiben ohne neuen Download)", cached)
		} else if err := os.Remove(cached); err == nil {
			ui.Info("Zwischendatei gelöscht (mit --behalten bleibt sie für weitere Sticks liegen).")
		} else {
			ui.Warn("Zwischendatei nicht gelöscht: %v", err)
		}
	}
	switch {
	case e == nil:
		ui.Info("Starten: Stick bzw. SD-Karte in das Zielgerät stecken und einschalten. Am PC dabei das Startmenü öffnen (meist F12, F11, F8 oder Esc; Mac: Alt-Taste) und den Stick wählen.")
	case e.Kind == "img" || e.Kind == "tar":
		ui.Info("Starten: Stick bzw. SD-Karte in das Gerät stecken (%s) und einschalten. Beim ersten Start wird die Partition automatisch auf die volle Größe erweitert.", e.Note)
	default:
		ui.Info("Starten: Stick am Ziel-PC anstecken, einschalten und das Startmenü öffnen (meist F12, F11, F8 oder Esc; Mac: Alt-Taste) und den Stick wählen. Secure Boot darf bei Ubuntu, Debian, Fedora und openSUSE eingeschaltet bleiben.")
	}
	ui.Info("Danach wieder als normalen Datenstick nutzen: fpt usb reset GERÄT")
}

// cmdUSBReset: Stick wieder zum normalen Datenstick machen.
func cmdUSBReset(dev string, o usb.ResetOptions) error {
	o.FS, o.Scheme = strings.ToLower(o.FS), strings.ToLower(o.Scheme)
	if o.Label == "" || o.Label == "FPT-BOOT" {
		o.Label = "USB-STICK"
	}
	d, inf, err := openForWrite(dev, false, false)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := o.Check(d.Size()); err != nil {
		return err
	}
	name := map[string]string{"fat32": "FAT32", "exfat": "exFAT", "ext4": "ext4"}[o.FS]
	if !ui.ConfirmDestructive("JA", "%s wird gelöscht und als normaler Datenstick (%s) neu formatiert", describe(inf), name) {
		return fmt.Errorf("abgebrochen")
	}
	if _, err := usb.ResetAs(d, o); err != nil {
		return err
	}
	ui.OK("Stick ist wieder ein normaler Datenstick: eine Partition mit %s, Name „%s“, %s.", name, o.Label, ui.SI(d.Size()))
	switch o.FS {
	case "fat32":
		ui.Info("Einzelne Dateien dürfen auf FAT32 höchstens 4 GiB groß sein. Für größere Dateien nimm exFAT.")
	case "exfat":
		ui.Info("exFAT lesen Windows, macOS und Linux. Ältere Fernseher und Autoradios kennen es oft nicht.")
	case "ext4":
		ui.Info("ext4 liest nur Linux. Windows und macOS zeigen den Stick als unformatiert an.")
	}
	return nil
}

// linuxCatalogJSON: Liste für die Oberfläche.
func linuxCatalogJSON() []map[string]string {
	var out []map[string]string
	cat := distro.Catalog()
	for _, e := range cat {
		id := e.ID
		if e.Arch != "amd64" && !onlyArch(cat, e.ID, e.Arch) {
			id += ":" + e.Arch
		}
		out = append(out, map[string]string{"id": id, "name": e.Name, "arch": e.Arch, "archName": distro.Archs[e.Arch], "note": e.Note, "kind": e.Kind})
	}
	sort.SliceStable(out, func(i, j int) bool {
		order := map[string]int{"amd64": 0, "arm64": 1, "armhf": 2}
		return order[out[i]["arch"]] < order[out[j]["arch"]]
	})
	return out
}
