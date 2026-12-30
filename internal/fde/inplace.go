package fde

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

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
	// ErrInPlaceGone: Das Laufwerk antwortet nicht mehr; nach dem neuen Anstecken geht es weiter.
	ErrInPlaceGone = errors.New("das Laufwerk antwortet nicht mehr")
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
	Progress func(stage string, done, total int64) // stage: „verschlüsseln“, „entschlüsseln“ oder „prüfen“
	Stop     func() bool
	SkipBad  bool                    // unlesbare Sektoren durch Nullen ersetzen statt abzubrechen
	hook     func(step string) error // Tests: vor jedem Schreiben
	chunk    int64                   // Tests: andere Stückgröße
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

const ipFileMagic = "FPTX1\x00\x00\x00"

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
	if err := writeTwice(fHead, encodeExtents(int64(len(hdr)), append(append([]extent(nil), hdr...), enc...))); err != nil {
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
	if st.Decrypting() {
		return errors.New("in diesem Journal steht eine Entschlüsselung, keine Verschlüsselung")
	}
	done, err := resumable(d, base, st)
	if err != nil || done {
		return err
	}
	return (&ipJob{d: d, base: base, st: st, opt: opt}).run(password, false)
}

// resumable prüft, ob Laufwerk und Journal zusammengehören. done: Es war schon alles fertig.
func resumable(d disk.Device, base string, st *InPlaceState) (done bool, err error) {
	if d.Size() != st.Size {
		return false, fmt.Errorf("das Laufwerk passt nicht zum Journal (Größe %d statt %d Byte) – falsches Laufwerk?", d.Size(), st.Size)
	}
	id, err := ReadInPlaceMarker(d, 0)
	if err != nil {
		return false, fmt.Errorf("%w (%w)", ErrInPlaceGone, err)
	}
	marked := id == st.ID
	if st.Phase == 4 && !marked { // fertig und geprüft, nur das Aufräumen fehlt noch
		RemoveInPlaceJournal(base)
		return true, nil
	}
	if _, _, err := readHead(base); errors.Is(err, os.ErrNotExist) && !marked && st.Phase == 1 && st.Done == 0 {
		return false, ErrInPlaceUntouched // Rest eines verworfenen Anlaufs
	}
	return false, nil
}

var errIPForeign = errors.New("das Laufwerk passt nicht zum Journal oder wurde inzwischen verändert – nichts geschrieben. Ist es das richtige Laufwerk?")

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
