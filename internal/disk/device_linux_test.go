package disk_test

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Lesen, Schreiben, Nullen und TRIM auf einem echten Blockgerät mit O_DIRECT, je Sektorgröße.
func TestLoopReadWrite(t *testing.T) {
	for _, ss := range []int{512, 4096} {
		path, img := testutil.Loop(t, 8<<20, ss)
		d, err := disk.Open(path, disk.OpenOptions{Write: true, Direct: true, Exclusive: true, PrepareWrite: true})
		if err != nil {
			t.Fatal(err)
		}
		if d.Size() != 8<<20 || d.SectorSize() != ss || d.PhysicalSectorSize() < ss || d.IsFile() || d.Path() != path || d.Fd() == 0 {
			t.Fatalf("Größe %d, Sektor %d/%d, Datei %v", d.Size(), d.SectorSize(), d.PhysicalSectorSize(), d.IsFile())
		}
		want := make([]byte, 8<<20)
		rand.Read(want)
		buf := disk.AlignedBuf(len(want))
		copy(buf, want)
		if _, err := d.WriteAt(buf, 0); err != nil {
			t.Fatal(err)
		}
		check := func(what string) {
			t.Helper()
			if err := d.Sync(); err != nil {
				t.Fatal(err)
			}
			if err := disk.FlushCache(d); err != nil {
				t.Fatalf("FlushCache: %v", err)
			}
			if err := disk.ReadFull(d, buf, 0); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf, want) {
				t.Fatalf("%s (%d-Byte-Sektoren): Gerät hat falschen Inhalt", what, ss)
			}
			if b, _ := os.ReadFile(img); !bytes.Equal(b, want) {
				t.Fatalf("%s (%d-Byte-Sektoren): Daten kamen nicht am Datenträger an", what, ss)
			}
		}
		check("Schreiben")
		// Krumme Position und Länge: Die Nachbarbytes im selben Sektor müssen bleiben
		if err := disk.WriteSectors(d, 5000, []byte("mitten im Sektor")); err != nil {
			t.Fatal(err)
		}
		copy(want[5000:], "mitten im Sektor")
		check("WriteSectors")
		if b, err := disk.ReadSectors(d, 5003, 6); err != nil || string(b) != "ten im" {
			t.Fatalf("ReadSectors: %q %v", b, err)
		}
		if err := disk.ZeroOut(d, 1<<20, 1<<20); err != nil {
			t.Fatalf("ZeroOut: %v", err)
		}
		copy(want[1<<20:2<<20], make([]byte, 1<<20))
		check("ZeroOut")
		if err := disk.Discard(d, 4<<20, 1<<20, false); err != nil {
			t.Fatalf("Discard: %v", err)
		}
		copy(want[4<<20:5<<20], make([]byte, 1<<20)) // Loop-Geräte liefern nach TRIM Nullen
		check("Discard")
		if disk.Grow(d, 16<<20) == nil {
			t.Error("Laufwerk ließ sich „vergrößern“")
		}
		if _, err := d.WriteAt(buf[:ss], 8<<20); err == nil {
			t.Error("Schreiben hinter das Ende nicht abgelehnt")
		}
		d.Close()
	}
}

// Schreibschutz des Kernels gilt auch für die Partitionen und verhindert das Schreiben wirklich.
func TestLoopReadOnly(t *testing.T) {
	path, _ := testutil.Loop(t, 16<<20, 512)
	partition(t, path)
	done, err := disk.SetReadOnly(path, true)
	if err != nil || len(done) != 3 {
		t.Fatalf("Schreibschutz für %v: %v", done, err)
	}
	for _, p := range done {
		if ro, err := disk.IsReadOnly(p); err != nil || !ro {
			t.Errorf("%s nicht schreibgeschützt: %v", p, err)
		}
		d, err := disk.Open(p, disk.OpenOptions{Write: true})
		if err != nil {
			continue
		}
		_, err = d.WriteAt(make([]byte, 512), 0)
		if err == nil {
			err = d.Sync()
		}
		d.Close()
		if err == nil {
			t.Errorf("%s trotz Schreibschutz beschrieben", p)
		}
	}
	if _, err := disk.SetReadOnly(path, false); err != nil {
		t.Fatal(err)
	}
	if ro, _ := disk.IsReadOnly(path); ro {
		t.Error("Schreibschutz lässt sich nicht aufheben")
	}
}

