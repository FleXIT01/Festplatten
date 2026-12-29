package fde

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// AskCredential wird für interaktive Passworteingaben genutzt (überschreibbar).
var AskCredential = func(what string) string {
	return ui.ReadPassword(what + ": ")
}

// credential liefert das Geheimnis aus Umgebungsvariablen oder per Eingabe.
func credential(what string) string {
	if v := os.Getenv("FPT_KEY"); v != "" {
		return v
	}
	if f := os.Getenv("FPT_KEYFILE"); f != "" {
		if strings.HasSuffix(strings.ToLower(f), ".bek") {
			return f
		}
		if b, err := os.ReadFile(f); err == nil {
			return string(b)
		}
	}
	pw := AskCredential(what)
	if pw != "" {
		os.Setenv("FPT_KEY", pw) // gilt für diesen Aufruf: nicht je Partition oder Schritt neu fragen
	}
	return pw
}

// ResolveOffset deutet „#N“ (Partition N) bzw. „@BYTES“.
func ResolveOffset(d disk.Device, sel string) (int64, error) {
	if sel == "" {
		return 0, nil
	}
	if strings.HasPrefix(sel, "@") {
		return ui.ParseSize(sel[1:])
	}
	n, err := strconv.Atoi(strings.TrimPrefix(sel, "#"))
	if err != nil {
		return 0, fmt.Errorf("ungültige Partitionsangabe %q", sel)
	}
	t, err := part.Read(d)
	if err != nil {
		return 0, err
	}
	for _, p := range t.Partitions {
		if p.Index == n {
			return int64(p.StartLBA) * int64(t.SectorSize), nil
		}
	}
	return 0, fmt.Errorf("Partition %d nicht gefunden", n)
}

// UnlockAuto sucht den verschlüsselten Bereich selbst: am Anfang des Laufwerks, dann in den Partitionen. Ist nichts
// zu erkennen, wird das Kennwort überall dort als VeraCrypt versucht, wo kein Dateisystem ist.
func UnlockAuto(d disk.Device) (*Volume, Found, error) {
	found, unknown := Locate(d)
	if len(found) > 0 {
		if len(found) > 1 {
			var l []string
			for _, f := range found {
				l = append(l, fmt.Sprintf("%d (%s)", f.Part, f.Kind))
			}
			ui.Info("Mehrere verschlüsselte Partitionen: %s – das Kennwort wird bei jeder versucht", strings.Join(l, ", "))
		}
		var first error
		for _, f := range found {
			v, err := Unlock(d, f.Offset)
			if err == nil {
				return v, f, nil
			}
			if first == nil {
				first = err
			}
		}
		return nil, found[0], first
	}
	if fs := plainFS(d); fs != "" && len(unknown) == 0 { // sonst liefe die lange VeraCrypt-Suche auf offenen Daten
		return nil, Found{}, fmt.Errorf("%s ist nicht verschlüsselt – die Dateien (%s) liegen offen. Trotzdem ein VeraCrypt-Kennwort versuchen: --offset 0", d.Path(), fs)
	}
	v, err := Unlock(d, 0)
	if err == nil {
		return v, Found{}, nil
	}
	for _, f := range unknown {
		if f.Offset == 0 {
			continue
		}
		if v, e := Unlock(d, f.Offset); e == nil {
			return v, f, nil
		}
	}
	return nil, Found{}, err
}

