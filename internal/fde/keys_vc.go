package fde

import (
	"bytes"
	"fmt"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// ChangeVeraCryptKey ersetzt das Kennwort eines VeraCrypt-Volumes (normal oder versteckt) in Haupt- und Sicherungskopf.
// Verfahren, Schlüsselableitung und PIM bleiben. Der Sicherungskopf kommt zuerst: Bricht es dazwischen ab, öffnet der
// Hauptkopf weiter mit dem alten Kennwort.
func ChangeVeraCryptKey(d disk.Device, off int64, old, neu []byte, o VeraCryptOptions) (*Volume, error) {
	if len(neu) == 0 {
		return nil, fmt.Errorf("kein Kennwort angegeben")
	}
	if len(neu) > vcMaxPassword {
		return nil, fmt.Errorf("Kennwort zu lang – VeraCrypt nimmt höchstens %d Bytes", vcMaxPassword)
	}
	if off == 0 && HasBootSignature(d) && d.Size() >= vcSysHeaderOffset+512 {
		so := o
		so.System = true
		if _, err := vcFindHeader(d, []vcCand{{off: vcSysHeaderOffset, system: true}}, old, so); err == nil {
			return nil, fmt.Errorf("das ist ein mit VeraCrypt verschlüsseltes Windows – das Kennwort dort in VeraCrypt ändern (Menü System), damit auch die Rettungsdisk neu erstellt wird")
		}
	}
	n, h := vcCands(d, off, false), vcCands(d, off, true)
	r, err := vcFindHeader(d, append(append([]vcCand{n[0], h[0]}, n[1:]...), h[1:]...), old, o)
	if err != nil {
		return nil, err
	}
	want, err := vcVolume(d, off, r)
	if err != nil {
		return nil, err
	}
	one := o
	one.Hash, one.Cipher = r.prf.key, r.ea.Name()
	// Nur beschreiben, was nachweislich ein Kopf dieses Volumes ist: Liegt es in einer Partition und ist das ganze
	// Laufwerk geöffnet, stehen am Laufwerksende fremde Daten. Der Hauptkopf ist über off bekannt und darf defekt sein.
	var at []vcCand
	for i, c := range vcCands(d, off, r.cand.hidden) {
		if i > 0 && c.off != r.cand.off {
			x, err := vcFindHeader(d, []vcCand{c}, old, one)
			if err != nil || !bytes.Equal(x.buf[192:448], r.buf[192:448]) {
				continue
			}
		}
		at = append(at, c)
	}
	for i := len(at) - 1; i >= 0; i-- {
		if err := vcReseal(d, at[i].off, r, neu, o.PIM); err != nil {
			return nil, err
		}
		got, err := vcFindHeader(d, at[i:i+1], neu, one)
		if err != nil || !bytes.Equal(got.buf, r.buf) {
			return nil, fmt.Errorf("Gegenprobe: Der neu geschriebene VeraCrypt-Kopf bei %d stimmt nicht (%v)", at[i].off, err)
		}
	}
	return want, nil
}

// vcReseal schreibt den Kopf r mit neuem Salz und dem Kennwort pw an die Stelle at.
func vcReseal(d disk.Device, at int64, r *vcHeader, pw []byte, pim int) error {
	salt := randB(vcSaltSize)
	iter, mem := vcIterations(r.prf, pim, false)
	n := 2 * r.ea.keySize()
	var k []byte
	if r.prf.argon {
		var err error
		if k, err = crypt.Argon2(crypt.Argon2id, pw, salt, uint32(iter), uint32(mem), 1, 192); err != nil {
			return err
		}
		k = k[:n]
	} else {
		k = crypt.PBKDF2(r.prf.new, pw, salt, iter, n)
	}
	c, err := r.ea.fromKey(k)
	if err != nil {
		return err
	}
	raw, err := disk.ReadSectors(d, at, 4096) // Laufwerke nehmen nur ganze Sektoren; der Rest dahinter ist Zufall und bleibt
	if err != nil {
		return err
	}
	b := append([]byte(nil), raw...)
	copy(b, salt)
	enc := b[vcSaltSize : vcSaltSize+vcEncHeaderSize]
	copy(enc, r.buf)
	c.EncryptSector(enc, 0)
	return writeSync(d, b, at)
}
