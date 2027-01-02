package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

func guiRescueArgs(c *command, args []string) ([]string, *rescueCLIOptions, error) {
	fs, config := rescueFlags(c)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var commandArgs []string
	for i := 1; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--lang", "--fall":
			if i+1 < len(args) {
				i++
				continue
			}
		case "--quiet", "--yes", "-y", "--ja", "--no-color":
			continue
		}
		if !strings.HasPrefix(arg, "--lang=") && !strings.HasPrefix(arg, "-psn_") {
			commandArgs = append(commandArgs, arg)
		}
	}
	pos, err := parse(fs, commandArgs)
	return pos, config, err
}

// Für die Schreibziele der Assistenten genügen Positionsargumente und
// Optionen mit Wert. Rescue verwendet denselben Parser wie der Kindprozess.
const guiValueFlags = "arch asset assets bin-dir block bodyfile case cert-dir cipher count customer description dir duration evidence examiner fall files filesize filter format fs fs-label interval iso key-dir keyfile known label lang level limit member method min-size mode name notes offset operator org out part passes password pubkey range report sector-size segment-size select settle signatures size split-size start table timeline timeline-html token type types verify write"

func guiTargetArgs(command string, args []string) ([]string, map[string]string) {
	var pos []string
	opts := make(map[string]string)
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" || isNumber(a) {
			pos = append(pos, a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !hasValue {
			value = "true"
			takesValue := strings.Contains(" "+guiValueFlags+" ", " "+name+" ")
			// clone, image restore und shred haben boolesche Verifikation.
			if name == "verify" && command != "wipe" {
				takesValue = false
			}
			if takesValue && i+1 < len(args) {
				i++
				value = args[i]
			}
		}
		opts[name] = value
	}
	return pos, opts
}

func guiWritePaths(c *command, args []string) []string {
	if c.name == "rescue" {
		return rescueWritePaths(c, args)
	}
	pos, opts := guiTargetArgs(c.name, args)
	if len(pos) == 0 {
		return nil
	}
	flag := func(name string) bool {
		value, _ := strconv.ParseBool(opts[name])
		return value
	}
	at := func(i int) []string {
		if i >= len(pos) {
			return nil
		}
		return []string{pos[i]}
	}
	switch c.name {
	case "sysrepair", "bootrepair":
		return repairWritePaths(c.name, pos, flag)
	case "wipe":
		if !flag("plan") && !flag("list-methods") {
			return pos
		}
	case "clean", "encrypt", "wipe-free", "shred":
		return pos
	case "clone", "decrypt", "carve", "photos":
		return at(1)
	case "image":
		switch pos[0] {
		case "create", "erstellen", "restore", "wiederherstellen":
			paths := at(2)
			if flag("write-block") && len(pos) > 1 {
				paths = append(paths, pos[1])
			}
			return paths
		}
	case "backup":
		switch pos[0] {
		case "restore", "zurueck", "zurück", "export", "create", "erstellen":
			return at(2)
		}
	case "part":
		return partWritePaths(pos, opts["write"] != "", flag("dry-run"))
	case "usb":
		switch pos[0] {
		case "write", "windows", "schreiben", "linux":
			return at(2)
		case "multiboot", "kit", "live", "reset", "normal", "format", "update", "aktualisieren":
			return at(1)
		}
	case "sanitize":
		if !flag("info") {
			return at(0)
		}
	case "surface":
		if mode := opts["mode"]; mode != "" && mode != "read" {
			return at(0)
		}
	case "hwtest":
		if flag("destructive") {
			return append(at(0), opts["out"])
		}
	case "hpa":
		if flag("remove") {
			return at(0)
		}
	case "writeblock":
		if !flag("status") {
			return at(0)
		}
	case "crypto-erase":
		path, _, _ := strings.Cut(pos[0], "#")
		return []string{path}
	case "password":
		switch pos[0] {
		case "backup":
			return at(2)
		case "info":
			return nil
		}
		if len(pos) > 1 {
			path, _, _ := strings.Cut(pos[1], "#")
			return []string{path}
		}
	case "fakecheck", "opal", "hex":
		return at(0)
	case "undelete":
		return []string{opts["out"], opts["bodyfile"], opts["timeline"], opts["timeline-html"]}
	case "unlock":
		if flag("remove") {
			return append(at(0), opts["out"], opts["files"])
		}
		return []string{opts["out"], opts["files"]}
	case "repair", "dbrecover", "cert":
		return []string{opts["out"]}
	}
	return nil
}

