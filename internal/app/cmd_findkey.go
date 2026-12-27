package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/keyfind"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/zipaes"
)

func init() {
	register(&command{name: "findkey", aliases: []string{"schluessel-suchen"}, group: "Datenrettung",
		short: "AES-Schlüssel in einem RAM-Abbild oder einer Ruhezustandsdatei (hiberfil.sys) suchen",
		usage: `findkey DATEI [--128] [--256] [--tolerance 0] [--max 50]
       Durchsucht ein Speicherabbild nach AES-Schlüsseln (z. B. den FVEK/BitLocker- oder dm-crypt-Schlüssel
       eines laufenden Systems). Nur für eigene Systeme bzw. mit Erlaubnis. Gefundene Schlüssel kann fpt
       als crypt:…?key=… oder über die jeweiligen Werkzeuge zum Entsperren nutzen.`,
		run: cmdFindkey})
}

func cmdFindkey(args []string) error {
	c := find("findkey")
	fs := flags(c)
	only128 := fs.Bool("128", false, "nur AES-128 suchen")
	only256 := fs.Bool("256", false, "nur AES-256 suchen")
	tol := fs.Int("tolerance", 0, "erlaubte Fehler im Schlüsselplan (für zerfallene RAM-Abbilder > 0)")
	max := fs.Int("max", 50, "höchstens so viele Treffer")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	want128, want256 := !*only256, !*only128
	if *only128 {
		want128, want256 = true, false
	}
	if *only256 {
		want128, want256 = false, true
	}
	// Abbild lesen (hiberfil.sys bei Bedarf nicht dekomprimiert – nur Rohsuche; Hinweis unten)
	r, _, err := imaging.OpenImageStream(pos[0])
	if err != nil {
		return err
	}
	defer r.Close()
	ui.Header("Schlüsselsuche im Speicherabbild")
	ui.Warn("Nur für eigene Systeme oder mit Erlaubnis.")
	const chunk = 32 << 20
	overlap := 240
	buf := make([]byte, chunk+overlap)
	var base int64
	seen := map[string]bool{}
	found := 0
	p := ui.NewProgress("Durchsuche", 0)
	if st, err := os.Stat(pos[0]); err == nil {
		p.Reset("Durchsuche", st.Size())
	}
	carry := 0
	for {
		if stopped() {
			p.Finish()
			return fmt.Errorf("abgebrochen – Schlüssel bis dahin: %d, der Rest ist nicht durchsucht", found)
		}
		n, rerr := fullRead(r, buf[carry:])
		total := carry + n
		if total == 0 {
			break
		}
		keys := keyfind.Find(buf[:total], base-int64(carry), *tol, want256, want128)
		for _, k := range keys {
			if seen[k.Hex] {
				continue
			}
			seen[k.Hex] = true
			found++
			ui.Printf("  %s\n", k.Describe())
			if found >= *max {
				ui.Info("(Obergrenze erreicht – mit --max erhöhen)")
				p.Finish()
				return nil
			}
		}
		base += int64(n)
		p.Set(base)
		if rerr != nil {
			break
		}
		// Überlappung erhalten
		if total > overlap {
			copy(buf, buf[total-overlap:total])
			carry = overlap
		} else {
			carry = total
		}
	}
	p.Finish()
	if strings.HasSuffix(strings.ToLower(pos[0]), "hiberfil.sys") {
		ui.Info("Hinweis: hiberfil.sys ist oft Xpress-komprimiert; für die vollständige Suche vorher entpacken.")
	}
	if found == 0 {
		return fmt.Errorf("keine AES-Schlüssel gefunden (bei zerfallenem RAM-Abbild --tolerance erhöhen)")
	}
	ui.OK("Mögliche Schlüssel gefunden: %d", found)
	return nil
}

// fullRead liest so viel wie möglich in b (bis b voll ist oder EOF).
func fullRead(r interface{ Read([]byte) (int, error) }, b []byte) (int, error) {
	total := 0
	for total < len(b) {
		n, err := r.Read(b[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

var _ = disk.List

func init() {
	register(&command{name: "decrypt", aliases: []string{"entschluesseln"}, group: "Datenrettung",
		short: "Verschlüsseltes Laufwerk dauerhaft entschlüsseln (→ offenes Image oder Laufwerk) oder verschlüsselte ZIP-Datei entpacken",
		usage: `decrypt QUELLE ZIEL [--part N] [--verify]
       decrypt DATEI.zip ORDNER   (AES-verschlüsselte ZIP-Datei entpacken)
       Liest die entschlüsselten Daten (Kennwort per FPT_KEY/Eingabe) und schreibt sie offen nach ZIEL
       (Image-Datei oder Laufwerk). Aus einem verschlüsselten wird ein ganz normales, lesbares Volume.`,
		run: cmdDecrypt})
}

func cmdDecrypt(args []string) error {
	c := find("decrypt")
	fs := flags(c)
	partN := fs.Int("part", 0, "Partition der Quelle (verschlüsseltes Volume)")
	verify := fs.Bool("verify", true, "nach dem Schreiben prüfen")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk als Ziel erlauben")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	if fi, err := os.Stat(pos[0]); err == nil && fi.Mode().IsRegular() && zipaes.Encrypted(pos[0]) {
		return decryptZip(pos[0], pos[1])
	}
	src := "crypt:" + pos[0]
	if *partN > 0 {
		src += fmt.Sprintf("#%d", *partN)
	}
	s, err := disk.Open(src, disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer s.Close()
	ui.Header("Dauerhaft entschlüsseln")
	ui.Printf("  Quelle (entschlüsselt): %s\n  Ziel: %s\n", s.Path(), pos[1])
	dstPath := disk.ResolvePath(pos[1])
	var dst disk.Device
	if isDev(dstPath) {
		d, inf, err := openForWrite(dstPath, *forceSys, true)
		if err != nil {
			return err
		}
		if !ui.ConfirmDestructive("JA", "%s wird mit den entschlüsselten Daten überschrieben", describe(inf)) {
			d.Close()
			return fmt.Errorf("abgebrochen")
		}
		dst = d
	} else {
		if dir := filepath.Dir(dstPath); dir != "" {
			_ = os.MkdirAll(dir, 0o755) // Zielordner anlegen, sonst scheitert das Erstellen (Issue #14)
		}
		d, err := disk.Open(dstPath, disk.OpenOptions{Write: true, Create: true})
		if err != nil {
			return err
		}
		dst = d
	}
	defer dst.Close()
	p := ui.NewProgress("Entschlüsseln", s.Size())
	res, err := imaging.Clone(s, dst, imaging.Options{Verify: *verify, Progress: p, Stop: &Stop})
	_ = disk.RereadPartitions(dst)
	if err != nil {
		return err
	}
	ui.OK("Entschlüsselt: %s nach %s, SHA-256 %s", ui.SI(res.Bytes), pos[1], res.SHA256)
	return nil
}

// decryptZip entpackt eine AES-verschlüsselte ZIP-Datei nach dir.
func decryptZip(p, dir string) error {
	pw := os.Getenv("FPT_KEY")
	if pw == "" {
		pw = ui.ReadPassword("Kennwort: ")
	}
	n, err := zipaes.Extract(p, dir, []byte(pw), zipaes.Options{Stop: stopRequested,
		Skip: func(name string, _ error) { ui.Warn("übersprungen (Verknüpfung oder Sonderdatei): %s", name) }})
	if err != nil {
		return err
	}
	ui.OK("Dateien entschlüsselt und geprüft: %d (%s)", n, dir)
	return nil
}
