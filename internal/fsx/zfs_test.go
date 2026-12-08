package fsx

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Echte ZFS-Abbilder (Erzeuger: scripts/zfstest):
//   - zfs-fuse.img.gz: zfs-fuse 0.7, Pool-Version 23, ZPL 4 (znode_phys), lzjb, Kind-Datasets
//     gzip-9 (4K-Records, 2 Ebenen indirekter Blöcke) und zle, Fat-ZAP, Snapshot @snap1
//   - zfs-spiegel-{1,2}.img.gz: Spiegel aus zwei Dateien (zfs-fuse)
//   - zfs-openzfs.img.gz: OpenZFS 2.2.2 (Ubuntu-Kernel in qemu), GPT-Platte, ashift=12,
//     lz4, zstd, gzip-1 mit 1M-Records, SA + large_dnode, verschlüsseltes Dataset,
//     eingebettete Blöcke, Snapshot, eine Datei gelöscht nach eigener Transaktion
// Die SHA-256-Werte stammen von sha256sum auf dem eingehängten Pool bzw. den Quelldateien.

var zfsFuseWant = map[string]string{
	"/Grüße äöü.txt": "d3404ac489207b0c", "/dir/datei_1.txt": "88d17233bcdc40db", "/dir/datei_10.txt": "6c857d170cc639f9",
	"/dir/datei_11.txt": "8e3c3d3c4e733e47", "/dir/datei_12.txt": "9dab47d28f05140d", "/dir/datei_13.txt": "d778a380b720a57e",
	"/dir/datei_14.txt": "e426332b0a78c2ff", "/dir/datei_15.txt": "d6690a61eb858341", "/dir/datei_16.txt": "c3ab0b705469c80e",
	"/dir/datei_17.txt": "c628f94c51b12b0a", "/dir/datei_18.txt": "c27ef35ee7d35591", "/dir/datei_19.txt": "4a1013125bcbffe3",
	"/dir/datei_2.txt": "90cbb67715a89e4e", "/dir/datei_20.txt": "e2504abb2f98d186", "/dir/datei_21.txt": "b350ac46cae0396c",
	"/dir/datei_22.txt": "2cf107867b4285a4", "/dir/datei_23.txt": "e61f3f6bbcff0351", "/dir/datei_24.txt": "797b0a3b202a5b90",
	"/dir/datei_25.txt": "026381adb6d3349d", "/dir/datei_26.txt": "35b18dfc73ab8711", "/dir/datei_27.txt": "445cfc5622d66249",
	"/dir/datei_28.txt": "e95ac00f7198f483", "/dir/datei_29.txt": "0a870ddbc596fe71", "/dir/datei_3.txt": "235ef4968e5234fa",
	"/dir/datei_30.txt": "78616e9fda3b5bc6", "/dir/datei_31.txt": "4220df0da8d856c6", "/dir/datei_32.txt": "d8ba1fa96871e37c",
	"/dir/datei_33.txt": "2adbe2c7df414134", "/dir/datei_34.txt": "b819343751a696c2", "/dir/datei_35.txt": "336518565656e104",
	"/dir/datei_36.txt": "1f085045cd99bf2e", "/dir/datei_37.txt": "0ff919e1278b4e45", "/dir/datei_38.txt": "31d9de635b5d53d6",
	"/dir/datei_39.txt": "8094632319b5adb0", "/dir/datei_4.txt": "785171f78494d3b9", "/dir/datei_40.txt": "05690ddb47fa9d68",
	"/dir/datei_5.txt": "a1765f091bddc470", "/dir/datei_6.txt": "6ba4f850219b45bf", "/dir/datei_7.txt": "8189d90ff8fadcd3",
	"/dir/datei_8.txt": "4292641538cd211d", "/dir/datei_9.txt": "5cecef0e25fe58e9",
	"/dir/ein_sehr_langer_dateiname_der_mehr_als_fünfzig_zeichen_hat_und_fatzap_erzwingt.txt": "a42acd4592f3e703",
	"/dir/sub/deep.txt": "bd3618e48574eae2", "/empty.txt": "e3b0c44298fc1c14", "/gz/big.txt": "0e4a09104f36aa57",
	"/neu_nach_snap.txt": "585fa26a53a28a55", "/rand.bin": "d0edc24cc01b1a78", "/sparse.bin": "17a8b089206273ce",
	"/text.txt": "7208fe899e9d1a4e", "/zle/nullen.bin": "6a703e508ba2d4c3",
}

