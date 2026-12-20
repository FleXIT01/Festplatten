package fsx

import "sync/atomic"

// RAID-Z (Z1/Z2/Z3) lesen: Aufteilung eines Blocks auf die Spalten der Platten, Lesen der
// Datenspalten und – wenn eine Platte fehlt oder die Prüfsumme nicht passt – Wiederherstellung
// aus der Parität (P = XOR, Q und R in GF(2^8) mit den Erzeugern 2 und 4).

// raidzSwaps zählt die Blöcke mit getauschter Paritätsspalte (nur für Tests).
var raidzSwaps atomic.Int64

// zRaidz beschreibt ein RAID-Z-Top-Level-Vdev.
type zRaidz struct {
	nparity int
	ashift  int
	cols    []ReaderAt // je Kind-Platte, nil = fehlt
}

func (r *zRaidz) missing() int {
	n := 0
	for _, c := range r.cols {
		if c == nil {
			n++
		}
	}
	return n
}

// zrCol ist eine Spalte des Blocks: Platte, Versatz auf der Platte und Länge.
type zrCol struct {
	dev  int
	off  int64
	size int
}

// raidzMap verteilt einen Block (Versatz off, Länge psize im Adressraum des Vdevs) auf die
// Spalten. Die ersten nparity Spalten sind Parität, die übrigen enthalten die Daten in Reihenfolge.
func (r *zRaidz) raidzMap(off int64, psize int) []zrCol {
	dcols := int64(len(r.cols))
	np := int64(r.nparity)
	sh := uint(r.ashift)
	b := off >> sh
	s := (int64(psize) + 1<<sh - 1) >> sh
	f := b % dcols
	o := (b / dcols) << sh
	q := s / (dcols - np)
	rem := s - q*(dcols-np)
	var bc int64
	if rem != 0 {
		bc = rem + np
	}
	acols, scols := dcols, dcols
	if q == 0 {
		acols = bc
		scols = (bc + np) / (np + 1) * (np + 1)
		if scols > dcols {
			scols = dcols
		}
	}
	out := make([]zrCol, 0, scols)
	for c := int64(0); c < scols; c++ {
		col, coff := f+c, o
		if col >= dcols {
			col -= dcols
			coff += 1 << sh
		}
		var size int64
		switch {
		case c >= acols:
			size = 0
		case c < bc:
			size = (q + 1) << sh
		default:
			size = q << sh
		}
		out = append(out, zrCol{dev: int(col), off: coff, size: int(size)})
	}
	// RAID-Z1: Paritäts- und erste Datenspalte tauschen in jedem zweiten MiB die Plätze.
	if np == 1 && len(out) > 1 && off&(1<<20) != 0 {
		out[0].dev, out[1].dev = out[1].dev, out[0].dev
		out[0].off, out[1].off = out[1].off, out[0].off
		raidzSwaps.Add(1)
	}
	return out
}

