package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fleet"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/usb"
)

// Live-Stick aktualisieren: Ein fpt-Live-Stick ist die 1:1 geschriebene fpt-live.iso. Statt ihn neu zu
// erstellen, erkennt fpt den Stick samt Version, holt die neueste (per Prüfsumme geprüfte) ISO und
// schreibt nur die Bereiche, die sich geändert haben. Alles hinter dem ISO-Bereich bleibt unberührt.
// Das Live-System läuft vollständig im Arbeitsspeicher – es kann daher auch seinen eigenen Stick
// aktualisieren; die neue Version gilt ab dem nächsten Start.

// liveMediumArch sagt, für welchen Prozessor das fpt-Live-Medium r ist, leer, wenn es keines ist. Der Stick für ARM trägt
// einen eigenen Namen: Ältere fpt kennen ihn nicht und spielen ihm beim Aktualisieren nicht das falsche System auf.
func liveMediumArch(r io.ReaderAt) string {
	pvd := make([]byte, 2048)
	if _, err := r.ReadAt(pvd, 16*2048); err != nil || string(pvd[1:6]) != "CD001" {
		return ""
	}
	switch name := strings.TrimRight(string(pvd[40:72]), " \x00"); {
	case name == "FPT_ARM64":
		return "arm64"
	case strings.Contains(name, "FPT_LIVE"):
		return "amd64"
	}
	return ""
}

// liveISOName ist der Name des Live-Systems in der Veröffentlichung.
func liveISOName(arch string) string {
	if arch == "arm64" {
		return "fpt-live-arm64.iso"
	}
	return "fpt-live.iso"
}

// liveMediumVersion prüft, ob r ein fpt-Live-Medium ist, und liest die Version aus boot/fpt-live.id
// (leer bei Medien vor 2.7.2, die noch keine Version eintragen).
func liveMediumVersion(r io.ReaderAt) (bool, string) {
	if liveMediumArch(r) == "" {
		return false, ""
	}
	id, err := fleet.ReadISOFileAt(r, "boot/fpt-live.id")
	if err != nil {
		return true, ""
	}
	for _, line := range strings.Split(string(id), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "version="); ok {
			return true, v
		}
	}
	return true, ""
}

func showLiveVersion(v string) string {
	if v == "" {
		return ui.T("älter (vor 2.7.2)")
	}
	return v
}

// latestLiveISO liefert das neueste Live-System für arch aus der Veröffentlichung (geprüft); ohne Netz die
// zuletzt geladene bzw. eine vorhandene – mit Hinweis, dass sie nicht die neueste sein muss.
func latestLiveISO(arch string) (string, error) {
	name := liveISOName(arch)
	dest := filepath.Join(fptCacheDir(), name)
	ui.Info("Hole die neueste %s aus der Veröffentlichung (Prüfsumme wird geprüft) …", name)
	if _, err := fetchReleaseFile(name, dest); err == nil {
		return dest, nil
	} else if stopped() {
		return "", err
	} else if fileExistsApp(dest) {
		ui.Warn("Konnte nicht prüfen, ob es eine neuere gibt (%v) – verwende die früher geladene %s", err, dest)
		return dest, nil
	} else if p := findLiveISO(arch); p != "" {
		ui.Warn("Keine Verbindung (%v) – verwende die vorhandene %s", err, p)
		return p, nil
	} else {
		return "", fetchHint(name, err)
	}
}

// findLiveSticks sucht angeschlossene fpt-Live-Sticks (für „fpt usb update“ ohne Laufwerksangabe).
func findLiveSticks() []string {
	ds, err := disk.List()
	if err != nil {
		return nil
	}
	var out []string
	for _, d := range ds {
		if isLiveMedium(d.Path) {
			out = append(out, d.Path)
		}
	}
	return out
}

