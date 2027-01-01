// Package osdetect erkennt, welches Betriebssystem auf einem Dateisystem installiert ist: Windows
// (Version, Edition, Build, Computername aus der Registry), Linux (os-release), macOS
// (SystemVersion.plist), Android (build.prop) sowie Start- und Wiederherstellungspartitionen.
// Es wird nur gelesen.
package osdetect

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/winreg"
)

// KV ist eine Detailzeile.
type KV struct {
	K string `json:"k"`
	V string `json:"v"`
}

// Result ist ein gefundenes System.
type Result struct {
	Family  string `json:"family"` // windows, linux, macos, android, boot, recovery
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Details []KV   `json:"details,omitempty"`
}

// Title: Name und Version in einer Zeile.
func (r Result) Title() string {
	if r.Version == "" {
		return r.Name
	}
	return r.Name + " " + r.Version
}

type index struct {
	fs    fsx.Recoverer
	files map[string]*fsx.FileEntry // Pfad klein, ohne führenden Schrägstrich
	dirs  map[string]bool
}

// maxHive: größere SOFTWARE-Hives gibt es praktisch nicht; schützt vor kaputten Größenangaben.
const maxHive = 512 << 20

func (ix *index) read(p string, max int64) []byte {
	f := ix.files[p]
	if f == nil || f.Size <= 0 || f.Size > max {
		return nil
	}
	var buf bytes.Buffer
	if err := ix.fs.Recover(f, &buf); err != nil && buf.Len() == 0 {
		return nil
	}
	b := buf.Bytes()
	if int64(len(b)) > f.Size {
		b = b[:f.Size]
	}
	return b
}

// find liefert alle Pfade, die auf suffix enden (höchstens depth Ordner davor, z. B. btrfs-Subvolumes
// „@/etc/os-release“ oder die UUID-Ordner der APFS-Preboot-Volumes).
func (ix *index) find(suffix string, depth int) []string {
	var out []string
	for p := range ix.files {
		if p == suffix {
			out = append(out, p)
			continue
		}
		if strings.HasSuffix(p, "/"+suffix) && strings.Count(strings.TrimSuffix(p, suffix), "/") <= depth {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) < len(out[j]) || len(out[i]) == len(out[j]) && out[i] < out[j] })
	return out
}

// Inspect sucht nach installierten Systemen: gezielt, wo das Dateisystem es kann, sonst über die ganze Dateiliste. Ist beim
// gezielten Lesen ein Ordner beschädigt und kein System gefunden, hilft auch dort die ganze Liste (bei NTFS die MFT).
func Inspect(l fsx.Lister) ([]Result, error) {
	rec, ok := l.(fsx.Recoverer)
	if !ok {
		return nil, fmt.Errorf("%s: Dateien nicht lesbar", l.Kind())
	}
	if b, ok := l.(fsx.Browser); ok {
		ix, damaged := quickIndex(rec, b)
		out := evaluate(ix)
		if !damaged || hasSystem(out) {
			return out, nil
		}
	}
	return inspectList(l, rec)
}

func hasSystem(rs []Result) bool {
	for _, r := range rs {
		if r.Family != "boot" && r.Family != "recovery" {
			return true
		}
	}
	return false
}

func inspectList(l fsx.Lister, rec fsx.Recoverer) ([]Result, error) {
	files, err := l.List(false, nil)
	if err != nil {
		return nil, err
	}
	ix := &index{fs: rec, files: map[string]*fsx.FileEntry{}, dirs: map[string]bool{}}
	for _, f := range files {
		if f.Deleted {
			continue
		}
		p := strings.ToLower(strings.TrimLeft(strings.ReplaceAll(f.Path, "\\", "/"), "/"))
		if f.Dir {
			ix.dirs[p] = true
			continue
		}
		if old := ix.files[p]; old == nil || old.Size == 0 {
			ix.files[p] = f
		}
	}
	return evaluate(ix), nil
}

