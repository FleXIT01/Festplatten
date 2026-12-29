package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "password", aliases: []string{"kennwort", "passwort"}, group: "Datenrettung",
		short: "Kennwort eines verschlüsselten Laufwerks ändern, hinzufügen oder entfernen (LUKS, VeraCrypt) und den Kopf sichern",
		usage: `password change  LAUFWERK[#PARTITION]          (Kennwort ändern: LUKS, VeraCrypt)
       password add     LAUFWERK[#PARTITION]          (zusätzliches Kennwort, z. B. für den Notfall: LUKS)
       password remove  LAUFWERK[#PARTITION]          (ein Kennwort entfernen, das letzte bleibt immer: LUKS)
       password info    LAUFWERK[#PARTITION]          (Verfahren und belegte Schlüsselplätze)
       password backup  LAUFWERK[#PARTITION] DATEI    (Kopf sichern: LUKS, VeraCrypt, BitLocker)
       password restore LAUFWERK[#PARTITION] DATEI    (gesicherten Kopf zurückspielen)
       Die Dateien bleiben dabei unberührt. Das bisherige Kennwort kommt per Eingabe oder über FPT_KEY, das neue
       über FPT_KEY2. Ist der Kopf eines verschlüsselten Laufwerks beschädigt, hilft auch das richtige Kennwort nicht
       mehr – die Sicherung davon rettet dann alles. Sie öffnet das Laufwerk mit den Kennwörtern, die beim Sichern
       galten: getrennt vom Laufwerk und sicher aufbewahren, nach einem Kennwortwechsel neu anlegen.
       Eine LUKS-Sicherung ist dieselbe Datei wie von „cryptsetup luksHeaderBackup“.
       Bei VeraCrypt: --veracrypt angeben, wenn fpt die Art nicht erkennt; PIM über FPT_PIM.`,
		run: cmdPassword})
}

// lockedVolume ist der verschlüsselte Bereich, um den es geht.
type lockedVolume struct {
	d    disk.Device // nur der Bereich (Partition oder ganze Datei)
	kind string      // LUKS, BitLocker oder VeraCrypt (vermutet)
	name string
}