func cmdUSBUpdate(pos []string, isoPath string, noVerify bool) error {
	dev := ""
	if len(pos) > 0 {
		dev = pos[0]
	} else {
		sticks := findLiveSticks()
		switch len(sticks) {
		case 0:
			return fmt.Errorf("kein fpt-Live-Stick gefunden – Stick anstecken oder angeben: fpt usb update GERÄT")
		case 1:
			dev = sticks[0]
			ui.Info("fpt-Live-Stick gefunden: %s", dev)
		default:
			return fmt.Errorf("mehrere fpt-Live-Sticks angeschlossen (%s) – bitte einen angeben: fpt usb update GERÄT", strings.Join(sticks, ", "))
		}
	}
	// erst lesend prüfen: nur echte fpt-Live-Sticks werden „aktualisiert“
	rd, err := openRead(dev, false)
	if err != nil {
		return err
	}
	isLive, oldVer := liveMediumVersion(rd)
	arch := liveMediumArch(rd)
	rd.Close()
	if !isLive {
		return fmt.Errorf("%s ist kein fpt-Live-Stick – zum Neuerstellen: fpt usb live %s (überschreibt den Stick)", dev, dev)
	}
	if isoPath == "" {
		if isoPath, err = latestLiveISO(arch); err != nil {
			return err
		}
	}
	iso, err := os.Open(isoPath)
	if err != nil {
		return err
	}
	defer iso.Close()
	st, err := iso.Stat()
	if err != nil {
		return err
	}
	isLiveISO, newVer := liveMediumVersion(iso)
	if !isLiveISO {
		return fmt.Errorf("%s ist keine fpt-live.iso", isoPath)
	}
	if a := liveMediumArch(iso); a != arch {
		return fmt.Errorf("%s ist für einen anderen Prozessor (%s) als der Stick (%s)", isoPath, a, arch)
	}
	ui.Info("Stick %s: Version %s → neue Version %s", dev, showLiveVersion(oldVer), showLiveVersion(newVer))

	// Der eigene Startstick des Live-Systems ist sonst geschützt – hier ist das Überschreiben gewollt
	// (geprüft: es ist ein fpt-Live-Stick, und das System läuft aus dem Arbeitsspeicher).
	d, inf, err := openForWrite(dev, runningLive(), true)
	if err != nil {
		return err
	}
	defer d.Close()
	if st.Size() > d.Size() {
		return fmt.Errorf("Stick zu klein: %s nötig, %s vorhanden", ui.SI(st.Size()), ui.SI(d.Size()))
	}
	if !ui.Confirm(fmt.Sprintf("fpt-Live-Stick %s aktualisieren? Nur der fpt-Bereich (%s) wird ersetzt.", describe(inf), ui.SI(st.Size()))) {
		return fmt.Errorf("abgebrochen")
	}
	src, err := usb.KeepData(iso, st.Size(), d)
	if err != nil {
		return err
	}
	changed, err := diffWrite(src, d, st.Size())
	_ = disk.RereadPartitions(d)
	if err != nil {
		return fmt.Errorf("%v – den Vorgang einfach erneut starten (es wird dort weitergemacht, wo noch Unterschiede sind)", err)
	}
	if changed == 0 {
		ui.OK("Der Stick ist bereits auf dem neuesten Stand (%s).", showLiveVersion(newVer))
	} else {
		ui.OK("%s von %s geändert", ui.SI(changed), ui.SI(st.Size()))
	}
	if !noVerify {
		if err := verifyAgainst(src, d, st.Size()); err != nil {
			return err
		}
		ui.OK("Verifikation erfolgreich: Stick entspricht der neuen %s", liveISOName(arch))
	}
	if changed > 0 {
		ui.OK("fpt-Live-Stick aktualisiert: %s → %s", showLiveVersion(oldVer), showLiveVersion(newVer))
		if runningLive() {
			ui.Info("Die neue Version gilt ab dem nächsten Start (Menü: n = Neustart).")
		}
	}
	if !usb.DataArea(d) {
		ui.Info("Diesem Stick fehlt der Bereich %s, in den das Live-System Nachweise und Berichte sichert. Er entsteht, wenn du den Stick neu erstellst: fpt usb live %s", usb.DataLabel, dev)
	}
	return nil
}

