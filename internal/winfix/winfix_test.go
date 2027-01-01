package winfix

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/wim"
	"github.com/flexit01/festplatten/internal/winreg"
)

func fake(t *testing.T, pending bool) string {
	t.Helper()
	root := t.TempDir()
	cfg := filepath.Join(root, "Windows", "System32", "config")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	n := &winreg.Node{Name: "ROOT"}
	cv := n.Child("Microsoft").Child("Windows NT").Child("CurrentVersion")
	for k, v := range map[string]string{"EditionID": "Professional", "CurrentBuild": "22631", "BuildLabEx": "22621.1.amd64fre.ni_release.220506-1250"} {
		cv.Values = append(cv.Values, winreg.Value{Name: k, Type: 1, Data: winreg.UTF16(v)})
	}
	b, err := winreg.Build(n, "SOFTWARE", time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "SOFTWARE"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if pending {
		_ = os.MkdirAll(filepath.Join(root, "Windows", "WinSxS"), 0o755)
		if err := os.WriteFile(filepath.Join(root, "Windows", "WinSxS", "pending.xml"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestFind(t *testing.T) {
	root := fake(t, true)
	l := Find([]string{t.TempDir(), root})
	if len(l) != 1 || l[0].Name != "Windows 11 Professional" || l[0].Build != 22631 || l[0].Arch != "amd64" || !l[0].Pending {
		t.Fatalf("%+v", l)
	}
	// Eine zerstörte Registry verhindert nicht, dass fpt das Windows findet.
	if err := os.WriteFile(filepath.Join(root, "Windows", "System32", "config", "SOFTWARE"), []byte("kaputt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l := Find([]string{root}); len(l) != 1 || l[0].Build != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestDo(t *testing.T) {
	for _, pending := range []bool{false, true} {
		s := Find([]string{fake(t, pending)})[0]
		var calls []string
		r := &Repair{System: s, Source: `E:\sources\install.esd`, UEFI: true, Work: filepath.Join(s.Dir, "zwischen"),
			Boot: func() (string, func(), error) { return "S:", func() { calls = append(calls, "S: weg") }, nil }, Log: func(string, ...any) {},
			Images: []wim.Image{{Index: 1, Edition: "Core", Build: 22631, Arch: "amd64"}, {Index: 6, Edition: "Professional", Build: 22621, Arch: "amd64"}},
			Run: func(_ time.Duration, name string, args ...string) (string, int, error) {
				calls = append(calls, name+" "+strings.Join(args, " "))
				if name == "sfc" {
					return "a\r\nSchutz gescheitert", 1, nil
				}
				return "", rebootNeeded, nil
			}}
		err := r.Do()
		// sfc ist gescheitert und der Kernel fehlt noch: Das darf nicht als Erfolg gelten, und der Rest läuft trotzdem.
		if err == nil || !strings.Contains(err.Error(), "Schutz gescheitert") || !strings.Contains(err.Error(), "ntoskrnl.exe") || strings.Contains(err.Error(), "dism") {
			t.Error(err)
		}
		all := strings.Join(calls, "\n")
		if strings.Contains(all, "RevertPendingActions") != pending || !strings.Contains(all, `/Source:ESD:E:\sources\install.esd:6 /LimitAccess /ScratchDir:`) ||
			!strings.HasSuffix(all, "/s S: /f UEFI\nS: weg") || strings.Contains(all, "Export-Image") {
			t.Error(all)
		}
		if _, err := os.Stat(r.Work); !os.IsNotExist(err) {
			t.Error("Zwischendateien liegen geblieben", err)
		}
		// Auf einem Stick mit FAT32 liegt das Windows in Teilen. Damit kann dism nicht reparieren.
		r.Source, calls = `E:\sources\install.swm`, nil
		_ = r.Do()
		if all := strings.Join(calls, "\n"); !strings.HasPrefix(all, `dism /Export-Image /SourceImageFile:E:\sources\install.swm /SWMFile:E:\sources\install*.swm /SourceIndex:6 `) ||
			!strings.Contains(all, "/Source:WIM:"+filepath.Join(r.Work, "windows.wim")+":1 ") {
			t.Error(all)
		}
		// Ältere ISO: Der Grund steht in der Meldung.
		r.Images[1].Patch, s.Patch = 1, 3007
		if err := r.Do(); err == nil || !strings.Contains(err.Error(), "neueste ISO") {
			t.Error(err)
		}
		// Ohne passende Ausgabe wird nichts angefasst.
		r.Images, calls = r.Images[:1], nil
		if err := r.Do(); !errors.Is(err, errImage) || len(calls) != 0 {
			t.Error(err, calls)
		}
	}
}
