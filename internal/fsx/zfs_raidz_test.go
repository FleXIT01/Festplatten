package fsx

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Echte RAID-Z-Pools aus OpenZFS (Erzeuger: scripts/zfstest/mkraidz.sh), je Platte GPT mit
// ZFS-Partition ab 1 MiB:
//   - zfs-rz1-{0..2}: RAID-Z1, 3 Platten, ashift=9,  lz4
//   - zfs-rz2-{0..3}: RAID-Z2, 4 Platten, ashift=12, lz4, Dataset „roh“ ohne Kompression
//   - zfs-rz3-{0..4}: RAID-Z3, 5 Platten, ashift=9,  ohne Kompression
//
// Die SHA-256-Werte stammen von sha256sum auf den Quelldateien.
var raidzWant = map[string]string{
	"/klein1.txt": "9c2b94cb8457a8ae", "/klein2.bin": "8fad7547a0a520bf", "/klein3.bin": "92aa09b96e949af0",
	"/ordner/gross.bin": "74a19894253cc2cd", "/ordner/unter/mittel.txt": "ef234f8cb7c32368",
	"/rand.bin": "0fd1c3dc23e00c9e", "/text.txt": "085ca3ba678f7762",
}

var raidzPools = []struct {
	name    string
	disks   int
	nparity int
}{{"rz1", 3, 1}, {"rz2", 4, 2}, {"rz3", 5, 3}}

func raidzWantFor(pool string) map[string]string {
	w := map[string]string{}
	for k, v := range raidzWant {
		w[k] = v
	}
	if pool == "rz2" {
		w["/roh/rand.bin"] = raidzWant["/rand.bin"]
	}
	return w
}

// openRaidz öffnet den Pool aus den Platten, die nicht in missing stehen.
func openRaidz(t *testing.T, disks []*os.File, missing map[int]bool) (*ZFS, []ReaderAt) {
	t.Helper()
	var rs []ReaderAt
	for i, d := range disks {
		if !missing[i] {
			rs = append(rs, offReader{d, 1 << 20})
		}
	}
	old := ZFSMembers
	ZFSMembers = func(uint64) []ReaderAt { return rs }
	t.Cleanup(func() { ZFSMembers = old })
	z, err := OpenZFS(rs[0], 0)
	if err != nil {
		t.Fatal(err)
	}
	return z, rs
}

func raidzDisks(t *testing.T, pool string, n int) []*os.File {
	var ds []*os.File
	for i := 0; i < n; i++ {
		ds = append(ds, gzToFile(t, fmt.Sprintf("zfs-%s-%d.img.gz", pool, i)))
	}
	return ds
}

func TestZFSRaidzComplete(t *testing.T) {
	before := raidzSwaps.Load()
	for _, p := range raidzPools {
		t.Run(p.name, func(t *testing.T) {
			disks := raidzDisks(t, p.name, p.disks)
			if inf := Detect(disks[0], 1<<20); inf == nil || inf.Type != "ZFS" || !strings.Contains(inf.Note, "raidz") {
				t.Fatalf("Erkennung: %+v", inf)
			}
			z, _ := openRaidz(t, disks, nil)
			if len(z.Warnings) != 0 {
				t.Errorf("Warnungen bei vollständigem Pool: %v", z.Warnings)
			}
			l, err := z.List(false, nil)
			if err != nil {
				t.Fatal(err)
			}
			checkZFSFiles(t, z, l, raidzWantFor(p.name))
		})
	}
	if raidzSwaps.Load() == before {
		t.Error("kein RAID-Z1-Block jenseits der 1-MiB-Grenze gelesen – Spaltentausch ungetestet")
	}
}

// Jede mögliche Kombination von bis zu nparity fehlenden Platten muss alle Dateien liefern.
func TestZFSRaidzMissingDisks(t *testing.T) {
	for _, p := range raidzPools {
		t.Run(p.name, func(t *testing.T) {
			disks := raidzDisks(t, p.name, p.disks)
			for k := 1; k <= p.nparity; k++ {
				subsets(p.disks, k, func(s []int) {
					miss := map[int]bool{}
					for _, x := range s {
						miss[x] = true
					}
					z, _ := openRaidz(t, disks, miss)
					if !strings.Contains(strings.Join(z.Warnings, " "), "aus der Parität wiederhergestellt") {
						t.Errorf("fehlend %v: keine Warnung: %v", s, z.Warnings)
					}
					l, err := z.List(false, nil)
					if err != nil {
						t.Fatalf("fehlend %v: %v", s, err)
					}
					checkZFSFiles(t, z, l, raidzWantFor(p.name))
				})
			}
		})
	}
}

