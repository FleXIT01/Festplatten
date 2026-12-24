package fde

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// Verschlüsseln an Ort und Stelle: Das Dateisystem samt Dateien bleibt, jeder Block wird gelesen, verschlüsselt und
// zurückgeschrieben. Bei LUKS2 und VeraCrypt rückt dabei alles um den Schlüsselbereich nach hinten; das Dateisystem
// muss vorher um InPlaceVolSize verkleinert sein. Bei BitLocker bleibt alles, wo es ist, dafür muss das Dateisystem
// die Stücke aus BDEHoles freigegeben haben.
//
// Ein Abbruch (Strom, abgezogener Stick) an beliebiger Stelle verliert nichts. Dafür liegen auf einem ANDEREN Laufwerk:
//
//	NAME.json     Stand (atomar ersetzt)
//	NAME.kopf     neue Schlüsselbereiche und der verschlüsselte Anfang des Dateisystems
//	NAME.stueck   das Stück, das gerade geschrieben wird (verschlüsselt), nur wenn es seine eigene Quelle überschreibt
//	NAME.summen   Prüfsummen der Originaldaten (mit dem Laufwerksschlüssel gebildet)
//
// Ablauf: 1. Der erste Sektor wird durch eine Kennung ersetzt, damit kein Betriebssystem das halb verschlüsselte
// Dateisystem einhängt. 2. Alle Stücke, von hinten nach vorn. 3. Alles zurücklesen und mit den Prüfsummen vergleichen.
// 4. Erst dann die Schlüsselbereiche, der Anfang des Laufwerks zuletzt.

const (
	ipChunk = 16 << 20
	ipHead  = 1 << 20
	ipMagic = fsx.InPlaceMagic
)

var (
	// ErrInPlacePaused: auf Wunsch angehalten; mit ResumeInPlace geht es weiter.
	ErrInPlacePaused = errors.New("angehalten")
	// ErrInPlaceUntouched: Das Journal ist da, am Laufwerk wurde aber noch nichts verändert.
	ErrInPlaceUntouched = errors.New("am Laufwerk wurde noch nichts verändert")
	// ErrInPlacePassword: Das Kennwort passt nicht zum Journal.
	ErrInPlacePassword = errors.New("das Kennwort passt nicht zu dieser Verschlüsselung")
)

// InPlaceSpec beschreibt die gewünschte Verschlüsselung.
type InPlaceSpec struct {
	Kind     string // luks, veracrypt, bitlocker
	Cipher   string
	Password string
	Recovery string // BitLocker: Wiederherstellungsschlüssel
	LUKS     CreateOptions
	Hidden   uint32    // BitLocker: Sektoren vor der Partition
	Layout   BDELayout // BitLocker: Lage der freigegebenen Stücke
	FS       string    // Dateisystem (nur für die Anzeige)
	Name     string    // Laufwerk (nur für die Anzeige)
	ID       string    // Kennung (siehe NewInPlaceID)
	// Prepare passt das Dateisystem an (verkleinern, Platz freigeben). Es arbeitet auf einer Schattenkopie: Die
	// Änderungen stehen im Journal, bevor am Laufwerk etwas passiert.
	Prepare func(d disk.Device, spec *InPlaceSpec) error
}

// NewInPlaceID liefert die Kennung, die am Laufwerk und im Journal steht.
func NewInPlaceID() string { return hex.EncodeToString(randB(16)) }

// InPlaceOptions steuert den Ablauf.
type InPlaceOptions struct {
	Progress func(stage string, done, total int64) // stage: „verschlüsseln“ oder „prüfen“
	Stop     func() bool
	SkipBad  bool                    // unlesbare Sektoren durch Nullen ersetzen statt abzubrechen
	hook     func(step string) error // Tests: vor jedem Schreiben
	chunk    int64                   // Tests: andere Stückgröße
}

// InPlaceState ist der Stand im Journal.
type InPlaceState struct {
	Version  int        `json:"version"`
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Cipher   string     `json:"cipher"`
	FS       string     `json:"fs"`
	Name     string     `json:"name"`
	Size     int64      `json:"size"`
	Sector   int        `json:"sector"`
	VolSize  int64      `json:"volume"`
	Chunk    int64      `json:"chunk"`
	Chunks   int64      `json:"chunks"`
	Done     int64      `json:"done"`
	Overlap  bool       `json:"overlap"`        // Ein Stück überschreibt seine eigene Quelle
	Phase    int        `json:"phase"`          // 1 verschlüsseln, 2 prüfen, 3 Schlüsselbereiche schreiben, 4 fertig
	Prep     [][2]int64 `json:"prep,omitempty"` // geänderte Bereiche des Dateisystems (Inhalt verschlüsselt in NAME.kopf)
	BadBytes []int64    `json:"unlesbar,omitempty"`
}

