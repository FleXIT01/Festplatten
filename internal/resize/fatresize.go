package resize

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/flexit01/festplatten/internal/ui"
)

// FAT16, FAT32 und exFAT verkleinert und vergrößert fpt selbst – auf jedem Betriebssystem, ohne fremde
// Werkzeuge. Das Verfahren ist für alle drei gleich:
//
//  1. Den ganzen Verzeichnisbaum lesen und für jede Datei, jedes Verzeichnis (bei exFAT auch Belegungs-
//     bitmap und Großbuchstabentabelle) die Cluster-Kette ermitteln. Querverweise, Ketten außerhalb des
//     Volumes oder Schleifen brechen ab, bevor etwas geschrieben wird.
//  2. Die neue Lage berechnen: Muss die FAT größer werden (beim Vergrößern), rückt der Datenbereich um
//     k ganze Cluster nach hinten; ein Cluster behält dann seinen Platz auf dem Laufwerk und bekommt die
//     Nummer c−k. Cluster, die danach im FAT-Bereich (Nummer < 2) oder hinter dem neuen Ende lägen,
//     werden in freie Cluster umgesetzt.
//  3. Schreiben, in dieser Reihenfolge: umgesetzte Cluster kopieren (nur in freie Ziele, die Quelle bleibt
//     unberührt), Verzeichniseinträge anpassen, (exFAT) Bitmap neu schreiben, FAT neu schreiben, zuletzt
//     den Bootsektor. Bis zum Bootsektor gilt für jedes andere Programm noch die alte Größe.

// maxFATClusters begrenzt den Speicherbedarf (FAT und Belegung liegen im Speicher).
const maxFATClusters = 64 << 20

var errFATBroken = errors.New("das Dateisystem ist fehlerhaft – erst mit chkdsk bzw. fsck.fat/fsck.exfat reparieren")

// NativeFS: Dateisysteme, die fpt selbst in der Größe ändert.
func NativeFS(fs string) bool {
	switch normFS(fs) {
	case "fat32", "fat16", "exfat", "vfat":
		return true
	}
	return false
}

// fatLayout ist die neue Lage.
type fatLayout struct {
	totSec int64
	fatLen int64
	heap   int64
	count  uint32
	k      int64 // Cluster, um die der Datenbereich nach hinten rückt
}

// layoutFor berechnet die Lage für newBytes (FAT wächst bei Bedarf; der Datenbereich rückt dann um ganze
// Cluster nach hinten). FAT16 kann den Wurzelbereich nicht verschieben und wächst daher nur, so weit die FAT reicht.
func (v *fatVol) layoutFor(newBytes int64) (fatLayout, error) {
	L := fatLayout{totSec: newBytes / v.bps, fatLen: v.fatLen, heap: v.heap}
	if v.exfat() {
		// VolumeLength muss ein Vielfaches der Clustergröße nicht sein, die Clusterzahl ergibt sich
		L.totSec = newBytes / v.bps
	}
	maxCount := uint32(0xFFFFFFF5)
	switch v.kind {
	case "FAT32":
		maxCount = 0x0FFFFFF5
	case "FAT16":
		maxCount = 65524
	}
	for i := 0; i < 64; i++ {
		if L.totSec <= L.heap {
			return L, fmt.Errorf("zu klein")
		}
		cnt := (L.totSec - L.heap) / v.spc
		if cnt > int64(maxCount) {
			cnt = int64(maxCount)
		}
		L.count = uint32(cnt)
		capa := L.fatLen*v.bps/v.entSize() - 2
		if int64(L.count) <= capa {
			break
		}
		if v.kind == "FAT16" {
			// FAT16: so weit die FAT reicht
			L.count = uint32(capa)
			break
		}
		needLen := ((int64(L.count)+2)*v.entSize() + v.bps - 1) / v.bps
		if v.exfat() {
			gap := v.heap - (v.fatStart + v.nfats*v.fatLen)
			if v.nfats*(needLen-v.fatLen) <= gap+(L.heap-v.heap) {
				L.fatLen = needLen
				continue
			}
			extra := v.nfats*(needLen-v.fatLen) - gap - (L.heap - v.heap)
			k := (extra + v.spc - 1) / v.spc
			L.heap += k * v.spc
			L.fatLen = needLen
			continue
		}
		// FAT32: zusätzliche FAT-Sektoren so wählen, dass der Datenbereich um ganze Cluster rückt
		add := needLen - v.fatLen
		for (v.nfats*add)%v.spc != 0 {
			add++
		}
		L.fatLen = v.fatLen + add
		L.heap = v.heap + v.nfats*add
	}
	if (L.totSec-L.heap)/v.spc > int64(L.count) {
		// FAT16/Höchstzahl: Volume endet nach dem letzten Cluster (sonst stimmt die Clusterzahl nicht mehr)
		L.totSec = L.heap + int64(L.count)*v.spc
	}
	L.k = (L.heap - v.heap) / v.spc
	if (L.heap-v.heap)%v.spc != 0 {
		return L, fmt.Errorf("interne Lage nicht clusterbündig")
	}
	switch v.kind {
	case "FAT32":
		if L.count < 65525 {
			return L, fmt.Errorf("FAT32 braucht mindestens 65525 Cluster (%s)", ui.SI((v.heap*v.bps)+65525*v.csz))
		}
	case "FAT16":
		if L.count < 4085 {
			return L, fmt.Errorf("FAT16 braucht mindestens 4085 Cluster")
		}
	}
	if L.count > maxFATClusters {
		return L, fmt.Errorf("zu viele Cluster für den Umbau")
	}
	return L, nil
}

