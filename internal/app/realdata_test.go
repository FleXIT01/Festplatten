package app

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/vdisk"
)

// Echtdaten-Test gegen Digital Corpora (NPS 2009): Images echter Datenträger mit Musterlösung (DFXML von
// fiwalk/TSK). Läuft nur, wenn FPT_REALDATA auf den Ordner von scripts/realdata.sh zeigt.

type dfxmlFile struct {
	Name   string `xml:"filename"`
	Size   int64  `xml:"filesize"`
	MD5    string `xml:"md5"`
	Digest []struct {
		Type string `xml:"type,attr"`
		V    string `xml:",chardata"`
	} `xml:"hashdigest"`
	Alloc  string `xml:"alloc"`
	Reason string `xml:"reference>reason"`
}

func readDFXML(t *testing.T, path string) []dfxmlFile {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("Musterlösung fehlt: %v", err)
	}
	// Die NPS-Dateien sind ISO-8859-1 und nutzen das Präfix dc: ohne Namensraum – für den Go-Parser glätten.
	s := regexp.MustCompile(`(?s)<!DOCTYPE.*?\]>`).ReplaceAllString(string(b), "")
	s = strings.Replace(s, "encoding='ISO-8859-1'", "", 1)
	s = strings.ReplaceAll(s, "dc:", "dc_")
	var out []dfxmlFile
	dec := xml.NewDecoder(strings.NewReader(s))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "fileobject" {
			var f dfxmlFile
			if dec.DecodeElement(&f, &se) == nil {
				for _, d := range f.Digest {
					if strings.EqualFold(d.Type, "md5") {
						f.MD5 = d.V
					}
				}
				out = append(out, f)
			}
		}
	}
	return out
}

func realFiles(t *testing.T, img string) map[string]*fsx.FileEntry {
	d, ok, err := vdisk.Open(img)
	if err == nil && !ok { // kein Containerformat – Rohabbild
		d, err = disk.Open(img, disk.OpenOptions{})
	}
	if err != nil {
		t.Fatalf("%s: %v", img, err)
	}
	t.Cleanup(func() { d.Close() })
	r := disk.NewAlignedReader(d)
	var l fsx.Lister
	for _, off := range []int64{0, 26112, 512 * 63, 512 * 2048} {
		if l, err = fsx.OpenAny(r, off); err == nil {
			break
		}
	}
	if l == nil {
		t.Fatalf("%s: kein Dateisystem erkannt", img)
	}
	files, err := l.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]*fsx.FileEntry{}
	for _, f := range files {
		if !f.Dir {
			m[strings.ToLower(strings.TrimPrefix(f.Path, "/"))] = f
		}
	}
	return m
}

