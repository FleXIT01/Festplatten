package dbrec

import (
	"os"
	"path/filepath"
	"testing"
)

// FuzzSQLite: gerettete Datenbanken sind per Definition kaputt oder fremd – der Seiten-Parser
// darf bei keiner Eingabe abstürzen oder endlos laufen.
func FuzzSQLite(f *testing.F) {
	dir := f.TempDir()
	db := filepath.Join(dir, "seed.db")
	if makeDBFile(db) {
		if b, err := os.ReadFile(db); err == nil {
			f.Add(b)
			// beschädigte Varianten: Blattseite mit kaputten Zellzeigern
			if len(b) > 4096+20 {
				c := append([]byte(nil), b...)
				for i := 4096 + 8; i < 4096+20; i++ {
					c[i] = 0xff
				}
				f.Add(c)
			}
		}
	}
	hdr := make([]byte, 1024)
	copy(hdr, "SQLite format 3\x00")
	hdr[16], hdr[17] = 2, 0 // 512 Byte
	hdr[512] = 0x0d         // Tabellen-Blattseite
	hdr[512+3], hdr[512+4] = 0xff, 0xff
	f.Add(hdr)
	f.Fuzz(func(t *testing.T, b []byte) {
		res, err := recoverSQLite(b, 10000)
		if err == nil && res == nil {
			t.Fatal("kein Ergebnis ohne Fehler")
		}
	})
}
