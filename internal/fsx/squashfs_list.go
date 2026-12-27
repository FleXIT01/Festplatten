package fsx

// Auflisten und Wiederherstellen von SquashFS.

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type squashList struct {
	f     *SquashFS
	out   []*FileEntry
	queue []squashJob
	seen  map[uint64]bool // gegen Schleifen
}

type squashJob struct {
	in    squashInode
	path  string
	depth int
}

// List liefert alle Dateien und Ordner. deletedOnly: in einem Abbild gibt es nichts Gelöschtes.
func (f *SquashFS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	f.Unlesbar = nil
	if deletedOnly {
		return nil, nil
	}
	root, err := f.inode(f.root, false)
	if err != nil || root.kind != 'd' {
		return nil, errors.New("SquashFS: Hauptverzeichnis nicht lesbar")
	}
	l := &squashList{f: f, queue: []squashJob{{in: root}}, seen: map[uint64]bool{f.root: true}}
	for len(l.queue) > 0 && len(l.out) < squashMaxEntries {
		j := l.queue[0]
		l.queue = l.queue[1:]
		entries, err := f.dir(j.in)
		if err != nil {
			if j.depth == 0 && len(entries) == 0 {
				return nil, errors.New("SquashFS: Hauptverzeichnis nicht lesbar")
			}
			l.unreadable(j.path)
		}
		for _, e := range entries {
			l.add(j, e)
		}
		if progress != nil {
			progress(int64(len(l.out)), int64(len(l.out)+len(l.queue)))
		}
	}
	return l.out, nil
}

// unreadable merkt sich einen Ordner, in dem etwas fehlen kann, nur einmal.
func (l *squashList) unreadable(path string) {
	path = "/" + strings.TrimPrefix(path, "/")
	for _, p := range l.f.Unlesbar {
		if p == path {
			return
		}
	}
	l.f.Unlesbar = append(l.f.Unlesbar, path)
}

func (l *squashList) add(j squashJob, e squashEntry) {
	in, err := l.f.inode(e.ref, false)
	if err != nil {
		l.unreadable(j.path)
		return
	}
	if in.kind == 0 {
		return
	}
	name := discName(strings.ToValidUTF8(e.name, "_"))
	fe := &FileEntry{ID: uint64(in.number), Name: name, Path: j.path + "/" + name, Modified: time.Unix(int64(in.mtime), 0), Chance: "vorhanden", fs: l.f, extra: e.ref}
	switch in.kind {
	case 'd':
		fe.Dir = true
		if !l.seen[e.ref] && j.depth < squashMaxDepth {
			l.seen[e.ref] = true
			l.queue = append(l.queue, squashJob{in, fe.Path, j.depth + 1})
		}
	case 'l': // nie folgen: gezeigt und gerettet wird nur das Ziel als Text
		fe.Resident, fe.Size, fe.Note = []byte(in.link), int64(len(in.link)), "Verknüpfung → "+in.link
	default:
		fe.Size = in.size
	}
	l.out = append(l.out, fe)
}

// Recover schreibt den Inhalt einer Datei nach w.
func (f *SquashFS) Recover(fe *FileEntry, w io.Writer) error {
	if fe.Resident != nil {
		_, err := w.Write(fe.Resident)
		return err
	}
	ref, ok := fe.extra.(uint64)
	if !ok || fe.Dir {
		return errors.New("SquashFS: keine Datei")
	}
	in, err := f.inode(ref, true)
	if err != nil {
		return err
	}
	file := f.file(in)
	c := newContent(w, in.size)
	if err := c.copy(file, 0, in.size); err != nil {
		return err
	}
	err = c.finish(false)
	var gap *GapError
	if file.filter != nil && (err == nil || errors.As(err, &gap)) { // kein Lesefehler, sondern fpt kann es nicht
		return fmt.Errorf("SquashFS: unvollständig, dort stehen Nullen: %w", file.filter)
	}
	return err
}
