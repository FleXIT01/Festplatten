// Package bcd baut den Startspeicher von Windows (BCD) neu, ohne dass Windows dafür laufen muss. Der BCD ist eine
// Registry-Datei: Unter „Objects“ liegt je Eintrag ein Schlüssel mit seinen Einstellungen („Elements“).
package bcd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/winreg"
)

// GUID in der Schreibweise auf dem Datenträger (die ersten drei Felder Little Endian).
type GUID [16]byte

func (g GUID) String() string {
	le := binary.LittleEndian
	return fmt.Sprintf("{%08x-%04x-%04x-%x-%x}", le.Uint32(g[:]), le.Uint16(g[4:]), le.Uint16(g[6:]), g[8:10], g[10:])
}

// Partition sagt Windows, wo ein Laufwerk liegt.
type Partition struct {
	MBR       bool
	Disk      GUID   // GPT: Kennung des Laufwerks
	Part      GUID   // GPT: Kennung der Partition
	Signature uint32 // MBR: Datenträgersignatur
	Offset    uint64 // MBR: Beginn der Partition in Byte
}

// device ist der Inhalt eines Geräte-Elements („partition=…“).
func (p Partition) device() []byte {
	le := binary.LittleEndian
	b := make([]byte, 0x58)
	le.PutUint32(b[0x10:], 6) // Partition, genau bezeichnet
	le.PutUint32(b[0x18:], 0x48)
	if p.MBR {
		le.PutUint64(b[0x20:], p.Offset)
		le.PutUint32(b[0x34:], 1)
		le.PutUint32(b[0x38:], p.Signature)
		return b
	}
	copy(b[0x20:], p.Part[:])
	copy(b[0x38:], p.Disk[:])
	return b
}

// System ist ein Windows, das im Startmenü stehen soll.
type System struct {
	Name         string // z. B. „Windows 11“
	Locale       string // z. B. „de-DE“
	Root         string // Ordner, normalerweise \Windows
	Where        Partition
	ID, ResumeID GUID // frei gewählt, aber verschieden
}

// Config beschreibt den ganzen Speicher. Das erste System startet von selbst.
type Config struct {
	UEFI    bool
	Boot    Partition // EFI-Partition oder die aktive Partition mit \bootmgr
	Systems []System
	Timeout uint64 // Sekunden, wenn mehrere Systeme zur Wahl stehen
}

// Feste Kennungen, die bei jedem Windows gleich sind.
const (
	bootmgr    = "{9dea862c-5cdd-4e70-acc1-f32b344d4795}"
	memdiag    = "{b2721d73-1db4-4c62-bf78-c548a880142d}"
	globalSet  = "{7ea2e1ac-2e61-4728-aaa3-896d9d0a9f0e}"
	loaderSet  = "{6efb52bf-1766-41db-a6b3-0ee5eff72bd7}"
	resumeSet  = "{1afa9c49-16ab-4a5c-901b-212802da9460}"
	debugSet   = "{4636856e-540f-4170-a130-a84776f4c654}"
	emsSet     = "{0ce4991b-e6b3-4b16-b23c-5e0d9250e5d9}"
	badMemory  = "{5189b25c-5558-4bf2-bca4-289b11bd29e2}"
	hypervisor = "{7ff607e0-4395-11db-b0de-0800200c9a66}"
)

type object struct{ n *winreg.Node }

func (o object) set(element uint32, typ uint32, data []byte) {
	e := o.n.Child("Elements").Child(fmt.Sprintf("%08x", element))
	e.Values = []winreg.Value{{Name: "Element", Type: typ, Data: data}}
}

func (o object) text(e uint32, s string)       { o.set(e, winreg.RegSZ, winreg.UTF16(s)) }
func (o object) part(e uint32, p Partition)    { o.set(e, winreg.RegBinary, p.device()) }
func (o object) number(e uint32, vs ...uint64) { o.set(e, winreg.RegBinary, numbers(vs)) }
func (o object) yes(e uint32)                  { o.set(e, winreg.RegBinary, []byte{1}) }

func (o object) list(e uint32, ids ...string) {
	var b []byte
	for _, s := range ids {
		b = append(b, winreg.UTF16(s)...)
	}
	o.set(e, winreg.RegMultiSZ, append(b, 0, 0))
}

func numbers(vs []uint64) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.LittleEndian.AppendUint64(b, v)
	}
	return b
}