// InPlaceVolSize: So groß ist das verschlüsselte Volume auf einem Laufwerk mit size Bytes, größer darf das Dateisystem
// nicht sein.
func InPlaceVolSize(kind string, size int64, sector int) (int64, error) {
	ss := int64(512)
	if sector == 4096 {
		ss = 4096
	}
	var n int64
	switch kind {
	case "luks":
		n = (size - luksDataOffset) / ss * ss
	case "veracrypt":
		n = size&^511 - 4*vcHiddenHeaderOffset
		n = n / ss * ss
	case "bitlocker":
		n = size / ss * ss
	default:
		return 0, fmt.Errorf("Verfahren %q: Dateien behalten geht nicht", kind)
	}
	if n < 8<<20 {
		return 0, fmt.Errorf("Laufwerk zu klein (%d Bytes)", size)
	}
	return n, nil
}

type extent struct {
	off  int64
	data []byte
}

// overlay: Schreibzugriffe landen im Speicher, gelesen wird zuerst aus ihnen, dann von base (nil = Nullen).
type overlay struct {
	base     disk.Device
	size     int64
	ss, pss  int
	ext      []extent
	capacity int // so groß wird ein neues Stück gleich angelegt
}

func newOverlay(d disk.Device) *overlay {
	ss := d.SectorSize()
	if ss < 512 {
		ss = 512
	}
	return &overlay{size: d.Size(), ss: ss, pss: d.PhysicalSectorSize()}
}

func (o *overlay) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= o.size {
		return 0, io.EOF
	}
	n, eof := len(p), error(nil)
	if off+int64(n) > o.size {
		n, eof = int(o.size-off), io.EOF
	}
	covered := false
	for _, e := range o.ext {
		if off >= e.off && off+int64(n) <= e.off+int64(len(e.data)) {
			covered = true
		}
	}
	if o.base != nil && !covered {
		if err := disk.ReadFull(o.base, p[:n], off); err != nil {
			return 0, err
		}
	} else if !covered {
		for i := range p[:n] {
			p[i] = 0
		}
	}
	for _, e := range o.ext {
		a, b := e.off, e.off+int64(len(e.data))
		if a < off {
			a = off
		}
		if b > off+int64(n) {
			b = off + int64(n)
		}
		if a < b {
			copy(p[a-off:b-off], e.data[a-e.off:])
		}
	}
	return n, eof
}

func (o *overlay) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > o.size {
		return 0, fmt.Errorf("Schreiben außerhalb des Laufwerks (%d+%d)", off, len(p))
	}
	if k := len(o.ext) - 1; k >= 0 && o.ext[k].off+int64(len(o.ext[k].data)) == off {
		o.ext[k].data = append(o.ext[k].data, p...)
		return len(p), nil
	}
	c := o.capacity
	if c < len(p) {
		c = len(p)
	}
	o.ext = append(o.ext, extent{off, append(make([]byte, 0, c), p...)})
	return len(p), nil
}

// ranges liefert die beschriebenen Bereiche zwischen lo und hi, sortiert, zusammengefasst und an 4 KiB ausgerichtet.
func (o *overlay) ranges(lo, hi int64) [][2]int64 {
	var l [][2]int64
	for _, e := range o.ext {
		a, b := e.off&^4095, (e.off+int64(len(e.data))+4095)&^4095
		if a < lo {
			a = lo
		}
		if b > hi {
			b = hi
		}
		if a < b {
			l = append(l, [2]int64{a, b})
		}
	}
	sort.Slice(l, func(i, k int) bool { return l[i][0] < l[k][0] })
	var out [][2]int64
	for _, r := range l {
		if k := len(out) - 1; k >= 0 && r[0] <= out[k][0]+out[k][1] {
			if n := r[1] - out[k][0]; n > out[k][1] {
				out[k][1] = n
			}
			continue
		}
		out = append(out, [2]int64{r[0], r[1] - r[0]})
	}
	return out
}