func cmdPassword(args []string) error {
	c := find("password")
	fs := flags(c)
	force := fs.Bool("force-system", false, "Systemlaufwerk erlauben")
	vera := fs.Bool("veracrypt", false, "Es ist VeraCrypt (hat keinen erkennbaren Kopf)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	what, file := pos[0], ""
	switch what {
	case "backup", "restore":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		file = pos[2]
	case "change", "add", "remove", "info":
	default:
		return fmt.Errorf("unbekannte Aktion %q (möglich: change, add, remove, info, backup, restore)", what)
	}
	spec, sel := pos[1], ""
	if i := strings.LastIndexAny(spec, "#@"); i > 0 {
		spec, sel = spec[:i], spec[i:]
	}
	adminHint()
	var d disk.Device
	if what == "info" || what == "backup" {
		d, err = disk.Open(spec, disk.OpenOptions{})
	} else {
		d, _, err = openForWrite(spec, *force, false)
	}
	if err != nil {
		return err
	}
	defer d.Close()
	if what == "restore" {
		return restoreHeader(d, sel, file)
	}
	v, err := findLocked(d, sel, *vera)
	if err != nil {
		return err
	}
	if what == "info" {
		return passwordInfo(v)
	}
	if what == "backup" {
		return backupHeader(v, file)
	}
	return editPassword(v, what)
}

// partRegion liefert den mit #N oder @BYTES gewählten Bereich, ohne Angabe das Ganze.
func partRegion(d disk.Device, sel string) (disk.Device, error) {
	off, err := fde.ResolveOffset(d, sel)
	if err != nil || off == 0 {
		return d, err
	}
	size := d.Size() - off
	if t, err := part.Read(d); err == nil {
		for _, p := range t.Partitions {
			if int64(p.StartLBA)*int64(t.SectorSize) == off {
				size = int64(p.Sectors()) * int64(t.SectorSize)
			}
		}
	}
	if off < 0 || size <= 0 || off+size > d.Size() {
		return nil, fmt.Errorf("der gewählte Bereich liegt außerhalb des Laufwerks")
	}
	return disk.Window(d, off, size), nil
}

func findLocked(d disk.Device, sel string, vera bool) (*lockedVolume, error) {
	name := d.Path()
	if sel == "" {
		found, unknown := fde.Locate(d)
		if len(found) == 0 {
			found = unknown
		}
		if len(found) > 1 {
			var l []string
			for _, f := range found {
				l = append(l, fmt.Sprintf("#%d %s", f.Part, f.Kind))
			}
			return nil, fmt.Errorf("mehrere Partitionen kommen in Frage (%s) – bitte die Nummer der Partition angeben", strings.Join(l, ", "))
		}
		if len(found) == 0 && !vera {
			return nil, fmt.Errorf("%s ist nicht verschlüsselt", name)
		}
		if len(found) == 1 && found[0].Offset > 0 {
			sel = fmt.Sprintf("#%d", found[0].Part)
		}
	}
	r, err := partRegion(d, sel)
	if err != nil {
		return nil, err
	}
	v := &lockedVolume{d: r, kind: "VeraCrypt", name: name + sel}
	switch {
	case vera:
	case fde.IsLUKS(r, 0):
		v.kind = "LUKS"
	case fde.IsBitLocker(r, 0):
		v.kind = "BitLocker"
	}
	return v, nil
}

func passwordInfo(v *lockedVolume) error {
	switch v.kind {
	case "LUKS":
		inf, err := fde.InspectLUKS(v.d, 0)
		if err != nil {
			return err
		}
		ui.Info("%s: LUKS%d, %s, %d Bit", v.name, inf.Version, inf.Cipher, inf.Bits)
		ui.Info("Eingerichtete Kennwörter und Schlüssel: %d (%s)", len(inf.Keyslots), strings.Join(inf.Keyslots, ", "))
	case "BitLocker":
		inf, err := fde.InspectBitLocker(v.d, 0)
		if err != nil {
			return err
		}
		ui.Info("%s: BitLocker (%s), Schutz: %s", v.name, fde.MethodName(inf.Method), ui.TList(inf.Protectors))
	default:
		ui.Info("%s: keine Kennung. Das ist bei VeraCrypt normal: Es sieht aus wie Zufall, bis das Kennwort stimmt.", v.name)
	}
	return nil
}

func currentPassword() (string, error) {
	pw := os.Getenv("FPT_KEY")
	if pw == "" && ui.IsTerminal(os.Stdin) {
		pw = ui.ReadPassword(ui.T("Bisheriges Kennwort: "))
	}
	if pw == "" {
		return "", fmt.Errorf("kein Kennwort angegeben")
	}
	return pw, nil
}

func editPassword(v *lockedVolume, what string) error {
	if v.kind == "BitLocker" {
		return fmt.Errorf("bei BitLocker geht das nur unter Windows: Rechtsklick auf das Laufwerk, „BitLocker verwalten“, „Kennwort ändern“. Den Kopf kann fpt sichern (password backup)")
	}
	if v.kind == "VeraCrypt" && what != "change" {
		return fmt.Errorf("VeraCrypt kennt nur ein Kennwort je Laufwerk – es lässt sich ändern (password change), aber nicht ergänzen oder entfernen")
	}
	old, err := currentPassword()
	if err != nil {
		return err
	}
	if what == "remove" {
		if !ui.ConfirmRisky("JA", "Dieses Kennwort öffnet %s danach nicht mehr", v.name) {
			return fmt.Errorf("abgebrochen")
		}
		if err := fde.RemoveLUKSKey(v.d, 0, []byte(old)); err != nil {
			return wrongPassword(err)
		}
		ui.OK("Kennwort entfernt. Die übrigen gelten weiter.")
		return nil
	}
	neu, err := askNewPasswordEnv("FPT_KEY2", ui.T("Neues Kennwort: "))
	if err != nil {
		return err
	}
	if neu == old {
		return fmt.Errorf("das neue Kennwort ist dasselbe wie das bisherige")
	}
	ui.Info("Kennwort wird geprüft und der Schlüssel neu verpackt …")
	switch {
	case v.kind == "VeraCrypt":
		var o fde.VeraCryptOptions
		if o.PIM, err = pimFromEnv(); err != nil {
			return err
		}
		_, err = fde.ChangeVeraCryptKey(v.d, 0, []byte(old), []byte(neu), o)
	case what == "add":
		_, err = fde.AddLUKSKey(v.d, 0, []byte(old), []byte(neu), fde.KeyKDF{})
	default:
		err = fde.ChangeLUKSKey(v.d, 0, []byte(old), []byte(neu), fde.KeyKDF{})
	}
	if err != nil {
		return wrongPassword(err)
	}
	if what == "add" {
		ui.OK("Zusätzliches Kennwort eingerichtet. Beide öffnen das Laufwerk.")
		return nil
	}
	ui.OK("Kennwort geändert und geprüft. Die Dateien sind unverändert.")
	ui.Warn("Ältere Kopien des Kopfes (Kopfsicherung, Image des Laufwerks) lassen sich weiter mit dem alten Kennwort öffnen. Eine Kopfsicherung jetzt neu anlegen und die alte löschen.")
	return nil
}

func pimFromEnv() (int, error) {
	s := os.Getenv("FPT_PIM")
	if s == "" {
		return 0, nil
	}
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n < 0 {
		return 0, fmt.Errorf("ungültige PIM %q", s)
	}
	return n, nil
}

func wrongPassword(err error) error {
	switch {
	case errors.Is(err, fde.ErrWrongKey):
		return fde.HintKey(fmt.Errorf("das bisherige Kennwort stimmt nicht – es wurde nichts verändert"))
	case errors.Is(err, fde.ErrNoVeraCrypt):
		return fde.HintKey(fmt.Errorf("das bisherige Kennwort stimmt nicht, oder hier ist kein VeraCrypt – es wurde nichts verändert"))
	}
	return err
}

func backupHeader(v *lockedVolume, file string) error {
	if v.kind == "VeraCrypt" { // ohne Kennung: nur mit Kennwort ist sicher, dass die Sicherung etwas taugt
		pw, err := currentPassword()
		if err != nil {
			return err
		}
		pim, err := pimFromEnv()
		if err != nil {
			return err
		}
		if _, err := fde.OpenVeraCryptAuto(v.d, 0, []byte(pw), fde.VeraCryptOptions{PIM: pim}); err != nil {
			return wrongPassword(err)
		}
	}
	h, err := fde.ReadHeader(v.d, v.kind == "VeraCrypt")
	if err != nil {
		return err
	}
	if err := saveHeader(h, file); err != nil {
		return err
	}
	ui.OK("Kopf von %s gesichert: %s", v.name, file)
	ui.Warn("Nicht auf demselben Laufwerk aufbewahren. Die Datei öffnet das Laufwerk zusammen mit dem jetzigen Kennwort, auch wenn es später geändert wird.")
	return nil
}

func saveHeader(h *fde.HeaderBackup, file string) error {
	if _, err := os.Lstat(file); err == nil {
		return fmt.Errorf("%s gibt es schon – bitte einen anderen Namen wählen", file)
	}
	b, err := h.Bytes()
	if err != nil {
		return err
	}
	if err := atomicfile.Create(file, func(tmp string) error { return os.WriteFile(tmp, b, 0o600) }); err != nil {
		return err
	}
	if _, err := fde.LoadHeader(file); err != nil {
		return fmt.Errorf("die Kopfsicherung lässt sich nicht wieder lesen: %v", err)
	}
	return nil
}

// restoreHeader spielt die Sicherung zurück; der jetzige Kopf wird vorher daneben gesichert.
func restoreHeader(d disk.Device, sel, file string) error {
	h, err := fde.LoadHeader(file)
	if err != nil {
		return err
	}
	r, err := headerTarget(d, sel, h)
	if err != nil {
		return err
	}
	if err := h.Fits(r); err != nil {
		return err
	}
	if !ui.ConfirmRisky("SCHREIBEN", "Der Kopf (%s) auf %s wird durch die Sicherung ersetzt", h.Kind, d.Path()+sel) {
		return fmt.Errorf("abgebrochen")
	}
	if now, err := h.Current(r); err != nil {
		ui.Warn("Der jetzige Kopf ist nicht lesbar und wird nicht gesichert: %v", err)
	} else {
		b, err := now.Raw()
		if err != nil {
			return err
		}
		keep := file + ".vorher-" + time.Now().Format("20060102-150405")
		if err := atomicfile.Create(keep, func(tmp string) error { return os.WriteFile(tmp, b, 0o600) }); err != nil {
			return fmt.Errorf("der jetzige Kopf ließ sich nicht sichern, es wurde nichts verändert: %v", err)
		}
		ui.Info("Der jetzige Kopf liegt zur Sicherheit in %s", keep)
	}
	if err := h.Restore(r); err != nil {
		return err
	}
	ui.OK("Kopf zurückgespielt und geprüft. Es gelten wieder die Kennwörter von damals.")
	return nil
}

// headerTarget findet den Bereich, zu dem die Sicherung gehört: angegeben, sonst der einzige mit passender Größe.
func headerTarget(d disk.Device, sel string, h *fde.HeaderBackup) (disk.Device, error) {
	if sel != "" {
		return partRegion(d, sel)
	}
	t, err := part.Read(d)
	if err != nil || len(t.Partitions) == 0 || h.Size == d.Size() {
		return d, nil
	}
	return nil, fmt.Errorf("%s hat Partitionen – bitte die Nummer der verschlüsselten Partition angeben", d.Path())
}
