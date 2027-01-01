package sysrepair

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

// Kernel ist ein Kernel samt dem, was er zum Starten braucht.
type Kernel struct {
	Version string
	Image   string // Pfad im System, leer: fehlt
	Initrd  string
	Modules string
	name    string // so heißen die Dateien in /boot hinter vmlinuz-
	noImage bool   // der Kernel selbst fehlt oder ist kaputt
	Faults  []string
}

// OK: Mit diesem Kernel kann das System starten.
func (k *Kernel) OK() bool { return len(k.Faults) == 0 }

// checkImage prüft den Aufbau eines Kernels für x86 (bzImage) oder ARM. Einzelne falsche Bytes findet nur die Prüfsumme des Pakets.
func checkImage(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if known, err := checkARM(f, st.Size()); err != nil && known {
		return err
	} else if known {
		return readable(f)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var h [0x210]byte
	if _, err := io.ReadFull(f, h[:]); err != nil {
		return errors.New("viel zu klein")
	}
	if h[0x1fe] != 0x55 || h[0x1ff] != 0xaa || string(h[0x202:0x206]) != "HdrS" {
		return errNoKernel
	}
	setup := int64(h[0x1f1])
	if setup == 0 {
		setup = 4
	}
	if want := (setup+1)*512 + int64(binary.LittleEndian.Uint32(h[0x1f4:]))*16; st.Size() < want {
		return fmt.Errorf("abgeschnitten, %d von %d Bytes", st.Size(), want)
	}
	return readable(f)
}

// readable: Auch hinter dem Kopf muss alles lesbar sein.
func readable(f io.ReadSeeker) error {
	_, err := f.Seek(0, io.SeekStart)
	if err == nil {
		_, err = io.Copy(io.Discard, f)
	}
	if err != nil {
		return fmt.Errorf("nicht lesbar: %w", err)
	}
	return nil
}

// checkInitrd geht das ganze Archiv durch und verlangt ein Startprogramm darin. Mehrere Archive hintereinander sind
// üblich: zuerst Microcode, ungepackt, dann das eigentliche.
func checkInitrd(p string) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	hasInit := false
	for len(b) > 0 {
		if b[0] == 0 { // Auffüllung zwischen den Archiven
			b = b[1:]
			continue
		}
		if bytes.HasPrefix(b, []byte("070701")) || bytes.HasPrefix(b, []byte("070702")) {
			n, found, err := walkInitrd(bytes.NewReader(b))
			if err != nil {
				return err
			}
			hasInit = hasInit || found
			b = b[n:]
			continue
		}
		r, err := initrdReader(b)
		if err != nil {
			return err
		}
		if r == nil { // Packverfahren, das fpt nicht auspackt (lz4, lzop)
			return nil
		}
		_, found, err := walkInitrd(r)
		r.Close()
		if err != nil {
			return err
		}
		hasInit = hasInit || found
		break // dahinter kommt nichts mehr
	}
	if !hasInit {
		return errors.New("das Startprogramm (init) fehlt darin")
	}
	return nil
}

func initrdReader(b []byte) (io.ReadCloser, error) {
	switch {
	case bytes.HasPrefix(b, []byte("\x1f\x8b")):
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err == nil {
			z.Multistream(false)
		}
		return z, err
	case bytes.HasPrefix(b, []byte("\xfd7zXZ\x00")):
		return xz.NewReader(bytes.NewReader(b)), nil
	case bytes.HasPrefix(b, []byte("\x28\xb5\x2f\xfd")):
		return zstd.NewReader(bytes.NewReader(b)), nil
	case bytes.HasPrefix(b, []byte("\x02\x21\x4c\x18")), bytes.HasPrefix(b, []byte("\x04\x22\x4d\x18")), bytes.HasPrefix(b, []byte("\x89LZO")):
		return nil, nil
	}
	return nil, errors.New("kein Startarchiv, der Inhalt ist zerstört")
}