func (o *overlay) take() []extent          { e := o.ext; o.ext = nil; return e }
func (o *overlay) Size() int64             { return o.size }
func (o *overlay) SectorSize() int         { return o.ss }
func (o *overlay) PhysicalSectorSize() int { return o.pss }
func (o *overlay) Sync() error             { return nil }
func (o *overlay) Close() error            { return nil }
func (o *overlay) Path() string            { return "journal" }
func (o *overlay) IsFile() bool            { return true }
func (o *overlay) Direct() bool            { return false }
func (o *overlay) Fd() uintptr             { return 0 }

// on liefert dasselbe Volume über einem anderen Laufwerk. BitLocker liest seine verschobenen ersten 8 KiB über das
// Laufwerk, mit dem es geöffnet wurde; hier wird nur geschrieben, deshalb reicht das.
func (v *Volume) on(d disk.Device) *Volume {
	return &Volume{src: d, off: v.off, size: v.size, sectorSize: v.sectorSize, ivOffset: v.ivOffset, ivStep: v.ivStep, c: v.c,
		mapSector: v.mapSector, mapWrite: v.mapWrite, holes: v.holes, kind: v.kind, key: v.key, rw: true}
}

// encryptChunk verschlüsselt plain (ab off im Volume) auf allen Kernen und liefert, was wohin zu schreiben ist.
func (v *Volume) encryptChunk(like *overlay, plain []byte, off int64) ([]extent, error) {
	parts := splitWork(len(plain))
	res := make([][]extent, len(parts))
	errs := make([]error, len(parts))
	var wg sync.WaitGroup
	for i, p := range parts {
		wg.Add(1)
		go func(i int, a, b int) {
			defer wg.Done()
			o := &overlay{size: like.size, ss: like.ss, pss: like.pss, capacity: b - a}
			_, errs[i] = v.on(o).WriteAt(plain[a:b], off+int64(a))
			res[i] = o.ext
		}(i, p[0], p[1])
	}
	wg.Wait()
	var out []extent
	for i := range parts {
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, res[i]...)
	}
	return out, nil
}

// splitWork teilt n Bytes an 64-KiB-Grenzen auf die Kerne auf.
func splitWork(n int) [][2]int {
	w := runtime.GOMAXPROCS(0)
	if w > 8 {
		w = 8
	}
	step := (n/w + 65535) &^ 65535
	if step == 0 {
		step = 65536
	}
	var out [][2]int
	for a := 0; a < n; a += step {
		b := a + step
		if b > n {
			b = n
		}
		out = append(out, [2]int{a, b})
	}
	return out
}

// ---------- Dateien des Journals ----------

const ipFileMagic = "FPTX1\x00\x00\x00"

func encodeExtents(tag int64, ext []extent) []byte {
	n := len(ipFileMagic) + 16
	for _, e := range ext {
		n += 16 + len(e.data)
	}
	b := make([]byte, 0, n+32)
	b = append(b, ipFileMagic...)
	b = append(b, le64(uint64(tag))...)
	b = append(b, le64(uint64(len(ext)))...)
	for _, e := range ext {
		b = append(b, le64(uint64(e.off))...)
		b = append(b, le64(uint64(len(e.data)))...)
		b = append(b, e.data...)
	}
	h := sha256.Sum256(b)
	return append(b, h[:]...)
}

func decodeExtents(b []byte) (int64, []extent, error) {
	bad := errors.New("Journaldatei unvollständig")
	if len(b) < len(ipFileMagic)+16+32 || string(b[:len(ipFileMagic)]) != ipFileMagic {
		return 0, nil, bad
	}
	body := b[:len(b)-32]
	if h := sha256.Sum256(body); !bytes.Equal(h[:], b[len(b)-32:]) {
		return 0, nil, bad
	}
	body = body[len(ipFileMagic):]
	tag, n := int64(binary.LittleEndian.Uint64(body)), binary.LittleEndian.Uint64(body[8:])
	body = body[16:]
	var ext []extent
	for ; n > 0; n-- {
		if len(body) < 16 {
			return 0, nil, bad
		}
		off, l := int64(binary.LittleEndian.Uint64(body)), binary.LittleEndian.Uint64(body[8:])
		body = body[16:]
		if l > uint64(len(body)) {
			return 0, nil, bad
		}
		ext = append(ext, extent{off, body[:l:l]})
		body = body[l:]
	}
	return tag, ext, nil
}