func evaluate(ix *index) []Result {
	var out []Result
	add := func(r *Result) {
		if r == nil {
			return
		}
		for _, o := range out {
			if o.Family == r.Family && o.Title() == r.Title() {
				return
			}
		}
		out = append(out, *r)
	}
	add(windows(ix))
	for _, r := range linux(ix) {
		add(r)
	}
	add(macos(ix))
	add(android(ix))
	if len(out) == 0 {
		add(linuxBoot(ix))
	}
	add(efi(ix))
	add(winre(ix))
	return out
}

// ---------- Windows ----------

func windows(ix *index) *Result {
	hives := ix.find("windows/system32/config/software", 1)
	if len(hives) == 0 {
		return nil
	}
	root := strings.TrimSuffix(hives[0], "windows/system32/config/software")
	r := &Result{Family: "windows", Name: "Windows"}
	h, err := winreg.Open(ix.read(hives[0], maxHive))
	if err != nil {
		if ix.files[root+"windows/system32/ntoskrnl.exe"] != nil {
			r.Details = append(r.Details, KV{"Hinweis", "Version nicht lesbar (Registry beschädigt oder nicht lesbar)"})
			return r
		}
		return nil
	}
	cv := h.Key(`Microsoft\Windows NT\CurrentVersion`)
	if cv == nil {
		return nil
	}
	name := cv.String("ProductName")
	build, _ := strconv.Atoi(cv.String("CurrentBuild"))
	if build == 0 {
		build, _ = strconv.Atoi(cv.String("CurrentBuildNumber"))
	}
	// Windows 11 trägt in ProductName weiterhin „Windows 10 …“ – maßgeblich ist die Build-Nummer.
	if build >= 22000 && strings.HasPrefix(name, "Windows 10") {
		name = "Windows 11" + strings.TrimPrefix(name, "Windows 10")
	}
	if name != "" {
		r.Name = name
	}
	ver := cv.String("DisplayVersion")
	if ver == "" {
		ver = cv.String("ReleaseId")
	}
	if sp := cv.String("CSDVersion"); sp != "" { // Windows 7/8: „Service Pack 1“
		ver = strings.TrimSpace(ver + " " + sp)
	}
	if build > 0 {
		b := strconv.Itoa(build)
		if ubr, ok := cv.Uint("UBR"); ok {
			b += "." + strconv.FormatUint(ubr, 10)
		}
		ver = strings.TrimSpace(ver + " (Build " + b + ")")
	}
	r.Version = ver
	if e := cv.String("EditionID"); e != "" {
		r.Details = append(r.Details, KV{"Edition", e})
	}
	if t, ok := cv.Uint("InstallDate"); ok && t > 0 {
		r.Details = append(r.Details, KV{"Installiert am", time.Unix(int64(t), 0).UTC().Format("02.01.2006")})
	}
	if root != "" {
		r.Details = append(r.Details, KV{"Ordner", "/" + strings.TrimSuffix(root, "/")})
	}
	if sys, err := winreg.Open(ix.read(root+"windows/system32/config/system", maxHive)); err == nil {
		cs := "ControlSet001"
		if n, ok := sys.Key("Select").Uint("Current"); ok && n > 0 && n < 1000 {
			cs = fmt.Sprintf("ControlSet%03d", n)
		}
		if n := sys.Key(cs + `\Control\ComputerName\ComputerName`).String("ComputerName"); n != "" {
			r.Details = append(r.Details, KV{"Computername", n})
		}
		switch sys.Key(cs + `\Control\Session Manager\Environment`).String("PROCESSOR_ARCHITECTURE") {
		case "AMD64":
			r.Details = append(r.Details, KV{"Architektur", "64-Bit (x64)"})
		case "ARM64":
			r.Details = append(r.Details, KV{"Architektur", "64-Bit (ARM)"})
		case "x86":
			r.Details = append(r.Details, KV{"Architektur", "32-Bit (x86)"})
		}
	}
	return r
}