// GF(2^8) mit dem Polynom x^8+x^4+x^3+x^2+1 (0x11d), wie in RAID-Z.
var gfExp, gfLog = func() ([512]byte, [256]byte) {
	var e [512]byte
	var l [256]byte
	x := 1
	for i := 0; i < 255; i++ {
		e[i] = byte(x)
		l[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		e[i] = e[i-255]
	}
	return e, l
}()

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func gfInv(a byte) byte { return gfExp[255-int(gfLog[a])] }

// gfPow liefert g^n für g ∈ {1, 2, 4}.
func gfPow(g byte, n int) byte {
	if g == 1 {
		return 1
	}
	return gfExp[(int(gfLog[g])*n)%255]
}

var raidzGen = [3]byte{1, 2, 4}

// read liest einen Block und probiert so lange Wiederherstellungen, bis try die Daten annimmt.
func (r *zRaidz) read(off int64, psize int, try func([]byte) bool) bool {
	m := r.raidzMap(off, psize)
	np := r.nparity
	if len(m) <= np {
		return false
	}
	bufs := make([][]byte, len(m))
	bad := map[int]bool{}
	for i, c := range m {
		if c.size == 0 {
			bufs[i] = nil
			continue
		}
		bufs[i] = make([]byte, c.size)
		if c.dev >= len(r.cols) || r.cols[c.dev] == nil {
			bad[i] = true
			continue
		}
		if n, _ := r.cols[c.dev].ReadAt(bufs[i], zfsDataStart+c.off); n != c.size {
			bad[i] = true
		}
	}
	assemble := func(cols [][]byte) []byte {
		out := make([]byte, 0, psize)
		for i := np; i < len(cols); i++ {
			out = append(out, cols[i]...)
		}
		if len(out) < psize {
			return nil
		}
		return out[:psize]
	}
	var dataBad []int
	for i := range bad {
		if i >= np {
			dataBad = append(dataBad, i)
		}
	}
	if len(dataBad) == 0 {
		if raw := assemble(bufs); raw != nil && try(raw) {
			return true
		}
	}
	// Wiederherstellung: zuerst die sicher fehlenden Spalten, dann zusätzlich still beschädigte.
	nd := len(m) - np
	var combos [][]int
	if len(dataBad) > 0 {
		combos = append(combos, dataBad)
	}
	for k := 1; k <= np; k++ {
		subsets(nd, k, func(s []int) {
			c := append([]int(nil), dataBad...)
			for _, x := range s {
				if !bad[x+np] {
					c = append(c, x+np)
				}
			}
			if len(c) > len(dataBad) && len(c) <= np {
				combos = append(combos, c)
			}
		})
	}
	var avail []int // lesbare Paritätsspalten; eine davon kann still beschädigt sein
	for p := 0; p < np; p++ {
		if !bad[p] && bufs[p] != nil {
			avail = append(avail, p)
		}
	}
	for _, miss := range combos {
		ok := false
		subsets(len(avail), len(miss), func(s []int) {
			if ok {
				return
			}
			par := make([]int, len(s))
			for i, x := range s {
				par[i] = avail[x]
			}
			if fixed := r.reconstruct(m, bufs, par, miss); fixed != nil {
				if raw := assemble(fixed); raw != nil && try(raw) {
					ok = true
				}
			}
		})
		if ok {
			return true
		}
	}
	return false
}

// subsets ruft f mit allen k-elementigen Teilmengen von 0..n-1 auf.
func subsets(n, k int, f func([]int)) {
	s := make([]int, k)
	var rec func(start, i int)
	rec = func(start, i int) {
		if i == k {
			f(s)
			return
		}
		for x := start; x < n; x++ {
			s[i] = x
			rec(x+1, i+1)
		}
	}
	rec(0, 0)
}

// reconstruct berechnet die Datenspalten miss aus den Paritätsspalten par (gleich viele) neu.
func (r *zRaidz) reconstruct(m []zrCol, bufs [][]byte, par []int, miss []int) [][]byte {
	np := r.nparity
	nd := len(m) - np
	if len(miss) == 0 || len(miss) != len(par) {
		return nil
	}
	plen := len(bufs[0])
	// Syndrome: Parität minus Beitrag der bekannten Datenspalten.
	isMiss := map[int]bool{}
	for _, x := range miss {
		isMiss[x] = true
	}
	syn := make([][]byte, len(par))
	for i, p := range par {
		s := append([]byte(nil), bufs[p]...)
		for j := 0; j < nd; j++ {
			col := j + np
			if isMiss[col] || bufs[col] == nil {
				continue
			}
			coef := gfPow(raidzGen[p], nd-1-j)
			d := bufs[col]
			for k := 0; k < len(d) && k < len(s); k++ {
				s[k] ^= gfMul(coef, d[k])
			}
		}
		syn[i] = s
	}
	// Koeffizientenmatrix A[i][x] = g_p^(nd-1-j) invertieren (Gauß-Jordan über GF(2^8)).
	n := len(miss)
	a := make([][]byte, n)
	inv := make([][]byte, n)
	for i, p := range par {
		a[i] = make([]byte, n)
		inv[i] = make([]byte, n)
		inv[i][i] = 1
		for x, col := range miss {
			a[i][x] = gfPow(raidzGen[p], nd-1-(col-np))
		}
	}
	for c := 0; c < n; c++ {
		piv := -1
		for i := c; i < n; i++ {
			if a[i][c] != 0 {
				piv = i
				break
			}
		}
		if piv < 0 {
			return nil
		}
		a[c], a[piv] = a[piv], a[c]
		inv[c], inv[piv] = inv[piv], inv[c]
		iv := gfInv(a[c][c])
		for k := 0; k < n; k++ {
			a[c][k] = gfMul(a[c][k], iv)
			inv[c][k] = gfMul(inv[c][k], iv)
		}
		for i := 0; i < n; i++ {
			if i == c || a[i][c] == 0 {
				continue
			}
			f := a[i][c]
			for k := 0; k < n; k++ {
				a[i][k] ^= gfMul(f, a[c][k])
				inv[i][k] ^= gfMul(f, inv[c][k])
			}
		}
	}
	out := make([][]byte, len(bufs))
	copy(out, bufs)
	for x, col := range miss {
		d := make([]byte, m[col].size)
		for k := range d {
			if k >= plen {
				break
			}
			var v byte
			for i := 0; i < n; i++ {
				v ^= gfMul(inv[x][i], syn[i][k])
			}
			d[k] = v
		}
		out[col] = d
	}
	return out
}
