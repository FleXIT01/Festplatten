package app

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Eine Mapdatei darf nur zu dem Abbild passen, für das sie geschrieben wurde. Wird das Abbild verschoben
// (oder gelöscht) und die Map bleibt liegen, darf ein neuer Lauf nicht „vollständig gerettet“ melden,
// während das neu angelegte Abbild nur Nullen enthält.
func TestRescueMapBoundToTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	data := make([]byte, 4<<20)
	rand.Read(data)
	os.WriteFile(src, data, 0o644)
	dst := filepath.Join(dir, "ziel.img")
	if code, out := runFpt(t, "rescue", src, dst); code != 0 {
		t.Fatalf("erste Rettung: %s", out)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("erste Rettung nicht bitgleich")
	}
	// Abbild woandershin verschieben, Map bleibt liegen
	if err := os.Rename(dst, filepath.Join(dir, "verschoben.img")); err != nil {
		t.Fatal(err)
	}
	code, out := runFpt(t, "rescue", src, dst)
	got, _ := os.ReadFile(dst)
	if code == 0 && !bytes.Equal(got, data) {
		t.Fatalf("Rettung meldet Erfolg, obwohl das neue Abbild nicht die Quelldaten enthält:\n%s", out)
	}
	if code != 0 && !strings.Contains(out, "Mapdatei") {
		t.Fatalf("Abbruch ohne verständlichen Grund:\n%s", out)
	}
}

// Fremde Map (GNU ddrescue, ohne fpt-Zuordnung) nur mit --accept-map; normales Fortsetzen geht weiter.
func TestRescueForeignMapNeedsAccept(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	data := make([]byte, 1<<20)
	rand.Read(data)
	os.WriteFile(src, data, 0o644)
	dst := filepath.Join(dir, "ziel.img")
	os.WriteFile(dst, data, 0o644) // Ziel existiert schon (z. B. mit ddrescue erstellt)
	ddmap := "# Mapfile. Created by GNU ddrescue version 1.27\n0x00000000     +               1\n0x00000000  0x00100000  +\n"
	os.WriteFile(dst+".map", []byte(ddmap), 0o644)
	if code, out := runFpt(t, "rescue", src, dst); code == 0 || !strings.Contains(out, "--accept-map") {
		t.Fatalf("fremde Map ohne Rückfrage übernommen:\n%s", out)
	}
	if code, out := runFpt(t, "rescue", src, dst, "--accept-map"); code != 0 {
		t.Fatalf("mit --accept-map abgelehnt:\n%s", out)
	}
	// jetzt trägt die Map die Zuordnung – derselbe Befehl ohne Zusatz läuft wieder
	if code, out := runFpt(t, "rescue", src, dst); code != 0 {
		t.Fatalf("Fortsetzen mit eigener Map abgelehnt:\n%s", out)
	}
	if code, _ := runFpt(t, "rescue", src, src); code == 0 {
		t.Fatal("Quelle = Ziel wurde angenommen")
	}
}

// Nachprüfung: Ziel an Ort und Stelle gekürzt oder mit Fremddaten überschrieben (gleiche Datei, gleiche
// Zuordnung) – die Map darf dann nicht „vollständig gerettet“ bestätigen.
func TestRescueTargetTruncatedInPlace(t *testing.T) {
	for _, tc := range [][2]string{{"zufall", "gekürzt"}, {"zufall", "genullt"}, {"dünn", "gekürzt"}, {"dünn", "genullt"}} {
		kind, damage := tc[0], tc[1]
		dir := t.TempDir()
		src := filepath.Join(dir, "quelle.img")
		data := make([]byte, 4<<20)
		if kind == "zufall" {
			rand.Read(data)
		} else {
			// überwiegend Nullbytes, Nutzdaten nur an drei kleinen Stellen – Stichproben aus der Quelle
			// treffen dann fast sicher Nullbereiche (so in der zweiten Prüfung nachgestellt)
			for _, off := range []int{123 << 12, 517 << 12, 901 << 12} {
				rand.Read(data[off : off+4096])
			}
		}
		os.WriteFile(src, data, 0o644)
		dst := filepath.Join(dir, "ziel.img")
		if code, out := runFpt(t, "rescue", src, dst); code != 0 {
			t.Fatalf("erste Rettung: %s", out)
		}
		switch damage {
		case "gekürzt":
			os.Truncate(dst, 0)
		case "genullt":
			f, _ := os.OpenFile(dst, os.O_WRONLY, 0)
			f.WriteAt(make([]byte, len(data)), 0)
			f.Close()
		}
		code, out := runFpt(t, "rescue", src, dst)
		got, _ := os.ReadFile(dst)
		if code == 0 && !bytes.Equal(got, data) {
			t.Fatalf("Ziel %s (%s): Rettung meldet Erfolg, Abbild stimmt aber nicht:\n%s", damage, kind, out)
		}
	}
}

// Ältere Map ohne Zeugenstellen, Ziel am selben Ort auf 0 Byte gekürzt: Jeder Fortsetzungsversuch muss
// ablehnen – auch der zweite. Vorher vergrößerte der erste (abgelehnte) Versuch das Ziel schon wieder auf
// volle Größe, und der zweite meldete „Vollständig gerettet“ (so in der dritten Prüfung nachgestellt).
func TestRescueOldMapTruncatedTargetRepeated(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "quelle.img")
	data := make([]byte, 4<<20) // überwiegend Nullbytes – Stichproben aus der Quelle treffen fast nur Nullen
	for _, off := range []int{123 << 12, 517 << 12, 901 << 12} {
		rand.Read(data[off : off+4096])
	}
	os.WriteFile(src, data, 0o644)
	dst := filepath.Join(dir, "ziel.img")
	if code, out := runFpt(t, "rescue", src, dst); code != 0 {
		t.Fatalf("erste Rettung: %s", out)
	}
	// Map wie von einer älteren fpt-Version: ohne Zeugenzeile
	mp := dst + ".map"
	b, _ := os.ReadFile(mp)
	var keep []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(l, "# fpt-zeugen:") {
			keep = append(keep, l)
		}
	}
	os.WriteFile(mp, []byte(strings.Join(keep, "\n")), 0o644)
	os.Truncate(dst, 0)
	for try := 1; try <= 2; try++ {
		code, out := runFpt(t, "rescue", src, dst)
		got, _ := os.ReadFile(dst)
		if code == 0 && !bytes.Equal(got, data) {
			t.Fatalf("Versuch %d: Rettung meldet Erfolg, Abbild stimmt aber nicht:\n%s", try, out)
		}
		if st, _ := os.Stat(dst); st.Size() != 0 {
			t.Fatalf("Versuch %d: abgelehnter Versuch hat das Ziel verändert (jetzt %d Byte)", try, st.Size())
		}
	}
}
