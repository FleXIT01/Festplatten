package dbrec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Mit echter SQLite-DB (sqlite3 oder python3), sonst übersprungen.
func makeDB(t *testing.T, path string) bool {
	t.Helper()
	return makeDBFile(path)
}

func makeDBFile(path string) bool {
	sql := "create table kunden(id integer primary key, name text, betrag real);" +
		"insert into kunden(name,betrag) values('Müller',12.5),('Meier-GmbH',99.9),('X',0.0);"
	if _, err := exec.LookPath("sqlite3"); err == nil {
		cmd := exec.Command("sqlite3", path)
		cmd.Stdin = strings.NewReader(sql)
		if cmd.Run() == nil {
			return true
		}
	}
	if _, err := exec.LookPath("python3"); err == nil {
		py := "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.executescript(sys.argv[2]); c.commit()"
		if exec.Command("python3", "-I", "-c", py, path, sql).Run() == nil {
			return true
		}
	}
	return false
}

func TestRecoverSQLite(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "k.db")
	if !makeDB(t, db) {
		t.Skip("weder sqlite3 noch python3 verfügbar")
	}
	res, err := RecoverSQLite(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	var all string
	for _, r := range res.Rows {
		all += strings.Join(r.Values, "|") + "\n"
	}
	for _, want := range []string{"Müller", "12.5", "Meier-GmbH", "99.9"} {
		if !strings.Contains(all, want) {
			t.Fatalf("%q nicht gerettet:\n%s", want, all)
		}
	}
	if res.Tables["kunden"] == 0 {
		t.Fatalf("Tabelle kunden nicht erkannt: %v", res.Tables)
	}
}

// Auch bei überschriebenem Dateikopf (Schema zerstört) sollen Datenseiten lesbar bleiben.
func TestRecoverSQLiteDamaged(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "k.db")
	if !makeDB(t, db) {
		t.Skip("keine SQLite-Erzeugung möglich")
	}
	b, _ := os.ReadFile(db)
	// Datenseite (Seite 2) bleibt; Seite 1 (Schema) teilweise zerstören, Signatur erhalten
	ps := int(b[16])<<8 | int(b[17])
	if ps == 1 {
		ps = 65536
	}
	for i := 200; i < ps && i < len(b); i++ {
		b[i] = 0
	}
	os.WriteFile(db, b, 0o644)
	res, err := RecoverSQLite(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	var all string
	for _, r := range res.Rows {
		all += strings.Join(r.Values, "|")
	}
	if !strings.Contains(all, "Müller") {
		t.Fatalf("Datenseite nach Schaden nicht gerettet:\n%s", all)
	}
}