func winre(ix *index) *Result {
	for _, p := range []string{"recovery/windowsre/winre.wim"} {
		if ix.files[p] != nil {
			return &Result{Family: "recovery", Name: "Windows-Wiederherstellungsumgebung (WinRE)"}
		}
	}
	return nil
}

// ---------- EFI-Systempartition ----------

var efiNames = map[string]string{
	"microsoft": "Windows Boot Manager", "ubuntu": "Ubuntu", "debian": "Debian", "fedora": "Fedora", "opensuse": "openSUSE",
	"centos": "CentOS", "redhat": "Red Hat", "rocky": "Rocky Linux", "almalinux": "AlmaLinux", "arch": "Arch Linux",
	"manjaro": "Manjaro", "linuxmint": "Linux Mint", "pop": "Pop!_OS", "elementary": "elementary OS", "kali": "Kali Linux",
	"gentoo": "Gentoo", "nixos": "NixOS", "systemd": "systemd-boot", "refind": "rEFInd", "grub": "GRUB", "apple": "Apple",
	"proxmox": "Proxmox", "zorin": "Zorin OS", "endeavouros": "EndeavourOS", "freebsd": "FreeBSD", "boot": "Standard-Bootloader",
}

func efi(ix *index) *Result {
	seen := map[string]bool{}
	var names []string
	for p := range ix.files {
		if !strings.HasPrefix(p, "efi/") || !strings.HasSuffix(p, ".efi") {
			continue
		}
		parts := strings.Split(p, "/")
		if len(parts) < 3 {
			continue
		}
		vendor := parts[1]
		n := efiNames[vendor]
		if n == "" {
			n = vendor
		}
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return &Result{Family: "boot", Name: "EFI-Startpartition", Details: []KV{{"Starteinträge", strings.Join(names, ", ")}}}
}

// ---------- Linux ----------

func parseKV(b []byte) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		m[strings.TrimSpace(k)] = v
	}
	return m
}

func linux(ix *index) []*Result {
	var out []*Result
	done := map[string]bool{}
	cands := append(ix.find("etc/os-release", 2), ix.find("usr/lib/os-release", 2)...)
	for _, p := range cands {
		root := strings.TrimSuffix(strings.TrimSuffix(p, "etc/os-release"), "usr/lib/os-release")
		if done[root] {
			continue
		}
		b := ix.read(p, 64<<10)
		m := parseKV(b)
		if len(m) == 0 { // /etc/os-release ist meist ein Verweis auf /usr/lib/os-release
			m = parseKV(ix.read(root+"usr/lib/os-release", 64<<10))
		}
		if len(m) == 0 {
			continue
		}
		done[root] = true
		r := &Result{Family: "linux", Name: m["NAME"], Version: m["VERSION"]}
		if pn := m["PRETTY_NAME"]; pn != "" {
			r.Name, r.Version = pn, ""
		}
		if r.Name == "" {
			r.Name = "Linux"
		}
		if m["ID"] == "chromeos" || m["ID"] == "chromiumos" {
			r.Family = "chromeos"
		}
		if root != "" {
			r.Details = append(r.Details, KV{"Ordner", "/" + strings.TrimSuffix(root, "/")})
		}
		if h := strings.TrimSpace(string(ix.read(root+"etc/hostname", 256))); h != "" && !strings.ContainsAny(h, "\n\x00") {
			r.Details = append(r.Details, KV{"Rechnername", h})
		}
		if k := kernels(ix, root); k != "" {
			r.Details = append(r.Details, KV{"Kernel", k})
		}
		out = append(out, r)
	}
	return out
}

