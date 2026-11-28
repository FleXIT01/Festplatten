package app

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "install-desktop", aliases: []string{"desktop", "verknuepfung", "einrichten"}, group: "Werkzeuge",
		short: "fpt mit Symbol ins Startmenü/App-Menü eintragen (Start per Klick, ohne Terminal)",
		usage: "install-desktop [--system] [--remove]\n" +
			"       Linux: Menüeintrag „Festplatten-Toolkit“ (~/.local, mit --system für alle Benutzer)\n" +
			"       Windows: Startmenü- und Desktop-Verknüpfung (Programm nach %LOCALAPPDATA%\\Programs\\fpt)\n" +
			"       macOS: „Festplatten-Toolkit.app“ aus dem Download in „Programme“ ziehen", run: cmdInstallDesktop})
}

func cmdInstallDesktop(args []string) error {
	fs := flags(find("install-desktop"))
	system := fs.Bool("system", false, "für alle Benutzer einrichten (Administratorrechte nötig)")
	remove := fs.Bool("remove", false, "Eintrag wieder entfernen")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	icon, _ := webFiles.ReadFile("web/icon.png")
	switch runtime.GOOS {
	case "linux":
		return installLinux(exe, icon, *system, *remove)
	case "windows":
		return installWindows(exe, icon, *remove)
	case "darwin":
		ui.Info("Unter macOS: „Festplatten-Toolkit.app“ (fpt-macos-app.zip) in den Ordner „Programme“ ziehen und per Doppelklick starten.")
		return nil
	}
	return errors.New("auf diesem System nicht unterstützt")
}

func installLinux(exe string, icon []byte, system, remove bool) error {
	var bin, iconDir, appDir string
	uid, gid := -1, -1
	if system {
		if !isAdmin() {
			return errors.New("--system braucht Root-Rechte (sudo)")
		}
		bin, iconDir, appDir = "/usr/local/bin/fpt", "/usr/share/icons/hicolor/512x512/apps", "/usr/share/applications"
	} else {
		home, _ := os.UserHomeDir()
		if u := desktopUser(); u != nil && u.home != "" { // per sudo: für den angemeldeten Benutzer
			home, uid, gid = u.home, u.uid, u.gid
		}
		if home == "" {
			return errors.New("Heimatordner unbekannt")
		}
		bin = filepath.Join(home, ".local/bin/fpt")
		iconDir = filepath.Join(home, ".local/share/icons/hicolor/512x512/apps")
		appDir = filepath.Join(home, ".local/share/applications")
	}
	desktop := filepath.Join(appDir, "festplatten-toolkit.desktop")
	iconFile := filepath.Join(iconDir, "festplatten-toolkit.png")
	if remove {
		for _, p := range []string{desktop, iconFile, bin} {
			if err := os.Remove(p); err == nil {
				ui.OK("entfernt: %s", p)
			}
		}
		refreshMenus(appDir)
		return nil
	}
	if exe != bin {
		if err := copyExe(exe, bin); err != nil {
			return err
		}
	}
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Festplatten-Toolkit
GenericName=Laufwerkswerkzeug
Comment=Festplatten sicher löschen, Daten retten, klonen und prüfen
Exec=%s gui
Icon=%s
Terminal=false
Categories=System;Utility;
Keywords=Festplatte;SSD;USB;löschen;retten;Rettung;klonen;SMART;Laufwerk;
StartupWMClass=fpt
`, desktopQuote(bin), iconFile)
	for _, w := range []struct {
		path string
		data []byte
		mode os.FileMode
	}{{iconFile, icon, 0o644}, {desktop, []byte(entry), 0o644}} {
		if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(w.path, w.data, w.mode); err != nil {
			return err
		}
	}
	if uid >= 0 && gid >= 0 { // Dateien gehören dem Benutzer, nicht root
		home := filepath.Dir(filepath.Dir(filepath.Dir(bin)))
		for _, p := range []string{bin, iconFile, desktop} {
			for d := p; strings.HasPrefix(d, home+"/"); d = filepath.Dir(d) {
				_ = os.Lchown(d, uid, gid)
			}
		}
	}
	refreshMenus(appDir)
	ui.OK("Programm:    %s", bin)
	ui.OK("Menüeintrag: %s", desktop)
	ui.Info("„Festplatten-Toolkit“ erscheint jetzt im Anwendungsmenü. Beim Start fragt fpt nach dem Kennwort (Administratorrechte).")
	return nil
}

func refreshMenus(appDir string) {
	if p, err := exec.LookPath("update-desktop-database"); err == nil {
		_ = exec.Command(p, appDir).Run()
	}
}

// desktopQuote setzt einen Pfad für Exec= in Anführungszeichen, falls nötig.
func desktopQuote(p string) string {
	if !strings.ContainsAny(p, " \t\"'\\$`") {
		return p
	}
	return `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace(p) + `"`
}

