package sysrepair

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- Windows 7 signiert noch so; hier geht es um Beschädigung, nicht um Fälschung
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/bcd"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/winreg"
)

// Windows startet in drei Schritten: Startprogramm (EFI-Partition oder \bootmgr), Startmenü (BCD), dann winload aus dem
// Windows-Ordner. Alles für die ersten zwei Schritte liegt noch einmal in \Windows\Boot, nur das Startmenü muss fpt bauen.

//go:embed mbr/mbr.bin
var mbrCode []byte

// WinRoot ist ein gefundenes Windows.
type WinRoot struct {
	Dir   string // eingehängt
	Where bcd.Partition
	Name  string // „Windows 11“
	Lang  string // „de-DE“
	CA23  bool   // Secure Boot nur noch mit den Schlüsseln von 2023
}

// WinBoot ist der Startbereich, der zu einem oder mehreren Windows gehört.
type WinBoot struct {
	Dir     string // eingehängte EFI-Partition oder aktive Partition
	UEFI    bool
	Where   bcd.Partition
	Systems []WinRoot // das erste startet von selbst
}

// fold sucht einen Pfad ohne Rücksicht auf Groß- und Kleinschreibung, wie Windows.
func fold(root, p string) (string, error) {
	cur := root
	for _, part := range strings.Split(strings.Trim(p, "/"), "/") {
		if part == "" {
			continue
		}
		next := filepath.Join(cur, part)
		if _, err := os.Lstat(next); err != nil {
			l, err := os.ReadDir(cur)
			if err != nil {
				return "", err
			}
			next = ""
			for _, e := range l {
				if strings.EqualFold(e.Name(), part) {
					next = filepath.Join(cur, e.Name())
				}
			}
			if next == "" {
				return "", fmt.Errorf("%s: %w", p, fs.ErrNotExist)
			}
		}
		if st, err := os.Lstat(next); err != nil {
			return "", err
		} else if st.Mode()&os.ModeSymlink != 0 { // führt vielleicht aus dem kaputten System hinaus
			return "", fmt.Errorf("%s ist eine Verknüpfung", p)
		}
		cur = next
	}
	return cur, nil
}

func readFold(root, p string, max int64) ([]byte, error) {
	f, err := fold(root, p)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(f)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > max {
		return nil, fmt.Errorf("%s ist keine lesbare Datei", p)
	}
	return os.ReadFile(f)
}

