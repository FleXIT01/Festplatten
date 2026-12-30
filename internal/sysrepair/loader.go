package sysrepair

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// Layout beschreibt, was ein Startprogramm auf dem Laufwerk vorfindet.
type Layout struct {
	Table    string // gpt, mbr oder none
	ESP      string // Ordner, unter dem die EFI-Partition eingehängt ist, leer: keine
	BootCode []byte // erste 440 Bytes
	Areas    []Area // hierhin schreibt GRUB beim Start über das BIOS
}

// grubNames: So heißen GRUB und seine Teile in dieser Distribution.
type grubNames struct {
	dir, install string
	config       []string // Befehl, der das Startmenü baut
	bios, uefi   []string // Pakete, das wichtigste zuerst
	signed       bool     // für UEFI kommt GRUB fertig aus dem Paket, seine Teile liegen nicht unter /boot
}

// Area ist ein Bereich des Laufwerks in Bytes.
type Area struct{ Off, Len int64 }

const biosGrubGUID = "21686148-6449-6E6F-744E-656564454649"

// ReadLayout liest Startbereich und Partitionstabelle.
func ReadLayout(r io.ReaderAt, t *part.Table, sector int64) (Layout, error) {
	l := Layout{Table: t.Kind, BootCode: make([]byte, 440), Areas: []Area{{0, 440}}}
	if _, err := r.ReadAt(l.BootCode, 0); err != nil {
		return l, err
	}
	first := int64(2048 * 512)
	for _, p := range t.Partitions {
		start := int64(p.StartLBA) * sector
		if t.Kind == "gpt" && strings.EqualFold(p.TypeID, biosGrubGUID) {
			l.Areas = append(l.Areas, Area{start, int64(p.Sectors()) * sector})
		}
		if start < first {
			first = start
		}
	}
	if t.Kind == "mbr" && first > sector {
		l.Areas = append(l.Areas, Area{sector, first - sector})
	}
	return l, nil
}

func (l Layout) hasGrub() bool { return bytes.Contains(l.BootCode, []byte("GRUB")) }

// Targets sagt, für welche Startarten GRUB auf dieses System gehört. Ein fremder Startbereich (z. B. von Windows) bleibt
// unberührt, solange nichts dafür spricht, dass dort GRUB war.
func (l Layout) Targets(installed func(pkg string) bool, bootDir func(target string) bool) (bios, uefi bool) {
	bios = installed("grub-pc") || l.hasGrub() || bootDir("i386-pc")
	uefi = l.ESP != "" && (installed("grub-efi-amd64") || bootDir("x86_64-efi"))
	if !bios && !uefi {
		uefi = l.ESP != ""
		bios = len(l.Areas) > 1 && (l.Table == "gpt" || !uefi)
	}
	return bios && len(l.Areas) > 1, uefi
}

func checkPE(b []byte) bool {
	if len(b) < 0x100 || b[0] != 'M' || b[1] != 'Z' {
		return false
	}
	o := int(binary.LittleEndian.Uint32(b[0x3C:]) & 0xFFFFFF)
	return o+6 < len(b) && string(b[o:o+4]) == "PE\x00\x00" && binary.LittleEndian.Uint16(b[o+4:]) == 0x8664
}

// loaderFaults prüft die Startprogramme; leer heißt in Ordnung.
func loaderFaults(root string, g grubNames, l Layout, r io.ReaderAt, bios, uefi bool) []string {
	var out []string
	dir := g.dir
	if bios {
		if !l.hasGrub() {
			out = append(out, ui.T("im Startbereich des Laufwerks fehlt GRUB"))
		} else if !coreMatches(root, dir, l, r) {
			out = append(out, ui.T("GRUB im Startbereich ist beschädigt"))
		}
		out = append(out, moduleFaults(root, dir, "i386-pc")...)
	}
	if uefi {
		good := false
		for _, f := range glob(root, l.ESP+"/EFI", "*") {
			for _, n := range []string{"grubx64.efi", "shimx64.efi"} {
				b, err := readFile(root, f+"/"+n)
				if err != nil {
					continue
				}
				if !checkPE(b) {
					out = append(out, ui.Tf("%s ist beschädigt", f+"/"+n))
				} else if n == "grubx64.efi" {
					good = true
				}
			}
		}
		if !good {
			out = append(out, ui.T("auf der EFI-Partition fehlt GRUB"))
		}
		if !g.signed {
			out = append(out, moduleFaults(root, dir, "x86_64-efi")...)
		}
	}
	return append(out, configFaults(root, dir)...)
}