// Build liefert die fertige Datei.
func Build(c Config, now time.Time) ([]byte, error) {
	if len(c.Systems) == 0 {
		return nil, errors.New("kein Windows für das Startmenü")
	}
	root := &winreg.Node{Name: "NewStoreRoot"}
	root.Child("Description").Values = []winreg.Value{
		{Name: "KeyName", Type: winreg.RegSZ, Data: winreg.UTF16("BCD00000000")},
		{Name: "System", Type: winreg.RegDWORD, Data: []byte{1, 0, 0, 0}},
		{Name: "TreatAsSystem", Type: winreg.RegDWORD, Data: []byte{1, 0, 0, 0}},
	}
	objects := root.Child("Objects")
	add := func(id string, typ uint32) object {
		n := objects.Child(id)
		n.Child("Description").Values = []winreg.Value{{Name: "Type", Type: winreg.RegDWORD, Data: binary.LittleEndian.AppendUint32(nil, typ)}}
		return object{n}
	}
	settings(add)

	ext := ".exe"
	if c.UEFI {
		ext = ".efi"
	}
	locale := c.Systems[0].Locale
	var order []string
	for _, s := range c.Systems {
		if s.ID == s.ResumeID || s.ID == (GUID{}) || s.ResumeID == (GUID{}) {
			return nil, errors.New("BCD: Kennung fehlt oder ist doppelt")
		}
		dir := strings.TrimRight(s.Root, `\`)
		l := add(s.ID.String(), 0x10200003)
		l.part(0x11000001, s.Where)
		l.text(0x12000002, dir+`\system32\winload`+ext)
		l.text(0x12000004, s.Name)
		l.text(0x12000005, s.Locale)
		l.list(0x14000006, loaderSet)
		l.part(0x21000001, s.Where)
		l.text(0x22000002, dir)
		l.text(0x23000003, s.ResumeID.String())
		l.number(0x25000020, 0) // Datenausführungsverhinderung: OptIn
		l.number(0x250000c2, 1) // Startmenü im neuen Stil
		if c.UEFI {
			l.yes(0x16000060)
			l.number(0x17000077, 0x15000075)
		}
		r := add(s.ResumeID.String(), 0x10200004)
		r.part(0x11000001, s.Where)
		r.text(0x12000002, dir+`\system32\winresume`+ext)
		r.text(0x12000004, "Windows Resume Application")
		r.text(0x12000005, s.Locale)
		r.list(0x14000006, resumeSet)
		r.part(0x21000001, s.Where)
		r.text(0x22000002, `\hiberfil.sys`)
		r.number(0x25000008, 1)
		if c.UEFI {
			r.yes(0x16000060)
			r.number(0x17000077, 0x15000075)
		}
		order = append(order, s.ID.String())
	}

	m := add(bootmgr, 0x10100002)
	m.part(0x11000001, c.Boot)
	if c.UEFI {
		m.text(0x12000002, `\EFI\Microsoft\Boot\bootmgfw.efi`)
	}
	m.text(0x12000004, "Windows Boot Manager")
	m.text(0x12000005, locale)
	m.list(0x14000006, globalSet)
	m.text(0x23000003, order[0])
	m.text(0x23000006, c.Systems[0].ResumeID.String())
	m.list(0x24000001, order...)
	m.list(0x24000010, memdiag)
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 30
	}
	m.number(0x25000004, timeout)

	d := add(memdiag, 0x10200005)
	d.part(0x11000001, c.Boot)
	d.text(0x12000002, map[bool]string{true: `\EFI\Microsoft\Boot\memtest.efi`, false: `\boot\memtest.exe`}[c.UEFI])
	d.text(0x12000004, "Windows Memory Diagnostic")
	d.text(0x12000005, locale)
	d.list(0x14000006, globalSet)
	d.yes(0x1600000b)
	return winreg.Build(root, "BCD", now)
}

// settings sind die gemeinsamen Vorgaben, auf die sich alle Einträge berufen.
func settings(add func(string, uint32) object) {
	add(globalSet, 0x20100000).list(0x14000006, debugSet, emsSet, badMemory)
	add(loaderSet, 0x20200003).list(0x14000006, globalSet, hypervisor)
	add(resumeSet, 0x20200004).list(0x14000006, globalSet)
	add(debugSet, 0x20100000).number(0x15000011, 4) // Fehlersuche: lokal
	add(emsSet, 0x20100000).set(0x16000020, winreg.RegBinary, []byte{0})
	add(badMemory, 0x20100000)
	h := add(hypervisor, 0x20200003)
	h.number(0x250000f3, 0)
	h.number(0x250000f4, 1)
	h.number(0x250000f5, 115200)
}
