package pkgrepo

import (
	"os"
	"strings"
	"testing"
)

const garbage = "\x00\xff\xfe\x01Müll"

func TestLostRPMSources(t *testing.T) {
	for _, c := range []struct{ osr, file, want string }{
		{"ID=fedora\nVERSION_ID=45\n", "/etc/yum.repos.d/fedora.repo", "https://dl.fedoraproject.org/pub/fedora/linux/releases/45/Everything/x86_64/os/"},
		{"ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.9\"\n", "/etc/yum.repos.d/rocky.repo", "https://dl.rockylinux.org/pub/rocky/9/BaseOS/x86_64/os/"},
		{"ID=\"opensuse-leap\"\nVERSION_ID=\"16.0\"\n", "/etc/zypp/repos.d/oss.repo", "https://cdn.opensuse.org/distribution/leap/16.0/repo/oss/x86_64/"},
		{"ID=\"opensuse-leap\"\nVERSION_ID=\"15.6\"\n", "/etc/zypp/repos.d/oss.repo", "https://cdn.opensuse.org/distribution/leap/15.6/repo/oss/"},
	} {
		root := t.TempDir()
		write(t, root+"/etc/os-release", c.osr)
		write(t, root+c.file, "[eigen]\nbaseurl=http://x/\n")
		if r := LostRPMSources(root, "x86_64"); r.File != "" || len(r.Broken) != 0 {
			t.Fatalf("heil, aber ersetzt: %+v", r)
		}
		write(t, root+c.file, garbage)
		r := LostRPMSources(root, "x86_64")
		if len(r.Broken) != 1 || r.Broken[0] != c.file || r.File == "" {
			t.Fatalf("%+v", r)
		}
		os.Remove(root + c.file)
		if g := LostRPMSources(root, "x86_64"); g.Text != r.Text || len(g.Broken) != 0 {
			t.Errorf("fehlende Datei: %+v", g)
		}
		write(t, root+r.File, r.Text)
		s := RPMSources(root, "x86_64")
		if len(s) == 0 || len(s[0].Base) == 0 || s[0].Base[0] != c.want {
			t.Errorf("%+v statt %s", s, c.want)
		}
		if g := LostRPMSources(root, "x86_64"); g.File != "" {
			t.Errorf("zweiter Lauf: %+v", g)
		}
	}
	root := t.TempDir()
	write(t, root+"/etc/os-release", "ID=unbekannt\nVERSION_ID=1\n")
	if r := LostRPMSources(root, "x86_64"); r.File != "" {
		t.Errorf("%+v", r)
	}
}

func TestLostPacmanSources(t *testing.T) {
	for id, want := range map[string]string{"arch": "https://geo.mirror.pkgbuild.com/core/os/x86_64", "manjaro": "https://ftp.gwdg.de/pub/linux/manjaro/stable/core/x86_64"} {
		root := t.TempDir()
		write(t, root+"/etc/os-release", "ID="+id+"\n")
		write(t, root+"/etc/pacman.conf", garbage)
		write(t, root+"/etc/pacman.d/mirrorlist", garbage)
		l := LostPacmanSources(root)
		if len(l) != 2 {
			t.Fatalf("%+v", l)
		}
		for _, r := range l {
			write(t, root+r.File, r.Text)
		}
		s := PacmanSources(root, "x86_64")
		if len(s) != 2 || len(s[0].Servers) != 1 || s[0].Servers[0] != want {
			t.Errorf("%+v", s)
		}
		if l := LostPacmanSources(root); len(l) != 0 {
			t.Errorf("zweiter Lauf: %+v", l)
		}
		write(t, root+"/etc/pacman.conf", "[core]\nServer = http://eigen/$repo\n")
		os.Remove(root + "/etc/pacman.d/mirrorlist")
		if l := LostPacmanSources(root); len(l) != 0 || !strings.Contains(PacmanSources(root, "x86_64")[0].Servers[0], "eigen") {
			t.Errorf("eigene Einstellung nicht beachtet: %+v", l)
		}
	}
}