// coreMatches vergleicht den Hauptteil von GRUB im Startbereich mit der Kopie unter /boot/grub. Der erste Teil wird beim
// Installieren angepasst und zählt nicht.
func coreMatches(root, dir string, l Layout, r io.ReaderAt) bool {
	core, err := readFile(root, dir+"/i386-pc/core.img")
	if err != nil || len(core) < 8192 {
		return false
	}
	at := int64(binary.LittleEndian.Uint64(l.bootSector(r)[0x5C:]) & 0xFFFFFFFFFF * 512)
	got := make([]byte, len(core))
	if _, err := r.ReadAt(got, at); err != nil {
		return false
	}
	return bytes.Equal(core[4096:], got[4096:])
}

func (l Layout) bootSector(r io.ReaderAt) []byte {
	b := make([]byte, 512)
	_, _ = r.ReadAt(b, 0)
	return b
}

func glob(root, dir, pat string) []string {
	full, err := pkgrepo.Rooted(root, dir)
	if err != nil {
		return nil
	}
	l, _ := filepath.Glob(filepath.Join(full, pat))
	for i := range l {
		l[i] = path.Join(dir, filepath.Base(l[i]))
	}
	return l
}

// grubModules: die Teile von GRUB aus dem Paket. openSUSE hat dafür einen eigenen Ordner.
func grubModules(root, target string) []string {
	for _, d := range []string{"/usr/lib/grub/", "/usr/share/grub2/"} {
		if l := glob(root, d+target, "*.mod"); len(l) > 0 {
			return l
		}
	}
	return nil
}

// moduleFaults vergleicht die Teile von GRUB unter /boot mit denen aus dem Paket.
func moduleFaults(root, dir, target string) []string {
	src := grubModules(root, target)
	bad := 0
	for _, f := range src {
		a, err1 := readFile(root, f)
		b, err2 := readFile(root, dir+"/"+target+"/"+path.Base(f))
		if err1 == nil && (err2 != nil || !bytes.Equal(a, b)) {
			bad++
		}
	}
	if bad > 0 {
		return []string{ui.Tf("%d Teile von GRUB unter %s/%s fehlen oder sind beschädigt", bad, dir, target)}
	}
	return nil
}

// configFaults prüft das Startmenü: Alles, worauf es zeigt, muss es geben.
func configFaults(root, dir string) []string {
	b, err := readFile(root, dir+"/grub.cfg")
	if err != nil || !isText(b) || !bytes.Contains(b, []byte("menuentry")) && !bytes.Contains(b, []byte("blscfg")) {
		return []string{ui.T("das Startmenü (grub.cfg) fehlt oder ist beschädigt")}
	}
	var out []string
	kernels, seen := 0, map[string]bool{}
	b = otherSystems.ReplaceAll(b, nil)
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || !(strings.HasPrefix(f[0], "linux") || strings.HasPrefix(f[0], "initrd")) || !strings.HasPrefix(f[1], "/") {
			continue
		}
		kernels++
		for _, p := range f[1:] {
			if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "/dev/") {
				break
			}
			if !seen[p] && !bootFileExists(root, p) {
				out = append(out, ui.Tf("das Startmenü zeigt auf %s, das es nicht gibt", p))
			}
			seen[p] = true
			if strings.HasPrefix(f[0], "linux") {
				break
			}
		}
	}
	if m := unsteadyRoot.Find(b); m != nil && !wantsDeviceName(root) {
		out = append(out, ui.Tf("das Startmenü sucht das System unter %s, dieser Name kann sich bei jedem Start ändern", strings.TrimPrefix(strings.TrimSpace(string(m)), "root=")))
	}
	if kernels == 0 && !bytes.Contains(b, []byte("blscfg")) {
		out = append(out, ui.T("im Startmenü steht kein Kernel"))
	}
	return out
}