// Reparaturen am System und am Windows-Start schreiben nur mit --apply (sysrepair auch mit --undo).
func repairWritePaths(cmd string, pos []string, flag func(string) bool) []string {
	switch {
	case cmd == "sysrepair" && (flag("apply") || flag("undo")):
		return pos
	case cmd == "bootrepair" && flag("apply"):
		return pos[:1]
	}
	return nil
}

func rescueWritePaths(c *command, args []string) []string {
	pos, config, err := guiRescueArgs(c, args)
	if err != nil || len(pos) < 2 || config.planOnly {
		return nil
	}
	target, mapFile := disk.ResolvePath(pos[1]), config.mapf
	if mapFile == "" {
		mapFile = rescueMapPath(target, disk.IsDeviceTarget(target))
	}
	paths := []string{target, mapFile}
	if config.wblock {
		paths = append(paths, pos[0])
	}
	return paths
}

func partWritePaths(pos []string, write, dryRun bool) []string {
	at := func(i int) []string {
		if i >= len(pos) {
			return nil
		}
		return []string{pos[i]}
	}
	switch pos[0] {
	case "show", "anzeigen", "types":
	case "backup", "sichern":
		return at(2)
	case "scan", "suchen":
		if write {
			return at(1)
		}
	case "convert":
		if !dryRun {
			return at(1)
		}
	default:
		return at(1)
	}
	return nil
}

type guiWriteTarget struct {
	path  string
	info  os.FileInfo
	drive string
}

func identifyGUIWriteTarget(path string, drives []disk.Info) guiWriteTarget {
	// Partitionsangaben aus Kommandos wie crypto-erase und Gerätealiase
	// reservieren dasselbe physische Laufwerk.
	resolved := disk.ResolvePath(path)
	if stem, _, ok := strings.Cut(resolved, "#"); ok && disk.IsDeviceTarget(stem) {
		resolved = stem
	}
	info, _ := os.Stat(resolved)
	p := resolveGUIWritePath(absolutePath(resolved))
	var physical string
	for _, d := range drives {
		if guiPathsEqual(p, d.Path) || guiPathsEqual(p, d.RawPath) {
			physical = d.Path
			break
		}
		for _, part := range d.Partitions {
			if guiPathsEqual(p, part.Path) || guiPathsEqual(p, "/dev/r"+strings.TrimPrefix(part.Path, "/dev/")) {
				physical = d.Path
				break
			}
			for _, mount := range part.Mountpoints {
				if len(mount) == 2 && mount[1] == ':' && strings.EqualFold(p, `\\.\`+mount) {
					physical = d.Path
					break
				}
			}
		}
		if physical != "" {
			break
		}
	}
	return guiWriteTarget{path: p, info: info, drive: physical}
}

func guiPathsEqual(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// Auch eine Verknüpfung auf eine erst noch anzulegende Datei bezeichnet
// dasselbe Ziel wie der spätere Dateiname.
func resolveGUIWritePath(path string) string {
	for links := 0; links < 40; links++ {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return real
		}
		link, err := os.Readlink(path)
		if err != nil {
			dir := filepath.Dir(path)
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				return filepath.Join(real, filepath.Base(path))
			}
			return filepath.Clean(path)
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(path), link)
		}
		path = link
	}
	return path
}

type guiWriteReservation struct {
	title   string
	targets []guiWriteTarget
}

func (s *guiServer) reserveWriteTargets(id, title string, paths []string) (func(), error) {
	var targets []guiWriteTarget
	var drives []disk.Info
	for _, path := range paths {
		if disk.IsDeviceTarget(path) {
			drives, _ = disk.List()
			break
		}
	}
	for _, path := range paths {
		if path != "" {
			targets = append(targets, identifyGUIWriteTarget(path, drives))
		}
	}
	if len(targets) == 0 {
		return func() {}, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	for _, reservation := range s.writers {
		for _, target := range targets {
			for _, held := range reservation.targets {
				if target.conflicts(held) {
					return nil, fmt.Errorf("Schreibziel %s wird bereits von Auftrag „%s“ verwendet", target.path, reservation.title)
				}
			}
		}
	}
	if s.writers == nil {
		s.writers = make(map[string]guiWriteReservation)
	}
	s.writers[id] = guiWriteReservation{title: title, targets: targets}
	return func() {
		s.writeMu.Lock()
		delete(s.writers, id)
		s.writeMu.Unlock()
	}, nil
}

func (target guiWriteTarget) conflicts(held guiWriteTarget) bool {
	if guiPathsEqual(target.path, held.path) || target.drive != "" && target.drive == held.drive {
		return true
	}
	if target.info == nil {
		return false
	}
	current, _ := os.Stat(held.path) // Ziel kann erst nach der Reservierung angelegt worden sein.
	return held.info != nil && os.SameFile(target.info, held.info) || current != nil && os.SameFile(target.info, current)
}