// Unlock öffnet LUKS oder BitLocker ab off (fragt ggf. nach dem Schlüssel).
func Unlock(d disk.Device, off int64) (*Volume, error) {
	switch {
	case IsLUKS(d, off):
		pw := credential("LUKS-Passphrase")
		return OpenLUKS(d, off, []byte(pw))
	case IsBitLocker(d, off):
		if inf, err := InspectBitLocker(d, off); err == nil {
			ui.Info("BitLocker (%s), Schutz: %s %s", MethodName(inf.Method), ui.TList(inf.Protectors), inf.Description)
			if m, err := readBDEMeta(d, off); err == nil && m.curState == 1 {
				return OpenBitLocker(d, off, Credentials{})
			}
			for _, p := range inf.Protectors {
				if strings.Contains(p, "ungeschützt") {
					return OpenBitLocker(d, off, Credentials{})
				}
			}
		}
		c := credential("BitLocker-Kennwort, 48-stelliger Wiederherstellungsschlüssel oder Pfad zur .BEK-Datei")
		return OpenBitLocker(d, off, ParseCredential(c))
	}
	// VeraCrypt/TrueCrypt haben keinen erkennbaren Kopf – mit dem Passwort versuchen
	// (erst normales, dann verstecktes Volume). Nur, wenn ein Geheimnis vorliegt
	// oder interaktiv gefragt werden kann, sonst gäbe es auf unverschlüsselten
	// Datenträgern eine sinnlose Passwortabfrage.
	if os.Getenv("FPT_KEY") == "" && os.Getenv("FPT_KEYFILE") == "" && !ui.IsTerminal(os.Stdin) {
		return nil, fmt.Errorf("Hier ist keine Verschlüsselung, die fpt erkennt (weder LUKS noch BitLocker bei Offset %d). VeraCrypt erkennt fpt nur mit Passwort: gleich mit angeben (FPT_KEY)", off)
	}
	pw := []byte(credential("VeraCrypt-Passwort"))
	pim := 0
	if s := os.Getenv("FPT_PIM"); s != "" {
		pim, _ = strconv.Atoi(s)
	}
	// Welches Verfahren es ist, steht nirgends: Ein falsches Kennwort fällt erst auf, wenn alle durchprobiert sind.
	wait := time.AfterFunc(2*time.Second, func() {
		ui.Info("Kennwort wird geprüft … Bei VeraCrypt probiert fpt alle Verfahren durch, das kann bis zu einer Minute dauern")
	})
	v, err := OpenVeraCryptAuto(d, off, pw, VeraCryptOptions{PIM: pim})
	wait.Stop()
	if err == nil {
		ui.Info("%s", v.Info)
		return v, nil
	}
	if off == 0 && HasBootSignature(d) {
		return nil, fmt.Errorf("weder LUKS, BitLocker noch VeraCrypt (auch nicht als Systemverschlüsselung) bei Offset 0 (oder falsches Passwort)")
	}
	return nil, fmt.Errorf("weder LUKS, BitLocker noch VeraCrypt bei Offset %d (oder falsches Passwort)", off)
}

// HintKey ergänzt, was man bei einem abgelehnten Kennwort noch versuchen kann.
func HintKey(err error) error {
	pw := os.Getenv("FPT_KEY")
	switch {
	case pw == "":
	case pw != strings.TrimSpace(pw):
		return fmt.Errorf("%w. Das Kennwort beginnt oder endet mit einem Leerzeichen – beim Einfügen mitkopiert?", err)
	case strings.ToUpper(pw) == pw && strings.ToLower(pw) != pw:
		return fmt.Errorf("%w. Das Kennwort besteht nur aus Großbuchstaben – ist die Feststelltaste an?", err)
	case strings.ContainsAny(pw, "yzYZäöüÄÖÜß"):
		return fmt.Errorf("%w. Wurde das Kennwort mit einer anderen Tastatur festgelegt? Bei englischer Belegung sind Y und Z vertauscht, Umlaute liegen anders", err)
	}
	return err
}

// hasAPFS: Liegt am Anfang oder in einer Partition ein APFS-Container?
func hasAPFS(d disk.Device) bool {
	offs := []int64{0}
	if t, err := part.Read(d); err == nil {
		for _, p := range t.Partitions {
			offs = append(offs, int64(p.StartLBA)*int64(t.SectorSize))
		}
	}
	for _, o := range offs {
		if b, err := disk.ReadSectors(d, o, 4096); err == nil && string(b[32:36]) == "NXSB" {
			return true
		}
	}
	return false
}

func init() {
	// crypt:/dev/sdb#2  bzw.  crypt:image.img@1M
	disk.RegisterScheme("crypt:", func(spec string, o disk.OpenOptions) (disk.Device, error) {
		s := strings.TrimPrefix(spec, "crypt:")
		sel := ""
		if i := strings.LastIndexAny(s, "#@"); i > 0 {
			s, sel = s[:i], s[i:]
		}
		d, err := disk.Open(s, disk.OpenOptions{})
		if err != nil {
			return nil, err
		}
		if sel == "" {
			// FileVault verschlüsselt je Datei: Hier bleibt es beim Laufwerk, der APFS-Leser nimmt das Kennwort selbst.
			if found, _ := Locate(d); len(found) == 0 && hasAPFS(d) {
				return d, nil
			}
			v, _, err := UnlockAuto(d)
			if err != nil {
				d.Close()
				return nil, HintKey(err)
			}
			ui.OK("%s", v.Info)
			return v, nil
		}
		off, err := ResolveOffset(d, sel)
		if err != nil {
			d.Close()
			return nil, err
		}
		v, err := Unlock(d, off)
		if err != nil {
			d.Close()
			return nil, HintKey(err)
		}
		ui.OK("%s", v.Info)
		return v, nil
	})
}
