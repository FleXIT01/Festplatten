package fsx

import "sort"

// Namen gelöschter Dateien auf ext3/4. Neuere Linux-Kernel (ab 5.13) überschreiben den Ordnereintrag beim Löschen. Im
// Journal liegen aber meist noch ältere Kopien der Ordnerblöcke.

type extName struct {
	name   string
	parent uint32
}

type extNames map[uint32]extName

// sortCopies ordnet die Journal-Kopien nach Alter. Das Journal läuft im Kreis: Weiter hinten heißt nicht neuer.
func (e *Ext) sortCopies(seq map[int64]uint32) {
	for _, c := range e.jmap {
		c := c
		sort.SliceStable(c, func(a, b int) bool { return int32(seq[c[a]]-seq[c[b]]) < 0 })
	}
}

// dirBlock prüft streng, ob b ein ganzer Ordnerblock ist, und liefert seine Einträge.
func (e *Ext) dirBlock(b []byte) []dirEnt {
	p, n := 0, 0
	for p+8 <= len(b) {
		ino, rl, nl := le32(b, p), int(le16(b, p+4)), int(b[p+6])
		if len(b) == 65536 && rl == 65535 {
			rl = 65536
		}
		if rl < 12 || rl%4 != 0 || p+rl > len(b) || ino > e.inodes {
			return nil
		}
		if ino != 0 {
			if nl == 0 || 8+nl > rl || b[p+7] > 7 || !validName(b[p+8:p+8+nl]) {
				return nil
			}
			n++
		}
		p += rl
	}
	if p != len(b) || n == 0 {
		return nil
	}
	return e.parseDirBlock(b)
}

// journalNames sammelt Inode → Name und Ordner aus allen Ordnerblöcken im Journal. Die jüngste Kopie gilt.
func (e *Ext) journalNames() extNames {
	if e.jmap == nil {
		e.loadJournal()
	}
	names := extNames{}
	owner := map[uint64]uint32{} // Block → Ordner
	later := map[uint64][]dirEnt{}
	blocks := make([]uint64, 0, len(e.jmap))
	for nr := range e.jmap {
		blocks = append(blocks, nr)
	}
	sort.Slice(blocks, func(a, b int) bool { return blocks[a] < blocks[b] })
	for _, nr := range blocks {
		for _, off := range e.jmap[nr] {
			ents := e.dirBlock(read(e.r, off, int(e.bs)))
			if len(ents) == 0 {
				continue
			}
			if ents[0].name != "." {
				later[nr] = append(later[nr], ents...)
				continue
			}
			self := ents[0].ino
			names.add(self, ents)
			e.ownBlocks(self, owner)
		}
	}
	for ino := range e.dirPath {
		e.ownBlocks(ino, owner)
	}
	for _, nr := range blocks {
		if ents := later[nr]; len(ents) > 0 {
			names.add(owner[nr], ents)
		}
	}
	return names
}

// ownBlocks merkt sich, welche Blöcke zum Ordner ino gehören (nötig ab dem zweiten Block).
func (e *Ext) ownBlocks(ino uint32, owner map[uint64]uint32) {
	in := parseInode(e.inode(ino))
	if in == nil || !in.isDir || in.dtime != 0 || in.size == 0 {
		in = e.journalDir(ino)
	}
	if in == nil {
		return
	}
	runs, _ := e.runs(in)
	left := int64(1 << 16)
	for _, r := range runs {
		for b := int64(0); r.LCN >= 0 && b < r.Length && left > 0; b++ {
			owner[uint64(r.LCN+b)] = ino
			left--
		}
	}
}

func (n extNames) add(parent uint32, ents []dirEnt) {
	for _, d := range ents {
		if d.name == "." || d.name == ".." {
			continue
		}
		if old, ok := n[d.ino]; ok && d.deleted && old.name != "" {
			continue // ein gelöschter Eintrag verdrängt keinen gültigen
		}
		n[d.ino] = extName{d.name, parent}
	}
}

// path setzt Name und Pfad zusammen; live sind die Pfade vorhandener Ordner. Endet die Spur vorher, liegt die Datei
// unter $Verwaist.
func (n extNames) path(ino uint32, live map[uint32]string) (name, path string) {
	at, ok := n[ino]
	if !ok {
		return "", ""
	}
	name = at.name
	path = "/" + name
	for i := 0; i < 64; i++ {
		if p, ok := live[at.parent]; ok {
			return name, p + path
		}
		if at, ok = n[at.parent]; !ok {
			break
		}
		path = "/" + at.name + path
	}
	return name, "/$Verwaist" + path
}