func syncParent(path string) {
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// writeFileSync ersetzt path atomar.
func writeFileSync(path string, b []byte) error {
	f, err := os.OpenFile(path+".neu", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err == nil {
		_, err = f.Write(b)
		if e := f.Sync(); err == nil {
			err = e
		}
		if e := f.Close(); err == nil {
			err = e
		}
	}
	if err == nil {
		err = os.Rename(path+".neu", path)
	}
	if err != nil {
		return fmt.Errorf("Journal schreiben: %w", err)
	}
	syncParent(path)
	return nil
}

func ipFiles(base string) (state, head, chunk, sums string) {
	return base + ".json", base + ".kopf", base + ".stueck", base + ".summen"
}

// RemoveInPlaceJournal räumt die Dateien eines Journals weg.
func RemoveInPlaceJournal(base string) {
	a, b, c, d := ipFiles(base)
	for _, f := range []string{a, b, c, d, a + ".neu", b + ".neu"} {
		os.Remove(f)
	}
}

// ReadInPlaceState liest den Stand eines Journals (Pfad ohne Endung).
func ReadInPlaceState(base string) (*InPlaceState, error) {
	f, _, _, _ := ipFiles(base)
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, err
	}
	st := &InPlaceState{}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("Journal %s ist beschädigt: %w", f, err)
	}
	if st.Version != 1 || st.ID == "" || st.Chunk <= 0 || st.Chunk > 1<<30 || st.Chunks <= 0 || st.VolSize <= 0 || st.VolSize > st.Size || st.Done < 0 || st.Done > st.Chunks ||
		(st.VolSize+st.Chunk-1)/st.Chunk != st.Chunks {
		return nil, fmt.Errorf("Journal %s enthält keinen gültigen Stand", f)
	}
	return st, nil
}

// InPlaceMarker erkennt an der Kennung ein Laufwerk, auf dem eine Verschlüsselung unterbrochen ist.
func InPlaceMarker(d disk.Device, off int64) string {
	b, err := disk.ReadSectors(d, off, 512)
	if err != nil || len(b) < 512 || !bytes.HasPrefix(b, []byte(ipMagic)) {
		return ""
	}
	id := string(b[len(ipMagic) : len(ipMagic)+32])
	if _, err := hex.DecodeString(id); err != nil {
		return ""
	}
	return id
}

// ---------- Ablauf ----------

type ipJob struct {
	d    disk.Device
	base string
	st   *InPlaceState
	opt  InPlaceOptions
	hdr  []extent // neue Schlüsselbereiche; der Laufwerksanfang ist der letzte
	head []byte   // Klartext der ersten ipHead Bytes des Dateisystems
	v    *Volume
	mac  []byte
	sums *os.File
}

func (j *ipJob) step(name string) error {
	if j.opt.hook != nil {
		return j.opt.hook(name)
	}
	return nil
}

func (j *ipJob) save() error {
	b, err := json.MarshalIndent(j.st, "", " ")
	if err != nil {
		return err
	}
	f, _, _, _ := ipFiles(j.base)
	if err := j.step("stand"); err != nil {
		return err
	}
	return writeFileSync(f, b)
}

