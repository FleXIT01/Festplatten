package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/ui"
)

// remove entfernt die Verschlüsselung, die Dateien bleiben. LUKS und VeraCrypt macht fpt selbst, BitLocker und FileVault
// das System.
func (k *keepJob) remove(target string) error {
	if runtime.GOOS != "darwin" {
		if err := refuseFileVault(target); err != nil {
			return err
		}
	}
	own, err := k.ownRemoval(target)
	if err != nil {
		return err
	}
	if !own {
		return removeEncryption(target)
	}
	d, inf, err := openForWrite(target, false, false)
	if err != nil {
		return err
	}
	k.dev = d
	defer func() { k.dev.Close() }()
	ui.Header("Verschlüsselung entfernen, Dateien behalten")
	if inf != nil {
		ui.Println("  " + describe(inf))
	}
	dir, done, err := k.journalDir(target)
	if err != nil {
		return err
	}
	if done != nil {
		defer done()
	}
	if err := journalElsewhere(dir, inf); err != nil {
		return err
	}
	for _, w := range k.candidates(d, inf, target) {
		if fde.InPlaceMarker(w.d, 0) != "" {
			return k.resume(w, dir, target)
		}
		// Ganz am Ende steht schon das offene Dateisystem da, nur das Aufräumen fehlt noch
		if base, st, err := findKeepJournal(w, dir); err == nil && st.Decrypting() {
			if st.Phase >= 3 {
				return k.resume(w, dir, target)
			}
			if fde.InPlaceUntouched(w.d, base) {
				fde.RemoveInPlaceJournal(base)
			}
		}
	}
	return k.startUndo(d, inf, target, dir)
}

// ownRemoval: Macht fpt das selbst (true) oder das Betriebssystem?
func (k *keepJob) ownRemoval(target string) (bool, error) {
	if runtime.GOOS == "linux" {
		return true, nil
	}
	d, err := disk.Open(target, disk.OpenOptions{})
	if err != nil {
		return false, err
	}
	defer d.Close()
	for _, w := range k.candidates(d, nil, target) {
		if fde.InPlaceMarker(w.d, 0) != "" || fde.IsLUKS(w.d, 0) {
			return true, nil
		}
	}
	found, unknown := fde.Locate(d)
	if len(found) > 0 || len(unknown) == 0 {
		return false, nil
	}
	ap, _ := findFileVault(d, 0)
	return ap == nil, nil // sonst bleibt nur VeraCrypt
}

// find öffnet das verschlüsselte Volume und liefert sein Fenster. Es beginnt dort bei Byte 0.
func (k *keepJob) find(d disk.Device, inf *disk.Info, target string) (*keepTarget, *fde.Volume, error) {
	var v *fde.Volume
	at := fde.Found{Part: k.part}
	var err error
	if k.part > 0 {
		if at.Offset, err = fde.ResolveOffset(d, fmt.Sprintf("#%d", k.part)); err == nil {
			v, err = fde.Unlock(d, at.Offset)
		}
	} else {
		v, at, err = fde.UnlockAuto(d)
	}
	if err != nil {
		return nil, nil, fde.HintKey(err)
	}
	for _, w := range k.candidates(d, inf, target) {
		if w.off == at.Offset {
			return w, v, nil
		}
	}
	return nil, nil, fmt.Errorf("Partition %d gibt es nicht", at.Part)
}

// refuseFileVault: FileVault entfernt nur macOS selbst. Ohne diese Prüfung hieße es unter Linux „nicht verschlüsselt“,
// unter Windows liefe es in den BitLocker-Weg.
func refuseFileVault(target string) error {
	d, err := disk.Open(target, disk.OpenOptions{})
	if err != nil {
		return nil // das meldet der normale Weg
	}
	defer d.Close()
	if found, _ := fde.Locate(d); len(found) > 0 {
		return nil
	}
	if a, _ := findFileVault(d, 0); a == nil {
		return nil
	}
	return errors.New("FileVault entfernt nur macOS selbst: das Laufwerk an einem Mac anstecken und dort „fpt unlock … --remove“ aufrufen. Hier geht: Dateien mit --files herausholen")
}