// addDataArea legt auf einem neuen Live-Stick den Bereich FPT-DATEN an. Klappt das nicht, startet der Stick trotzdem.
func addDataArea(isoPath, dev string) {
	st, err := os.Stat(isoPath)
	if err != nil || liveFileArch(isoPath) == "" {
		return
	}
	d, _, err := openForWrite(dev, false, true)
	if err != nil {
		ui.Warn("Bereich %s nicht angelegt: %v", usb.DataLabel, err)
		return
	}
	defer d.Close()
	size, err := usb.AddData(d, st.Size())
	switch {
	case err != nil:
		ui.Warn("Bereich %s nicht angelegt: %v", usb.DataLabel, err)
	case size == 0:
		ui.Info("Für den Bereich %s ist der Stick zu klein (ab 2 GB). Das Live-System startet trotzdem, Nachweise sicherst du dort auf einen zweiten Stick.", usb.DataLabel)
	default:
		ui.OK("Bereich %s angelegt (%s): Dort sichert das Live-System Zertifikate, Nachweise und Berichte.", usb.DataLabel, ui.SI(size))
	}
}

func liveFileArch(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	return liveMediumArch(f)
}

// diffWrite schreibt src[0:n] nach dst, aber nur Blöcke, die sich unterscheiden. Der erste Block
// (Partitionstabelle und Startcode) kommt zuletzt, damit ein abgebrochener Lauf möglichst lange den
// alten Startbereich behält. Liefert die Zahl der geänderten Bytes.
func diffWrite(src io.ReaderAt, dst disk.Device, n int64) (int64, error) {
	const blk = 1 << 20
	a, b := disk.AlignedBuf(blk), disk.AlignedBuf(blk)
	var changed int64
	p := ui.NewProgress("Abgleich", n)
	writeIfDiff := func(off int64) error {
		l := int64(blk)
		if off+l > n {
			l = n - off
		}
		if _, err := src.ReadAt(a[:l], off); err != nil && err != io.EOF {
			return err
		}
		// Gerät in ganzen Sektoren lesen/schreiben (direkter Zugriff verlangt Ausrichtung)
		sec := int64(dst.SectorSize())
		if sec <= 0 {
			sec = 512
		}
		la := (l + sec - 1) / sec * sec
		if off+la > dst.Size() {
			la = l
		}
		if err := disk.ReadFull(dst, b[:la], off); err != nil {
			return fmt.Errorf("Stick lesen bei %d: %v", off, err)
		}
		if !bytes.Equal(a[:l], b[:l]) {
			copy(b[:l], a[:l]) // Rest des letzten Sektors bleibt wie auf dem Stick
			if _, err := dst.WriteAt(b[:la], off); err != nil {
				return fmt.Errorf("Stick schreiben bei %d: %v", off, err)
			}
			changed += l
		}
		p.Add(l)
		return nil
	}
	for off := int64(blk); off < n; off += blk {
		if stopped() {
			return changed, fmt.Errorf("abgebrochen")
		}
		if err := writeIfDiff(off); err != nil {
			return changed, err
		}
	}
	if err := dst.Sync(); err != nil {
		return changed, err
	}
	if err := writeIfDiff(0); err != nil {
		return changed, err
	}
	p.Finish()
	return changed, dst.Sync()
}

// verifyAgainst liest den Stick zurück und vergleicht ihn per SHA-256 mit src[0:n].
func verifyAgainst(src io.ReaderAt, dst disk.Device, n int64) error {
	if err := disk.FlushCache(dst); err != nil {
		return fmt.Errorf("Cache vor der Verifikation nicht geleert (%v) – die Verifikation wäre nicht aussagekräftig", err)
	}
	hs, hd := sha256.New(), sha256.New()
	if _, err := io.Copy(hs, io.NewSectionReader(src, 0, n)); err != nil {
		return err
	}
	const blk = 4 << 20
	buf := disk.AlignedBuf(blk)
	p := ui.NewProgress("Verifikation", n)
	for off := int64(0); off < n; off += blk {
		l := int64(blk)
		if off+l > n {
			l = n - off
		}
		sec := int64(dst.SectorSize())
		if sec <= 0 {
			sec = 512
		}
		la := (l + sec - 1) / sec * sec
		if off+la > dst.Size() {
			la = l
		}
		if err := disk.ReadFull(dst, buf[:la], off); err != nil {
			return err
		}
		hd.Write(buf[:l])
		p.Add(l)
	}
	p.Finish()
	if a, b := hex.EncodeToString(hs.Sum(nil)), hex.EncodeToString(hd.Sum(nil)); a != b {
		return fmt.Errorf("Verifikation fehlgeschlagen: Stick (%s) weicht von der ISO (%s) ab – erneut starten", b[:16], a[:16])
	}
	return nil
}