// StartInPlace verschlüsselt das Dateisystem auf d (ein ganzes Volume, ab Byte 0). base: Journal ohne Endung, auf einem
// anderen Laufwerk.
func StartInPlace(d disk.Device, spec InPlaceSpec, base string, opt InPlaceOptions) error {
	if old, err := ReadInPlaceState(base); err == nil && old.Phase < 4 {
		return fmt.Errorf("im Journal %s steht noch eine unterbrochene Verschlüsselung", base)
	}
	vol, err := InPlaceVolSize(spec.Kind, d.Size(), d.SectorSize())
	if err != nil {
		return err
	}
	src := newOverlay(d) // Schattenkopie mit dem angepassten Dateisystem
	src.base = d
	if spec.Prepare != nil {
		if err := spec.Prepare(src, &spec); err != nil {
			return err
		}
	}
	if spec.ID == "" {
		spec.ID = NewInPlaceID()
	}
	o := newOverlay(d)
	var v *Volume
	switch spec.Kind {
	case "luks":
		c := spec.LUKS
		c.Cipher = spec.Cipher
		v, err = FormatLUKS2Device(o, []byte(spec.Password), c)
	case "veracrypt":
		v, err = FormatVeraCryptDevice(o, []byte(spec.Password), spec.Cipher)
	case "bitlocker":
		var mb, boot []byte
		mb, boot, _, err = bdeArtifacts(vol, int64(o.ss), spec.Hidden, spec.Password, spec.Recovery, spec.Cipher, spec.Layout)
		if err == nil {
			for _, m := range spec.Layout.Meta {
				o.ext = append(o.ext, extent{m, mb})
			}
			first := make([]byte, bdeHdrLen)
			copy(first, boot)
			o.ext = append(o.ext, extent{0, first})
			v, err = OpenBitLocker(o, 0, Credentials{Password: spec.Password})
		}
	}
	if err != nil {
		return err
	}
	if v.size != vol {
		return fmt.Errorf("interner Fehler: Volume %d statt %d Bytes", v.size, vol)
	}
	var hdr, first []extent
	for _, e := range o.take() {
		switch {
		case e.off == 0:
			first = append(first, e)
		case spec.Kind == "luks": // die gelöschte GPT-Zweitkopie am Ende – dort liegen jetzt Daten
		default:
			hdr = append(hdr, e)
		}
	}
	hdr = append(hdr, first...)
	st := &InPlaceState{Version: 1, ID: spec.ID, Kind: spec.Kind, Cipher: spec.Cipher, FS: spec.FS, Name: spec.Name,
		Size: d.Size(), Sector: o.ss, VolSize: vol, Chunk: ipChunk, Phase: 1}
	if opt.chunk > 0 {
		st.Chunk = opt.chunk
	}
	st.Overlap = v.off < st.Chunk
	st.Chunks = (vol + st.Chunk - 1) / st.Chunk
	head := disk.AlignedBuf(ipHead)
	if err := disk.ReadFull(src, head, 0); err != nil {
		return fmt.Errorf("Anfang des Laufwerks nicht lesbar: %w", err)
	}
	enc, err := v.encryptChunk(o, head, 0)
	if err != nil {
		return err
	}
	st.Prep = src.ranges(ipHead, vol)
	for _, r := range st.Prep {
		b := disk.AlignedBuf(int(r[1]))
		if err := disk.ReadFull(src, b, r[0]); err != nil {
			return err
		}
		e, err := v.encryptChunk(o, b, r[0])
		if err != nil {
			return err
		}
		enc = append(enc, e...)
	}
	// Reihenfolge in der Datei: erst die Schlüsselbereiche (Anzahl steht als Kennzahl davor), dann der Anfang
	RemoveInPlaceJournal(base)
	_, fHead, _, _ := ipFiles(base)
	if err := writeFileSync(fHead, encodeExtents(int64(len(hdr)), append(append([]extent(nil), hdr...), enc...))); err != nil {
		return err
	}
	j := &ipJob{d: d, base: base, st: st, opt: opt}
	if st.Overlap { // Platz gleich belegen: Eine volle Platte soll sich melden, bevor am Laufwerk etwas passiert
		_, _, f, _ := ipFiles(base)
		if err := writeFileSync(f, make([]byte, st.Chunk+1<<20)); err != nil {
			RemoveInPlaceJournal(base)
			return err
		}
	}
	if err := j.save(); err != nil {
		RemoveInPlaceJournal(base)
		return err
	}
	return j.run(spec.Password, true)
}

// ResumeInPlace setzt eine unterbrochene Verschlüsselung fort.
func ResumeInPlace(d disk.Device, base, password string, opt InPlaceOptions) error {
	st, err := ReadInPlaceState(base)
	if err != nil {
		return err
	}
	if d.Size() != st.Size {
		return fmt.Errorf("das Laufwerk passt nicht zum Journal (Größe %d statt %d Byte) – falsches Laufwerk?", d.Size(), st.Size)
	}
	return (&ipJob{d: d, base: base, st: st, opt: opt}).run(password, false)
}

func (j *ipJob) open(d disk.Device, pw string) (*Volume, error) {
	switch j.st.Kind {
	case "luks":
		return OpenLUKS(d, 0, []byte(pw))
	case "veracrypt":
		c := j.st.Cipher
		if c == "" {
			c = "AES"
		}
		return OpenVeraCryptOpts(d, 0, []byte(pw), false, VeraCryptOptions{Hash: "sha512", Cipher: c})
	case "bitlocker":
		return OpenBitLocker(d, 0, Credentials{Password: pw})
	}
	return nil, fmt.Errorf("Journal: Verfahren %q unbekannt", j.st.Kind)
}

