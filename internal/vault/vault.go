// Package vault erstellt und öffnet verschlüsselte Datei-Tresore: ein Ordner wird als tar gepackt und
// in einen LUKS2-Container (AES-256-XTS, Argon2id) gelegt. Der Tresor lässt sich mit fpt überall öffnen
// und unter Linux auch mit cryptsetup einbinden.
//
// Abstreitbarkeit (einfach): Mit einem zweiten Kennwort kann ein verborgener zweiter Tresor im selben
// Bereich liegen. Es ist KEIN vollwertiges verstecktes Volume wie bei VeraCrypt (zwei LUKS2-Köpfe sind
// für Fachleute erkennbar) – aber ohne das zweite Kennwort bleiben die verborgenen Daten unlesbar.
package vault

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
)

var fastForTest *fde.CreateOptions // in Tests gesetzt, um Argon2 zu beschleunigen

// SetFastKDF beschleunigt die Schlüsselableitung (nur für Tests).
func SetFastKDF(o *fde.CreateOptions) { fastForTest = o }

func kdf(label string) fde.CreateOptions {
	if fastForTest != nil {
		o := *fastForTest
		o.Label = label
		return o
	}
	return fde.CreateOptions{Label: label}
}

// tarFolder packt einen Ordner (rekursiv) als tar.
func tarFolder(dir string) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == "." {
			return nil
		}
		h, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if fi.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, f)
			f.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func untar(data []byte, dir string) (int, error) {
	tr := tar.NewReader(bytes.NewReader(data))
	n := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return n, err
		}
		// Pfad-Sicherheit: kein Ausbruch aus dir
		clean := filepath.Clean("/" + h.Name)
		target := filepath.Join(dir, clean)
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) && target != filepath.Clean(dir) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return n, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return n, err
			}
			f, err := os.Create(target)
			if err != nil {
				return n, err
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

const vaultMagicOff = 0 // der LUKS2-Kopf dient zugleich als Erkennung

// payloadLen schreibt/liest die Nutzlänge in den ersten 8 Byte der entschlüsselten Daten.
func writePayload(v *fde.Volume, data []byte) error {
	hdr := make([]byte, 8)
	for i := 0; i < 8; i++ {
		hdr[i] = byte(len(data) >> (8 * uint(i)))
	}
	if err := disk.Grow(v, int64(8+len(data))); err != nil {
		return err
	}
	if _, err := v.WriteAt(hdr, 0); err != nil {
		return err
	}
	if _, err := v.WriteAt(data, 8); err != nil {
		return err
	}
	return v.Sync()
}

func readPayload(v *fde.Volume) ([]byte, error) {
	hdr := make([]byte, 8)
	if _, err := v.ReadAt(hdr, 0); err != nil {
		return nil, err
	}
	var n int64
	for i := 0; i < 8; i++ {
		n |= int64(hdr[i]) << (8 * uint(i))
	}
	if n <= 0 || n > v.Size() {
		return nil, fmt.Errorf("Tresor beschädigt oder falsches Kennwort")
	}
	data := make([]byte, n)
	if err := disk.ReadFull(v, data, 8); err != nil {
		return nil, err
	}
	return data, nil
}

// Create legt einen Tresor an. hiddenDir/hiddenPw optional: zweiter, verborgener Tresor.
func Create(path, srcDir string, pw []byte, hiddenDir string, hiddenPw []byte) error {
	data, err := tarFolder(srcDir)
	if err != nil {
		return err
	}
	var hidData []byte
	if hiddenDir != "" {
		if hidData, err = tarFolder(hiddenDir); err != nil {
			return err
		}
	}
	off2 := hiddenOffset(len(data))
	minSize := int64(len(data) + 8 + (1 << 20))
	if hiddenDir != "" {
		// zweiter Container beginnt bei off2 und braucht 16 MiB Kopf + Nutzdaten
		minSize = (off2 - (16 << 20)) + int64((16<<20)+len(hidData)+8+(1<<20))
	}
	v, err := fde.CreateLUKS2(path, pw, func() fde.CreateOptions { o := kdf("fpt-vault"); o.MinSize = minSize; return o }())
	if err != nil {
		return err
	}
	if err := writePayload(v, data); err != nil {
		v.Close()
		return err
	}
	v.Close()
	if hiddenDir != "" {
		if err := addHidden(path, hidData, hiddenPw, len(data)); err != nil {
			return err
		}
	}
	return nil
}

// Open öffnet einen Tresor und entpackt ihn nach destDir. Es wird zuerst der sichtbare, dann der
// verborgene Tresor mit dem Kennwort versucht.
func Open(path string, pw []byte, destDir string) (int, bool, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, false, err
	}
	// sichtbarer Tresor
	if v, err := openVol(path, pw, false); err == nil {
		data, err := readPayload(v)
		v.Close()
		if err == nil {
			n, err := untar(data, destDir)
			return n, false, err
		}
	}
	// verborgener Tresor
	if v, err := openVol(path, pw, true); err == nil {
		data, err := readPayload(v)
		v.Close()
		if err == nil {
			n, err := untar(data, destDir)
			return n, true, err
		}
	}
	return 0, false, fmt.Errorf("Tresor lässt sich mit diesem Kennwort nicht öffnen")
}