// kernels: installierte Kernel aus /boot (vmlinuz-*) bzw. den Modulordnern.
func kernels(ix *index, root string) string {
	set := map[string]bool{}
	for p := range ix.files {
		rel := strings.TrimPrefix(p, root)
		if rel == p && root != "" {
			continue
		}
		switch {
		case strings.HasPrefix(rel, "boot/vmlinuz-") && !strings.Contains(rel[5:], "/"):
			set[strings.TrimPrefix(rel, "boot/vmlinuz-")] = true
		case strings.HasPrefix(rel, "lib/modules/") || strings.HasPrefix(rel, "usr/lib/modules/"):
			rest := rel[strings.Index(rel, "modules/")+8:]
			if i := strings.IndexByte(rest, '/'); i > 0 {
				set[rest[:i]] = true
			}
		}
	}
	var ks []string
	for k := range set {
		if k != "" && !strings.Contains(k, "rescue") {
			ks = append(ks, k)
		}
	}
	sort.Strings(ks)
	if len(ks) > 3 {
		ks = ks[len(ks)-3:]
	}
	return strings.Join(ks, ", ")
}

// linuxBoot: eigene /boot-Partition (Kernel und GRUB, aber kein System).
func linuxBoot(ix *index) *Result {
	var set []string
	for p := range ix.files {
		if strings.HasPrefix(p, "vmlinuz-") && !strings.Contains(p, "/") {
			set = append(set, strings.TrimPrefix(p, "vmlinuz-"))
		}
	}
	if len(set) == 0 {
		return nil
	}
	sort.Strings(set)
	return &Result{Family: "boot", Name: "Linux-Startpartition (/boot)", Details: []KV{{"Kernel", strings.Join(set, ", ")}}}
}

// ---------- Android ----------

func android(ix *index) *Result {
	for _, p := range append([]string{"build.prop"}, ix.find("system/build.prop", 1)...) {
		m := parseKV(ix.read(p, 256<<10))
		v := m["ro.build.version.release"]
		if v == "" {
			v = m["ro.system.build.version.release"]
		}
		if v == "" {
			continue
		}
		r := &Result{Family: "android", Name: "Android", Version: v}
		if id := m["ro.build.display.id"]; id != "" {
			r.Details = append(r.Details, KV{"Build", id})
		}
		if mo := m["ro.product.model"]; mo != "" {
			r.Details = append(r.Details, KV{"Gerät", mo})
		}
		return r
	}
	return nil
}

// ---------- macOS ----------

var macNames = map[string]string{
	"10.9": "Mavericks", "10.10": "Yosemite", "10.11": "El Capitan", "10.12": "Sierra", "10.13": "High Sierra",
	"10.14": "Mojave", "10.15": "Catalina", "11": "Big Sur", "12": "Monterey", "13": "Ventura", "14": "Sonoma",
	"15": "Sequoia", "26": "Tahoe",
}

func macos(ix *index) *Result {
	for _, p := range ix.find("system/library/coreservices/systemversion.plist", 2) {
		m := plistStrings(ix.read(p, 64<<10))
		v := m["ProductVersion"]
		if v == "" {
			continue
		}
		name := m["ProductName"]
		if name == "" || name == "Mac OS X" && !strings.HasPrefix(v, "10.") {
			name = "macOS"
		}
		parts := strings.Split(v, ".")
		key := parts[0]
		if key == "10" && len(parts) > 1 {
			key = parts[0] + "." + parts[1]
		}
		ver := v
		if n := macNames[key]; n != "" {
			ver = n + " " + v
		}
		if b := m["ProductBuildVersion"]; b != "" {
			ver += " (Build " + b + ")"
		}
		return &Result{Family: "macos", Name: name, Version: ver}
	}
	return nil
}

// plistStrings liest die <key>/<string>-Paare einer XML-Property-List (eine Ebene).
func plistStrings(b []byte) map[string]string {
	m := map[string]string{}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	var key, cur string
	for i := 0; i < 10000; i++ {
		t, err := d.Token()
		if err == io.EOF || err != nil {
			break
		}
		switch e := t.(type) {
		case xml.StartElement:
			cur = e.Name.Local
		case xml.CharData:
			s := strings.TrimSpace(string(e))
			switch cur {
			case "key":
				key = s
			case "string":
				if key != "" {
					m[key] = s
					key = ""
				}
			}
		case xml.EndElement:
			cur = ""
		}
	}
	return m
}
