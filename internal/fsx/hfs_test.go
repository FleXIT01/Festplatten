package fsx

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// HFS+ von xorriso (libisofs) erzeugt; Löschen wird wie bei macOS nachgestellt:
// Datensatz aus dem Blattknoten entfernen (Knoten wird verdichtet), eine ältere
// Kopie des Knotens liegt noch in einem freien Katalogknoten.
func TestHFSPlusUndelete(t *testing.T) {
	testutil.Need(t, "xorriso")
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(filepath.Join(src, "Ordner"), 0o755)
	data := make([]byte, 30000)
	rand.Read(data)
	os.WriteFile(filepath.Join(src, "Ordner", "geheim.bin"), data, 0o644)
	os.WriteFile(filepath.Join(src, "bleibt.txt"), []byte("bleibt\n"), 0o644)
	iso := filepath.Join(dir, "x.iso")
	if out, err := exec.Command("xorriso", "-as", "mkisofs", "-hfsplus", "-o", iso, src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	img, _ := os.ReadFile(iso)
	off := int64(bytes.Index(img, []byte("H+\x00\x04")) - 1024)
	h, err := OpenHFS(memR(img), off)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := h.List(false, nil)
	var target *FileEntry
	for _, f := range files {
		if f.Path == "/Ordner/geheim.bin" {
			target = f
		}
	}
	if target == nil {
		t.Fatalf("Datei nicht gelistet: %v", len(files))
	}
	var buf bytes.Buffer
	h.Recover(target, &buf)
	if !bytes.Equal(buf.Bytes(), data) {
		t.Fatal("vorhandene Datei falsch gelesen")
	}
	// Löschen nachstellen: wie macOS den Datensatz aus dem Blattknoten entfernen.
	// Ist er der letzte im Knoten, bleiben seine Bytes im Freiraum stehen.
	cat := h.catalog[0].LCN
	ns := int64(h.nodeSize)
	hdr := img[cat : cat+ns]
	leaf := int64(be32(hdr, 14+10))
	node := img[cat+leaf*ns : cat+(leaf+1)*ns]
	cnt := int(be16(node, 10))
	// Datensätze so umsortieren, dass geheim.bin zuletzt steht (wie bei der neuesten Datei)
	var recs [][]byte
	var last []byte
	for i := 0; i < cnt; i++ {
		o := int(be16(node, int(ns)-2*(i+1)))
		e := int(be16(node, int(ns)-2*(i+2)))
		r := append([]byte(nil), node[o:e]...)
		if rec, _ := h.parseRecord(node, o); rec != nil && rec.name == "geheim.bin" {
			last = r
			continue
		}
		recs = append(recs, r)
	}
	recs = append(recs, last)
	p := 14
	for i, r := range recs {
		copy(node[p:], r)
		node[int(ns)-2*(i+1)], node[int(ns)-2*(i+1)+1] = byte(p>>8), byte(p)
		p += len(r)
	}
	node[int(ns)-2*(cnt+1)], node[int(ns)-2*(cnt+1)+1] = byte(p>>8), byte(p)
	// jetzt löschen: Zähler und Freiraum-Zeiger zurücksetzen
	node[10], node[11] = byte((cnt-1)>>8), byte(cnt-1)
	start := p - len(last)
	node[int(ns)-2*cnt], node[int(ns)-2*cnt+1] = byte(start>>8), byte(start)
	h2, _ := OpenHFS(memR(img), off)
	del, _ := h2.List(true, nil)
	found := false
	for _, f := range del {
		if f.Name == "geheim.bin" {
			buf.Reset()
			h2.Recover(f, &buf)
			found = bytes.Equal(buf.Bytes(), data) && f.Path == "/Ordner/geheim.bin"
		}
	}
	if !found {
		t.Fatalf("gelöschte Datei nicht gerettet (%d Funde)", len(del))
	}
}

func TestHFSExtentsOverflow(t *testing.T) {
	const ns = 512
	data := make([]byte, 3*ns)
	put32 := func(b []byte, o int, v uint32) {
		b[o], b[o+1], b[o+2], b[o+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	put16 := func(b []byte, o int, v uint16) { b[o], b[o+1] = byte(v>>8), byte(v) }
	rec := func(n []byte, p int, id, start uint32, ex ...uint32) {
		put16(n, p, 10)
		put32(n, p+4, id)
		put32(n, p+8, start)
		for i := 0; i+1 < len(ex); i += 2 {
			put32(n, p+12+4*i, ex[i])
			put32(n, p+16+4*i, ex[i+1])
		}
	}
	n := data[ns : 2*ns]
	n[8] = 0xFF // Blatt
	put16(n, 10, 1)
	rec(n, 14, 20, 16, 1000, 4, 2000, 4) // Datei 20: Blöcke 16–23
	put16(n, ns-2, 14)
	put16(n, ns-4, 14+76)        // Freiraum beginnt hinter dem Datensatz
	rec(n, 14+76, 33, 8, 500, 2) // gelöschter Datensatz im Freiraum
	m := parseOverflowNodes(data, ns)
	if len(m[20]) != 1 || !m[20][0].live || m[20][0].start != 16 || m[20][0].extents[1] != [2]uint32{2000, 4} {
		t.Fatalf("live: %+v", m[20])
	}
	if len(m[33]) != 1 || m[33][0].live {
		t.Fatalf("gelöscht: %+v", m[33])
	}
	h := &HFS{bs: 4096, total: 100000, overflow: m}
	r := &hfsRec{id: 20, name: "frag.bin", typ: 2, fork: hfsFork{size: 24 * 4096}}
	for i := uint32(0); i < 8; i++ {
		r.fork.extents = append(r.fork.extents, [2]uint32{100 + 10*i, 2})
	}
	fe := h.entry(r, "", false)
	if len(fe.Runs) != 10 || fe.Runs[9].LCN != 2000 {
		t.Fatalf("Runs: %+v", fe.Runs)
	}
}
