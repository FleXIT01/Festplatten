package hashset

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHashset(t *testing.T) {
	dir := t.TempDir()
	known := []byte("C:\\Windows\\notepad.exe – bekannte Systemdatei")
	other := []byte("Urlaubsfoto")
	s1 := sha1.Sum(known)
	m5 := md5.Sum([]byte("etwas anderes"))
	s256 := sha256.Sum256([]byte("noch etwas"))
	// NSRL RDS v2 (CSV) + sha256sum-Format + Kommentar gemischt
	nsrl := `"SHA-1","MD5","CRC32","FileName","FileSize","ProductCode","OpSystemCode","SpecialCode"` + "\n" +
		`"` + strings.ToUpper(hex.EncodeToString(s1[:])) + `","` + strings.ToUpper(hex.EncodeToString(m5[:])) + `","ABCD1234","notepad.exe",123,1,"WIN",""` + "\n"
	other256 := hex.EncodeToString(s256[:]) + "  datei.bin\n# Kommentar\n"
	p1, p2 := filepath.Join(dir, "NSRLFile.txt"), filepath.Join(dir, "liste.sha256")
	os.WriteFile(p1, []byte(nsrl), 0o644)
	os.WriteFile(p2, []byte(other256), 0o644)
	s, err := Load(p1 + "," + p2)
	if err != nil {
		t.Fatal(err)
	}
	if s.Len() != 3 {
		t.Fatalf("%d Hashwerte geladen, erwartet 3", s.Len())
	}
	if ok, _ := s.Match(strings.NewReader(string(known))); !ok {
		t.Fatal("bekannte Datei (SHA-1 aus NSRL) nicht erkannt")
	}
	if ok, _ := s.Match(strings.NewReader("noch etwas")); !ok {
		t.Fatal("SHA-256 nicht erkannt")
	}
	if ok, _ := s.Match(strings.NewReader(string(other))); ok {
		t.Fatal("unbekannte Datei als bekannt gemeldet")
	}
	if _, err := Load(filepath.Join(dir, "gibtsnicht")); err == nil {
		t.Fatal("fehlende Datei nicht gemeldet")
	}
}