// FATMinSize liefert die kleinste mögliche Größe in Byte.
func FATMinSize(d rw, base int64) (int64, error) {
	v, err := openFATVol(d, base)
	if err != nil {
		return 0, err
	}
	t, err := v.walk()
	if err != nil {
		return 0, err
	}
	used := t.used()
	// bei exFAT schrumpft die Bitmap mit; etwas Luft lassen
	cnt := used + used/100 + 16
	switch v.kind {
	case "FAT32":
		if cnt < 65525 {
			cnt = 65525
		}
	case "FAT16":
		if cnt < 4085 {
			cnt = 4085
		}
	}
	n := v.heap*v.bps + cnt*v.csz
	return (n + (1 << 20) - 1) &^ ((1 << 20) - 1), nil
}

// FATResize bringt das Volume ab base auf newBytes (kleiner oder größer).
func FATResize(d rw, base, newBytes int64, log func(string)) error {
	if log == nil {
		log = func(string) {}
	}
	v, err := openFATVol(d, base)
	if err != nil {
		return err
	}
	t, err := v.walk()
	if err != nil {
		return err
	}
	if t.lost > 0 {
		log(fmt.Sprintf(ui.T("%d Cluster waren belegt, gehören aber zu keiner Datei – sie werden freigegeben (wie chkdsk)."), t.lost))
	}
	L, err := v.layoutFor(newBytes)
	if err != nil {
		return err
	}
	if v.kind == "FAT16" && L.totSec < newBytes/v.bps-v.spc {
		log(ui.T("FAT16: Die FAT reicht nicht für die ganze Partition – das Dateisystem wird so weit wie möglich vergrößert."))
	}
	if L.count == v.count && L.heap == v.heap && L.totSec == v.totSec {
		return nil
	}
	// Bis hierher und beim Planen wird nichts geschrieben.
	p := newFATPlan(v, t, L)
	if err := p.place(); err != nil {
		return err
	}
	if n := int64(len(p.moves)); n > 0 {
		log(fmt.Sprintf(ui.T("%s: %d Cluster (%s) werden umgesetzt."), v.kind, n, ui.SI(n*v.csz)))
	}
	// Die Reihenfolge ist wichtig, siehe oben: Erst mit dem Bootsektor gilt die neue Größe.
	if err := p.moveData(); err != nil {
		return err
	}
	if err := syncRW(d); err != nil {
		return err
	}
	if err := p.writeEntries(); err != nil {
		return err
	}
	if err := p.writeBitmap(); err != nil {
		return err
	}
	if err := p.writeFAT(); err != nil {
		return err
	}
	if err := syncRW(d); err != nil {
		return err
	}
	free := int64(L.count)
	for _, o := range t.objs {
		free -= int64(len(o.nchain))
	}
	if err := v.writeBoot(L, t, free); err != nil {
		return err
	}
	return syncRW(d)
}

func (v *fatVol) writeBoot(L fatLayout, t *ftree, free int64) error {
	if v.exfat() {
		boot := append([]byte(nil), v.boot...)
		binary.LittleEndian.PutUint64(boot[72:], uint64(L.totSec))
		binary.LittleEndian.PutUint32(boot[84:], uint32(L.fatLen))
		binary.LittleEndian.PutUint32(boot[88:], uint32(L.heap))
		binary.LittleEndian.PutUint32(boot[92:], L.count)
		binary.LittleEndian.PutUint32(boot[96:], t.objs[t.root].nchain[0])
		boot[112] = 0xFF
		sum := exfatBootChecksum(boot[:11*v.bps], v.bps)
		for i := int64(0); i < v.bps; i += 4 {
			binary.LittleEndian.PutUint32(boot[11*v.bps+i:], sum)
		}
		// Sicherung zuerst, dann das Original
		if err := v.io.write(v.base+12*v.bps, boot); err != nil {
			return err
		}
		return v.io.write(v.base, boot)
	}
	b := append([]byte(nil), v.boot...)
	if L.totSec < 65536 && v.kind == "FAT16" {
		binary.LittleEndian.PutUint16(b[19:], uint16(L.totSec))
		binary.LittleEndian.PutUint32(b[32:], 0)
	} else {
		binary.LittleEndian.PutUint16(b[19:], 0)
		binary.LittleEndian.PutUint32(b[32:], uint32(L.totSec))
	}
	if v.kind == "FAT32" {
		binary.LittleEndian.PutUint32(b[36:], uint32(L.fatLen))
		binary.LittleEndian.PutUint32(b[44:], t.objs[t.root].nchain[0])
		fsi := int64(binary.LittleEndian.Uint16(b[48:]))
		bk := int64(binary.LittleEndian.Uint16(b[50:]))
		if fsi > 0 && fsi < 32 {
			s, err := v.io.read(v.base+fsi*v.bps, int(v.bps))
			if err != nil {
				return err
			}
			if le32b(s, 0) == 0x41615252 && le32b(s, 484) == 0x61417272 {
				binary.LittleEndian.PutUint32(s[488:], uint32(free))
				binary.LittleEndian.PutUint32(s[492:], 0xFFFFFFFF)
				if err := v.io.write(v.base+fsi*v.bps, s); err != nil {
					return err
				}
				if bk > 0 && bk < 32 {
					if err := v.io.write(v.base+(bk+fsi)*v.bps, s); err != nil {
						return err
					}
				}
			}
		}
		if bk > 0 && bk < 32 {
			if err := v.io.write(v.base+bk*v.bps, b); err != nil {
				return err
			}
		}
	}
	return v.io.write(v.base, b)
}