// Fehlen mehr Platten als Parität vorhanden ist, darf fpt keine falschen Daten liefern.
func TestZFSRaidzTooManyMissing(t *testing.T) {
	disks := raidzDisks(t, "rz1", 3)
	z, _ := openRaidz(t, disks, map[int]bool{1: true, 2: true})
	if !strings.Contains(strings.Join(z.Warnings, " "), "höchstens 1 dürfen fehlen") {
		t.Errorf("Warnung fehlt: %v", z.Warnings)
	}
	l, _ := z.List(false, nil)
	for _, f := range l {
		if f.Deleted {
			continue
		}
		if s, err := zfsSum(t, z, f); err == nil && s != raidzWant[f.Path] {
			t.Errorf("%s: falsche Daten ohne Fehler (%s)", f.Path, s)
		}
	}
}

// Still beschädigte Platten (Datenbereich überschrieben, Labels heil): die Prüfsumme deckt es auf,
// die Parität stellt die Daten wieder her – bei RAID-Z2 auch mit zwei beschädigten Platten oder einer
// fehlenden und einer beschädigten.
func TestZFSRaidzSilentCorruption(t *testing.T) {
	for _, c := range []struct {
		pool    string
		n       int
		corrupt []int
		missing int // -1: keine fehlt
	}{{"rz1", 3, []int{0}, -1}, {"rz2", 4, []int{1}, -1}, {"rz2", 4, []int{0, 3}, -1}, {"rz3", 5, []int{0, 2, 4}, -1},
		{"rz2", 4, []int{0}, 2}, {"rz3", 5, []int{1, 3}, 0}} {
		t.Run(fmt.Sprint(c.pool, c.corrupt, c.missing), func(t *testing.T) {
			disks := raidzDisks(t, c.pool, c.n)
			junk := []byte(strings.Repeat("kaputt!!", 1<<16))
			for _, i := range c.corrupt {
				fi, _ := disks[i].Stat()
				end := fi.Size() - 1<<20 - 512<<10 // hintere Labels bleiben
				for off := int64(1<<20 + zfsDataStart); off+int64(len(junk)) <= end; off += int64(len(junk)) {
					if _, err := disks[i].WriteAt(junk, off); err != nil {
						t.Fatal(err)
					}
				}
			}
			z, _ := openRaidz(t, disks, map[int]bool{c.missing: true})
			l, err := z.List(false, nil)
			if err != nil {
				t.Fatal(err)
			}
			checkZFSFiles(t, z, l, raidzWantFor(c.pool))
		})
	}
}

// Die Wiederherstellung über GF(2^8) muss für jede Lage der fehlenden Spalten stimmen.
func TestRaidzReconstructMath(t *testing.T) {
	for np := 1; np <= 3; np++ {
		for nd := np; nd <= 6; nd++ {
			r := &zRaidz{nparity: np, ashift: 9}
			m := make([]zrCol, np+nd)
			bufs := make([][]byte, np+nd)
			for i := range m {
				size := 64
				if i == np+nd-1 {
					size = 32 // kürzere letzte Spalte
				}
				m[i] = zrCol{dev: i, size: size}
				bufs[i] = make([]byte, size)
			}
			for j := 0; j < nd; j++ {
				for k := range bufs[np+j] {
					bufs[np+j][k] = byte(31*j + 7*k + 1)
				}
			}
			for p := 0; p < np; p++ { // Parität per Horner wie OpenZFS
				for k := 0; k < 64; k++ {
					var v byte
					for j := 0; j < nd; j++ {
						var d byte
						if k < len(bufs[np+j]) {
							d = bufs[np+j][k]
						}
						v = gfMul(v, raidzGen[p]) ^ d
					}
					bufs[p][k] = v
				}
			}
			for k := 1; k <= np; k++ {
				subsets(nd, k, func(s []int) {
					miss := []int{}
					broken := make([][]byte, len(bufs))
					copy(broken, bufs)
					for _, x := range s {
						miss = append(miss, x+np)
						broken[x+np] = make([]byte, len(bufs[x+np]))
					}
					par := []int{}
					for i := 0; i < len(miss); i++ {
						par = append(par, np-1-i) // auch Q/R allein, nicht nur P
					}
					out := r.reconstruct(m, broken, par, miss)
					if out == nil {
						t.Fatalf("np=%d nd=%d fehlend %v: keine Lösung", np, nd, s)
					}
					for _, x := range miss {
						if string(out[x]) != string(bufs[x]) {
							t.Fatalf("np=%d nd=%d fehlend %v: Spalte %d falsch", np, nd, s, x)
						}
					}
				})
			}
		}
	}
}
