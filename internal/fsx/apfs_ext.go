package fsx

import (
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/lzfse"
	"github.com/flexit01/festplatten/internal/num"
)

// PasswordFunc fragt ein Kennwort ab (wird von der Anwendung gesetzt:
// Umgebungsvariable FPT_KEY oder verdeckte Eingabe). nil = keine Abfrage.
var PasswordFunc func(prompt string) string

// apFile hält APFS-spezifische Angaben einer Datei.
type apFile struct {
	exts []apExtent
	cmp  *apCmp
}

// apCmp beschreibt eine transparent komprimierte Datei (decmpfs).
type apCmp struct {
	typ      uint32
	data     []byte // Nutzdaten im Attribut (nach dem 16-Byte-Kopf)
	fork     []byte // Ressourcenzweig, falls eingebettet
	forkExts []apExtent
	forkSize int64
}

const ufCompressed = 0x20

func (ix *apIndex) xattr(id uint64, name string) *apXattr {
	if m := ix.xattrs[id]; m != nil {
		return m[name]
	}
	return nil
}

func sortedExtents(m map[uint64]apExtent) []apExtent {
	out := make([]apExtent, 0, len(m))
	for _, e := range m {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].logical < out[j].logical })
	return out
}

// attachCompression erkennt komprimierte Dateien und merkt sich Attribut bzw.
// Ressourcenzweig; die Dateigröße wird auf die unkomprimierte Größe gesetzt.
func (a *APFS) attachCompression(fe *FileEntry, info *apFile, in *apInode, ix, live *apIndex) {
	if in.bsdFlags&ufCompressed == 0 {
		return
	}
	x := ix.xattr(in.id, "com.apple.decmpfs")
	src := ix
	if x == nil {
		x, src = live.xattr(in.id, "com.apple.decmpfs"), live
	}
	if x == nil {
		return
	}
	hdr := x.data
	if x.stream != 0 && x.size < 1<<20 {
		exts := src.extents[x.stream]
		if len(exts) == 0 {
			exts = live.extents[x.stream]
		}
		hdr = make([]byte, x.size)
		n, _ := a.stream(sortedExtents(exts), x.size).ReadAt(hdr, 0)
		hdr = hdr[:n]
	}
	if len(hdr) < 16 || string(hdr[:4]) != "fpmc" {
		return
	}
	c := &apCmp{typ: le32(hdr, 4), data: hdr[16:]}
	usize := int64(le64(hdr, 8))
	switch c.typ {
	case 4, 8, 10, 12, 14: // Daten im Ressourcenzweig
		rx := ix.xattr(in.id, "com.apple.ResourceFork")
		rsrc := ix
		if rx == nil {
			rx, rsrc = live.xattr(in.id, "com.apple.ResourceFork"), live
		}
		if rx == nil {
			fe.Chance = "verloren (Ressourcenzweig fehlt)"
			return
		}
		if rx.stream != 0 {
			exts := rsrc.extents[rx.stream]
			if len(exts) == 0 {
				exts = live.extents[rx.stream]
			}
			c.forkExts, c.forkSize = sortedExtents(exts), rx.size
		} else {
			c.fork, c.forkSize = rx.data, int64(len(rx.data))
		}
	}
	info.cmp = c
	fe.Size = usize
	fe.Note = joinNote(fe.Note, cmpName(c.typ))
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func cmpName(t uint32) string {
	switch t {
	case 1, 9:
		return "APFS-komprimiert (unkomprimiert gespeichert)"
	case 3, 4:
		return "APFS-komprimiert (zlib)"
	case 7, 8:
		return "APFS-komprimiert (LZVN)"
	case 11, 12:
		return "APFS-komprimiert (LZFSE)"
	}
	return fmt.Sprintf("APFS-komprimiert (Typ %d)", t)
}

// ---------- Datenströme ----------

type apStream struct {
	a    *APFS
	exts []apExtent
	size int64

	missing int64 // so viele Bytes waren nicht lesbar
}

func (a *APFS) stream(exts []apExtent, size int64) *apStream {
	return &apStream{a: a, exts: exts, size: size}
}

// ReadAt liest logische Dateibytes; Lücken sind Nullen, verschlüsselte Extents
// werden mit dem Volume-Schlüssel entschlüsselt (XTS, Tweak = crypto_id·Blockgröße/512 + 512-Byte-Einheit).
func (s *apStream) ReadAt(p []byte, off int64) (int, error) {
	if off >= s.size {
		return 0, io.EOF
	}
	n := len(p)
	if off+int64(n) > s.size {
		n = int(s.size - off)
	}
	for i := 0; i < n; i++ {
		p[i] = 0
	}
	end := off + int64(n)
	i := sort.Search(len(s.exts), func(i int) bool { return int64(s.exts[i].logical+s.exts[i].length) > off })
	for ; i < len(s.exts); i++ {
		e := s.exts[i]
		es, ee := int64(e.logical), int64(e.logical+e.length)
		if es >= end {
			break
		}
		if e.phys == 0 {
			continue
		}
		lo, hi := off, end
		if es > lo {
			lo = es
		}
		if ee < hi {
			hi = ee
		}
		if lo >= hi {
			continue
		}
		rs, re := lo-es, hi-es
		as, ae := rs&^511, (re+511)&^511
		buf := make([]byte, ae-as)
		var gaps [][2]int
		s.missing += readGaps(s.a.r, buf, s.a.off+int64(e.phys)*s.a.bs+as, func(from, to int) { gaps = append(gaps, [2]int{from, to}) })
		if s.a.vek != nil {
			base := e.crypto * uint64(s.a.bs/512) // crypto_id zählt in Blöcken
			for u := int64(0); u*512 < int64(len(buf)); u++ {
				s.a.vek.DecryptSector(buf[u*512:(u+1)*512], base+uint64(as/512+u))
			}
			for _, g := range gaps { // entschlüsselte Nullen wären Zufallsdaten
				copy(buf[g[0]:g[1]], make([]byte, g[1]-g[0]))
			}
		}
		copy(p[lo-off:hi-off], buf[rs-as:re-as])
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func copyStream(w io.Writer, r io.ReaderAt, size int64) error {
	buf := make([]byte, 1<<20)
	for pos := int64(0); pos < size; {
		k := int64(len(buf))
		if size-pos < k {
			k = size - pos
		}
		n, err := r.ReadAt(buf[:k], pos)
		if n == 0 && err != nil {
			return err
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return err
		}
		pos += int64(n)
	}
	return nil
}

// ---------- decmpfs ----------

const cmpChunk = 65536

func (a *APFS) decompress(info *apFile, size int64, w io.Writer) error {
	c := info.cmp
	var out []byte
	var err error
	emit := func(b []byte) error {
		if int64(len(b)) > size {
			b = b[:size]
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
		if int64(len(b)) < size {
			_, err := w.Write(make([]byte, size-int64(len(b))))
			if err == nil {
				err = fmt.Errorf("dekomprimierte Daten unvollständig (%d von %d Bytes)", len(b), size)
			}
			return err
		}
		return nil
	}
	if size > 1<<34 {
		return fmt.Errorf("unplausible unkomprimierte Größe")
	}
	switch c.typ {
	case 1, 9:
		return emit(c.data)
	case 3:
		out, err = zlibOrRaw(c.data)
	case 7:
		out, err = lzvnOrRaw(c.data, int(size))
	case 11:
		out, err = lzfseOrRaw(c.data, int(size))
	case 4, 8, 12, 10:
		var r io.ReaderAt
		if c.fork != nil {
			r = bytes.NewReader(c.fork)
		} else {
			r = a.stream(c.forkExts, c.forkSize)
		}
		return a.decompressFork(c.typ, r, c.forkSize, size, w)
	default:
		return fmt.Errorf("Kompressionstyp %d nicht unterstützt", c.typ)
	}
	if err != nil {
		_ = emit(out)
		return err
	}
	return emit(out)
}

func zlibOrRaw(b []byte) ([]byte, error) {
	if len(b) > 0 && b[0]&0x0F == 0x0F {
		return b[1:], nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(zr, 1<<31))
}

func lzvnOrRaw(b []byte, size int) ([]byte, error) {
	if len(b) > 0 && b[0] == 0x06 {
		return b[1:], nil
	}
	return lzfse.DecodeLZVN(b, size)
}

func lzfseOrRaw(b []byte, size int) ([]byte, error) {
	if len(b) >= 4 && string(b[:3]) == "bvx" {
		return lzfse.Decode(b, size)
	}
	if len(b) > 0 && (b[0] == 0xFF || b[0] == 0x06) {
		return b[1:], nil
	}
	return lzfse.Decode(b, size)
}

func readAtN(r io.ReaderAt, off int64, n int) []byte {
	if n < 0 || n > 1<<26 {
		return nil
	}
	b := make([]byte, n)
	k, _ := r.ReadAt(b, off)
	return b[:k]
}

// decompressFork dekomprimiert Daten aus dem Ressourcenzweig (blockweise je 64 KiB).
func (a *APFS) decompressFork(typ uint32, r io.ReaderAt, forkSize, size int64, w io.Writer) error {
	type blk struct{ off, len int64 }
	var blocks []blk
	if typ == 4 { // klassischer Ressourcenzweig mit 'cmpf'-Ressource
		h := readAtN(r, 0, 16)
		if len(h) < 16 {
			return fmt.Errorf("Ressourcenzweig zu kurz")
		}
		dataOff := int64(binary.BigEndian.Uint32(h))
		t := readAtN(r, dataOff+4, 4)
		if len(t) < 4 {
			return fmt.Errorf("Ressourcenzweig beschädigt")
		}
		n := num.Len(binary.LittleEndian.Uint32(t))
		if n < 0 || int64(n) > size/cmpChunk+2 {
			return fmt.Errorf("Blocktabelle unplausibel")
		}
		tab := readAtN(r, dataOff+8, 8*n)
		for i := 0; i+8 <= len(tab); i += 8 {
			blocks = append(blocks, blk{dataOff + 4 + int64(le32(tab, i)), int64(le32(tab, i+4))})
		}
	} else { // LZVN/LZFSE/roh: Offsettabelle am Anfang
		first := readAtN(r, 0, 4)
		if len(first) < 4 {
			return fmt.Errorf("Ressourcenzweig zu kurz")
		}
		ts := num.Len(le32(first, 0))
		if ts < 8 || ts%4 != 0 || int64(ts/4-1) > size/cmpChunk+2 {
			return fmt.Errorf("Blocktabelle unplausibel")
		}
		tab := readAtN(r, 0, ts)
		for i := 0; i+8 <= len(tab); i += 4 {
			o, e := int64(le32(tab, i)), int64(le32(tab, i+4))
			blocks = append(blocks, blk{o, e - o})
		}
	}
	var written int64
	for _, b := range blocks {
		if written >= size {
			break
		}
		want := size - written
		if want > cmpChunk {
			want = cmpChunk
		}
		if b.len < 0 || b.len > 2*cmpChunk || b.off+b.len > forkSize {
			return fmt.Errorf("Block außerhalb des Ressourcenzweigs")
		}
		raw := readAtN(r, b.off, int(b.len))
		var out []byte
		var err error
		switch typ {
		case 4:
			out, err = zlibOrRaw(raw)
		case 8:
			if int64(len(raw)) == want+1 && raw[0] == 0x06 {
				out = raw[1:]
			} else {
				out, err = lzfse.DecodeLZVN(raw, int(want))
			}
		case 12:
			out, err = lzfseOrRaw(raw, int(want))
		default:
			out = raw
		}
		if err != nil {
			return fmt.Errorf("Block bei %d: %v", written, err)
		}
		if int64(len(out)) > want {
			out = out[:want]
		}
		if _, err := w.Write(out); err != nil {
			return err
		}
		written += int64(len(out))
	}
	if written < size {
		w.Write(make([]byte, size-written))
		return fmt.Errorf("dekomprimierte Daten unvollständig (%d von %d Bytes)", written, size)
	}
	return nil
}

// ---------- FileVault (Software-Verschlüsselung) ----------

func (a *APFS) decryptMeta(b []byte, paddr uint64) []byte {
	c := append([]byte(nil), b...)
	u := uint64(a.bs / 512)
	for i := uint64(0); i < u; i++ {
		a.vek.DecryptSector(c[i*512:(i+1)*512], paddr*u+i)
	}
	return c
}

type kbEntry struct {
	uuid []byte
	tag  uint16
	data []byte
}

// readKeybag liest und entschlüsselt einen Schlüsselbund (AES-XTS mit UUID als Schlüssel).
func (a *APFS) readKeybag(paddr, count uint64, uuid []byte, typ uint32) ([]kbEntry, error) {
	if paddr == 0 || count == 0 || count > 16 {
		return nil, errors.New("kein Schlüsselbund vorhanden")
	}
	x, err := crypt.NewXTS(append(append([]byte(nil), uuid...), uuid...))
	if err != nil {
		return nil, err
	}
	u := uint64(a.bs / 512)
	var all []byte
	for i := uint64(0); i < count; i++ {
		b := a.block(paddr + i)
		if b == nil {
			return nil, errors.New("Schlüsselbund nicht lesbar")
		}
		b = append([]byte(nil), b...)
		for k := uint64(0); k < u; k++ {
			x.DecryptSector(b[k*512:(k+1)*512], (paddr+i)*u+k)
		}
		all = append(all, b...)
	}
	if le32(all, 24) != typ || (!validObj(all[:a.bs]) && !validObj(all)) {
		return nil, errors.New("Schlüsselbund beschädigt oder falscher Schlüssel")
	}
	nkeys := int(le16(all, 34))
	nbytes := num.Len(le32(all, 36))
	if 48+nbytes > len(all) {
		nbytes = len(all) - 48
	}
	var out []kbEntry
	p := 48
	for i := 0; i < nkeys && p+24 <= 48+nbytes; i++ {
		kl := int(le16(all, p+18))
		if p+24+kl > len(all) {
			break
		}
		out = append(out, kbEntry{uuid: all[p : p+16], tag: le16(all, p+16), data: all[p+24 : p+24+kl]})
		p += (24 + kl + 15) &^ 15
	}
	return out, nil
}

// derFields zerlegt eine DER-Folge in Tag → Inhalt (nur einfache, kurze Strukturen).
func derFields(b []byte) map[byte][]byte {
	m := map[byte][]byte{}
	for len(b) >= 2 {
		tag, l, h := b[0], int(b[1]), 2
		if l&0x80 != 0 {
			n := l & 0x7F
			if n == 0 || n > 3 || 2+n > len(b) {
				break
			}
			l = 0
			for i := 0; i < n; i++ {
				l = l<<8 | int(b[2+i])
			}
			h = 2 + n
		}
		if h+l > len(b) {
			break
		}
		m[tag] = b[h : h+l]
		b = b[h+l:]
	}
	return m
}

func derInt(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

// keyblob liefert die innere Schlüsselstruktur eines KEK-/VEK-Blobs.
func keyblob(blob []byte) map[byte][]byte {
	top := derFields(blob)[0x30]
	return derFields(derFields(top)[0xA3])
}

// aesUnwrap entpackt einen Schlüssel nach RFC 3394.
func aesUnwrap(kek, c []byte) ([]byte, error) {
	if len(c)%8 != 0 || len(c) < 24 {
		return nil, errors.New("ungültige Schlüssellänge")
	}
	blk, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	n := len(c)/8 - 1
	A := binary.BigEndian.Uint64(c)
	R := append([]byte(nil), c[8:]...)
	var B [16]byte
	for j := 5; j >= 0; j-- {
		for i := n; i >= 1; i-- {
			binary.BigEndian.PutUint64(B[:], A^uint64(n*j+i))
			copy(B[8:], R[(i-1)*8:i*8])
			blk.Decrypt(B[:], B[:])
			A = binary.BigEndian.Uint64(B[:])
			copy(R[(i-1)*8:], B[8:])
		}
	}
	if A != 0xA6A6A6A6A6A6A6A6 {
		return nil, errors.New("Schlüssel passt nicht")
	}
	return R, nil
}

// unwrapAny probiert AES-256 und AES-128 sowie gekürzte Felder (aus CoreStorage
// konvertierte Volumes speichern 128-Bit-Schlüssel in 40-Byte-Feldern).
func unwrapAny(key, wrapped []byte) ([]byte, error) {
	var err error
	for _, w := range [][]byte{wrapped, trimWrapped(wrapped)} {
		for _, k := range [][]byte{key, key[:len(key)/2]} {
			if len(k) != 16 && len(k) != 32 {
				continue
			}
			var r []byte
			if r, err = aesUnwrap(k, w); err == nil {
				return r, nil
			}
		}
	}
	return nil, err
}

func trimWrapped(w []byte) []byte {
	if len(w) == 40 && bytes.Equal(w[24:], make([]byte, 16)) {
		return w[:24]
	}
	return w
}

// Unlock entschlüsselt ein FileVault-Volume mit Kennwort oder persönlichem
// Wiederherstellungsschlüssel.
func (a *APFS) Unlock(password string) error {
	if !a.encrypted || a.vek != nil {
		return nil
	}
	ckb, err := a.readKeybag(a.keylocker[0], a.keylocker[1], a.nxUUID, 0x6B657973) // 'keys'
	if err != nil {
		return fmt.Errorf("Container-Schlüsselbund: %v (Hardware-Verschlüsselung T2/Apple Silicon lässt sich nur auf dem Gerät entsperren)", err)
	}
	var vekBlob []byte
	var recs [2]uint64
	for _, e := range ckb {
		if !bytes.Equal(e.uuid, a.volUUID) {
			continue
		}
		switch e.tag {
		case 2:
			vekBlob = e.data
		case 3:
			if len(e.data) >= 16 {
				recs = [2]uint64{le64(e.data, 0), le64(e.data, 8)}
			}
		}
	}
	if vekBlob == nil {
		return errors.New("kein Volume-Schlüssel im Container-Schlüsselbund")
	}
	vkb, err := a.readKeybag(recs[0], recs[1], a.volUUID, 0x72656373) // 'recs'
	if err != nil {
		return fmt.Errorf("Volume-Schlüsselbund: %v", err)
	}
	var keks [][]byte
	for _, e := range vkb {
		switch e.tag {
		case 3:
			keks = append(keks, e.data)
		case 4:
			a.hint = string(bytes.TrimRight(e.data, "\x00"))
		}
	}
	vb := keyblob(vekBlob)
	for _, kb := range keks {
		f := keyblob(kb)
		iter := derInt(f[0x84])
		if iter == 0 || iter > 50_000_000 || len(f[0x85]) == 0 {
			continue
		}
		dk := crypt.PBKDF2(sha256.New, []byte(password), f[0x85], int(iter), 32)
		kek, err := unwrapAny(dk, f[0x83])
		if err != nil {
			continue
		}
		vek, err := unwrapAny(kek, vb[0x83])
		if err != nil {
			continue
		}
		var cands [][]byte
		if len(vek) >= 32 {
			cands = append(cands, vek[:32])
		} else if len(vek) == 16 { // aus CoreStorage konvertiert: zweite XTS-Hälfte abgeleitet
			for _, u := range [][]byte{vb[0x81], a.volUUID} {
				h := sha256.Sum256(append(append([]byte(nil), vek...), u...))
				cands = append(cands, append(append([]byte(nil), vek...), h[:16]...))
			}
		}
		for _, c := range cands {
			x, err := crypt.NewXTS(c)
			if err != nil {
				continue
			}
			a.vek = x
			if a.checkKey() {
				return nil
			}
			a.vek = nil
		}
	}
	return errors.New("falsches Kennwort bzw. Wiederherstellungsschlüssel")
}

// checkKey prüft den Volume-Schlüssel am Wurzelknoten des Dateisystembaums.
func (a *APFS) checkKey() bool {
	p, fl := a.omapLookup(a.volOmap, a.rootTree, a.lookupXID())
	b := a.block(p)
	if b == nil {
		return false
	}
	if fl&4 == 0 {
		return validObj(b)
	}
	return validObj(a.decryptMeta(b, p))
}

// Hint liefert den Kennworthinweis (nach einem Entsperrversuch).
func (a *APFS) Hint() string { return a.hint }

// Encrypted meldet, ob das Volume mit FileVault verschlüsselt ist.
func (a *APFS) Encrypted() bool { return a.encrypted }

func (a *APFS) unlockInteractive() error {
	if PasswordFunc == nil {
		return fmt.Errorf("APFS-Volume %q ist verschlüsselt (FileVault) – Kennwort über FPT_KEY angeben", a.volName)
	}
	last := ""
	var err error
	for try := 0; try < 3; try++ {
		prompt := fmt.Sprintf("FileVault-Kennwort oder Wiederherstellungsschlüssel für %q", a.volName)
		if a.hint != "" {
			prompt += " (Hinweis: " + a.hint + ")"
		}
		pw := PasswordFunc(prompt)
		if pw == "" || pw == last {
			break
		}
		last = pw
		if err = a.Unlock(pw); err == nil {
			return nil
		}
	}
	if err == nil {
		err = errors.New("kein Kennwort angegeben")
	}
	return fmt.Errorf("APFS-Volume %q (FileVault): %v", a.volName, err)
}

// SelectVolume wählt das Volume i des Containers.
func (a *APFS) SelectVolume(i int) error {
	if i < 0 || i >= len(a.volumes) {
		return fmt.Errorf("Volume %d existiert nicht", i)
	}
	return a.selectVolume(i)
}

// VolumeName liefert den Namen des gewählten Volumes.
func (a *APFS) VolumeName() string { return a.volName }