func (j *ipJob) run(pw string, fresh bool) error {
	_, fHead, _, fSums := ipFiles(j.base)
	b, err := os.ReadFile(fHead)
	if err != nil {
		return fmt.Errorf("Journal lesen: %w", err)
	}
	n, ext, err := decodeExtents(b)
	if err != nil || n < 1 || n > int64(len(ext)) {
		return fmt.Errorf("Journal %s ist beschädigt", fHead)
	}
	j.hdr = ext[:n]
	o := newOverlay(j.d)
	o.ext = ext
	if j.v, err = j.open(o, pw); err != nil {
		return fmt.Errorf("%w (%v)", ErrInPlacePassword, err)
	}
	j.v.size = j.st.VolSize
	j.head = make([]byte, ipHead)
	if err := disk.ReadFull(j.v, j.head, 0); err != nil {
		return err
	}
	// Schlüssel für die Prüfsummen: aus dem Laufwerksschlüssel, so verraten sie nichts über den Inhalt
	k := make([]byte, 512)
	j.v.c.EncryptSector(k, 1<<40)
	m := sha256.Sum256(append([]byte("fpt-inplace"), k...))
	j.mac = m[:]
	if j.sums, err = os.OpenFile(fSums, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return err
	}
	defer j.sums.Close()

	if j.st.Phase == 1 {
		if err := j.mark(fresh); err != nil {
			return err
		}
		if err := j.convert(); err != nil {
			return err
		}
		j.st.Phase = 2
		if err := j.save(); err != nil {
			return err
		}
	}
	if j.st.Phase == 2 {
		if InPlaceMarker(j.d, 0) != j.st.ID {
			return errIPForeign
		}
		if err := j.verify(pw); err != nil {
			return err
		}
		j.st.Phase = 3
		if err := j.save(); err != nil {
			return err
		}
	}
	if j.st.Phase == 3 {
		if err := j.finish(pw); err != nil {
			return err
		}
		j.st.Phase = 4
		if err := j.save(); err != nil {
			return err
		}
	}
	j.sums.Close()
	RemoveInPlaceJournal(j.base)
	return nil
}

var errIPForeign = errors.New("das Laufwerk passt nicht zum Journal oder wurde inzwischen verändert – nichts geschrieben. Ist es das richtige Laufwerk?")

// mark ersetzt den Anfang des Dateisystems durch die Kennung. Der erste Sektor kommt zuerst: Fehlt die Kennung, ist
// sicher noch nichts verändert.
func (j *ipJob) mark(fresh bool) error {
	if InPlaceMarker(j.d, 0) != j.st.ID {
		if j.st.Done > 0 {
			return errIPForeign
		}
		if !fresh {
			return ErrInPlaceUntouched
		}
		s := disk.AlignedBuf(j.st.Sector)
		copy(s, ipMagic+j.st.ID+"\n\nEncryption by fpt (Festplatten-Toolkit) was interrupted here. Your files are still there.\n"+
			"DO NOT FORMAT! Continue on the same computer: fpt encrypt DEVICE --resume\n\n"+
			"Verschluesselung mit fpt unterbrochen, die Dateien sind noch da.\nNICHT FORMATIEREN! Am selben Rechner weitermachen.\n")
		if err := j.write("kennung", []extent{{0, s}}); err != nil {
			return err
		}
	}
	if j.st.Done == 0 {
		if _, ext, err := j.loadChunk(); err == nil && ext != nil {
			return nil // das erste Stück war schon unterwegs, der Anfang ist längst ersetzt
		}
		ext := []extent{{int64(j.st.Sector), make([]byte, ipHead-j.st.Sector)}}
		for _, r := range j.st.Prep { // das angepasste Dateisystem
			b := make([]byte, r[1])
			if err := disk.ReadFull(j.v, b, r[0]); err != nil {
				return err
			}
			ext = append(ext, extent{r[0], b})
		}
		return j.write("anfang", ext)
	}
	return nil
}

