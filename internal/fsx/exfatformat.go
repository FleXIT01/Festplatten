package fsx

import (
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"fmt"
	"unicode/utf16"
)

// exfatUpcase ist die in der exFAT-Spezifikation (Abschnitt 7.2.5.1) empfohlene Großschreibtabelle, gepackt.
//
//go:embed exfat_upcase.bin
var exfatUpcase []byte

// FormatExFAT legt ein exFAT-Dateisystem an (eigene Implementierung nach der Microsoft-Spezifikation, ohne
// Zusatzwerkzeuge auf allen Systemen). off/size in Bytes, bps = Sektorgröße, hiddenLBA = Startsektor der
// Partition (0, wenn es keine gibt). Der Bootbereich kommt zuletzt: Bricht das Schreiben ab, steht dort kein
// halbes Dateisystem.
func FormatExFAT(w WriterAt, off, size int64, bps int, label string, hiddenLBA uint64) error {
	return FormatExFATReserve(w, off, size, bps, label, hiddenLBA, 0)
}

// exfatGeo ist die Aufteilung eines exFAT-Dateisystems. Ohne Zusatz in Sektoren.
type exfatGeo struct {
	ss, cs, spc           int64 // Sektor und Cluster in Bytes, Sektoren je Cluster
	total                 int64
	fatOff, fatLen, heap  int64
	clusters              int64
	bmLen, nBM, nUp, used int64 // Belegungskarte in Bytes; Cluster für Karte, Großschreibtabelle und alles zusammen
}

func newExfatGeo(size int64, bps int, reserve int64) (*exfatGeo, error) {
	if bps == 0 {
		bps = 512
	}
	if bps&(bps-1) != 0 || bps < 512 || bps > 4096 {
		return nil, fmt.Errorf("exFAT: Sektorgröße %d nicht unterstützt", bps)
	}
	if size < 2<<20 {
		return nil, fmt.Errorf("zu klein für exFAT (mindestens 2 MB)")
	}
	ss := int64(bps)
	total := size / ss
	// Clustergröße nach Microsoft-Vorgabe
	cs := int64(128 << 10)
	switch {
	case size <= 256<<20:
		cs = 4 << 10
	case size <= 32<<30:
		cs = 32 << 10
	}
	for size/cs > 0xFFFFFFF0/2 {
		cs *= 2
	}
	if cs > 32<<20 {
		return nil, fmt.Errorf("zu groß für exFAT")
	}
	align := int64(1 << 20) // FAT und Datenbereich ausrichten (Flash-Speicher)
	if size < 64<<20 {
		align = 64 << 10
	}
	al, spc := align/ss, cs/ss
	fatOff := al
	if r := (reserve/ss + al - 1) / al * al; r > fatOff {
		fatOff = r
	}
	fatLen := (((total-fatOff)/spc+2)*4 + ss - 1) / ss
	heap := (fatOff + fatLen + al - 1) / al * al
	clusters := (total - heap) / spc
	bmLen := (clusters + 7) / 8
	nBM, nUp := (bmLen+cs-1)/cs, (int64(len(exfatUpcase))+cs-1)/cs
	used := nBM + nUp + 1 // Belegungskarte, Großschreibtabelle, Wurzelverzeichnis
	if clusters < used+1 {
		return nil, fmt.Errorf("zu klein für exFAT")
	}
	return &exfatGeo{ss, cs, spc, total, fatOff, fatLen, heap, clusters, bmLen, nBM, nUp, used}, nil
}

// FormatExFATReserve lässt die ersten reserve Bytes (außer dem Bootbereich) unbenutzt.
func FormatExFATReserve(w WriterAt, off, size int64, bps int, label string, hiddenLBA uint64, reserve int64) error {
	g, err := newExfatGeo(size, bps, reserve)
	if err != nil {
		return err
	}
	boot, err := g.boot(hiddenLBA)
	if err != nil {
		return err
	}
	// alles vor dem Datenbereich leeren (alte Kennungen, FAT)
	if err := writeZeros(w, off, g.heap*g.ss); err != nil {
		return err
	}
	cluster := func(n int64) int64 { return off + (g.heap+(n-2)*g.spc)*g.ss }
	bitmap := make([]byte, g.nBM*g.cs)
	for i := int64(0); i < g.used; i++ {
		bitmap[i/8] |= 1 << (i % 8)
	}
	upcase := make([]byte, g.nUp*g.cs)
	copy(upcase, exfatUpcase)
	for _, s := range []struct { // der Bootbereich zuletzt: vorher gilt das Laufwerk als nicht formatiert
		at   int64
		data []byte
	}{{off + g.fatOff*g.ss, g.fat()}, {cluster(2), bitmap}, {cluster(2 + g.nBM), upcase}, {cluster(2 + g.nBM + g.nUp), g.root(label)},
		{off + 12*g.ss, boot}, {off, boot}} {
		if _, err := w.WriteAt(s.data, s.at); err != nil {
			return err
		}
	}
	return nil
}