// hiddenOffset wählt den Beginn des verborgenen Tresors (hinter dem sichtbaren Nutzbereich, auf 4 MiB
// ausgerichtet).
func hiddenOffset(visibleLen int) int64 {
	const dataOff = 16 << 20 // luksDataOffset
	region := int64(visibleLen) + 8 + (1 << 20)
	off := dataOff + ((region + (4<<20 - 1)) &^ (4<<20 - 1))
	return off
}

// addHidden baut einen zweiten LUKS2-Container (eigenes Kennwort) und schreibt ihn in den reservierten
// Bereich am Ende der Tresordatei.
func addHidden(path string, hidData []byte, hiddenPw []byte, visibleLen int) error {
	tmp := path + ".hid"
	o := kdf("fpt-vault-hidden")
	o.MinSize = int64(len(hidData) + 8 + (1 << 20))
	v, err := fde.CreateLUKS2(tmp, hiddenPw, o)
	if err != nil {
		return err
	}
	if err := writePayload(v, hidData); err != nil {
		v.Close()
		os.Remove(tmp)
		return err
	}
	v.Close()
	b, err := os.ReadFile(tmp)
	os.Remove(tmp)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// Beginn aus der sichtbaren Nutzlänge ableiten (deterministisch beim Öffnen wiederfindbar per Magic-Suche)
	off := hiddenOffset(visibleLen)
	st, _ := f.Stat()
	if off+int64(len(b)) > st.Size() {
		return fmt.Errorf("Tresordatei zu klein für den verborgenen Teil")
	}
	_, err = f.WriteAt(b, off)
	return err
}

// openVol öffnet den Container an Offset 0 (sichtbar) oder am zweiten LUKS-Kopf (verborgen).
func openVol(path string, pw []byte, hidden bool) (*fde.Volume, error) {
	d, err := disk.Open(path, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	off := int64(0)
	if hidden {
		off, err = secondLUKS(path)
		if err != nil {
			d.Close()
			return nil, err
		}
	}
	v, err := fde.OpenLUKS(d, off, pw)
	if err != nil {
		d.Close()
		return nil, err
	}
	return v, nil
}

// secondLUKS findet den Offset des zweiten LUKS-Primärkopfes (verborgener Tresor).
func secondLUKS(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	magic := []byte("LUKS\xba\xbe")
	buf := make([]byte, 1<<20)
	var pos int64
	for {
		n, err := f.ReadAt(buf, pos)
		if n > 0 {
			// erste 6 Byte bei pos==0 (sichtbarer Kopf) überspringen
			start := 0
			if pos == 0 {
				start = 1
			}
			if i := bytesIndexAligned(buf[:n], magic, start); i >= 0 {
				return pos + int64(i), nil
			}
		}
		if err != nil || n < len(buf) {
			break
		}
		pos += int64(n) - int64(len(magic))
	}
	return 0, fmt.Errorf("kein verborgener Tresor gefunden")
}

func bytesIndexAligned(b, sub []byte, from int) int {
	// LUKS-Köpfe liegen an 4-MiB-Grenzen bzw. 0; wir suchen an jeder Position, nehmen aber nur Treffer
	// jenseits des sichtbaren Kopfes.
	for i := from; i+len(sub) <= len(b); i++ {
		if bytes.Equal(b[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}
