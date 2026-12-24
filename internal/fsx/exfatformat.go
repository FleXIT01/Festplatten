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

// FormatExFATReserve lässt die ersten reserve Bytes (außer dem Bootbereich) unbenutzt.
func FormatExFATReserve(w WriterAt, off, size int64, bps int, label string, hiddenLBA uint64, reserve int64) error {
	if bps == 0 {
		bps = 512
	}
	var bpsShift uint
	for 1<<bpsShift < bps {
		bpsShift++
	}
	if 1<<bpsShift != bps || bps < 512 || bps > 4096 {
		return fmt.Errorf("exFAT: Sektorgröße %d nicht unterstützt", bps)
	}
	if size < 2<<20 {
		return fmt.Errorf("zu klein für exFAT (mindestens 2 MB)")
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
		return fmt.Errorf("zu groß für exFAT")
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
		return fmt.Errorf("zu klein für exFAT")
	}
	at := func(sec int64) int64 { return off + sec*ss }
	cl := func(n int64) int64 { return at(heap + (n-2)*spc) }
	write := func(pos int64, b []byte) error {
		_, err := w.WriteAt(b, pos)
		return err
	}
	zeros := make([]byte, 1<<20)
	fill := func(pos, n int64) error {
		for n > 0 {
			k := int64(len(zeros))
			if k > n {
				k = n
			}
			if err := write(pos, zeros[:k]); err != nil {
				return err
			}
			pos, n = pos+k, n-k
		}
		return nil
	}
	pad := func(b []byte) []byte { // auf ganze Sektoren
		return append(b, make([]byte, (ss-int64(len(b))%ss)%ss)...)
	}
	// alles vor dem Datenbereich leeren (alte Kennungen, FAT), dann FAT-Anfang mit den drei Ketten
	if err := fill(at(0), heap*ss); err != nil {
		return err
	}
	fat := make([]byte, (used+2)*4)
	binary.LittleEndian.PutUint32(fat, 0xFFFFFFF8)
	binary.LittleEndian.PutUint32(fat[4:], 0xFFFFFFFF)
	for n := int64(2); n < used+2; n++ {
		next := uint32(n + 1)
		if n == nBM+1 || n == nBM+nUp+1 || n == used+1 {
			next = 0xFFFFFFFF
		}
		binary.LittleEndian.PutUint32(fat[n*4:], next)
	}
	if err := write(at(fatOff), pad(fat)); err != nil {
		return err
	}
	bm := make([]byte, nBM*cs)
	for i := int64(0); i < used; i++ {
		bm[i/8] |= 1 << (i % 8)
	}
	if err := write(cl(2), bm); err != nil {
		return err
	}
	up := make([]byte, nUp*cs)
	copy(up, exfatUpcase)
	if err := write(cl(2+nBM), up); err != nil {
		return err
	}
	root := make([]byte, cs)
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
	binary.LittleEndian.PutUint64(e[24:], uint64(bmLen))
	e = e[32:]
	e[0] = 0x82
	var sum uint32
	for _, c := range exfatUpcase {
		sum = (sum<<31 | sum>>1) + uint32(c)
	}
	binary.LittleEndian.PutUint32(e[4:], sum)
	binary.LittleEndian.PutUint32(e[20:], uint32(2+nBM))
	binary.LittleEndian.PutUint64(e[24:], uint64(len(exfatUpcase)))
	if err := write(cl(2+nBM+nUp), root); err != nil {
		return err
	}
	// Bootbereich: 1 Bootsektor, 8 erweiterte, OEM, reserviert, Prüfsumme – zweimal
	b := make([]byte, 12*ss)
	copy(b, "\xEB\x76\x90EXFAT   ")
	binary.LittleEndian.PutUint64(b[64:], hiddenLBA)
	binary.LittleEndian.PutUint64(b[72:], uint64(total))
	binary.LittleEndian.PutUint32(b[80:], uint32(fatOff))
	binary.LittleEndian.PutUint32(b[84:], uint32(fatLen))
	binary.LittleEndian.PutUint32(b[88:], uint32(heap))
	binary.LittleEndian.PutUint32(b[92:], uint32(clusters))
	binary.LittleEndian.PutUint32(b[96:], uint32(2+nBM+nUp))
	if _, err := rand.Read(b[100:104]); err != nil {
		return err
	}
	b[105] = 1 // Version 1.00
	b[108] = byte(bpsShift)
	for spc>>b[109] > 1 {
		b[109]++
	}
	b[110], b[111] = 1, 0x80
	for i := 120; i < 510; i++ {
		b[i] = 0xF4 // hlt
	}
	b[510], b[511] = 0x55, 0xAA
	for i := int64(1); i <= 8; i++ {
		copy(b[(i+1)*ss-4:], "\x00\x00\x55\xAA")
	}
	sum = 0
	for i, c := range b[:11*ss] {
		if i != 106 && i != 107 && i != 112 {
			sum = (sum<<31 | sum>>1) + uint32(c)
		}
	}
	for i := 11 * ss; i < 12*ss; i += 4 {
		binary.LittleEndian.PutUint32(b[i:], sum)
	}
	if err := write(at(12), b); err != nil {
		return err
	}
	return write(at(0), b)
}
