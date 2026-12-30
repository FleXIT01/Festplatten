package sysrepair

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const testSpec = `Name: probe%d
Version: 1.%d
Release: 3
Epoch: %d
Summary: Test
License: Test
BuildArch: noarch
%%description
Test
%%install
mkdir -p %%{buildroot}/usr/bin %%{buildroot}/etc %%{buildroot}/usr/share/p%d
echo programm %d > %%{buildroot}/usr/bin/p%d
ln -s p%d %%{buildroot}/usr/bin/l%d
echo einstellung > %%{buildroot}/etc/p%d.conf
for i in $(seq 1 %d); do echo $i > %%{buildroot}/usr/share/p%d/datei-mit-einem-langen-namen-$i; done
%%files
/usr/bin/p%d
/usr/bin/l%d
%%config /etc/p%d.conf
/usr/share/p%d
%%ghost /var/log/p%d
`

// buildRPMs baut mit dem echten rpmbuild ein paar Pakete, eines mit so vielen Dateien, dass der Kopf viele Seiten füllt.
func buildRPMs(t *testing.T) []string {
	t.Helper()
	if _, err := exec.LookPath("rpmbuild"); err != nil {
		t.Skip("rpmbuild fehlt")
	}
	top := t.TempDir()
	for i := 1; i <= 3; i++ {
		files := 2
		if i == 2 {
			files = 1500
		}
		s := filepath.Join(top, fmt.Sprintf("p%d.spec", i))
		spec := fmt.Sprintf(testSpec, i, i, i-1, i, i, i, i, i, i, files, i, i, i, i, i, i)
		if err := os.WriteFile(s, []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("rpmbuild", "-bb", "--define", "_topdir "+top, s).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	l, _ := filepath.Glob(top + "/RPMS/noarch/*.rpm")
	if len(l) != 3 {
		t.Fatal(l)
	}
	return l
}

func TestRPMDatabase(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("braucht root")
	}
	rpms := buildRPMs(t)
	for _, backend := range []string{"sqlite", "ndb"} {
		t.Run(backend, func(t *testing.T) {
			root := t.TempDir()
			rpm := func(args ...string) string {
				out, err := exec.Command("rpm", append([]string{"--root", root, "--dbpath", "/var/lib/rpm", "--define", "_db_backend " + backend}, args...)...).CombinedOutput()
				if err != nil && args[0] != "-Va" {
					t.Fatalf("%v %s", err, out)
				}
				return string(out)
			}
			rpm(append([]string{"-i", "--nodeps"}, rpms...)...)
			if backend == "sqlite" { // die Daten liegen erst nach dem Zusammenführen ganz in der Datei
				if _, err := os.Stat(root + "/var/lib/rpm/rpmdb.sqlite-wal"); err == nil {
					t.Log("WAL vorhanden")
				}
			}
			checkRPMs(t, root)
			for _, f := range []string{"/usr/bin/p1", "/usr/share/p2/datei-mit-einem-langen-namen-777", "/etc/p3.conf"} {
				if err := os.WriteFile(root+f, []byte("kaputt"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			os.Remove(root + "/usr/bin/l3")
			pkgs, err := ReadRPMDB(root)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, d := range VerifyRPM(root, pkgs) {
				got = append(got, d.Files...)
			}
			if want := "usr/bin/p1 usr/share/p2/datei-mit-einem-langen-namen-777 usr/bin/l3"; strings.Join(got, " ") != want {
				t.Errorf("%v\nrpm meldet:\n%s", got, rpm("-Va", "--nodeps"))
			}
		})
	}
}

func checkRPMs(t *testing.T, root string) {
	t.Helper()
	pkgs, err := ReadRPMDB(root)
	if err != nil || len(pkgs) != 3 {
		t.Fatalf("%d Pakete, %v", len(pkgs), err)
	}
	if p := pkgs[1]; p.Name != "probe2" || p.Version != "1:1.2-3" || len(p.Files) != 1505 || strings.Join(p.Conffiles, "") != "etc/p2.conf" {
		t.Errorf("%s %s %d %v", p.Name, p.Version, len(p.Files), p.Conffiles)
	}
	if d := VerifyRPM(root, pkgs); len(d) != 0 {
		t.Errorf("heil, trotzdem beanstandet: %+v", d)
	}
}

// Die alte Bauart (Berkeley DB) legt das heutige rpm nicht mehr an, db_load schon.
func TestRPMDatabaseOld(t *testing.T) {
	load, err := exec.LookPath("db_load")
	if err != nil || os.Getuid() != 0 {
		t.Skip("db_load fehlt oder nicht root")
	}
	root := t.TempDir()
	if out, err := exec.Command("rpm", append([]string{"--root", root, "--dbpath", "/var/lib/rpm", "--define", "_db_backend ndb", "-i", "--nodeps"}, buildRPMs(t)...)...).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, err := os.ReadFile(root + "/var/lib/rpm/Packages.db")
	if err != nil {
		t.Fatal(err)
	}
	var in bytes.Buffer
	in.WriteString("VERSION=3\nformat=bytevalue\ntype=hash\ndb_pagesize=4096\nHEADER=END\n 00000000\n 04000000\n")
	n := 0
	if err := ndbBlobs(b, func(h []byte) {
		n++
		fmt.Fprintf(&in, " %02x000000\n %s\n", n, hex.EncodeToString(h))
	}); err != nil {
		t.Fatal(err)
	}
	in.WriteString("DATA=END\n")
	os.Remove(root + "/var/lib/rpm/Packages.db")
	c := exec.Command(load, root+"/var/lib/rpm/Packages")
	c.Stdin = &in
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	checkRPMs(t, root)
}

func FuzzRPMBlobs(f *testing.F) {
	f.Add([]byte("SQLite format 3\x00" + strings.Repeat("\x00", 1024)))
	f.Add([]byte("RpmP" + strings.Repeat("\x01", 8192)))
	old := make([]byte, 8192)
	copy(old[12:], []byte{0x61, 0x15, 0x06, 0})
	copy(old[20:], []byte{0, 16, 0, 0})
	f.Add(old)
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = rpmBlobs(b, func(h []byte) {
			if len(h) > maxRPMBlob {
				t.Fatal("zu groß")
			}
		})
	})
}

func TestPacmanDB(t *testing.T) {
	root := t.TempDir()
	put := func(p string, b []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bsdtar, err := exec.LookPath("bsdtar")
	if err != nil {
		t.Skip("bsdtar fehlt")
	}
	put("/usr/bin/prog", []byte("programm"))
	put("/usr/share/mit leer", []byte("x"))
	put("/etc/prog.conf", []byte("a"))
	os.Symlink("prog", root+"/usr/bin/link")
	db := "/var/lib/pacman/local/mein-prog-1:2.0-1"
	put(db+"/desc", []byte("%NAME%\nmein-prog\n\n%VERSION%\n1:2.0-1\n\n%ARCH%\nx86_64\n\n"))
	put(db+"/files", []byte("%FILES%\nusr/\n\n%BACKUP%\netc/prog.conf\tabc\n\n"))
	c := exec.Command(bsdtar, "-czf", root+db+"/mtree", "--format=mtree", "--options=!all,use-set,type,uid,gid,mode,time,size,md5,sha256,link", "usr", "etc")
	c.Dir = root
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	check := func(want string, unknown bool) {
		t.Helper()
		pkgs, _ := ReadPacman(root)
		if len(pkgs) != 1 || pkgs[0].Name != "mein-prog" || pkgs[0].Version != "1:2.0-1" {
			t.Fatalf("%+v", pkgs)
		}
		got, u := "", false
		for _, d := range VerifyPacman(root, pkgs) {
			got, u = strings.Join(d.Files, " "), d.Unknown
		}
		if got != want || u != unknown {
			t.Errorf("%q %v, erwartet %q %v", got, u, want, unknown)
		}
	}
	check("", false)
	put("/etc/prog.conf", []byte("eigene Einstellung"))
	check("", false)
	put("/usr/share/mit leer", []byte("y"))
	os.Remove(root + "/usr/bin/link")
	pkgs, _ := ReadPacman(root)
	if d := VerifyPacman(root, pkgs); len(d) != 1 || len(d[0].Files) != 2 {
		t.Errorf("%+v", d)
	}
	var z bytes.Buffer // ein Sammelpaket ohne eigene Dateien ist nicht kaputt
	w := gzip.NewWriter(&z)
	w.Write([]byte("#mtree\n/set type=file uid=0 gid=0 mode=644\n./.PKGINFO time=1.0 size=832 sha256digest=ab\n"))
	w.Close()
	put(db+"/mtree", z.Bytes())
	check("", false)
	put(db+"/desc", []byte("\x00\xff"))
	put(db+"/mtree", []byte("Müll"))
	check("", true)
}

// TestSQLiteWAL: Das Neueste steht nach einem Absturz nur im Protokoll. Ein halber Vorgang am Ende zählt nicht.
func TestSQLiteWAL(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 fehlt")
	}
	dir := t.TempDir()
	out, err := exec.Command("python3", "-I", "-c", `
import sqlite3,sys,shutil
d=sys.argv[1]; c=sqlite3.connect(d+"/a"); c.execute("pragma journal_mode=wal"); c.execute("pragma wal_autocheckpoint=0")
c.execute("create table Packages(hnum integer primary key, blob blob not null)")
c.executemany("insert into Packages(blob) values(?)",[(bytes([i%251])*(300*i+1),) for i in range(60)]); c.commit()
c.execute("pragma wal_checkpoint(truncate)")
c.execute("delete from Packages where hnum<=20"); c.executemany("insert into Packages(blob) values(?)",[(b"neu%d"%i,) for i in range(30)]); c.commit()
shutil.copy(d+"/a",d+"/db"); shutil.copy(d+"/a-wal",d+"/wal")
`, dir).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	db, _ := os.ReadFile(dir + "/db")
	wal, _ := os.ReadFile(dir + "/wal")
	count := func(wal []byte) (n, fresh int) {
		if err := rpmBlobs(sqliteWAL(db, wal), func(b []byte) {
			n++
			if strings.HasPrefix(string(b), "neu") {
				fresh++
			}
		}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if n, f := count(wal); n != 70 || f != 30 {
		t.Errorf("mit Protokoll: %d, neu %d", n, f)
	}
	if n, f := count(wal[:len(wal)-1]); n != 60 || f != 0 {
		t.Errorf("halber Vorgang: %d, neu %d", n, f)
	}
	for i := 0; i < len(wal); i += 97 { // kaputte Protokolle dürfen nie stören
		w := append([]byte(nil), wal...)
		w[i] ^= 0xFF
		_ = rpmBlobs(sqliteWAL(db, w), func([]byte) {})
	}
}
