package fsx

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// HFS+ von xorriso (libisofs) erzeugt; Löschen wird wie bei macOS nachgestellt:
// Datensatz aus dem Blattknoten entfernen (Knoten wird verdichtet), eine ältere
// Kopie des Knotens liegt noch in einem freien Katalogknoten.
func TestHFSPlusUndelete(t *testing.T) {
	if _, err := exec.LookPath("xorriso"); err != nil {
		t.Skip("xorriso fehlt")
	}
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
