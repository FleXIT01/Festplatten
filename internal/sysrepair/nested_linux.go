package sysrepair

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/lvm"
)

// Viele Linux-Systeme liegen verschlüsselt (LUKS) oder in einer LVM-Gruppe, oft beides ineinander. Der Kernel stellt sie
// über den Device-Mapper so bereit, wie es das System selbst täte: mit denselben Namen und Kennungen. Nur dann erkennen
// GRUB und das Startarchiv sie wieder.

// ErrLocked: Ein verschlüsselter Teil blieb zu.
var ErrLocked = errors.New("ein verschlüsselter Teil ist noch zu – das Kennwort fehlt")

// Crypt merkt sich, aus welchem LUKS-Bereich ein Teil stammt.
type Crypt struct{ Name, UUID string }

// OpenNested öffnet LUKS und LVM, bis nur noch Dateisysteme übrig sind. ask fragt nach dem Kennwort eines Bereichs; nil
// heißt: zu lassen.
func (vs *Volumes) OpenNested(ask func(v *Volume, try int) []byte, write bool) error {
	for round := 0; round < 4; round++ {
		n := len(*vs)
		for _, v := range append(Volumes(nil), *vs...) {
			if v.opened || !strings.HasPrefix(v.Type, "LUKS") {
				continue
			}
			v.opened = true
			if err := vs.openLUKS(v, ask, write); err != nil && !errors.Is(err, ErrLocked) {
				return err
			}
		}
		if err := vs.openLVM(write); err != nil {
			return err
		}
		if len(*vs) == n {
			return nil
		}
	}
	return nil
}

