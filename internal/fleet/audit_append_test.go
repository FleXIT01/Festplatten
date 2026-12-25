package fleet

import (
	"os"
	"path/filepath"
	"testing"
)

// Nach einem Absturz mitten im Schreiben geht das Protokoll unter der halben Zeile weiter, statt sie zu verlängern.
func TestAuditAfterCrash(t *testing.T) {
	dir := t.TempDir()
	add := func(a string) {
		t.Helper()
		if err := AppendAudit(dir, "x", a, "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	add("eins")
	add("zwei")
	p := filepath.Join(dir, auditFile)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"nr":3,"halb`)
	f.Close()
	add("drei")
	add("vier")
	c, err := VerifyAudit(dir)
	if err != nil || len(c.Entries) != 4 || c.Entries[2].Prev != c.Entries[1].Hash || c.Entries[3].Prev != c.Entries[2].Hash {
		t.Fatalf("%v %+v", err, c)
	}
	if len(c.Problems) == 0 {
		t.Error("halbe Zeile nicht gemeldet")
	}
}

// Ist das Protokoll nicht lesbar, darf keine neue Kette beginnen.
func TestAuditUnreadable(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, auditFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if AppendAudit(dir, "x", "eins", "", "", "") == nil {
		t.Error("kein Fehler gemeldet")
	}
}