// walkInitrd liest ein cpio-Archiv bis zum Ende-Eintrag und liefert dessen Länge.
func walkInitrd(r io.Reader) (n int64, hasInit bool, err error) {
	bad := errors.New("das Startarchiv ist beschädigt")
	cr := &countReader{r: r}
	for {
		var h [110]byte
		if _, err := io.ReadFull(cr, h[:]); err != nil {
			return 0, false, bad
		}
		if m := string(h[:6]); m != "070701" && m != "070702" {
			return 0, false, bad
		}
		var size, nameLen uint32
		if _, err := fmt.Sscanf(string(h[54:62])+" "+string(h[94:102]), "%x %x", &size, &nameLen); err != nil || nameLen == 0 || nameLen > 1<<16 {
			return 0, false, bad
		}
		name := make([]byte, nameLen)
		if _, err := io.ReadFull(cr, name); err != nil {
			return 0, false, bad
		}
		nm := strings.TrimPrefix(string(name[:nameLen-1]), "./")
		skip := -cr.n & 3
		skip += int64(size)
		skip += -(cr.n + skip) & 3
		if _, err := io.CopyN(io.Discard, cr, skip); err != nil {
			return 0, false, bad
		}
		if nm == "TRAILER!!!" {
			return cr.n, hasInit, nil
		}
		hasInit = hasInit || nm == "init"
	}
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// initrdNames: So heißen die Startdateien je nach Distribution.
func initrdNames(v string) []string {
	return []string{"/boot/initrd.img-" + v, "/boot/initramfs-" + v + ".img", "/boot/initrd-" + v, "/boot/initramfs-" + v}
}

// Kernels findet alle Kernel: aus /boot und aus den Ordnern mit Modulen. Die neuesten stehen vorne.
func Kernels(root string) []*Kernel {
	vers := map[string]bool{}
	exists := func(p string) bool {
		f, err := pkgrepo.Rooted(root, p)
		if err != nil {
			return false
		}
		st, err := os.Stat(f)
		return err == nil && (st.IsDir() || st.Size() > 0)
	}
	list := func(dir string, fn func(string)) {
		d, err := pkgrepo.Rooted(root, dir)
		if err != nil {
			return
		}
		es, _ := os.ReadDir(d)
		for _, e := range es {
			fn(e.Name())
		}
	}
	// Bei Arch heißen die Dateien in /boot nach dem Paket, bei Manjaro nach „kernelbase“. Die Version steht nur bei den Modulen.
	named, base := map[string]bool{}, map[string]string{}
	list("/lib/modules", func(n string) {
		for _, f := range []string{"pkgbase", "kernelbase"} {
			b, err := readFile(root, "/lib/modules/"+n+"/"+f)
			if s := strings.TrimSpace(string(b)); err == nil && s != "" && len(s) < 100 && isText(b) && !strings.ContainsAny(s, "/ \n") {
				base[n] = s
			}
		}
		if base[n] != "" {
			named[base[n]] = true
		}
	})
	var dirs []string
	list("/lib/modules", func(n string) { dirs = append(dirs, n) })
	for v, n := range apkKernels(root, dirs) {
		base[v], named[n] = n, true
	}
	list("/boot", func(n string) {
		if v := strings.TrimPrefix(n, "vmlinuz-"); v != n && !named[v] && !strings.HasSuffix(v, ".old") && !strings.Contains(v, "rescue") {
			vers[v] = true
		}
	})
	list("/lib/modules", func(n string) { vers[n] = true })
	var out []*Kernel
	for v := range vers {
		k := &Kernel{Version: v, Modules: "/lib/modules/" + v}
		f := v
		if base[v] != "" {
			f = base[v]
		}
		if exists("/boot/vmlinuz-" + f) {
			k.Image = "/boot/vmlinuz-" + f
		}
		k.name = f
		for _, n := range initrdNames(f) {
			if exists(n) {
				k.Initrd = n
			}
		}
		k.check(root)
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return pkgrepo.CompareDeb(out[i].Version, out[j].Version) > 0 })
	return out
}

func (k *Kernel) check(root string) {
	at := func(p string) string { f, _ := pkgrepo.Rooted(root, p); return f }
	if k.Image == "" {
		k.noImage = true
		k.Faults = append(k.Faults, ui.T("der Kernel fehlt"))
	} else if err := checkImage(at(k.Image)); err != nil {
		k.noImage = true
		k.Faults = append(k.Faults, ui.Tf("der Kernel ist beschädigt: %v", err))
	}
	if k.Initrd == "" {
		k.Faults = append(k.Faults, ui.T("das Startarchiv (initramfs) fehlt"))
	} else if err := checkInitrd(at(k.Initrd)); err != nil {
		k.Faults = append(k.Faults, ui.Tf("das Startarchiv (initramfs) ist beschädigt: %v", err))
	}
	dep, err := os.ReadFile(filepath.Join(at(k.Modules), "modules.dep"))
	if err != nil || len(dep) == 0 {
		k.Faults = append(k.Faults, ui.T("die Treiber (Module) fehlen"))
		return
	}
	missing, total := 0, 0
	for _, l := range strings.Split(string(dep), "\n") {
		if m, _, ok := strings.Cut(l, ":"); ok {
			total++
			if _, err := os.Stat(filepath.Join(at(k.Modules), m)); err != nil {
				missing++
			}
		}
	}
	if missing > 0 || total == 0 {
		k.Faults = append(k.Faults, ui.Tf("%d von %d Treibern (Modulen) fehlen", missing, total))
	}
}