var zfsNeuWant = map[string]string{
	"/Grüße äöü.txt": "d3404ac489207b0c", "/dir/sub/deep.txt": "bd3618e48574eae2",
	"/dir/ein_sehr_langer_dateiname_der_mehr_als_fünfzig_zeichen_hat_und_fatzap_erzwingt.txt": "a42acd4592f3e703",
	"/gross/gross.bin": "f8fcdbd1ca462b89", "/klein.txt": "2af24ecf2be65892", "/neu_nach_snap.txt": "5f65de34f0f43438",
	"/rand.bin": "d0edc24cc01b1a78", "/sa/xattr.txt": "2e77aa1a56e659cb", "/sparse.bin": "17a8b089206273ce",
	"/text.txt": "7208fe899e9d1a4e", "/zstd/zstd.txt": "4ddfb738684349de",
}

// gzToFile entpackt ein Testabbild in eine temporäre Datei (spart Arbeitsspeicher).
func gzToFile(t *testing.T, n string) *os.File {
	t.Helper()
	in, err := os.Open("testdata/" + n)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), strings.TrimSuffix(n, ".gz")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if _, err := io.Copy(f, zr); err != nil {
		t.Fatal(err)
	}
	return f
}

func zfsSum(t *testing.T, z *ZFS, f *FileEntry) (string, error) {
	h := sha256.New()
	err := z.Recover(f, h)
	return hex.EncodeToString(h.Sum(nil))[:16], err
}

func checkZFSFiles(t *testing.T, z *ZFS, l []*FileEntry, want map[string]string) {
	t.Helper()
	got := 0
	for _, f := range l {
		if f.Deleted {
			continue
		}
		w, ok := want[f.Path]
		if !ok {
			t.Errorf("unerwartete Datei %s", f.Path)
			continue
		}
		s, err := zfsSum(t, z, f)
		if err != nil || s != w {
			t.Errorf("%s: %s, %v – erwartet %s", f.Path, s, err, w)
		}
		got++
	}
	if got != len(want) {
		t.Errorf("%d von %d Dateien gefunden", got, len(want))
	}
}

func TestZFSFuse(t *testing.T) {
	f := gzToFile(t, "zfs-fuse.img.gz")
	inf := Detect(f, 0)
	if inf == nil || inf.Type != "ZFS" || inf.Label != "alt" || !strings.Contains(inf.Note, "Version 23") {
		t.Fatalf("Erkennung: %+v", inf)
	}
	l, err := OpenAny(f, 0)
	if err != nil {
		t.Fatal(err)
	}
	z := l.(*ZFS)
	all, err := z.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkZFSFiles(t, z, all, zfsFuseWant)
	del, _ := z.List(true, nil)
	if len(del) != 1 || del[0].Path != "/geloescht.txt" || !strings.Contains(del[0].Note, "Snapshot @snap1") || !strings.HasPrefix(del[0].Chance, "gut") {
		t.Fatalf("gelöschte Dateien: %+v", del)
	}
	if s, err := zfsSum(t, z, del[0]); err != nil || s != "be5c3853de3a4ec9" {
		t.Fatalf("gelöschte Datei: %s %v", s, err)
	}
	for _, e := range all {
		if e.Path == "/text.txt" && (e.Modified.Year() < 2020 || e.Created.IsZero()) {
			t.Errorf("Zeitstempel fehlen: %+v", e)
		}
	}
}