// fat baut den Anfang der FAT mit den Ketten für Belegungskarte, Großschreibtabelle und Stammverzeichnis.
func (g *exfatGeo) fat() []byte {
	n := (g.used + 2) * 4
	b := make([]byte, (n+g.ss-1)/g.ss*g.ss) // ganze Sektoren
	binary.LittleEndian.PutUint32(b, 0xFFFFFFF8)
	binary.LittleEndian.PutUint32(b[4:], 0xFFFFFFFF)
	for n := int64(2); n < g.used+2; n++ {
		next := uint32(n + 1)
		if n == g.nBM+1 || n == g.nBM+g.nUp+1 || n == g.used+1 {
			next = 0xFFFFFFFF
		}
		binary.LittleEndian.PutUint32(b[n*4:], next)
	}
	return b
}

// root baut das Stammverzeichnis mit Name, Belegungskarte und Großschreibtabelle.
func (g *exfatGeo) root(label string) []byte {
	root := make([]byte, g.cs)
	e := root
	if u := utf16.Encode([]rune(label)); len(u) > 0 {
		if len(u) > 11 {
			u = u[:11]
		}
		e[0], e[1] = 0x83, byte(len(u))
		for i, c := range u {
			binary.LittleEndian.PutUint16(e[2+2*i:], c)
		}
		e = e[32:]
	}
	e[0] = 0x81
	binary.LittleEndian.PutUint32(e[20:], 2)
	binary.LittleEndian.PutUint64(e[24:], uint64(g.bmLen))
	e = e[32:]
	e[0] = 0x82
	sum := exfatSum(0, exfatUpcase)
	binary.LittleEndian.PutUint32(e[4:], sum)
	binary.LittleEndian.PutUint32(e[20:], uint32(2+g.nBM))
	binary.LittleEndian.PutUint64(e[24:], uint64(len(exfatUpcase)))
	return root
}

// boot baut den Bootbereich: 1 Bootsektor, 8 erweiterte, OEM, reserviert, Prüfsumme.
func (g *exfatGeo) boot(hiddenLBA uint64) ([]byte, error) {
	b := make([]byte, 12*g.ss)
	copy(b, "\xEB\x76\x90EXFAT   ")
	binary.LittleEndian.PutUint64(b[64:], hiddenLBA)
	binary.LittleEndian.PutUint64(b[72:], uint64(g.total))
	binary.LittleEndian.PutUint32(b[80:], uint32(g.fatOff))
	binary.LittleEndian.PutUint32(b[84:], uint32(g.fatLen))
	binary.LittleEndian.PutUint32(b[88:], uint32(g.heap))
	binary.LittleEndian.PutUint32(b[92:], uint32(g.clusters))
	binary.LittleEndian.PutUint32(b[96:], uint32(2+g.nBM+g.nUp))
	if _, err := rand.Read(b[100:104]); err != nil {
		return nil, err
	}
	b[105] = 1 // Version 1.00
	for g.ss>>b[108] > 1 {
		b[108]++
	}
	for g.spc>>b[109] > 1 {
		b[109]++
	}
	b[110], b[111] = 1, 0x80
	for i := 120; i < 510; i++ {
		b[i] = 0xF4 // hlt
	}
	b[510], b[511] = 0x55, 0xAA
	for i := int64(1); i <= 8; i++ {
		copy(b[(i+1)*g.ss-4:], "\x00\x00\x55\xAA")
	}
	var sum uint32
	for i, c := range b[:11*g.ss] {
		if i != 106 && i != 107 && i != 112 {
			sum = (sum<<31 | sum>>1) + uint32(c)
		}
	}
	for i := 11 * g.ss; i < 12*g.ss; i += 4 {
		binary.LittleEndian.PutUint32(b[i:], sum)
	}
	return b, nil
}

func exfatSum(sum uint32, b []byte) uint32 {
	for _, c := range b {
		sum = (sum<<31 | sum>>1) + uint32(c)
	}
	return sum
}
