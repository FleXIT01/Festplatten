package sysrepair

import (
	"os"
	"regexp"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// themeLine: Zeilen der GRUB-Einstellungen, die eine Datei fürs Aussehen nennen.
var themeLine = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(GRUB_(?:FONT|THEME|BACKGROUND))=["']?(/[^"'\s#;]+)["']?.*$`)

// withoutLostTheme setzt Zeilen außer Kraft, deren Datei fehlt. Der Doppelpunkt ist ein leerer Befehl, damit die Datei
// auch dann gültig bleibt, wenn die Zeile allein in einer Bedingung steht.
func withoutLostTheme(b string, exists func(p string) bool) (out string, lost []string) {
	out = themeLine.ReplaceAllStringFunc(b, func(l string) string {
		p := themeLine.FindStringSubmatch(l)[2]
		if exists(p) {
			return l
		}
		lost = append(lost, p)
		return ": # " + strings.TrimSpace(l)
	})
	return out, lost
}

// dropLostTheme: Fehlt Schrift oder Hintergrund des Startmenüs, bricht grub-mkconfig ganz ab. Der Rechner soll deshalb
// nicht liegen bleiben, das Menü kommt dann ohne Design.
func (d *repair) dropLostTheme() (changed bool, err error) {
	exists := func(p string) bool {
		full, err := pkgrepo.Rooted(d.root, p)
		if err == nil {
			_, err = os.Stat(full)
		}
		return !os.IsNotExist(err)
	}
	for _, f := range append(glob(d.root, "/etc/default/grub.d", "*.cfg"), "/etc/default/grub") {
		b, err := readFile(d.root, f)
		if err != nil || !isText(b) {
			continue
		}
		s, lost := withoutLostTheme(string(b), exists)
		if len(lost) == 0 {
			continue
		}
		full, err := pkgrepo.Rooted(d.root, f)
		if err != nil {
			return changed, err
		}
		st, err := os.Stat(full)
		if err != nil {
			return changed, err
		}
		d.log("Dem Design des Startmenüs fehlt %s. Das Menü kommt ohne dieses Design.", strings.Join(lost, ", "))
		if err := d.txn.WriteFile(f, strings.NewReader(s), func(tmp string) error {
			if o, ok := st.Sys().(*syscall.Stat_t); ok {
				if err := os.Lchown(tmp, int(o.Uid), int(o.Gid)); err != nil {
					return err
				}
			}
			return os.Chmod(tmp, st.Mode().Perm())
		}); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}