func (k *keepJob) startUndo(d disk.Device, inf *disk.Info, target, dir string) error {
	if os.Getenv("FPT_KEY") == "" && os.Getenv("FPT_KEYFILE") == "" {
		os.Setenv("FPT_KEY", ui.ReadPassword("Kennwort: ")) // wird mehrmals gebraucht, gefragt wird nur einmal
	}
	t, v, err := k.find(d, inf, target)
	if err != nil {
		return err
	}
	switch {
	case v.Scheme() == "bitlocker":
		return fmt.Errorf("BitLocker entfernt nur Windows selbst: im Explorer das Laufwerk mit der rechten Maustaste anklicken → „BitLocker verwalten“ → „BitLocker deaktivieren“. Hier geht: Dateien mit --files herausholen")
	case v.Scheme() == "":
		return fmt.Errorf("%s lässt sich nicht an Ort und Stelle entschlüsseln. Dateien mit --files herausholen, dann das Laufwerk neu formatieren", v.Info)
	}
	k.kind, t.fs = v.Scheme(), ""
	if i := fsx.Detect(v, 0); i != nil {
		t.fs = i.Type
	} else {
		return fmt.Errorf("das Kennwort stimmt, im Inneren ist aber kein Dateisystem, das fpt erkennt. Es wurde nichts verändert")
	}
	ui.Info("Gefunden: %s, darin %s", v.Info, t.fs)
	ui.Warn("Danach liegen alle Dateien offen da: Wer das Laufwerk hat, kann sie lesen.")
	ui.Warn("Eine Sicherung wichtiger Dateien ist trotzdem ratsam. Laufwerk angesteckt und den Rechner eingeschaltet lassen.")
	ui.Info("Nach einer Unterbrechung am selben Rechner denselben Befehl noch einmal aufrufen: fpt unlock %s --remove", k.resumeArgs(target))
	if !ui.Confirm(ui.Tf("Verschlüsselung von %s entfernen? Die Dateien bleiben erhalten.", t.path)) {
		return fmt.Errorf("abgebrochen")
	}
	id := fde.NewInPlaceID()
	base := filepath.Join(dir, keepPrefix+id[:12])
	opt, end := k.options()
	err = fde.StartDecryptInPlace(t.d, fde.DecryptSpec{Kind: k.kind, FS: t.fs, Name: keepName(t), ID: id, Open: openAtStart}, base, opt)
	t, err = k.again(t, base, err, func(d disk.Device) error { return fde.ResumeDecryptInPlace(d, base, openAtStart, opt) }, end)
	if err != nil {
		if fde.InPlaceUntouched(t.d, base) {
			fde.RemoveInPlaceJournal(base)
			return fmt.Errorf("%w\nEs wurde nichts verändert, das Laufwerk ist weiter verschlüsselt", err)
		}
		return k.interrupted(err, target)
	}
	return k.opened(t)
}

func openAtStart(d disk.Device) (*fde.Volume, error) { return fde.Unlock(d, 0) }

func (k *keepJob) resumeUndo(t *keepTarget, base string, st *fde.InPlaceState, target string) error {
	ui.Info("Unterbrochene Entschlüsselung (%s, %d %% fertig) wird fortgesetzt", fde.InPlaceKindName(st.Kind), 100*st.Done/st.Chunks)
	if os.Getenv("FPT_KEY") == "" && os.Getenv("FPT_KEYFILE") == "" {
		os.Setenv("FPT_KEY", ui.ReadPassword("Kennwort: "))
	}
	opt, end := k.options()
	resume := func(d disk.Device) error { return fde.ResumeDecryptInPlace(d, base, openAtStart, opt) }
	err := resume(t.d)
	t, err = k.again(t, base, err, resume, end)
	switch {
	case errors.Is(err, fde.ErrInPlacePassword):
		return fmt.Errorf("%w\nDie Entschlüsselung ist noch unterbrochen, die Dateien sind bis zum Ende nicht lesbar. NICHT formatieren! Mit dem richtigen Kennwort fortsetzen: fpt unlock %s --remove", err, k.resumeArgs(target))
	case err != nil:
		return k.interrupted(err, target)
	}
	return k.opened(t)
}

func (k *keepJob) opened(t *keepTarget) error {
	if err := t.d.Sync(); err != nil {
		return err
	}
	if !t.d.IsFile() && t.info != nil && !isPartition(t.info) {
		_ = disk.RereadPartitions(windowParent(t))
	}
	ui.OK("%s ist nicht mehr verschlüsselt, die Dateien sind erhalten geblieben (alles zurückgelesen und verglichen)", t.path)
	ui.Info("Laufwerk abstecken und neu anstecken, dann öffnet es sich wie jedes andere.")
	return nil
}