// write schreibt und wartet, bis es sicher auf dem Laufwerk steht.
func (j *ipJob) write(what string, ext []extent) error {
	for _, e := range ext {
		if err := j.step(what); err != nil {
			return err
		}
		b := disk.AlignedBuf(len(e.data)) // direkter Zugriff verlangt ausgerichteten Speicher
		copy(b, e.data)
		if err := disk.WriteSectors(j.d, e.off, b); err != nil {
			return fmt.Errorf("Schreiben bei Byte %d: %w", e.off, err)
		}
	}
	if err := j.step(what + "-sync"); err != nil {
		return err
	}
	return j.d.Sync()
}

func (j *ipJob) at(k int64) (off, n int64) { // von hinten nach vorn
	end := j.st.VolSize - k*j.st.Chunk
	off = end - j.st.Chunk
	if off < 0 {
		off = 0
	}
	return off, end - off
}

func (j *ipJob) loadChunk() (int64, []extent, error) {
	_, _, f, _ := ipFiles(j.base)
	b, err := os.ReadFile(f)
	if err != nil {
		return 0, nil, err
	}
	return decodeExtents(b)
}

func (j *ipJob) sum(plain []byte, off int64) []byte {
	for _, h := range j.v.holes { // gehört BitLocker und liest sich später als Nullen
		a, b := h[0]-off, h[1]-off
		if a < 0 {
			a = 0
		}
		if b > int64(len(plain)) {
			b = int64(len(plain))
		}
		for i := a; i < b; i++ {
			plain[i] = 0
		}
	}
	m := hmac.New(sha256.New, j.mac)
	m.Write(plain)
	return m.Sum(nil)
}

func (j *ipJob) convert() error {
	_, _, fChunk, _ := ipFiles(j.base)
	var cf *os.File
	if j.st.Overlap {
		var err error
		if cf, err = os.OpenFile(fChunk, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
			return err
		}
		defer cf.Close()
	}
	if j.opt.Progress != nil {
		n := j.st.Done * j.st.Chunk
		if n > j.st.VolSize {
			n = j.st.VolSize
		}
		j.opt.Progress("verschlüsseln", n, j.st.VolSize)
	}
	advance := func(k int64) error {
		j.st.Done = k + 1
		if err := j.save(); err != nil {
			return err
		}
		if j.opt.Progress != nil {
			off, _ := j.at(k)
			j.opt.Progress("verschlüsseln", j.st.VolSize-off, j.st.VolSize)
		}
		return nil
	}
	// Ein vollständig gesichertes Stück, das vielleicht nur halb am Laufwerk steht, zuerst fertig schreiben
	if k, ext, err := j.loadChunk(); err == nil && j.st.Overlap && k == j.st.Done && k < j.st.Chunks {
		if err := j.write("stueck", ext); err != nil {
			return err
		}
		if err := advance(k); err != nil {
			return err
		}
	}
	like := newOverlay(j.d)
	buf := disk.AlignedBuf(int(j.st.Chunk))
	for k := j.st.Done; k < j.st.Chunks; k++ {
		if j.opt.Stop != nil && j.opt.Stop() {
			return ErrInPlacePaused
		}
		off, n := j.at(k)
		p := buf[:n]
		if err := j.readSource(p, off); err != nil {
			return err
		}
		if off < ipHead {
			copy(p, j.head[off:])
		}
		h := j.sum(p, off)
		ext, err := j.v.encryptChunk(like, p, off)
		if err != nil {
			return err
		}
		if err := j.step("summen"); err != nil {
			return err
		}
		if _, err := j.sums.WriteAt(h, 32*k); err != nil {
			return fmt.Errorf("Journal schreiben: %w", err)
		}
		if err := j.sums.Sync(); err != nil {
			return fmt.Errorf("Journal schreiben: %w", err)
		}
		if cf != nil {
			b := encodeExtents(k, ext)
			err := j.step("journal")
			if err != nil { // Test: Abbruch mitten im Schreiben des Journals
				_, _ = cf.WriteAt(b[:len(b)/2], 0)
				return err
			}
			if _, err = cf.WriteAt(b, 0); err == nil {
				err = cf.Truncate(int64(len(b)))
			}
			if err == nil {
				err = cf.Sync()
			}
			if err != nil {
				return fmt.Errorf("Journal schreiben: %w", err)
			}
		}
		if err := j.write("stueck", ext); err != nil {
			return err
		}
		if err := advance(k); err != nil {
			return err
		}
	}
	return nil
}

