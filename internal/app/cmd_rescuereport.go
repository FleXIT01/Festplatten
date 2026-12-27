package app

import (
	"encoding/base64"
	"encoding/csv"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/carve"
	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/pdf"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "rescue-report", aliases: []string{"kundenbericht"}, group: "Datenrettung",
		short: "Kundenbericht nach einer Rettung als PDF: Ergebnis, Datenträger, gerettete Dateien nach Art",
		usage: "rescue-report --out BERICHT.pdf [--map DATEI.map] [--files ORDNER] [--device GERÄT] [--customer NAME] [--order NR]\n" +
			"       [--examiner NAME] [--model TEXT] [--serial TEXT] [--note TEXT] [--list] [--json]\n" +
			"       Mindestens --map oder --files. Liest nur; Firmenname und Logo kommen aus den Einstellungen (fpt config).",
		run: cmdRescueReport})
}

// rescueReport ist der Inhalt des Kundenberichts (auch als JSON).
type rescueReport struct {
	Created  time.Time     `json:"created"`
	Org      string        `json:"organization,omitempty"`
	Examiner string        `json:"examiner,omitempty"`
	Customer string        `json:"customer,omitempty"`
	Order    string        `json:"order,omitempty"`
	Note     string        `json:"note,omitempty"`
	Device   *reportDevice `json:"device,omitempty"`
	Map      *reportMap    `json:"map,omitempty"`
	Files    *reportFiles  `json:"files,omitempty"`
	Summary  []string      `json:"summary"`
}