// ReadWinRoot liest, was das Startmenü über ein Windows wissen muss.
func ReadWinRoot(dir string, where bcd.Partition) WinRoot {
	w := WinRoot{Dir: dir, Where: where, Name: "Windows", Lang: "en-US"}
	if b, err := readFold(dir, "/Windows/System32/config/SOFTWARE", 1<<30); err == nil {
		if h, err := winreg.Open(b); err == nil {
			cv := h.Key(`Microsoft\Windows NT\CurrentVersion`)
			build := 0
			_, _ = fmt.Sscan(cv.String("CurrentBuild"), &build)
			f := strings.Fields(cv.String("ProductName"))
			switch {
			case len(f) >= 2 && f[0] == "Windows" && f[1] == "10" && build >= 22000:
				w.Name = "Windows 11"
			case len(f) >= 2 && f[0] == "Windows":
				w.Name = strings.Join(f[:2], " ")
			}
		}
	}
	b, err := readFold(dir, "/Windows/System32/config/SYSTEM", 1<<30)
	if err != nil {
		return w
	}
	h, err := winreg.Open(b)
	if err != nil {
		return w
	}
	set := "ControlSet001"
	if n, ok := h.Key("Select").Uint("Current"); ok && n > 0 && n < 1000 {
		set = fmt.Sprintf("ControlSet%03d", n)
	}
	for _, k := range h.Key(set + `\Control\MUI\UILanguages`).Subkeys() {
		if n := k.Name(); path.Base(n) == n && !strings.Contains(n, `\`) {
			if _, err := fold(dir, "/Windows/Boot/EFI/"+n); err == nil {
				w.Lang = n
				break
			}
		}
	}
	n, _ := h.Key(set + `\Control\SecureBoot\Servicing`).Uint("WindowsUEFICA2023Capable")
	w.CA23 = n == 2
	return w
}

// bootFiles sagt, welche Datei aus dem Windows-Ordner wohin gehört. Seit 2024 gibt es manche in zwei Fassungen, je nach
// Secure-Boot-Schlüssel („_EX“): Die erste in der Liste ist die richtige, die andere aber auch heil.
func (w *WinBoot) bootFiles() (map[string][]string, error) {
	win := w.Systems[0]
	out := map[string][]string{}
	from, to := "PCAT", "/Boot"
	if w.UEFI {
		from, to = "EFI", "/EFI/Microsoft/Boot"
	}
	for _, d := range []struct {
		from, to string
		must     bool
	}{{from, to, true}, {"Fonts", to + "/Fonts", false}, {"Resources", to + "/Resources", false}} { // Windows 7 hat noch keine Resources
		if err := collect(win.Dir, d.from, d.to, false, false, out); err != nil && (d.must || !errors.Is(err, fs.ErrNotExist)) {
			return nil, fmt.Errorf("die Vorlage der Startdateien in \\Windows\\Boot fehlt: %w", err)
		}
		if w.UEFI {
			if err := collect(win.Dir, d.from+"_EX", d.to, true, win.CA23, out); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
	}
	for _, f := range keys(out) {
		switch src := out[f]; f {
		case "/efi/microsoft/boot/bootmgfw.efi":
			out["/efi/boot/"+bootName(src)] = src
		case "/efi/microsoft/boot/boot.pnd.stl": // wartet nur auf ein Update
			delete(out, f)
		case "/boot/bootmgr", "/boot/bootnxt":
			delete(out, f)
			out[strings.TrimPrefix(f, "/boot")] = src
		}
	}
	return out, nil
}

// bootName ist der Name, unter dem UEFI das Startprogramm ohne eigenen Eintrag findet. Er hängt vom Prozessor ab, für den
// dieses Windows gebaut ist.
func bootName(src []string) string {
	for _, f := range src {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for m, name := range map[uint16]string{arm64.pe: "bootaa64.efi", 0x014C: "bootia32.efi"} {
			if (machine{pe: m}).checkPE(b) {
				return name
			}
		}
	}
	return "bootx64.efi"
}

// collect trägt einen Ordner aus \Windows\Boot ein. Die Ziele stehen klein geschrieben in out.
func collect(root, from, to string, ex, first bool, out map[string][]string) error {
	dir, err := fold(root, "/Windows/Boot/"+from)
	if err != nil {
		return err
	}
	return filepath.WalkDir(dir, func(f string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(dir, f)
		if err != nil {
			return err
		}
		rel = strings.ToLower(filepath.ToSlash(rel))
		if ex {
			rel = strings.Replace(rel, "_ex.", ".", 1)
		}
		k := path.Join(strings.ToLower(to), rel)
		if first {
			out[k] = append([]string{f}, out[k]...)
		} else {
			out[k] = append(out[k], f)
		}
		return nil
	})
}

func keys(m map[string][]string) (out []string) {
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PEState prüft ein Windows-Programm an der eigenen Signatur.
func PEState(b []byte) error {
	if len(b) < 0x100 || b[0] != 'M' || b[1] != 'Z' {
		return errors.New("kein Programm")
	}
	le := binary.LittleEndian
	pe := int64(le.Uint32(b[0x3C:]))
	if pe+0x18+0xA8 > int64(len(b)) || string(b[pe:pe+4]) != "PE\x00\x00" {
		return errors.New("Kopf beschädigt")
	}
	opt := pe + 0x18
	dir := opt + 0x80 // Eintrag „Certificate Table“
	switch le.Uint16(b[opt:]) {
	case 0x20b:
		dir = opt + 0x90
	case 0x10b:
	default:
		return errors.New("Kopf beschädigt")
	}
	off, size := int64(le.Uint32(b[dir:])), int64(le.Uint32(b[dir+4:]))
	if off == 0 { // Signatur steht in einem Katalog
		return nil
	}
	if off < dir+8 || size < 16 || off+size > int64(len(b)) {
		return errors.New("Signatur abgeschnitten")
	}
	sum := opt + 0x40
	h2, h1 := sha256.New(), sha1.New() // #nosec G401
	for _, p := range [][]byte{b[:sum], b[sum+4 : dir], b[dir+8 : off]} {
		h2.Write(p)
		h1.Write(p)
	}
	cert := b[off : off+size]
	if bytes.Contains(cert, h2.Sum(nil)) || bytes.Contains(cert, h1.Sum(nil)) {
		return nil
	}
	return errors.New("Inhalt passt nicht zur Signatur")
}

func isProgram(f string) bool {
	e := strings.ToLower(path.Ext(f))
	return e == ".efi" || e == ".exe" || e == ".dll"
}

// fileFaults nennt Startdateien, die fehlen oder beschädigt sind.
func (w *WinBoot) fileFaults(files map[string][]string) (bad []string, err error) {
	for _, f := range keys(files) {
		b, err := readFold(w.Dir, f, 64<<20)
		ok := err == nil && isProgram(f) && PEState(b) == nil // darf eine andere Fassung sein
		for _, src := range files[f] {
			if ok || err != nil {
				break
			}
			want, err := os.ReadFile(src)
			if err != nil {
				return nil, err
			}
			ok = bytes.Equal(b, want)
		}
		if !ok {
			bad = append(bad, f)
		}
	}
	return bad, nil
}

func (w *WinBoot) storePath() string {
	if w.UEFI {
		return "/EFI/Microsoft/Boot/BCD"
	}
	return "/Boot/BCD"
}

// storeFault prüft das Startmenü. Nach dem Klonen zeigt es oft noch auf das alte Laufwerk.
func (w *WinBoot) storeFault() error {
	b, err := readFold(w.Dir, w.storePath(), 64<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("das Startmenü (BCD) fehlt")
	}
	if err != nil {
		return err
	}
	s, err := bcd.Read(b)
	if err != nil {
		return fmt.Errorf("das Startmenü (BCD) ist beschädigt: %w", err)
	}
	if s.Boot != nil && *s.Boot != w.Where {
		return errors.New("das Startmenü (BCD) zeigt auf ein anderes Laufwerk")
	}
	for _, e := range s.Entries {
		if !e.Windows || e.ID != s.Default && s.Default != "" {
			continue
		}
		if e.Where == nil { // z. B. Windows in einer VHD-Datei; darüber weiß fpt nichts
			return nil
		}
		for _, sys := range w.Systems {
			if *e.Where == sys.Where {
				return nil
			}
		}
	}
	return errors.New("das Startmenü (BCD) zeigt auf kein vorhandenes Windows")
}

// Faults untersucht alles und ändert nichts.
func (w *WinBoot) Faults() (out []string, err error) {
	files, err := w.bootFiles()
	if err != nil {
		return nil, err
	}
	bad, err := w.fileFaults(files)
	if err != nil {
		return nil, err
	}
	if len(bad) > 0 {
		out = append(out, ui.Tf("%d Startdateien von Windows fehlen oder sind beschädigt, z. B. %s", len(bad), bad[0]))
	}
	if err := w.storeFault(); err != nil {
		out = append(out, err.Error())
	}
	return out, nil
}

// KernelFaults prüft die Teile von Windows, die nach dem Startmenü kommen.
func (s WinRoot) KernelFaults(uefi bool) (out []string) {
	load := "winload.exe"
	if uefi {
		load = "winload.efi"
	}
	for _, f := range []string{load, "ntoskrnl.exe", "hal.dll", "ntdll.dll"} {
		b, err := readFold(s.Dir, "/Windows/System32/"+f, 256<<20)
		if err == nil {
			err = PEState(b)
		}
		if errors.Is(err, fs.ErrNotExist) {
			err = errors.New("fehlt")
		}
		if err != nil {
			out = append(out, ui.Tf("Windows selbst ist beschädigt: \\Windows\\System32\\%s (%v)", f, err))
		}
	}
	for _, f := range []string{"SYSTEM", "SOFTWARE"} {
		b, err := readFold(s.Dir, "/Windows/System32/config/"+f, 1<<30)
		if err == nil {
			_, err = winreg.Open(b)
		}
		if err != nil {
			out = append(out, ui.Tf("die Registry von Windows ist beschädigt: %s", f))
		}
	}
	return out
}

// Repair legt fehlende und beschädigte Teile neu an. Alles Alte liegt danach in der Sicherung von t.
func (w *WinBoot) Repair(t *Txn, now time.Time, log func(string, ...any)) error {
	files, err := w.bootFiles()
	if err != nil {
		return err
	}
	bad, err := w.fileFaults(files)
	if err != nil {
		return err
	}
	for _, f := range bad {
		b, err := os.ReadFile(files[f][0])
		if err != nil {
			return err
		}
		if isProgram(f) {
			if err := PEState(b); err != nil {
				return fmt.Errorf("auch die Vorlage %s in \\Windows\\Boot ist beschädigt: %w", path.Base(f), err)
			}
		}
		if err := t.WriteFile(w.existing(f), bytes.NewReader(b), nil); err != nil {
			return err
		}
	}
	if len(bad) > 0 {
		log("%d Startdateien von Windows ersetzt.", len(bad))
	}
	why := w.storeFault()
	if why == nil {
		return nil
	}
	c := bcd.Config{UEFI: w.UEFI, Boot: w.Where}
	for _, s := range w.Systems {
		var id, resume bcd.GUID
		if err := newID(&id); err != nil {
			return err
		}
		if err := newID(&resume); err != nil {
			return err
		}
		c.Systems = append(c.Systems, bcd.System{Name: s.Name, Locale: s.Lang, Root: `\Windows`, Where: s.Where, ID: id, ResumeID: resume})
	}
	b, err := bcd.Build(c, now)
	if err != nil {
		return err
	}
	log("Ich baue das Startmenü von Windows neu.")
	for _, ext := range []string{".LOG", ".LOG1", ".LOG2"} { // gehören zum alten Stand, Windows würde sie einspielen
		if err := t.Remove(w.existing(w.storePath() + ext)); err != nil {
			return err
		}
	}
	return t.WriteFile(w.existing(w.storePath()), bytes.NewReader(b), nil)
}

// existing übernimmt die Schreibweise vorhandener Ordner und Dateien.
func (w *WinBoot) existing(p string) string {
	out := "/"
	for _, part := range strings.Split(strings.Trim(p, "/"), "/") {
		if f, err := fold(w.Dir, path.Join(out, part)); err == nil {
			part = filepath.Base(f)
		}
		out = path.Join(out, part)
	}
	return out
}

func newID(g *bcd.GUID) error {
	if _, err := rand.Read(g[:]); err != nil {
		return err
	}
	g[7] = g[7]&0x0F | 0x40
	g[8] = g[8]&0x3F | 0x80
	return nil
}