// ---------- Laufwerk weg: warten und von selbst weitermachen ----------

const rejoinWait = 30 * time.Minute

var (
	rejoinPause = 2 * time.Second
	driveList   = disk.List // für Tests
)

// again wartet, wenn das Laufwerk mitten in der Arbeit verschwunden ist, bis genau dieses wieder da ist, und macht weiter.
func (k *keepJob) again(t *keepTarget, base string, err error, resume func(d disk.Device) error, end func()) (*keepTarget, error) {
	end() // die Fortschrittsanzeige
	last, stuck := "", 0
	for errors.Is(err, fde.ErrInPlaceGone) && t.info != nil {
		st, e := fde.ReadInPlaceState(base)
		if e != nil {
			return t, err
		}
		if now := fmt.Sprint(st.Phase, st.Done); now != last {
			last, stuck = now, 0
		} else if stuck++; stuck >= 3 {
			return t, err // kommt zurück, aber nicht voran
		}
		ui.Warn("Das Laufwerk antwortet nicht mehr. Der Zwischenstand ist gesichert.")
		ui.Info("Laufwerk abstecken und neu anstecken, am besten an einem anderen Anschluss und ohne USB-Hub. fpt wartet bis zu 30 Minuten und macht dann von selbst weiter.")
		w := k.rejoin(t, base, st)
		if w == nil {
			return t, err
		}
		t = w
		ui.OK("Dasselbe Laufwerk ist wieder da (%s), es geht weiter", t.path)
		err = resume(t.d)
		end()
	}
	return t, err
}

func (k *keepJob) rejoin(t *keepTarget, base string, st *fde.InPlaceState) *keepTarget {
	old := k.dev
	old.Close()
	k.dev = closedDev{old}
	for until := time.Now().Add(rejoinWait); time.Now().Before(until) && !stopRequested(); time.Sleep(rejoinPause) {
		list, err := driveList()
		if err != nil {
			continue
		}
		for i := range list {
			for _, p := range places(&list[i], st.Size, t.d != old) {
				if w := k.reopen(p, base, st); w != nil {
					return w
				}
			}
		}
	}
	return nil
}

// place ist eine Stelle, an der das Laufwerk wieder aufgetaucht sein könnte.
type place struct {
	path      string // was geöffnet wird
	off, size int64  // Partition darin
	show      string
}

// places: das Laufwerk oder seine Partitionen, soweit die Größe stimmt. whole: Vorher war das ganze Laufwerk offen und
// bearbeitet wurde eine Partition darauf.
func places(inf *disk.Info, size int64, whole bool) (l []place) {
	if inf.Size == size {
		l = append(l, place{inf.Path, 0, size, inf.Path})
	}
	for _, p := range inf.Partitions {
		show := p.Path
		if show == "" {
			show = inf.Path
		}
		if p.Size != size {
			continue
		} else if whole {
			l = append(l, place{inf.Path, p.Start, size, show})
		} else if p.Path != "" {
			l = append(l, place{p.Path, 0, size, show})
		}
	}
	return l
}

// reopen prüft zuerst nur lesend, ob die Kennung (128 Bit Zufall) dieses Vorgangs am Laufwerk steht. Nur wo sie schon oder
// noch fehlt, entscheiden Modell, Seriennummer und Größe.
func (k *keepJob) reopen(p place, base string, st *fde.InPlaceState) *keepTarget {
	ro, err := disk.Open(p.path, disk.OpenOptions{})
	if err != nil {
		return nil
	}
	id, err := fde.ReadInPlaceMarker(ro, p.off)
	ro.Close()
	if err != nil || id != st.ID && (id != "" || st.Phase < 3) {
		return nil
	}
	d, inf, err := openForWrite(p.path, false, false)
	if err != nil {
		return nil
	}
	w := &keepTarget{d: d, off: p.off, path: p.show, open: p.show, info: inf}
	if p.off > 0 {
		w.d = disk.Window(d, p.off, p.size)
	}
	if got, _, err := findKeepJournal(w, filepath.Dir(base)); err != nil || got != base || id == "" && (inf == nil || inf.Serial == "") {
		d.Close()
		return nil
	}
	k.dev = d
	return w
}

// closedDev: schon geschlossen, ein zweites Close schadet nicht.
type closedDev struct{ disk.Device }

func (closedDev) Close() error { return nil }