// otherSystems: Einträge für andere Systeme des Rechners. Deren Dateien liegen auf anderen Partitionen.
var otherSystems = regexp.MustCompile(`(?s)### BEGIN /etc/grub\.d/\d+_os-prober ###.*?### END /etc/grub\.d/\d+_os-prober ###`)

// unsteadyRoot: Namen nach der Reihenfolge, in der Laufwerke gefunden werden. Steckt ein Stick, heißt das zweite anders.
var unsteadyRoot = regexp.MustCompile(`(?m)\sroot=/dev/(?:sd|hd|vd|xvd|nvme|mmcblk)[a-z0-9]+`)

// wantsDeviceName: Der Besitzer hat solche Namen selbst eingestellt.
func wantsDeviceName(root string) bool {
	for _, f := range append(glob(root, "/etc/default/grub.d", "*.cfg"), "/etc/default/grub") {
		b, _ := readFile(root, f)
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); !strings.HasPrefix(l, "#") && (strings.Contains(l, "root=/dev/") || strings.HasPrefix(l, "GRUB_DISABLE_LINUX_UUID=") && strings.Contains(l, "true")) {
				return true
			}
		}
	}
	return false
}

// mountedSubvol nennt das btrfs-Subvolume, das bei dir eingehängt ist, z. B. /@/.snapshots/1/snapshot bei openSUSE.
func mountedSubvol(mountinfo, dir string) string {
	sub := ""
	for _, l := range strings.Split(mountinfo, "\n") {
		if f := strings.Fields(l); len(f) > 6 && unescapeMount(f[4]) == filepath.Clean(dir) && strings.Contains(l, " - btrfs ") {
			sub = strings.TrimSuffix(unescapeMount(f[3]), "/") // die letzte Zeile gilt, sie liegt obenauf
		}
	}
	return sub
}

func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// bootFileExists: Im Startmenü zählen Pfade ab dem Dateisystem, auf dem /boot liegt, bei btrfs samt Subvolume.
func bootFileExists(root, p string) bool {
	if strings.Contains(p, "memtest") {
		return true
	}
	cs := []string{p, "/boot" + p, strings.TrimPrefix(p, "/@"), strings.TrimPrefix(p, "/@rootfs"), strings.TrimPrefix(p, "/root")}
	if info, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if sub := mountedSubvol(string(info), root); sub != "" && strings.HasPrefix(p, sub+"/") {
			cs = append(cs, strings.TrimPrefix(p, sub))
		}
	}
	for _, c := range cs {
		if full, err := pkgrepo.Rooted(root, c); err == nil {
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				return true
			}
		}
	}
	return false
}

func isText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// NewFstab baut eine fstab aus dem, was eingehängt ist. sub: btrfs-Subvolume des Systems; more: was sonst noch dazugehört.
func NewFstab(here map[string]Ident, sub string, more []FstabEntry) []byte {
	out := "# Von fpt neu angelegt, weil die alte Datei fehlte oder zerstört war.\n"
	for _, d := range []string{"/", "/usr", "/var", "/boot", "/boot/efi", "/efi"} {
		v, ok := here[d]
		listed := false
		for _, e := range more {
			listed = listed || e.Dir == d
		}
		if !ok || listed || v.UUID == "" {
			continue
		}
		typ, _, _ := kernelFS(v.Type)
		opts, check := "defaults", "2"
		switch {
		case typ == "vfat":
			opts, check = "umask=0077", "1"
		case typ == "btrfs" || typ == "xfs":
			check = "0"
			if d == "/" && sub != "" {
				opts = "defaults,subvol=" + sub
			}
		case d == "/":
			check = "1"
		}
		out += FstabEntry{Spec: "UUID=" + v.UUID, Dir: d, Type: typ, Options: opts, Dump: "0", Check: check}.String() + "\n"
	}
	for _, e := range more {
		out += e.String() + "\n"
	}
	return []byte(out)
}