func TestZFSMirror(t *testing.T) {
	old := ZFSMembers
	defer func() { ZFSMembers = old }()
	want := map[string]string{"/a.txt": "011939876a015a4b", "/b.bin": "dee7f00d04f2038e"}
	m1 := gzToFile(t, "zfs-spiegel-1.img.gz")
	m2 := gzToFile(t, "zfs-spiegel-2.img.gz")
	// jedes Mitglied allein genügt
	ZFSMembers = nil
	for _, m := range []*os.File{m1, m2} {
		z, err := OpenZFS(m, 0)
		if err != nil {
			t.Fatal(err)
		}
		l, err := z.List(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		checkZFSFiles(t, z, l, want)
	}
	// Mitglied 1 im Datenbereich zerstört (Labels/Uberblocks bleiben): ohne Mitglied 2 scheitert
	// das Lesen, mit Mitglied 2 liefert die Prüfsumme die richtige Kopie.
	zero := make([]byte, 1<<20)
	for off := int64(zfsDataStart); off < 60<<20; off += int64(len(zero)) {
		if _, err := m1.WriteAt(zero, off); err != nil {
			t.Fatal(err)
		}
	}
	z, err := OpenZFS(m1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if l, err := z.List(false, nil); err == nil && len(l) > 0 {
		t.Fatalf("zerstörtes Mitglied lieferte trotzdem Dateien: %d", len(l))
	}
	ZFSMembers = func(g uint64) []ReaderAt {
		if g != z.PoolGUID {
			t.Errorf("falsche Pool-GUID %x", g)
		}
		return []ReaderAt{m1, m2}
	}
	z, err = OpenZFS(m1, 0)
	if err != nil {
		t.Fatal(err)
	}
	l, err := z.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkZFSFiles(t, z, l, want)
}

func TestZFSOpenZFS(t *testing.T) {
	f := gzToFile(t, "zfs-openzfs.img.gz")
	if inf := Detect(f, 0); inf == nil || inf.Type != "GPT-Laufwerk" {
		t.Fatalf("Plattenanfang: %+v", inf)
	}
	inf := Detect(f, 1<<20)
	if inf == nil || inf.Type != "ZFS" || inf.Label != "neu" || inf.BlockSize != 4096 {
		t.Fatalf("Erkennung: %+v", inf)
	}
	l, err := OpenAny(f, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	z := l.(*ZFS)
	all, err := z.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkZFSFiles(t, z, all, zfsNeuWant)
	if !strings.Contains(strings.Join(z.Warnings, " "), "neu/krypt") {
		t.Errorf("verschlüsseltes Dataset nicht gemeldet: %v", z.Warnings)
	}
	del, _ := z.List(true, nil)
	found := map[string]string{}
	for _, e := range del {
		s, err := zfsSum(t, z, e)
		if err != nil || !strings.HasPrefix(e.Chance, "gut") {
			t.Errorf("%s: %v %s", e.Path, err, e.Chance)
		}
		found[e.Path] = s + " " + e.Note
	}
	if len(del) != 2 || !strings.HasPrefix(found["/geloescht.txt"], "be5c3853de3a4ec9 gelöscht – noch in Snapshot @snap1") ||
		!strings.HasPrefix(found["/spaeter_geloescht.txt"], "d50c1d029ee6d138 gelöscht – noch in Transaktion") {
		t.Fatalf("gelöschte Dateien: %v", found)
	}
}

// Eine veränderte Datenkopie wird per Prüfsumme erkannt, nicht stillschweigend geliefert.
func TestZFSChecksumDetectsDamage(t *testing.T) {
	f := gzToFile(t, "zfs-fuse.img.gz")
	z, err := OpenZFS(f, 0)
	if err != nil {
		t.Fatal(err)
	}
	l, _ := z.List(false, nil)
	var rf *FileEntry
	for _, e := range l {
		if e.Path == "/rand.bin" {
			rf = e
		}
	}
	if rf == nil {
		t.Fatal("rand.bin fehlt")
	}
	ref := rf.extra.(*zfsRef)
	bp := ref.dn.bp(0)
	off := int64(le64(bp, 8)&(1<<63-1))<<9 + zfsDataStart
	b := make([]byte, 1)
	f.ReadAt(b, off+100)
	b[0] ^= 0x40
	f.WriteAt(b, off+100)
	z.cache = map[string][]byte{}
	var buf bytes.Buffer
	if err := z.Recover(rf, &buf); err == nil || !strings.Contains(err.Error(), "Prüfsumme") {
		t.Fatalf("Beschädigung nicht erkannt: %v", err)
	}
}

func TestZFSCodecs(t *testing.T) {
	// lz4: Literal „abc“, dann Rückverweis (Abstand 3, Länge 6) und Abschluss-Literal
	lz := []byte{0x32, 'a', 'b', 'c', 3, 0, 0x10, 'z'}
	if out, err := lz4Block(lz, 10); err != nil || string(out) != "abcabcabcz" {
		t.Fatalf("lz4: %q %v", out, err)
	}
	// zle: 3 Literale, 5 Nullen
	if out, err := zleDecompress([]byte{2, 'x', 'y', 'z', 64 + 4}, 8); err != nil || !bytes.Equal(out, []byte("xyz\x00\x00\x00\x00\x00")) {
		t.Fatalf("zle: %q %v", out, err)
	}
	// lzjb: Kopiermaske 0b10 – erst Literal „a“, dann Verweis Abstand 1, Länge 3
	if out, err := lzjbDecompress([]byte{0x02, 'a', 0x00, 0x01}, 4); err != nil || string(out) != "aaaa" {
		t.Fatalf("lzjb: %q %v", out, err)
	}
	for _, bad := range [][]byte{{0xF0}, {0x10, 'a', 9, 0}, {0x02}} {
		lz4Block(bad, 100)
		lzjbDecompress(bad, 100)
		zleDecompress(bad, 100)
	}
}

func FuzzZFSNVList(f *testing.F) {
	f.Add([]byte{1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})
	f.Fuzz(func(t *testing.T, b []byte) {
		parseNVList(b)
		zfsInfo(append(make([]byte, 0x4000), b...))
		zapLeaf(b)
		lz4Block(b, 4096)
		lzjbDecompress(b, 4096)
		zleDecompress(b, 4096)
	})
}

// Chaos im Datenbereich: ZFS-Metadaten liegen ab 4 MiB, verteilt über den Pool. Bitfehler und
// Fremdsektoren in belegten Sektoren müssen per Prüfsumme (und Ditto-Kopien) abgefangen werden –
// ohne Absturz, Hänger oder Speicherexplosion.
func TestZFSChaosDataArea(t *testing.T) {
	f := gzToFile(t, "zfs-fuse.img.gz")
	orig, err := io.ReadAll(io.NewSectionReader(f, 0, 64<<20))
	if err != nil {
		t.Fatal(err)
	}
	var used []int
	for o := zfsDataStart; o+512 <= len(orig)-zfsLabelSize*2; o += 512 {
		if !bytes.Equal(orig[o:o+512], make([]byte, 512)) {
			used = append(used, o)
		}
	}
	rounds := 60
	if testing.Short() {
		rounds = 15
	}
	rng := uint64(len(used))
	next := func(n int) int {
		rng = rng*6364136223846793005 + 1442695040888963407
		return int(rng>>33) % n
	}
	img := make([]byte, len(orig))
	for r := 0; r < rounds; r++ {
		copy(img, orig)
		k := 1 + next(8)
		for i := 0; i < k; i++ {
			o := used[next(len(used))]
			if r%3 == 0 {
				for j := 0; j < 512; j++ {
					img[o+j] = byte(next(256))
				}
			} else {
				img[o+next(512)] ^= byte(1 << uint(next(8)))
			}
		}
		if err := chaosRun(img); err != nil {
			t.Fatalf("Runde %d: %v", r, err)
		}
	}
	t.Logf("%d belegte Sektoren, %d Runden überstanden", len(used), rounds)
}
