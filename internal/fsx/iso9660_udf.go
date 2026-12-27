package fsx

// CDs und DVDs mit zwei Verzeichnissen (ISO9660 und UDF): Bei Windows-ISOs steht im ISO9660-Teil
// nur ein Hinweis, alle Dateien stehen im UDF-Teil.

import (
	"errors"
	"io"
	"strings"

	"github.com/flexit01/festplatten/internal/udf"
)

const udfMaxSize = 1 << 40 // größer ist keine Datei auf einer CD oder in einem Abbild

type udfFile struct {
	fs    *udf.FS
	entry *udf.Entry
}

// fuller liefert die Einträge aus UDF, wenn dort mehr Dateien stehen als in iso, sonst iso.
func (f *ISO9660) fuller(iso []*FileEntry) []*FileEntry {
	r := io.NewSectionReader(f.r, f.off, 1<<62)
	if !udf.Is(r) {
		return iso
	}
	fs, err := udf.Open(r)
	var entries []*udf.Entry
	if err == nil {
		entries, err = fs.Files()
	}
	if err != nil {
		f.UDFFehler = err
	}
	files := 0
	for _, e := range iso {
		if !e.Dir {
			files++
		}
	}
	var out []*FileEntry
	for i, e := range entries {
		parts := strings.Split(e.Path, "/")
		for k := range parts {
			parts[k] = discName(parts[k])
		}
		fe := &FileEntry{ID: uint64(i + 1), Name: parts[len(parts)-1], Path: "/" + strings.Join(parts, "/"), Dir: e.Dir, Chance: "vorhanden", fs: f}
		if !e.Dir {
			fe.Size, fe.extra = e.Size, &udfFile{fs, e}
			files--
		}
		out = append(out, fe)
	}
	if files >= 0 { // UDF hat nicht mehr
		return iso
	}
	f.AusUDF = true
	return out
}

// recoverUDF schreibt eine Datei aus dem UDF-Teil.
func (f *ISO9660) recoverUDF(fe *FileEntry, u *udfFile, w io.Writer) error {
	if fe.Size < 0 || fe.Size > udfMaxSize {
		return errors.New("ISO9660: unplausible Dateigröße")
	}
	c := newContent(w, fe.Size)
	if err := c.copy(u.fs.Open(u.entry), 0, fe.Size); err != nil {
		return err
	}
	return c.finish(false)
}