// partition legt zwei Partitionen an (1–5 MiB, 5–15 MiB).
func partition(t *testing.T, dev string) {
	t.Helper()
	c := exec.Command("sfdisk", "-q", dev)
	c.Stdin = strings.NewReader("label: gpt\nstart=2048,size=8192\nstart=10240,size=20480\n")
	if out, err := c.CombinedOutput(); err != nil {
		testutil.SkipDevice(t, "sfdisk: %v: %s", err, out)
	}
	testutil.LoopPartitions(t, dev)
	for _, p := range []string{"p1", "p2"} {
		if _, err := os.Stat(dev + p); err != nil {
			testutil.SkipDevice(t, "keine Partitionsgeräte in dieser Umgebung")
		}
	}
}

// Vor dem Schreiben auf das ganze Laufwerk wird eine eingehängte Partition ausgehängt; ohne das
// verweigert der Kernel den exklusiven Zugriff.
func TestLoopUnmountBeforeWrite(t *testing.T) {
	path, _ := testutil.Loop(t, 16<<20, 512)
	partition(t, path)
	if out, err := exec.Command("mkfs.ext4", "-q", path+"p2").CombinedOutput(); err != nil {
		testutil.SkipDevice(t, "mkfs.ext4: %v: %s", err, out)
	}
	mp := t.TempDir() + "/mit Leerzeichen"
	os.Mkdir(mp, 0o755)
	if out, err := exec.Command("mount", path+"p2", mp).CombinedOutput(); err != nil {
		testutil.SkipDevice(t, "mount: %v: %s", err, out)
	}
	t.Cleanup(func() { exec.Command("umount", mp).Run() })
	if !disk.IsMountedPath(path) || !disk.IsMountedPath(path+"p2") || disk.IsMountedPath(path+"p1") {
		t.Fatal("Einhängepunkte falsch erkannt")
	}
	if inf := disk.FindInfo(path + "p2"); inf == nil || len(inf.Mounts) != 1 || inf.Mounts[0] != mp {
		t.Errorf("Einhängepunkt fehlt: %+v", inf)
	}
	if d, err := disk.Open(path, disk.OpenOptions{Write: true, Exclusive: true}); err == nil {
		d.Close()
		t.Fatal("exklusiver Zugriff trotz eingehängter Partition")
	} else if !strings.Contains(err.Error(), "in Benutzung") {
		t.Errorf("unverständliche Meldung: %v", err)
	}
	// p1 ist nicht eingehängt: p2 darf dabei nicht angefasst werden
	d, err := disk.Open(path+"p1", disk.OpenOptions{Write: true, Exclusive: true, PrepareWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if !disk.IsMountedPath(path + "p2") {
		t.Fatal("Schreiben auf p1 hat p2 ausgehängt")
	}
	d, err = disk.Open(path, disk.OpenOptions{Write: true, Exclusive: true, PrepareWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	if disk.IsMountedPath(path) {
		t.Error("noch eingehängt")
	}
	// Tabelle löschen und neu einlesen: Die Partitionen verschwinden
	if _, err := d.WriteAt(make([]byte, 1<<20), 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := disk.RereadPartitions(d); err != nil {
		t.Fatalf("RereadPartitions: %v", err)
	}
	d.Close()
	if _, err := os.Stat("/sys/class/block/" + path[5:] + "p2"); err == nil {
		t.Error("alte Partition noch da")
	}
}

// Nach dem Schreiben sieht sich das System (udev) die Partitionen oft noch kurz an. Das Einlesen der neuen
// Tabelle darf daran nicht scheitern, sonst zeigt Linux die alten Partitionen weiter an.
func TestLoopRereadPartitionsBusy(t *testing.T) {
	path, _ := testutil.Loop(t, 16<<20, 512)
	partition(t, path)
	d, err := disk.Open(path, disk.OpenOptions{Write: true, Exclusive: true, PrepareWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.WriteAt(make([]byte, 1<<20), 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Sync(); err != nil {
		t.Fatal(err)
	}
	p1, err := os.Open(path + "p1")
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { time.Sleep(300 * time.Millisecond); p1.Close(); close(closed) }()
	err = disk.RereadPartitions(d)
	<-closed
	if err != nil {
		t.Fatalf("kurz belegte Partition: %v", err)
	}
	if _, err := os.Stat("/sys/class/block/" + path[5:] + "p1"); err == nil {
		t.Error("alte Partition noch da")
	}
}
