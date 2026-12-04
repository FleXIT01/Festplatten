package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/rescue"
)

func TestRescuePlanKeepsSourceTargetAndMapUnchanged(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	dst := filepath.Join(dir, "ziel.img")
	mapFile := dst + ".map"
	data := bytes.Repeat([]byte{0x42}, 64<<10)
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}

	out := mustOK(t, "rescue", "--plan", "--write-block", src, dst)
	if !strings.Contains(out, "Neuer Rettungsvorgang") || !strings.Contains(out, "Benötigte Zielkapazität") {
		t.Fatal(out)
	}
	for _, path := range []string{dst, mapFile} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("Vorschau hat %s angelegt: %v", path, err)
		}
	}

	mustOK(t, "rescue", src, dst)
	before, err := os.ReadFile(mapFile)
	if err != nil {
		t.Fatal(err)
	}
	out = mustOK(t, "rescue", src, dst, "--plan")
	if !strings.Contains(out, "Fortsetzung möglich") {
		t.Fatal(out)
	}
	if err := os.Truncate(dst, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := makeRescuePlan(src, dst, mapFile, false, false); !errors.Is(err, rescue.ErrMapMismatch) {
		t.Fatalf("gekürztes Ziel akzeptiert: %v", err)
	}
	if info, err := os.Stat(dst); err != nil || info.Size() != 0 {
		t.Fatalf("Zieldatei wurde verändert: %v, %v", info, err)
	}
	if after, err := os.ReadFile(mapFile); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("Mapdatei wurde verändert: %v", err)
	}
	if after, err := os.ReadFile(src); err != nil || !bytes.Equal(data, after) {
		t.Fatalf("Quelle wurde verändert: %v", err)
	}
}

func TestRescueResumeOnlyRequiresOriginalTargetAndMap(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	dst := filepath.Join(dir, "ziel.img")
	mapFile := filepath.Join(dir, "stand.map")
	data := bytes.Repeat([]byte{0x42}, 64<<10)
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "rescue", src, dst, "--map", mapFile)
	args := []string{"rescue", src, dst, "--map", mapFile, "--resume-only"}
	mustOK(t, append(args, "--plan")...)
	mustOK(t, args...)

	mapData, err := os.ReadFile(mapFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(mapFile); err != nil {
		t.Fatal(err)
	}
	for _, invocation := range [][]string{append(args, "--plan"), args} {
		if code, out := runFpt(t, invocation...); code == 0 || !strings.Contains(out, "Mapdatei zum Fortsetzen fehlt") {
			t.Fatalf("fehlende Mapdatei akzeptiert: %d %s", code, out)
		}
	}
	if after, err := os.ReadFile(dst); err != nil || !bytes.Equal(data, after) {
		t.Fatalf("Zieldatei wurde verändert: %v", err)
	}
	if err := os.WriteFile(mapFile, mapData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	for _, invocation := range [][]string{append(args, "--plan"), args} {
		if code, out := runFpt(t, invocation...); code == 0 {
			t.Fatalf("fehlende Zieldatei akzeptiert: %s", out)
		}
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("Fortsetzen hat das Ziel angelegt: %v", err)
	}
}

func TestRescueRejectsMapTemporaryPathAsTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	mapFile := filepath.Join(dir, "stand.map")
	dst := mapFile + ".tmp"
	args := []string{"rescue", src, dst, "--map=" + mapFile}
	for _, invocation := range [][]string{append(args, "--plan"), args} {
		if code, out := runFpt(t, invocation...); code == 0 || !strings.Contains(out, "Die temporäre Mapdatei") {
			t.Fatalf("Kollision mit temporärer Mapdatei: %d %s", code, out)
		}
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("Zieldatei wurde angelegt: %v", err)
	}
}