func copyExe(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".neu"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = os.Remove(dst) // Windows: Umbenennen auf vorhandene Datei schlägt sonst fehl
	return os.Rename(tmp, dst)
}

func installWindows(exe string, icon []byte, remove bool) error {
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "fpt")
	bin := filepath.Join(dir, "fpt.exe")
	ico := filepath.Join(dir, "fpt.ico")
	startMenu, desktopDir := windowsShellFolders()
	links := []string{
		filepath.Join(startMenu, "Festplatten-Toolkit.lnk"),
		filepath.Join(desktopDir, "Festplatten-Toolkit.lnk"),
	}
	if os.Getenv("LOCALAPPDATA") == "" || os.Getenv("APPDATA") == "" {
		return errors.New("Benutzerordner unbekannt (LOCALAPPDATA/APPDATA)")
	}
	if remove {
		for _, p := range append(links, ico, bin) {
			if err := os.Remove(p); err == nil {
				ui.OK("entfernt: %s", p)
			}
		}
		if strings.EqualFold(exe, bin) { // läuft gerade von dort: nach dem Beenden löschen
			q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
			cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
				"Start-Sleep -Seconds 3; Remove-Item -Force -LiteralPath "+q(bin)+"; Remove-Item -LiteralPath "+q(dir))
			hideWindow(cmd)
			if cmd.Start() == nil {
				ui.OK("entfernt: %s (nach dem Beenden)", bin)
			}
			return nil
		}
		_ = os.Remove(dir)
		return nil
	}
	if !strings.EqualFold(exe, bin) {
		if err := copyExe(exe, bin); err != nil {
			return err
		}
	}
	if err := os.WriteFile(ico, pngToICO(icon), 0o644); err != nil {
		return err
	}
	psq := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	var ps strings.Builder
	ps.WriteString("$w = New-Object -ComObject WScript.Shell; ")
	for _, l := range links {
		fmt.Fprintf(&ps, "$s = $w.CreateShortcut(%s); $s.TargetPath = %s; $s.Arguments = 'gui'; $s.IconLocation = %s; "+
			"$s.WorkingDirectory = %s; $s.Description = 'Festplatten sicher löschen, Daten retten, klonen und prüfen'; $s.Save(); ",
			psq(l), psq(bin), psq(ico+",0"), psq(dir))
	}
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps.String())
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Verknüpfungen anlegen: %v %s", err, bytes.TrimSpace(out))
	}
	ui.OK("Programm: %s", bin)
	for _, l := range links {
		ui.OK("Verknüpfung: %s", l)
	}
	ui.Info("„Festplatten-Toolkit“ steht jetzt im Startmenü und auf dem Desktop.")
	return nil
}

// windowsShellFolders liefert Startmenü- und Desktop-Ordner so, wie Windows sie kennt – auch wenn
// der Desktop umgeleitet ist (OneDrive, Firmen-Richtlinie) oder anders heißt.
func windowsShellFolders() (startMenu, desktop string) {
	startMenu = filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`)
	desktop = filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"[Environment]::GetFolderPath('Programs'); [Environment]::GetFolderPath('Desktop')")
	hideWindow(cmd)
	if out, err := cmd.Output(); err == nil {
		l := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r", "")), "\n")
		if len(l) == 2 && strings.TrimSpace(l[0]) != "" && strings.TrimSpace(l[1]) != "" {
			startMenu, desktop = strings.TrimSpace(l[0]), strings.TrimSpace(l[1])
		}
	}
	return startMenu, desktop
}

// pngToICO verpackt das Symbol (verkleinert auf 256×256) als ICO-Datei;
// PNG-Einträge versteht Windows seit Vista.
func pngToICO(p []byte) []byte {
	if img, err := png.Decode(bytes.NewReader(p)); err == nil && img.Bounds().Dx() == 512 {
		small := image.NewNRGBA(image.Rect(0, 0, 256, 256))
		for y := 0; y < 256; y++ {
			for x := 0; x < 256; x++ {
				var r, g, bl, a float64
				for _, d := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
					c := color.NRGBAModel.Convert(img.At(2*x+d[0], 2*y+d[1])).(color.NRGBA)
					w := float64(c.A)
					r, g, bl, a = r+float64(c.R)*w, g+float64(c.G)*w, bl+float64(c.B)*w, a+w
				}
				if a > 0 {
					small.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(bl / a), uint8(a / 4)})
				}
			}
		}
		var out bytes.Buffer
		if png.Encode(&out, small) == nil {
			p = out.Bytes()
		}
	}
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, []uint16{0, 1, 1})                // reserviert, Typ Symbol, 1 Bild
	b.Write([]byte{0, 0, 0, 0})                                             // 256×256 (0 = 256), keine Palette
	binary.Write(&b, binary.LittleEndian, []uint16{1, 32})                  // Ebenen, Bit/Pixel
	binary.Write(&b, binary.LittleEndian, []uint32{uint32(len(p)), 6 + 16}) // Größe, Offset
	b.Write(p)
	return b.Bytes()
}