func (j *ipJob) readSource(p []byte, off int64) error {
	err := disk.ReadFull(j.d, p, off)
	if err == nil {
		return nil
	}
	if !j.opt.SkipBad {
		return fmt.Errorf("Lesen bei Byte %d: %w", off, err)
	}
	ss := j.st.Sector
	for i := 0; i < len(p); i += ss {
		s := p[i : i+ss]
		var e error
		for try := 0; try < 3; try++ {
			if e = disk.ReadFull(j.d, s, off+int64(i)); e == nil {
				break
			}
		}
		if e != nil {
			for x := range s {
				s[x] = 0
			}
			if len(j.st.BadBytes) < 10000 {
				j.st.BadBytes = append(j.st.BadBytes, off+int64(i))
			}
		}
	}
	return nil
}

// verify liest alles zurück und entschlüsselt es mit dem Kennwort, so wie später jedes andere Programm.
func (j *ipJob) verify(pw string) error {
	o := newOverlay(j.d)
	o.base, o.ext = j.d, append([]extent(nil), j.hdr...)
	v, err := j.open(o, pw)
	if err != nil {
		return fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err)
	}
	p := make([]byte, j.st.Chunk)
	raw := disk.AlignedBuf(int(j.st.Chunk))
	want := make([]byte, 32)
	hdr := o.ext
	if j.opt.Progress != nil {
		j.opt.Progress("prüfen", 0, j.st.VolSize)
	}
	for k := int64(0); k < j.st.Chunks; k++ {
		if j.opt.Stop != nil && j.opt.Stop() {
			return ErrInPlacePaused
		}
		off, n := j.at(k)
		if err := disk.ReadFull(j.d, raw[:n], v.off+off); err != nil {
			return fmt.Errorf("Prüflesen bei Byte %d: %w", v.off+off, err)
		}
		o.ext = append([]extent{{v.off + off, raw[:n]}}, hdr...) // einmal am Stück lesen, auf allen Kernen entschlüsseln
		parts := splitWork(int(n))
		errs := make([]error, len(parts))
		var wg sync.WaitGroup
		for i, q := range parts {
			wg.Add(1)
			go func(i, a, b int) {
				defer wg.Done()
				errs[i] = disk.ReadFull(v.on(o), p[a:b], off+int64(a))
			}(i, q[0], q[1])
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				return fmt.Errorf("Prüflesen bei Byte %d: %w", off, err)
			}
		}
		if _, err := j.sums.ReadAt(want, 32*k); err != nil {
			return fmt.Errorf("Journal lesen: %w", err)
		}
		if !hmac.Equal(want, j.sum(p[:n], off)) {
			return fmt.Errorf("Prüfung: Die Daten bei Byte %d stimmen nicht mit dem Original überein. Das Laufwerk schreibt vermutlich fehlerhaft", v.off+off)
		}
		if j.opt.Progress != nil {
			j.opt.Progress("prüfen", j.st.VolSize-off, j.st.VolSize)
		}
	}
	return nil
}

// finish schreibt die Schlüsselbereiche und öffnet das fertige Laufwerk zur Probe.
func (j *ipJob) finish(pw string) error {
	first := j.hdr[len(j.hdr)-1].data
	if InPlaceMarker(j.d, 0) != j.st.ID {
		cur, err := disk.ReadSectors(j.d, 0, j.st.Sector)
		if err != nil {
			return err
		}
		if !bytes.Equal(cur, first[:len(cur)]) {
			return errIPForeign
		}
	}
	for _, e := range j.hdr {
		if err := j.write("kopf", []extent{e}); err != nil {
			return err
		}
	}
	v, err := j.open(j.d, pw)
	if err != nil {
		return fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err)
	}
	b := make([]byte, ipHead)
	if err := disk.ReadFull(v, b, 0); err != nil {
		return fmt.Errorf("Gegenprobe: %w", err)
	}
	if !bytes.Equal(j.sum(b, 0), j.sum(append([]byte(nil), j.head...), 0)) {
		return errors.New("Gegenprobe: Der Anfang des Dateisystems stimmt nicht")
	}
	return nil
}

// InPlaceKindName für Meldungen.
func InPlaceKindName(kind string) string {
	switch strings.ToLower(kind) {
	case "luks":
		return "LUKS2"
	case "veracrypt":
		return "VeraCrypt"
	}
	return "BitLocker"
}
