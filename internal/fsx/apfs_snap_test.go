package fsx

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Echtes APFS-Image mit Snapshots (Testdaten von dissect.apfs): Jeder Snapshot zeigt die Datei so,
// wie sie damals war; der aktuelle Stand enthält sie nicht mehr.
func TestAPFSSnapshots(t *testing.T) {
	dir := os.Getenv("FPT_APFS_DATA")
	if dir == "" {
		t.Skip("FPT_APFS_DATA nicht gesetzt")
	}
	img := loadGz(t, filepath.Join(dir, "snapshot.bin.gz"))
	a, err := OpenAPFS(memR(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	vols := a.VolumeList()
	if len(vols) != 1 || vols[0].Name != "Snapshots" || vols[0].Snapshots == 0 {
		t.Fatalf("Volumes: %+v", vols)
	}
	snaps, err := a.Snapshots()
	if err != nil || len(snaps) != vols[0].Snapshots {
		t.Fatalf("%d Snapshots (Superblock: %d): %v", len(snaps), vols[0].Snapshots, err)
	}
	cur, _ := a.List(false, nil)
	for _, f := range cur {
		if f.Path == "/file" && !f.Deleted {
			t.Fatal("aktueller Stand enthält /file")
		}
	}
	for i, s := range snaps {
		if s.Name != fmt.Sprintf("Snapshot %d", i) || s.Created.Year() < 2015 {
			t.Fatalf("Snapshot %d: %+v", i, s)
		}
		if i%97 != 0 && i != len(snaps)-1 { // Stichprobe – jeder Snapshot liest den ganzen Baum
			continue
		}
		b, _ := OpenAPFS(memR(img), 0)
		if _, err := b.SelectSnapshot(s.Name); err != nil {
			t.Fatal(err)
		}
		files, err := b.List(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range files {
			if f.Path == "/file" {
				var buf bytes.Buffer
				if err := b.Recover(f, &buf); err != nil || buf.String() != fmt.Sprintf("Snapshot %d\n", i) {
					t.Fatalf("%s: Inhalt %q (%v)", s.Name, buf.String(), err)
				}
				found = f.Deleted == false
			}
		}
		if !found {
			t.Fatalf("%s: /file fehlt im Snapshot", s.Name)
		}
	}
	if _, err := a.SelectSnapshot("gibt es nicht"); err == nil {
		t.Fatal("unbekannter Snapshot angenommen")
	}
	if _, err := a.SelectSnapshot(fmt.Sprint(snaps[3].XID)); err != nil {
		t.Fatalf("Auswahl per Transaktion: %v", err)
	}
	// Vergleich mit dem aktuellen Stand: /file gibt es heute nicht mehr → als gelöscht gemeldet
	c, _ := OpenAPFS(memR(img), 0)
	gone, snap, err := c.ListSnapshot(snaps[len(snaps)-1].Name, true, nil)
	if err != nil || snap == nil {
		t.Fatal(err)
	}
	var file *FileEntry
	for _, f := range gone {
		switch {
		case f.Path == "/file":
			file = f
		case f.Deleted:
			t.Errorf("%s fälschlich als gelöscht gemeldet", f.Path)
		}
	}
	if file == nil || !file.Deleted || file.Note != "seit dem Snapshot gelöscht" {
		t.Fatalf("/file nicht als seit dem Snapshot gelöscht gemeldet: %+v", file)
	}
	var buf bytes.Buffer
	if err := c.Recover(file, &buf); err != nil || buf.String() != snap.Name+"\n" {
		t.Fatalf("Inhalt %q (%v)", buf.String(), err)
	}
}