func fileMD5(t *testing.T, f *fsx.FileEntry) string {
	dst := filepath.Join(t.TempDir(), "f")
	if err := f.RecoverTo(dst); err != nil {
		t.Fatalf("%s: %v", f.Path, err)
	}
	b, _ := os.ReadFile(dst)
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

func TestRealData(t *testing.T) {
	dir := os.Getenv("FPT_REALDATA")
	if dir == "" {
		t.Skip("FPT_REALDATA nicht gesetzt (scripts/realdata.sh)")
	}
	// NTFS mit unkomprimierten, NTFS-komprimierten (LZNT1), EFS-verschlüsselten und stark fragmentierten Dateien.
	t.Run("NTFS", func(t *testing.T) {
		got := realFiles(t, filepath.Join(dir, "nps-2009-ntfs1/ntfs1-gen2.E01"))
		n := 0
		for _, w := range readDFXML(t, filepath.Join(dir, "nps-2009-ntfs1/ntfs1-gen2.xml")) {
			if w.MD5 == "" || strings.HasPrefix(w.Name, "$") || strings.Contains(w.Name, "/$") {
				continue
			}
			f := got[strings.ToLower(w.Name)]
			if f == nil {
				t.Errorf("fehlt: %s", w.Name)
				continue
			}
			if f.Size != w.Size {
				t.Errorf("%s: Größe %d, soll %d", w.Name, f.Size, w.Size)
			} else if h := fileMD5(t, f); h != strings.ToLower(w.MD5) {
				t.Errorf("%s: MD5 %s, soll %s", w.Name, h, w.MD5)
			}
			n++
		}
		if n < 19 {
			t.Fatalf("nur %d Dateien verglichen", n)
		}
		t.Logf("%d Dateien bitgenau (darunter komprimierte und eine 21-MB-Datei mit Attributliste)", n)
	})
	// FAT einer echten Kamerakarte: vorhandene Fotos bitgenau, gelöschte, deren Cluster überschrieben sind,
	// dürfen nicht als „gut“ gelten.
	t.Run("FAT-Kamera", func(t *testing.T) {
		got := realFiles(t, filepath.Join(dir, "nps-2009-canon2/nps-2009-canon2-gen6.E01"))
		n := 0
		for _, w := range readDFXML(t, filepath.Join(dir, "nps-2009-canon2/report.xml")) {
			if w.Reason != "resident file" || w.MD5 == "" {
				continue
			}
			f := got[strings.ToLower(w.Name)]
			if f == nil {
				t.Errorf("fehlt: %s", w.Name)
				continue
			}
			if h := fileMD5(t, f); h != strings.ToLower(w.MD5) {
				t.Errorf("%s: MD5 %s, soll %s", w.Name, h, w.MD5)
			}
			n++
		}
		if n < 30 {
			t.Fatalf("nur %d Fotos verglichen", n)
		}
		for p, f := range got {
			if f.Deleted && strings.HasSuffix(p, ".jpg") {
				fsx.CheckContent(f)
				if strings.HasPrefix(f.Chance, "gut") {
					t.Errorf("%s: Cluster überschrieben, Chance aber %q", p, f.Chance)
				}
			}
		}
		t.Logf("%d Fotos bitgenau; gelöschte, überschriebene korrekt erkannt", n)
	})
	// HFS+ aus einem Apple-Disk-Image (DMG).
	t.Run("HFS+", func(t *testing.T) {
		got := realFiles(t, filepath.Join(dir, "nps-2009-hfsjtest1/image.gen1.dmg"))
		n := 0
		for _, w := range readDFXML(t, filepath.Join(dir, "nps-2009-hfsjtest1/image.gen1.dmg.xml")) {
			if w.MD5 == "" || strings.HasPrefix(w.Name, "$") {
				continue
			}
			f := got[strings.ToLower(w.Name)]
			if f == nil {
				t.Errorf("fehlt: %s", w.Name)
				continue
			}
			if h := fileMD5(t, f); h != strings.ToLower(w.MD5) {
				t.Errorf("%s: MD5 %s, soll %s", w.Name, h, w.MD5)
			}
			n++
		}
		if n < 5 {
			t.Fatalf("nur %d Dateien verglichen", n)
		}
		t.Logf("%d Dateien bitgenau", n)
	})
	// CIRCL-Übung „wiped disk“ (2023): primärer GPT-Kopf gelöscht, Partition 1 überschrieben, Partition 2
	// LUKS2. Die Analysten finden die Tabelle von Hand im Sicherungskopf am Plattenende – fpt muss dasselbe
	// automatisch: zwei Partitionen ab LBA 2048 und 7383040, die zweite LUKS2.
	t.Run("CIRCL-gelöschte-Platte", func(t *testing.T) {
		p := filepath.Join(dir, "circl-2023-wiped/wiped_disk.E01")
		d, _, err := vdisk.Open(p)
		if err != nil {
			t.Skipf("Image fehlt (scripts/realdata.sh): %v", err)
		}
		defer d.Close()
		tb, err := part.Read(d)
		if err != nil {
			t.Fatal(err)
		}
		if tb.Kind != "gpt" || tb.PrimaryOK || !tb.BackupOK || len(tb.Partitions) != 2 {
			t.Fatalf("Tabelle: %s, primär ok %v, Sicherung ok %v, %d Partitionen", tb.Kind, tb.PrimaryOK, tb.BackupOK, len(tb.Partitions))
		}
		if tb.Partitions[0].StartLBA != 2048 || tb.Partitions[1].StartLBA != 7383040 || tb.Partitions[1].EndLBA != 15972351 {
			t.Fatalf("Partitionsgrenzen falsch: %+v", tb.Partitions)
		}
		if fs := tb.Partitions[1].FS; fs == nil || fs.Type != "LUKS2" {
			t.Fatalf("Partition 2 nicht als LUKS2 erkannt: %+v", fs)
		}
		if fs := tb.Partitions[0].FS; fs != nil && fs.Type != "" {
			t.Fatalf("Partition 1 ist überschrieben, erkannt wurde aber %q", fs.Type)
		}
		t.Log("GPT aus der Sicherung, Partition 1 überschrieben, Partition 2 LUKS2 – wie in der CIRCL-Lösung")
	})
	// ext3 eines echten Ubuntu-Live-Sticks: muss sich ohne Fehler vollständig lesen lassen.
	t.Run("ext3", func(t *testing.T) {
		got := realFiles(t, filepath.Join(dir, "nps-2009-casper-rw/ubnist1.casper-rw.gen1.E01"))
		var buf bytes.Buffer
		n := 0
		for _, f := range got {
			if f.Deleted || f.Size > 4<<20 {
				continue
			}
			buf.Reset()
			if err := f.RecoverTo(filepath.Join(t.TempDir(), "x")); err != nil {
				t.Errorf("%s: %v", f.Path, err)
			}
			n++
		}
		if n < 100 {
			t.Fatalf("nur %d Dateien gelesen", n)
		}
		t.Logf("%d Dateien gelesen", n)
	})
}