func (vs *Volumes) openLUKS(v *Volume, ask func(*Volume, int) []byte, write bool) error {
	d, err := disk.Open(v.Dev, disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer d.Close()
	for try := 0; try < 3; try++ {
		pw := ask(v, try)
		if len(pw) == 0 {
			return ErrLocked
		}
		x, err := fde.OpenLUKS(d, 0, pw)
		if errors.Is(err, fde.ErrWrongKey) {
			continue
		}
		if err != nil {
			return err
		}
		table, err := x.DMTable(v.Dev)
		if err != nil {
			return err
		}
		name := "luks-" + v.UUID
		id := "CRYPT-" + x.Kind() + "-" + strings.ReplaceAll(v.UUID, "-", "") + "-" + name
		in, err := vs.mapped(v, name, id, table, write)
		if err == nil && in != nil {
			in.Crypt = &Crypt{Name: name, UUID: v.UUID}
		}
		return err
	}
	return ErrLocked
}

// dmsetup: Ohne laufenden udev-Dienst (Live-Stick) legt es die Gerätedateien selbst an.
func dmsetup(args ...string) *exec.Cmd {
	c := exec.Command("dmsetup", args...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	if _, err := os.Stat("/run/udev/control"); err != nil {
		c.Env = append(c.Env, "DM_DISABLE_UDEV=1")
	}
	return c
}

// mapped legt ein Gerät an und merkt sich, was darin steckt.
func (vs *Volumes) mapped(parent *Volume, name, id, table string, write bool) (*Volume, error) {
	if _, err := os.Stat("/dev/mapper/" + name); err == nil {
		return nil, fmt.Errorf("%s ist schon geöffnet – zuerst schließen", name)
	}
	args := []string{"create", name, "--uuid", id}
	if !write {
		args = append(args, "--readonly")
	}
	c := dmsetup(args...)
	c.Stdin = strings.NewReader(table) // nicht als Argument: Der Schlüssel stünde sonst in der Prozessliste
	if out, err := c.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%s öffnen: %w\n%s", name, err, tail(string(out)))
	}
	v := &Volume{Ident: Ident{Dev: "/dev/mapper/" + name}, Disk: parent.Disk, Part: parent.Part, mapper: name, Crypt: parent.Crypt}
	*vs = append(*vs, v)
	v.Names = []string{"dm-name-" + name, "dm-uuid-" + id}
	d, err := disk.Open(v.Dev, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if fs := fsx.Detect(d, 0); fs != nil {
		v.Type, v.UUID, v.Label = fs.Type, fs.UUID, fs.Label
	}
	return v, nil
}

func (vs *Volumes) openLVM(write bool) error {
	byGroup := map[string][]*Volume{}
	var order []string
	for _, v := range *vs {
		if v.opened || v.Type != "LVM2-PV" {
			continue
		}
		v.opened = true
		d, err := disk.Open(v.Dev, disk.OpenOptions{})
		if err != nil {
			return err
		}
		vg, err := lvm.Open([]disk.Device{d}, []string{v.Dev})
		d.Close()
		if err != nil {
			continue // unbenutzt oder beschädigt; findet sich kein System, sagt das die Meldung danach
		}
		if byGroup[vg.ID] == nil {
			order = append(order, vg.ID)
		}
		byGroup[vg.ID] = append(byGroup[vg.ID], v)
	}
	for _, id := range order {
		if err := vs.openGroup(byGroup[id], write); err != nil {
			return err
		}
	}
	return nil
}

func (vs *Volumes) openGroup(pvs []*Volume, write bool) error {
	var devs []disk.Device
	var names []string
	defer func() {
		for _, d := range devs {
			d.Close()
		}
	}()
	for _, v := range pvs {
		d, err := disk.Open(v.Dev, disk.OpenOptions{})
		if err != nil {
			return err
		}
		devs, names = append(devs, d), append(names, v.Dev)
	}
	vg, err := lvm.Open(devs, names)
	if err != nil {
		return err
	}
	esc := func(s string) string { return strings.ReplaceAll(s, "-", "--") }
	for _, n := range vg.Visible() {
		table, id, err := vg.DMTable(n)
		if err != nil { // Thin, Cache, fehlendes Laufwerk: Der Rest der Gruppe geht trotzdem
			continue
		}
		v, err := vs.mapped(pvs[0], esc(vg.Name)+"-"+esc(n), id, table, write)
		if err != nil {
			return err
		}
		v.Names = append(v.Names, "/dev/"+vg.Name+"/"+n)
	}
	return nil
}

// closeMapped löst alles in umgekehrter Reihenfolge.
func (vs Volumes) closeMapped() error {
	var first error
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		if v.mapper == "" {
			continue
		}
		var err error
		var out []byte
		for try := 0; try < 30; try++ {
			if out, err = dmsetup("remove", v.mapper).CombinedOutput(); err == nil {
				break
			}
			sleepShort()
		}
		if err != nil && first == nil {
			first = fmt.Errorf("%s schließen: %w\n%s", v.mapper, err, tail(string(out)))
		}
		v.mapper = ""
	}
	return first
}

// nameLikeSystem gibt geöffneten Bereichen die Namen aus der crypttab. Danach heißt alles so wie im laufenden System.
func (vs Volumes) nameLikeSystem(crypttab []byte) error {
	for _, e := range parseCrypttab(crypttab) {
		var src *Volume
		for _, v := range vs {
			if m, _ := v.Is(e.source); m && strings.HasPrefix(v.Type, "LUKS") {
				src = v
			}
		}
		if src == nil {
			continue
		}
		old := "luks-" + src.UUID
		if old == e.name {
			continue
		}
		for _, v := range vs {
			if v.mapper != old {
				continue
			}
			if out, err := dmsetup("rename", old, e.name).CombinedOutput(); err != nil {
				return fmt.Errorf("%s: %w\n%s", e.name, err, tail(string(out)))
			}
			v.mapper, v.Dev = e.name, "/dev/mapper/"+e.name
			v.Names = append(v.Names, "dm-name-"+e.name)
		}
		for _, v := range vs {
			if v.Crypt != nil && v.Crypt.UUID == src.UUID {
				v.Crypt = &Crypt{Name: e.name, UUID: src.UUID}
			}
		}
	}
	return nil
}

type crypttabEntry struct{ name, source string }

func parseCrypttab(b []byte) []crypttabEntry {
	var out []crypttabEntry
	if !isText(b) {
		return nil
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0][0] != '#' && path.Base(f[0]) == f[0] {
			out = append(out, crypttabEntry{f[0], f[1]})
		}
	}
	return out
}

// Opened sagt, ob ein LUKS-Bereich offen ist.
func (vs Volumes) Opened(luks *Volume) bool {
	for _, v := range vs {
		if v.Crypt != nil && v.Crypt.UUID == luks.UUID {
			return true
		}
	}
	return false
}

// newCrypttab: Ohne diese Datei öffnet das Startarchiv den verschlüsselten Teil nicht. nil: Es braucht keine.
func (m *Mounted) newCrypttab() []byte {
	out := ""
	seen := map[string]bool{}
	for _, v := range m.Vols {
		if c := v.Crypt; c != nil && v.mapper == c.Name && !seen[c.UUID] {
			seen[c.UUID] = true
			out += c.Name + " UUID=" + c.UUID + " none luks\n"
		}
	}
	if out == "" {
		return nil
	}
	return []byte("# Von fpt neu angelegt, weil die alte Datei fehlte oder zerstört war.\n" + out)
}
