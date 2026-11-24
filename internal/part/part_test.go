package part

import (
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/testutil"
)

func TestGPTRoundtripFixAndScan(t *testing.T) {
	d := testutil.NewMemDisk(256 << 20)
	tb := NewTable(d, "gpt")
	p1, err := tb.Add(0, 64<<20, "efi", "EFI")
	if err != nil {
		t.Fatal(err)
	}
	s1, n1 := int64(p1.StartLBA)*512, int64(p1.Sectors())*512
	p2, err := tb.Add(0, 0, "windows", "Daten")
	if err != nil {
		t.Fatal(err)
	}
	s2, n2 := int64(p2.StartLBA)*512, int64(p2.Sectors())*512
	if err := Write(d, tb); err != nil {
		t.Fatal(err)
	}
	if err := fsx.FormatFAT32(d, s1, n1, 512, "EFI", uint32(s1/512)); err != nil {
		t.Fatal(err)
	}
	if err := fsx.FormatFAT32(d, s2, n2, 512, "DATEN", uint32(s2/512)); err != nil {
		t.Fatal(err)
	}
	rt, err := Read(d)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Kind != "gpt" || len(rt.Partitions) != 2 || !rt.PrimaryOK || !rt.BackupOK {
		t.Fatalf("Tabelle falsch gelesen: %+v", rt)
	}
	if rt.Partitions[1].FS == nil || rt.Partitions[1].FS.Type != "FAT32" || rt.Partitions[1].FS.Label != "DATEN" {
		t.Fatalf("FAT32 nicht erkannt: %+v", rt.Partitions[1].FS)
	}
	if rt.Partitions[0].Name != "EFI" || rt.Partitions[0].TypeName != "EFI-Systempartition" {
		t.Fatalf("Name/Typ falsch: %+v", rt.Partitions[0])
	}
	// Primäre GPT zerstören → aus Sicherung reparieren
	for i := 512; i < 34*512; i++ {
		d.Data[i] = 0
	}
	bt, _ := Read(d)
	if bt.PrimaryOK || !bt.BackupOK || len(bt.Partitions) != 2 {
		t.Fatalf("Sicherung nicht genutzt: %+v", bt.Problems)
	}
	if _, _, err := Fix(d); err != nil {
		t.Fatal(err)
	}
	ft, _ := Read(d)
	if !ft.PrimaryOK || !ft.BackupOK {
		t.Fatalf("Reparatur fehlgeschlagen: %v", ft.Problems)
	}
	// Komplette Tabelle zerstören → per Scan wiederfinden
	for i := 0; i < 34*512; i++ {
		d.Data[i] = 0
	}
	for i := len(d.Data) - 33*512; i < len(d.Data); i++ {
		d.Data[i] = 0
	}
	cs, err := Scan(d, ScanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ch := SelectNonOverlapping(cs)
	if len(ch) != 2 || ch[0].Start != s1 || ch[1].Start != s2 || ch[1].Size != n2 {
		t.Fatalf("Scan fand %+v", ch)
	}
	nt, _ := BuildFromCandidates(d, "gpt", ch)
	if err := Write(d, nt); err != nil {
		t.Fatal(err)
	}
	rt2, _ := Read(d)
	if len(rt2.Partitions) != 2 || rt2.Partitions[1].FS == nil {
		t.Fatalf("Rekonstruktion fehlgeschlagen: %+v", rt2)
	}
}

func TestMBRAndBootRepair(t *testing.T) {
	d := testutil.NewMemDisk(128 << 20)
	tb := NewTable(d, "mbr")
	p, err := tb.Add(0, 0, "fat32", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(d, tb); err != nil {
		t.Fatal(err)
	}
	s, n := int64(p.StartLBA)*512, int64(p.Sectors())*512
	if err := fsx.FormatFAT32(d, s, n, 512, "STICK", uint32(p.StartLBA)); err != nil {
		t.Fatal(err)
	}
	rt, _ := Read(d)
	if rt.Kind != "mbr" || len(rt.Partitions) != 1 || rt.Partitions[0].Type != 0x0C {
		t.Fatalf("MBR falsch: %+v", rt)
	}
	// Bootsektor zerstören
	for i := s; i < s+512; i++ {
		d.Data[i] = 0
	}
	msg, err := RepairBoot(d, s, n, true)
	if err != nil {
		t.Fatal(err)
	}
	if inf := fsx.Detect(d, s); inf == nil || inf.Type != "FAT32" {
		t.Fatalf("Bootsektor nicht repariert: %s", msg)
	}
}

func TestMBRLogical(t *testing.T) {
	d := testutil.NewMemDisk(256 << 20)
	tb := NewTable(d, "mbr")
	for i := 0; i < 6; i++ {
		if _, err := tb.Add(0, 30<<20, "linux", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := Write(d, tb); err != nil {
		t.Fatal(err)
	}
	rt, err := Read(d)
	if err != nil {
		t.Fatal(err)
	}
	logical := 0
	for _, p := range rt.Partitions {
		if p.Logical {
			logical++
		}
	}
	if logical != 3 {
		t.Fatalf("erwartet 3 logische Partitionen, gefunden %d (%+v)", logical, rt.Partitions)
	}
	for _, pr := range rt.Problems {
		t.Errorf("Problem: %s", pr)
	}
}
