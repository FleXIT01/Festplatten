package app

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
)

// Jeder lange Befehl muss sich anhalten lassen: kein Erfolg gemeldet, keine halbe Datei unter dem
// richtigen Namen oder als Rest. keep nennt, was bleiben darf (Zwischenstand zum Fortsetzen).
func TestStopLeavesNothingHalf(t *testing.T) {
	t.Setenv("FPT_KEY", "Ein langes Kennwort 1")
	src := randomFile(t, "quelle.img", 48<<20)
	ready := t.TempDir()
	in := func(n string) string { return filepath.Join(ready, n) }
	for _, args := range [][]string{
		{"image", "create", src, in("a.img.gz"), "--yes"}, {"image", "create", src, in("a.E01"), "--yes"},
		{"image", "create", src, in("a.vhd"), "--yes"}, {"image", "create", src, in("a.img"), "--yes"},
		{"image", "create", src, in("a.luks"), "--yes"}, {"backup", "init", in("b")}, {"backup", "run", src, in("b"), "--all"},
	} {
		if code, out := runFpt(t, args...); code != 0 {
			t.Fatalf("%v: %d\n%s", args, code, out)
		}
	}
	defer atomic.StoreInt32(&Stop, 0)
	for _, c := range []struct {
		args []string
		keep []string
	}{
		{args: []string{"image", "create", src, "OUT/x.img", "--yes"}},
		{args: []string{"image", "create", src, "OUT/x.img.gz", "--yes"}},
		{args: []string{"image", "create", src, "OUT/x.E01", "--yes"}},
		{args: []string{"image", "create", src, "OUT/x.vhd", "--yes"}},
		{args: []string{"image", "create", src, "OUT/x.vhd", "--fixed", "--yes"}},
		{args: []string{"image", "create", src, "OUT/x.luks", "--yes"}},
		{args: []string{"image", "verify", in("a.img")}},
		{args: []string{"image", "verify", in("a.img.gz")}},
		{args: []string{"image", "verify", in("a.E01")}},
		{args: []string{"image", "verify", in("a.vhd")}},
		{args: []string{"image", "restore", in("a.img.gz"), "OUT/z.img", "--yes"}, keep: []string{"z.img"}},
		{args: []string{"backup", "check", in("b"), "--full"}},
		{args: []string{"search", src, "KommtNichtVor"}},
		{args: []string{"surface", src}},
		{args: []string{"datamap", src}},
		{args: []string{"findkey", src}},
		{args: []string{"thumbs", src, "OUT/v"}, keep: []string{"v"}},
		{args: []string{"shred", src, "--method", "zero", "--no-cert"}},
		{args: []string{"vault", "create", "OUT/t.luks", ready}},
		{args: []string{"undelete", src}},
		{args: []string{"photos", "dups", ready}},
		{args: []string{"photos", "sort", ready, "OUT"}},
		{args: []string{"crack", in("a.luks"), "--mask", "?d?d?d"}},
	} {
		dir := t.TempDir()
		for i := range c.args {
			c.args[i] = strings.Replace(c.args[i], "OUT", filepath.ToSlash(dir), 1)
		}
		name := strings.Join(c.args[:2], " ") + " " + filepath.Base(c.args[len(c.args)-2])
		atomic.StoreInt32(&Stop, 1)
		code, out := runFpt(t, c.args...)
		atomic.StoreInt32(&Stop, 0)
		if code == 0 || strings.Contains(out, "✔") {
			t.Errorf("%s: angehalten, aber Code %d\n%s", name, code, out)
		}
		var left []string
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			left = append(left, e.Name())
		}
		if _, err := os.Stat(src); err != nil {
			t.Fatalf("%s: Quelle weg", name)
		}
		sort.Strings(left)
		if strings.Join(left, " ") != strings.Join(c.keep, " ") {
			t.Errorf("%s: übrig %v, erlaubt %v", name, left, c.keep)
		}
	}
}