type reportDevice struct {
	Model   string   `json:"model,omitempty"`
	Serial  string   `json:"serial,omitempty"`
	Size    int64    `json:"size,omitempty"`
	Media   string   `json:"media,omitempty"`
	Health  string   `json:"health,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

type reportMap struct {
	Size     int64   `json:"size"`
	Rescued  int64   `json:"rescued"`
	Bad      int64   `json:"bad"`
	Open     int64   `json:"open"`
	ErrAreas int     `json:"error_areas"`
	Percent  float64 `json:"percent"`
	Bar      string  `json:"bar"` // je Abschnitt: + gerettet, - unlesbar, ? offen
}

type reportFiles struct {
	Count   int   `json:"count"`
	Bytes   int64 `json:"bytes"`
	Damaged int   `json:"damaged"`
	// Aus dem Carving-Bericht: zusammengesetzt/repariert und belegt bzw. nur plausibel.
	Reconstructed int          `json:"reconstructed,omitempty"`
	Hypotheses    int          `json:"hypotheses,omitempty"`
	Cats          []reportCat  `json:"categories"`
	List          []reportFile `json:"list,omitempty"`
}

type reportCat struct {
	Name    string `json:"name"`
	Count   int    `json:"count"`
	Bytes   int64  `json:"bytes"`
	Damaged int    `json:"damaged"`
}

type reportFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Status string `json:"status"`          // ok, beschädigt, leer, ungeprüft
	Class  string `json:"class,omitempty"` // rekonstruiert, hypothese (leer = Originaldaten)
}

// carveClasses liest die Klassen (rekonstruiert/Hypothese) aus allen Carving-Berichten unter
// root. Schlüssel: Ordner des Berichts + Dateiname (die Dateinamen sind je Lauf eindeutig).
func carveClasses(root string) map[string]string {
	m := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, e iofs.DirEntry, err error) error {
		if err != nil || e.IsDir() || e.Name() != "fpt-carve-bericht.csv" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		r := csv.NewReader(f)
		r.FieldsPerRecord = -1
		rows, _ := r.ReadAll()
		for i, row := range rows {
			if i == 0 || len(row) < 9 || row[7] == "" || row[7] == carve.ClassOriginal {
				continue
			}
			m[filepath.Join(filepath.Dir(p), path.Base(filepath.ToSlash(row[5])))] = row[7]
		}
		return nil
	})
	return m
}

// classOf sucht die Klasse einer geretteten Datei: Bericht in einem der Elternordner.
func classOf(m map[string]string, root, p string) string {
	if len(m) == 0 {
		return ""
	}
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		if c, ok := m[filepath.Join(d, filepath.Base(p))]; ok {
			return c
		}
		if d == root || d == filepath.Dir(d) || len(d) < len(root) {
			return ""
		}
	}
}

const reportBarCells = 100

var reportCatOrder = []string{"Fotos & Bilder", "Videos", "Musik & Audio", "Dokumente", "E-Mails", "Archive", "Datenbanken", "Sonstige"}

var reportCatOf = func() map[string]string {
	m := map[string]string{}
	add := func(cat, exts string) {
		for _, e := range strings.Fields(exts) {
			m[e] = cat
		}
	}
	add("Fotos & Bilder", "jpg jpeg jpe png gif bmp tif tiff heic heif webp cr2 cr3 nef arw dng orf rw2 raf raw psd svg ico")
	add("Videos", "mp4 m4v mov avi mkv webm 3gp wmv mpg mpeg mts m2ts vob flv")
	add("Musik & Audio", "mp3 wav flac m4a aac ogg oga wma aiff aif opus")
	add("Dokumente", "pdf doc docx dot dotx odt rtf txt md xls xlsx xlsm ods csv ppt pptx odp pages numbers key epub")
	add("E-Mails", "pst ost msg eml mbox emlx")
	add("Archive", "zip rar 7z gz tgz bz2 xz tar iso dmg cab")
	add("Datenbanken", "sqlite sqlite3 db mdb accdb sql")
	return m
}()

// scanRecovered zählt die geretteten Dateien nach Art und prüft bei bekannten Typen, ob der Dateianfang
// zum Typ passt (nur Nullen oder fremder Inhalt = vermutlich beschädigt). fpt-eigene Berichte zählen nicht.
func scanRecovered(root string, list bool) (*reportFiles, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s ist kein Ordner", root)
	}
	out := &reportFiles{}
	cats := map[string]*reportCat{}
	classes := carveClasses(root)
	err = filepath.WalkDir(root, func(p string, e iofs.DirEntry, err error) error {
		if err != nil || e.IsDir() || !e.Type().IsRegular() || strings.HasPrefix(e.Name(), "fpt-") {
			return nil
		}
		inf, err := e.Info()
		if err != nil {
			return nil
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(e.Name()), "."))
		cn := reportCatOf[ext]
		if cn == "" {
			cn = "Sonstige"
		}
		c := cats[cn]
		if c == nil {
			c = &reportCat{Name: cn}
			cats[cn] = c
		}
		status := "ungeprüft"
		switch {
		case inf.Size() == 0:
			status = "leer"
		default:
			if f, err := os.Open(p); err == nil {
				head := make([]byte, 32)
				n, _ := io.ReadFull(f, head)
				f.Close()
				head = head[:n]
				if n >= 8 {
					if known, ok := fsx.HeadMatches(e.Name(), head); known {
						status = "ok"
						if !ok {
							status = "beschädigt"
						}
					}
				}
			}
		}
		c.Count++
		c.Bytes += inf.Size()
		out.Count++
		out.Bytes += inf.Size()
		if status == "beschädigt" || status == "leer" {
			c.Damaged++
			out.Damaged++
		}
		class := classOf(classes, root, p)
		switch class {
		case carve.ClassReconstructed:
			out.Reconstructed++
		case carve.ClassHypothesis:
			out.Hypotheses++
		}
		if list {
			rel, _ := filepath.Rel(root, p)
			out.List = append(out.List, reportFile{filepath.ToSlash(rel), inf.Size(), status, class})
		}
		return nil
	})
	for _, n := range reportCatOrder {
		if c := cats[n]; c != nil {
			out.Cats = append(out.Cats, *c)
		}
	}
	sort.Slice(out.List, func(i, j int) bool { return out.List[i].Path < out.List[j].Path })
	return out, err
}

// mapSummary fasst eine Rettungskarte zusammen, samt grober Übersicht (Abschnitte über die Fläche).
func mapSummary(m *rescue.Map) *reportMap {
	t := m.Totals()
	r := &reportMap{Size: m.Size, Rescued: t[rescue.Finished], Bad: t[rescue.BadSector],
		Open: t[rescue.NonTried] + t[rescue.NonTrimmed] + t[rescue.NonScraped], ErrAreas: m.Errors()}
	if m.Size > 0 {
		r.Percent = float64(r.Rescued) * 100 / float64(m.Size)
	}
	cells := make([]byte, reportBarCells)
	for i := range cells {
		cells[i] = '+'
	}
	rank := func(b byte) int {
		switch b {
		case '-':
			return 2
		case '?':
			return 1
		}
		return 0
	}
	for _, rg := range m.Regions {
		st := byte('+')
		switch rg.Status {
		case rescue.BadSector:
			st = '-'
		case rescue.Finished:
			continue
		default:
			st = '?'
		}
		if m.Size <= 0 {
			break
		}
		a := int(rg.Pos * reportBarCells / m.Size)
		b := int((rg.End() - 1) * reportBarCells / m.Size)
		for i := a; i <= b && i < reportBarCells; i++ {
			if rank(st) > rank(cells[i]) {
				cells[i] = st
			}
		}
	}
	r.Bar = string(cells)
	return r
}

// reportSummary formuliert das Ergebnis in verständlichen Sätzen für den Kunden.
func reportSummary(r *rescueReport) []string {
	var s []string
	if m := r.Map; m != nil {
		s = append(s, ui.Tf("Vom Datenträger (%s) konnten %s gelesen werden.", ui.SI(m.Size), pctText(m.Percent)))
		if m.Bad > 0 {
			s = append(s, ui.Tf("%s blieben trotz mehrfacher Leseversuche unlesbar (%d Bereiche). Dateien, die ganz oder teilweise dort lagen, können unvollständig oder beschädigt sein.", ui.SI(m.Bad), m.ErrAreas))
		}
		if m.Open > 0 {
			s = append(s, ui.Tf("%s wurden nicht gelesen (Rettung abgebrochen oder auf das Wichtigste beschränkt).", ui.SI(m.Open)))
		}
	}
	if f := r.Files; f != nil {
		if f.Count == 1 {
			s = append(s, ui.Tf("Gerettet wurde eine Datei mit %s.", ui.SI(f.Bytes)))
		} else {
			s = append(s, ui.Tf("Gerettet wurden %d Dateien mit zusammen %s.", f.Count, ui.SI(f.Bytes)))
		}
		switch {
		case f.Damaged == 1:
			s = append(s, ui.T("Bei einer Datei passt der Inhalt nicht zum Dateityp oder sie ist leer – sie ist vermutlich beschädigt, liegt aber trotzdem bei."))
		case f.Damaged > 1:
			s = append(s, ui.Tf("Bei %d Dateien passt der Inhalt nicht zum Dateityp oder sie sind leer – sie sind vermutlich beschädigt, liegen aber trotzdem bei.", f.Damaged))
		}
		if f.Reconstructed > 0 {
			s = append(s, ui.Tf("%d Dateien wurden aus Bruchstücken zusammengesetzt oder repariert; eine Prüfung (Dekoder, Prüfsumme oder Inhaltsverzeichnis der Datei) belegt das Ergebnis.", f.Reconstructed))
		}
		if f.Hypotheses > 0 {
			s = append(s, ui.Tf("%d Dateien sind Hypothesen: plausibel zusammengesetzt, aber nicht eindeutig belegt – sie sind in der Liste gekennzeichnet und nicht als Original zu verwenden.", f.Hypotheses))
		}
	}
	if d := r.Device; d != nil && (d.Health == "SCHLECHT" || d.Health == "VORSICHT") {
		s = append(s, ui.T("Der Datenträger zeigt Verschleiß- oder Fehlermerkmale und sollte nicht mehr für wichtige Daten verwendet werden."))
	}
	s = append(s, ui.T("Bitte prüfen Sie die geretteten Daten zeitnah und legen Sie künftig regelmäßig Sicherungen an – am besten mehrere Kopien an verschiedenen Orten."))
	return s
}

func pctText(p float64) string {
	switch {
	case p >= 100:
		return "100 %"
	case p >= 99.99 && ui.Lang == "en":
		return "99.99 %"
	case p >= 99.99:
		return "99,99 %" // nie auf 100 % aufrunden, solange etwas fehlt
	}
	if ui.Lang == "en" { // alle anderen Sprachen schreiben ein Dezimalkomma
		return fmt.Sprintf("%.2f %%", p)
	}
	return strings.Replace(fmt.Sprintf("%.2f %%", p), ".", ",", 1)
}

func cmdRescueReport(args []string) error {
	c := find("rescue-report")
	fs := flags(c)
	cfg := config.Load()
	mapFile := fs.String("map", "", "Mapdatei des Rettungsvorgangs (fpt rescue / GNU ddrescue)")
	files := fs.String("files", "", "Ordner mit den geretteten Dateien (undelete/carve/Kopie)")
	dev := fs.String("device", "", "Datenträger auslesen (Modell, Seriennummer, SMART) – nur lesend")
	cust := fs.String("customer", "", "Kunde")
	order := fs.String("order", "", "Auftragsnummer")
	exam := fs.String("examiner", cfg.Operator, "Bearbeiter")
	model := fs.String("model", "", "Modell des Datenträgers (wenn nicht per --device gelesen)")
	serial := fs.String("serial", "", "Seriennummer des Datenträgers")
	note := fs.String("note", "", "Anmerkung für den Kunden")
	out := fs.String("out", "", "Zieldatei (PDF)")
	list := fs.Bool("list", false, "Liste aller geretteten Dateien als Anhang")
	asJSON := fs.Bool("json", false, "Inhalt als JSON ausgeben statt PDF")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("unerwartete Angabe %q – siehe fpt help rescue-report", pos[0])
	}
	if *mapFile == "" && *files == "" {
		return fmt.Errorf("mindestens --map oder --files angeben")
	}
	if *out == "" && !*asJSON {
		return fmt.Errorf("--out BERICHT.pdf angeben")
	}
	if *out != "" && disk.IsDeviceTarget(disk.ResolvePath(*out)) {
		return fmt.Errorf("%s ist ein Laufwerk – der Bericht wird nur als Datei gespeichert", *out)
	}
	r := &rescueReport{Created: time.Now(), Org: cfg.Organization, Examiner: *exam, Customer: *cust, Order: *order, Note: *note}
	if *dev != "" || *model != "" || *serial != "" {
		r.Device = readReportDevice(*dev, *model, *serial)
	}
	if *mapFile != "" {
		if err := r.addMap(*mapFile); err != nil {
			return err
		}
	}
	if *files != "" {
		f, err := scanRecovered(*files, *list)
		if err != nil {
			return err
		}
		r.Files = f
	}
	r.Summary = reportSummary(r)
	if *asJSON {
		printJSON(r)
		return nil
	}
	logo := logoFromDataURI(cfg.LogoDataURI)
	if err := writeOutput(*out, renderRescueReport(r, logo), 0o644); err != nil {
		return err
	}
	ui.OK("Kundenbericht: %s", *out)
	for _, s := range r.Summary {
		ui.Info("%s", s)
	}
	return nil
}

// readReportDevice stellt die Angaben zum Datenträger zusammen; dev (falls angegeben) wird nur
// gelesen, model und serial gehen den gelesenen Werten vor.
func readReportDevice(dev, model, serial string) *reportDevice {
	r := &reportDevice{Model: model, Serial: serial}
	if dev == "" {
		return r
	}
	var inf *disk.Info
	if simEnabled(dev) {
		_, inf = openSim(dev)
	} else {
		inf = disk.InfoFor(dev)
	}
	if inf != nil {
		if r.Model == "" {
			r.Model = inf.Model
		}
		if r.Serial == "" {
			r.Serial = inf.Serial
		}
		r.Size, r.Media = inf.Size, inf.MediaType()
	}
	if d, err := openRead(dev, false); err == nil {
		if rep, err := smart.Read(d); err == nil && rep != nil {
			r.Health, r.Reasons = rep.Health, rep.Reasons
		}
		if r.Size == 0 {
			r.Size = d.Size()
		}
		d.Close()
	}
	return r
}

// addMap übernimmt den Stand des Rettungsvorgangs aus der Mapdatei.
func (r *rescueReport) addMap(mapFile string) error {
	m, err := rescue.LoadMap(mapFile, 0)
	if err != nil {
		return fmt.Errorf("Mapdatei: %v", err)
	}
	if m.Size == 0 && len(m.Regions) > 0 {
		m.Size = m.Regions[len(m.Regions)-1].End()
	}
	if err := m.ValidateLayout(); err != nil {
		return fmt.Errorf("Mapdatei %s: %v", mapFile, err)
	}
	r.Map = mapSummary(m)
	if r.Device == nil {
		r.Device = &reportDevice{Size: m.Size}
	} else if r.Device.Size == 0 {
		r.Device.Size = m.Size
	}
	return nil
}

// logoFromDataURI liefert die Bilddaten des Firmenlogos aus der Einstellung (leer, wenn keines).
func logoFromDataURI(uri string) []byte {
	var logo []byte
	if i := strings.Index(uri, ","); strings.HasPrefix(uri, "data:") && i > 0 {
		logo, _ = base64.StdEncoding.DecodeString(uri[i+1:])
	}
	return logo
}

// renderRescueReport setzt den Bericht als A4-PDF.
func renderRescueReport(r *rescueReport, logo []byte) []byte {
	p := newReportPage(r, logo)
	p.heading(ui.T("Auftrag"))
	p.row(ui.T("Kunde"), r.Customer)
	p.row(ui.T("Auftragsnummer"), r.Order)
	p.row(ui.T("Bearbeiter"), r.Examiner)
	p.row(ui.T("Datum"), r.Created.Format("02.01.2006 15:04"))
	if r.Device != nil {
		p.device(r.Device)
	}
	p.result(r)
	if r.Map != nil {
		p.surface(r.Map)
	}
	if f := r.Files; f != nil && f.Count > 0 {
		p.categories(f)
	}
	p.signatures()
	if f := r.Files; f != nil && len(f.List) > 0 {
		p.fileList(f.List)
	}
	return p.d.Bytes()
}

const reportLeft, reportRight = 50.0, 545.0

// reportPage setzt den Bericht von oben nach unten; y ist die nächste freie Zeile.
type reportPage struct {
	d *pdf.Doc
	y float64
}

func newReportPage(r *rescueReport, logo []byte) *reportPage {
	title := ui.T("Datenrettungsbericht")
	p := &reportPage{pdf.New(title), 60}
	d := p.d
	if len(logo) > 0 {
		if err := d.Image(logo, reportLeft, 34, 120, 40); err == nil {
			p.y = 96
		}
	}
	p.blue()
	d.Rect(reportLeft, p.y+8, reportRight-reportLeft, 3)
	p.black()
	d.Text(reportLeft, p.y, pdf.HelveticaBold, 22, title)
	if r.Org != "" {
		d.Text(reportRight-200, p.y, pdf.Helvetica, 10, trunc(r.Org, 40))
	}
	p.y += 34
	return p
}

func (p *reportPage) black() { p.d.Color(0, 0, 0) }
func (p *reportPage) gray()  { p.d.Color(0.34, 0.38, 0.42) }
func (p *reportPage) blue()  { p.d.Color(0.04, 0.41, 0.85) }

func (p *reportPage) newPage() { p.d.AddPage(); p.y = 60 }

// need beginnt eine neue Seite, wenn h nicht mehr auf diese passt.
func (p *reportPage) need(h float64) {
	if p.y+h > 780 {
		p.newPage()
	}
}

func (p *reportPage) heading(s string) {
	p.need(40)
	p.y += 10
	p.blue()
	p.d.Text(reportLeft, p.y, pdf.HelveticaBold, 12, s)
	p.black()
	p.y += 16
}

// row schreibt eine Angabe; ohne Wert entfällt sie.
func (p *reportPage) row(k, v string) {
	if v == "" {
		return
	}
	lines := pdf.Wrap(v, 70)
	p.need(float64(len(lines)) * 13)
	p.gray()
	p.d.Text(reportLeft, p.y, pdf.HelveticaBold, 9.5, k)
	p.black()
	for i, l := range lines {
		p.d.Text(reportLeft+140, p.y+float64(i)*13, pdf.Helvetica, 10, l)
	}
	p.y += float64(len(lines))*13 + 2
}

func (p *reportPage) device(dv *reportDevice) {
	p.heading(ui.T("Datenträger"))
	p.row(ui.T("Modell"), dv.Model)
	p.row(ui.T("Seriennummer"), dv.Serial)
	if dv.Size > 0 {
		p.row(ui.T("Kapazität"), ui.SI(dv.Size))
	}
	p.row(ui.T("Art"), dv.Media)
	if dv.Health != "" {
		h := ui.T(dv.Health)
		if len(dv.Reasons) > 0 {
			h += " (" + strings.Join(dv.Reasons, "; ") + ")"
		}
		p.row(ui.T("Zustand (SMART)"), h)
	}
}

func (p *reportPage) result(r *rescueReport) {
	p.heading(ui.T("Ergebnis"))
	for _, s := range r.Summary {
		lines := pdf.Wrap(s, 92)
		p.need(float64(len(lines))*13 + 4)
		for i, l := range lines {
			if i == 0 {
				p.d.Text(reportLeft, p.y, pdf.Helvetica, 10, "•")
			}
			p.d.Text(reportLeft+12, p.y, pdf.Helvetica, 10, l)
			p.y += 13
		}
		p.y += 3
	}
	if r.Note != "" {
		p.y += 4
		p.row(ui.T("Anmerkung"), r.Note)
	}
}

// surface zeigt, wie viel vom Datenträger gelesen wurde, mit einem Balken vom Anfang bis zum Ende.
func (p *reportPage) surface(m *reportMap) {
	d := p.d
	p.heading(ui.T("Gelesene Fläche"))
	p.row(ui.T("Gerettet"), fmt.Sprintf("%s (%s)", ui.SI(m.Rescued), pctText(m.Percent)))
	if m.Bad > 0 {
		p.row(ui.T("Unlesbar"), ui.Tf("%s in %d Bereichen", ui.SI(m.Bad), m.ErrAreas))
	}
	if m.Open > 0 {
		p.row(ui.T("Nicht gelesen"), ui.SI(m.Open))
	}
	p.need(50)
	p.y += 4
	w := (reportRight - reportLeft) / reportBarCells
	for i, c := range []byte(m.Bar) {
		switch c {
		case '-':
			d.Color(0.81, 0.13, 0.18)
		case '?':
			d.Color(0.75, 0.77, 0.80)
		default:
			d.Color(0.10, 0.60, 0.28)
		}
		d.Rect(reportLeft+float64(i)*w, p.y, w+0.2, 16)
	}
	p.y += 28
	lx := reportLeft
	for _, l := range []struct {
		r, g, b float64
		t       string
	}{{0.10, 0.60, 0.28, ui.T("gerettet")}, {0.81, 0.13, 0.18, ui.T("unlesbar")}, {0.75, 0.77, 0.80, ui.T("nicht gelesen")}} {
		d.Color(l.r, l.g, l.b)
		d.Rect(lx, p.y-8, 9, 9)
		p.black()
		d.Text(lx+13, p.y, pdf.Helvetica, 8.5, l.t)
		lx += 110
	}
	p.gray()
	d.Text(reportRight-150, p.y, pdf.Helvetica, 8.5, ui.T("Anfang → Ende des Datenträgers"))
	p.black()
	p.y += 10
}

func (p *reportPage) categories(f *reportFiles) {
	d := p.d
	p.heading(ui.T("Gerettete Dateien nach Art"))
	cols := []float64{reportLeft, reportLeft + 200, reportLeft + 280, reportLeft + 375}
	line := func(y float64, font string, name string, count int, bytes int64, damaged int) {
		d.Text(cols[0], y, font, 10, ui.T(name))
		d.Text(cols[1], y, font, 10, fmt.Sprint(count))
		d.Text(cols[2], y, font, 10, ui.SI(bytes))
		if damaged > 0 {
			d.Text(cols[3], y, font, 10, fmt.Sprint(damaged))
		}
	}
	p.gray()
	for i, h := range []string{ui.T("Art"), ui.T("Anzahl"), ui.T("Größe"), ui.T("vermutlich beschädigt")} {
		d.Text(cols[i], p.y, pdf.HelveticaBold, 9, h)
	}
	p.black()
	d.Line(reportLeft, p.y+4, reportRight, p.y+4, 0.5, 0.7)
	p.y += 18
	for _, c := range f.Cats {
		p.need(15)
		line(p.y, pdf.Helvetica, c.Name, c.Count, c.Bytes, c.Damaged)
		p.y += 15
	}
	d.Line(reportLeft, p.y-9, reportRight, p.y-9, 0.5, 0.7)
	line(p.y+2, pdf.HelveticaBold, ui.N("Gesamt"), f.Count, f.Bytes, f.Damaged)
	p.y += 20
	p.gray()
	for _, l := range pdf.Wrap(ui.T("„Vermutlich beschädigt“: Der Dateianfang passt nicht zum Dateityp, enthält nur Nullen oder die Datei ist leer. Dateitypen ohne erkennbare Kennung werden nicht beurteilt."), 105) {
		p.need(12)
		d.Text(reportLeft, p.y, pdf.Helvetica, 8.5, l)
		p.y += 11
	}
	p.black()
}

// signatures setzt die Unterschriftenzeilen möglichst ans Seitenende.
func (p *reportPage) signatures() {
	p.need(60)
	sy := p.y + 50
	if sy < 760 {
		sy = 760
	}
	for i, s := range []string{ui.T("Ort, Datum"), ui.T("Unterschrift Bearbeiter"), ui.T("Übernommen (Kunde)")} {
		x := reportLeft + float64(i)*170
		p.d.Line(x, sy, x+150, sy, 0.6, 0)
		p.d.Text(x, sy+11, pdf.Helvetica, 8, s)
	}
}

// fileList ist der Anhang mit jeder geretteten Datei.
func (p *reportPage) fileList(list []reportFile) {
	d := p.d
	p.newPage()
	d.Text(reportLeft, p.y, pdf.HelveticaBold, 14, ui.T("Anhang: Liste der geretteten Dateien"))
	p.y += 22
	for _, it := range list {
		if p.y > 800 {
			p.newPage()
		}
		if it.Status == "beschädigt" || it.Status == "leer" {
			d.Color(0.81, 0.13, 0.18)
		}
		d.Text(reportLeft, p.y, pdf.Courier, 7.5, trunc(it.Path, 88))
		d.Text(reportRight-125, p.y, pdf.Helvetica, 7.5, ui.SI(it.Size))
		st := ui.T(it.Status)
		switch it.Class {
		case carve.ClassReconstructed:
			st += " · " + ui.T("rekonstruiert")
		case carve.ClassHypothesis:
			st += " · " + ui.T("Hypothese")
		}
		d.Text(reportRight-75, p.y, pdf.Helvetica, 7.5, st)
		p.black()
		p.y += 10
	}
}
