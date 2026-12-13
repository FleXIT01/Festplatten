package resize

import (
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// windowsTable: EFI, MSR, C: (NTFS), Wiederherstellung (NTFS) – geklont auf ein doppelt so großes Laufwerk.
func windowsTable() *part.Table {
	const mib = 2048 // Sektoren
	return &part.Table{Kind: "gpt", SectorSize: 512, DiskSectors: 2000 * mib, FirstUsable: 34, LastUsable: 2000*mib - 34,
		Partitions: []part.Partition{
			{Index: 1, StartLBA: 1 * mib, EndLBA: 101*mib - 1, FS: &fsx.Info{Type: "FAT32"}},
			{Index: 2, StartLBA: 101 * mib, EndLBA: 117*mib - 1},
			{Index: 3, StartLBA: 117 * mib, EndLBA: 900*mib - 1, FS: &fsx.Info{Type: "NTFS", Label: "Windows"}},
			{Index: 4, StartLBA: 900 * mib, EndLBA: 1000*mib - 1, FS: &fsx.Info{Type: "NTFS", Label: "Recovery"}},
		}}
}

func TestWizardGrowC(t *testing.T) {
	tb := windowsTable()
	idx, err := PickGrow(tb)
	if err != nil || idx != 3 {
		t.Fatalf("PickGrow = %d, %v", idx, err)
	}
	ws, err := WantsGrowInto(tb, idx)
	if err != nil {
		t.Fatal(err)
	}
	// Wiederherstellung ans Ende: letzter nutzbarer Sektor 2000*2048-34 → Anfang 1899 MiB
	if len(ws) != 2 || ws[0].Index != 4 || ws[0].Start != 1899*2048 || ws[1].Index != 3 || ws[1].Sectors != (1899-117)*2048 {
		t.Fatalf("Wünsche: %+v", ws)
	}
	pl, err := NewPlan("x", 2000<<20, tb, ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Steps[0].Kind != StepMove || pl.Steps[0].Index != 4 || pl.Steps[1].Kind != StepGrow || pl.Steps[1].Index != 3 {
		t.Fatalf("Schritte: %+v", pl.Steps)
	}
}

func TestWizardMakeSpace(t *testing.T) {
	tb := windowsTable()
	idx, _ := PickShrink(tb)
	if idx != 3 {
		t.Fatalf("PickShrink = %d", idx)
	}
	ws, err := WantsMakeSpace(tb, idx, 300<<20)
	if err != nil {
		t.Fatal(err)
	}
	if ws[0].Sectors != (900-117-300)*2048 {
		t.Fatalf("%+v", ws)
	}
	if _, err := WantsMakeSpace(tb, idx, 5000<<20); err == nil {
		t.Fatal("zu viel nicht abgelehnt")
	}
}

func TestWizardNoFreeSpace(t *testing.T) {
	tb := windowsTable()
	tb.LastUsable = 1000*2048 - 1
	if _, err := WantsGrowInto(tb, 3); err == nil {
		t.Fatal("kein freier Platz nicht erkannt")
	}
}
