package pkgrepo

import (
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/pgp"
)

// Replacement ersetzt Quellenlisten, die fehlen oder mit Müll überschrieben sind. Ohne sie fände weder fpt noch die
// Paketverwaltung des Systems etwas. An der Prüfung ändert sich nichts: Vertraut wird weiter nur den Schlüsseln des Systems.
type Replacement struct {
	Broken []string // Dateien voller Müll, sie kommen weg
	File   string   // hierhin kommt der Ersatz; leer: nicht nötig oder Distribution unbekannt
	Text   string
}

const replaced = "# Von fpt angelegt, weil die Quellenliste fehlte oder zerstört war.\n"

// defaultRPM nennt die offiziellen Adressen als Paare aus Name und Adresse.
func defaultRPM(rel map[string]string, arch string) (out [][2]string) {
	v := rel["VERSION_ID"]
	major, _, _ := strings.Cut(v, ".")
	if v == "" && rel["ID"] != "opensuse-tumbleweed" {
		return nil
	}
	add := func(name, url string) { out = append(out, [2]string{name, url}) }
	base := func(prefix, suffix string) {
		for _, r := range []string{"BaseOS", "AppStream"} {
			add(strings.ToLower(r), prefix+r+"/"+arch+suffix)
		}
	}
	switch rel["ID"] {
	case "fedora":
		add("fedora", "https://dl.fedoraproject.org/pub/fedora/linux/releases/"+v+"/Everything/"+arch+"/os/ https://archives.fedoraproject.org/pub/archive/fedora/linux/releases/"+v+"/Everything/"+arch+"/os/")
		add("updates", "https://dl.fedoraproject.org/pub/fedora/linux/updates/"+v+"/Everything/"+arch+"/ https://archives.fedoraproject.org/pub/archive/fedora/linux/updates/"+v+"/Everything/"+arch+"/")
	case "rocky":
		base("https://dl.rockylinux.org/pub/rocky/"+major+"/", "/os/")
	case "almalinux":
		base("https://repo.almalinux.org/almalinux/"+major+"/", "/os/")
	case "centos":
		if major != "7" && major != "8" { // CentOS Stream; die alten sind abgeschaltet
			base("https://mirror.stream.centos.org/"+major+"-stream/", "/os/")
		}
	case "opensuse-tumbleweed":
		add("oss", "https://cdn.opensuse.org/tumbleweed/repo/oss/")
	case "opensuse-leap":
		if major != "15" { // seit 16.0 liegt alles in einem Ordner je Architektur
			add("oss", "https://cdn.opensuse.org/distribution/leap/"+v+"/repo/oss/"+arch+"/")
			break
		}
		add("oss", "https://cdn.opensuse.org/distribution/leap/"+v+"/repo/oss/")
		for _, r := range []string{"oss", "sle", "backports"} {
			add("update-"+r, "https://cdn.opensuse.org/update/leap/"+v+"/"+r+"/")
		}
	}
	return out
}

// LostRPMSources prüft die Quellenlisten eines Systems mit rpm.
func LostRPMSources(root, arch string) (r Replacement) {
	dirs := []string{"/etc/yum.repos.d", "/etc/distro.repos.d", "/etc/zypp/repos.d"}
	lost := false
	for i, dir := range append(dirs, "/usr/share/dnf5/repos.d") {
		for _, f := range globRooted(root, dir, ".repo") {
			if b, err := readRooted(root, f); err == nil && !isText(b) {
				if lost = true; i < len(dirs) { // die unter /usr stellt das Paket wieder her
					r.Broken = append(r.Broken, f)
				}
			}
		}
	}
	rel := OSRelease(root)
	list := defaultRPM(rel, arch)
	if !lost && len(RPMSources(root, arch)) > 0 || len(list) == 0 {
		return r
	}
	r.File = "/etc/yum.repos.d/fpt-reparatur.repo"
	if strings.HasPrefix(rel["ID"], "opensuse") {
		r.File = "/etc/zypp/repos.d/fpt-reparatur.repo"
	}
	var keys []string
	files := globRooted(root, "/etc/pki/rpm-gpg", "")
	if rel["ID"] == "fedora" { // seit Fedora 45 liegen dort die Schlüssel aller Versionen
		files = append(files, "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-"+rel["VERSION_ID"]+"-"+arch)
	}
	for _, f := range files {
		if b, err := readRooted(root, f); err == nil {
			if k, err := pgp.ReadKeyring(b); err == nil && len(k) > 0 {
				keys = append(keys, "file://"+f)
			}
		}
	}
	r.Text = replaced
	for _, s := range list {
		r.Text += "\n[fpt-" + s[0] + "]\nname=" + s[0] + " (fpt)\nbaseurl=" + s[1] + "\nenabled=1\ngpgcheck=1\n"
		if len(keys) > 0 {
			r.Text += "gpgkey=" + strings.Join(keys, " ") + "\n"
		}
	}
	return r
}

// LostPacmanSources prüft pacman.conf und die Serverliste.
func LostPacmanSources(root string) (out []Replacement) {
	server := map[string]string{
		"arch":        "https://geo.mirror.pkgbuild.com/$repo/os/$arch",
		"endeavouros": "https://geo.mirror.pkgbuild.com/$repo/os/$arch",
		"manjaro":     "https://ftp.gwdg.de/pub/linux/manjaro/stable/$repo/$arch",
	}[OSRelease(root)["ID"]]
	if server == "" {
		return nil
	}
	const conf, list = "/etc/pacman.conf", "/etc/pacman.d/mirrorlist"
	check := func(f, text string) {
		b, err := readRooted(root, f)
		switch {
		case err == nil && !isText(b):
			out = append(out, Replacement{Broken: []string{f}, File: f, Text: replaced + text})
		case os.IsNotExist(err):
			out = append(out, Replacement{File: f, Text: replaced + text})
		}
	}
	check(conf, "[options]\nHoldPkg = pacman glibc\nArchitecture = auto\nSigLevel = Required DatabaseOptional\nLocalFileSigLevel = Optional\n\n[core]\nInclude = "+list+"\n\n[extra]\nInclude = "+list+"\n")
	if b, err := readRooted(root, conf); len(out) > 0 || err == nil && strings.Contains(string(b), list) {
		check(list, "Server = "+server+"\n")
	}
	return out
}
