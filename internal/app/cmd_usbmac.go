package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/ui"
)

const macStickName = "FPT-MACOS"

// macInstallers sucht Installationsprogramme von Apple, das neueste zuletzt.
func macInstallers(dir string) []string {
	l, _ := filepath.Glob(filepath.Join(dir, "Install*macOS*.app", "Contents", "Resources", "createinstallmedia"))
	for i := range l {
		l[i] = filepath.Dir(filepath.Dir(filepath.Dir(l[i])))
	}
	sort.Slice(l, func(a, b int) bool { return appTime(l[a]) < appTime(l[b]) })
	return l
}

func appTime(p string) int64 {
	if st, err := os.Stat(p); err == nil {
		return st.ModTime().Unix()
	}
	return 0
}

// macSteps sind die zwei Befehle von Apple: Stick löschen, dann den Installationsstick schreiben.
func macSteps(app, dev string) [][]string {
	return [][]string{
		{"/usr/sbin/diskutil", "eraseDisk", "JHFS+", macStickName, "GPT", dev},
		{filepath.Join(app, "Contents", "Resources", "createinstallmedia"), "--volume", "/Volumes/" + macStickName, "--nointeraction"},
	}
}

// usbMacOS erstellt einen macOS-Installationsstick mit dem Werkzeug von Apple. Das gibt es nur auf dem Mac.
func usbMacOS(dev, app string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("Einen macOS-Installationsstick kann man nur auf einem Mac erstellen: Das nötige Programm von Apple läuft nirgends sonst")
	}
	if app == "" {
		if l := macInstallers("/Applications"); len(l) > 0 {
			app = l[len(l)-1]
		}
	}
	if app == "" {
		ui.Info("Verfügbare Versionen anzeigen: softwareupdate --list-full-installers")
		ui.Info("Laden: softwareupdate --fetch-full-installer --full-installer-version VERSION")
		return fmt.Errorf("Im Ordner Programme liegt kein macOS-Installationsprogramm. Lade es zuerst bei Apple und starte dann noch einmal")
	}
	d, inf, err := openForWrite(dev, false, false)
	if err != nil {
		return err
	}
	size := d.Size()
	d.Close() // die Werkzeuge von Apple brauchen das Laufwerk für sich
	if size < 14e9 {
		return fmt.Errorf("Der Stick ist zu klein: macOS braucht mindestens 16 GB, der Stick hat %s", ui.SI(size))
	}
	name := strings.TrimSuffix(filepath.Base(app), ".app")
	if !ui.ConfirmDestructive("JA", "%s wird zum macOS-Installationsstick: %s", describe(inf), name) {
		return fmt.Errorf("abgebrochen")
	}
	if err := stillSame(inf); err != nil {
		return err
	}
	ui.Info("Das dauert je nach Stick 10 bis 40 Minuten.")
	for _, s := range macSteps(app, strings.Replace(inf.Path, "/dev/rdisk", "/dev/disk", 1)) {
		c := exec.Command(s[0], s[1:]...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(s[0]), err)
		}
	}
	ui.OK("macOS-Installationsstick fertig: %s", name)
	ui.Info("Mac mit Apple-Chip: Ein-/Aus-Taste gedrückt halten, bis die Startoptionen erscheinen. Mac mit Intel: beim Einschalten die Alt-Taste halten.")
	return nil
}
