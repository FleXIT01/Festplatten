package fde

import (
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// Found ist ein verschlüsselter Bereich eines Laufwerks. Kind ist leer, wenn nichts zu erkennen ist – das kann
// trotzdem VeraCrypt sein, das von außen wie Zufallsdaten aussieht.
type Found struct {
	Offset int64
	Part   int // Partitionsnummer, 0 = ganzes Laufwerk
	Kind   string
}

// Locate sucht LUKS und BitLocker am Anfang des Laufwerks und in allen Partitionen. unknown sind Bereiche ohne
// erkennbares Dateisystem, dort kann VeraCrypt liegen.
func Locate(d disk.Device) (found, unknown []Found) {
	kind := func(off int64) string {
		switch {
		case IsLUKS(d, off):
			return "LUKS"
		case IsBitLocker(d, off):
			return "BitLocker"
		}
		return ""
	}
	if k := kind(0); k != "" {
		return []Found{{Kind: k}}, nil
	}
	t, err := part.Read(d)
	if err != nil || len(t.Partitions) == 0 {
		if plainFS(d) != "" {
			return nil, nil
		}
		return nil, []Found{{}}
	}
	for _, p := range t.Partitions {
		f := Found{Offset: int64(p.StartLBA) * int64(t.SectorSize), Part: p.Index}
		if f.Kind = kind(f.Offset); f.Kind != "" {
			found = append(found, f)
		} else if p.FS == nil && int64(p.Sectors())*int64(t.SectorSize) >= 1<<20 {
			unknown = append(unknown, f)
		}
	}
	return found, unknown
}

// plainFS nennt das Dateisystem eines Laufwerks, das ohne Partitionen offen daliegt. VeraCrypt sieht aus wie
// Zufall, und kurze Kennungen kommen im Zufall vor – deshalb muss auch die Größe zum Laufwerk passen.
func plainFS(d disk.Device) string {
	if inf := fsx.Detect(d, 0); inf != nil && !inf.Encrypted && inf.Size > 0 && inf.Size <= d.Size() {
		return inf.Type
	}
	return ""
}
