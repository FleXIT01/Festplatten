//go:build linux

package sysrepair

import (
	"strings"
	"testing"
)

func traced(l []*Installed) string {
	var s []string
	for _, p := range l {
		s = append(s, strings.TrimSuffix(p.Name+" "+p.Version+" "+p.Arch, " "))
	}
	return strings.Join(s, "\n")
}

func TestTracePacman(t *testing.T) {
	r := t.TempDir()
	if tracePacman(r) != nil {
		t.Error("ohne Protokoll")
	}
	put(t, r+"/var/log/pacman.log", `[2026-01-01T10:00:00+0000] [PACMAN] Running 'pacman -Syu'
[2026-01-01T10:00:00+0000] [ALPM] installed filesystem (2025.10.12-1)
[2026-01-01T10:00:00+0000] [ALPM] installed glibc (2.40-1)
[2026-01-01T10:00:00+0000] [ALPM] installed nano (8.0-1)
[2026-01-01T10:00:00+0000] [ALPM] installed vim (9.0-1)
[2026-01-02T10:00:00+0000] [ALPM] upgraded glibc (2.40-1 -> 2.41-1)
[2026-01-02T10:00:00+0000] [ALPM] warning: /etc/passwd installed as /etc/passwd.pacnew
[2026-01-02T10:00:00+0000] [ALPM] removed vim (9.0-1)
[2026-01-03T10:00:00+0000] [ALPM] downgraded nano (8.0-1 -> 1:7.9-2)
[2026-01-03T10:00:00+0000] [ALPM] installed ha`, 0o644)
	if got := traced(tracePacman(r)); got != "filesystem 2025.10.12-1\nglibc 2.41-1\nnano 1:7.9-2" {
		t.Error(got)
	}
	put(t, r+"/var/log/pacman.log", "[2026-01-01T10:00:00+0000] [ALPM] installed nano (8.0-1)\n", 0o644)
	if tracePacman(r) != nil {
		t.Error("ein Protokoll ohne Grundsystem reicht nicht")
	}
}

func TestTraceRPM(t *testing.T) {
	r := t.TempDir()
	line := func(verb, nevra string) string {
		return "2026-01-01T10:00:00+0000 SUBDEBUG " + verb + ": " + nevra + "\n"
	}
	put(t, r+"/var/log/dnf.rpm.log.1", line("Installed", "filesystem-3.18-1.fc45.x86_64")+line("Installed", "glibc-2.43-1.fc45.x86_64")+
		line("Installed", "kernel-core-7.1.0-300.fc45.x86_64")+line("Installed", "vim-2:9.1-1.fc45.x86_64"), 0o644)
	put(t, r+"/var/log/dnf.rpm.log", line("Upgrade", "glibc-2.44-1.fc45.x86_64")+line("Upgraded", "glibc-2.43-1.fc45.x86_64")+
		line("Installed", "kernel-core-7.2.0-300.fc45.x86_64")+line("Erase", "vim-2:9.1-1.fc45.x86_64")+"Müll", 0o644)
	put(t, r+"/usr/lib/sysimage/libdnf5/nevras.toml", "version = \"1.0\"\n[nevras]\n\"nano-0:8.0-1.fc45.x86_64\" = {from_repo=\"fedora\"}\n\"glibc-2.1-1.fc45.x86_64\" = {}\n", 0o644)
	want := "filesystem 3.18-1.fc45 x86_64\nglibc 2.44-1.fc45 x86_64\nkernel-core 7.1.0-300.fc45 x86_64\nkernel-core 7.2.0-300.fc45 x86_64\nnano 8.0-1.fc45 x86_64"
	if got := traced(traceRPM(r)); got != want {
		t.Error(got)
	}
	r = t.TempDir()
	put(t, r+"/var/log/zypp/history", `# Kommentar
2026-01-01 10:00:00|install|filesystem|84.87-1.1|x86_64||repo-oss|abc|
2026-01-01 10:00:00|install|glibc|2.40-1.1|x86_64|root@pc|repo-oss|abc|
2026-01-02 10:00:00|install|glibc|2.40-2.1|x86_64|root@pc|repo-oss|abc|
2026-01-02 10:00:00|install|nano|8.0-1.1|x86_64|root@pc|repo-oss|abc|
2026-01-02 10:00:00|remove |nano|8.0-1.1|x86_64|root@pc|
`, 0o644)
	if got := traced(traceRPM(r)); got != "filesystem 84.87-1.1 x86_64\nglibc 2.40-2.1 x86_64" {
		t.Error(got)
	}
}
