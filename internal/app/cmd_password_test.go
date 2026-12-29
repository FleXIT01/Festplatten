package app

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

func TestPasswordBefehl(t *testing.T) {
	yes := ui.AssumeYes
	ui.AssumeYes = true
	defer func() { ui.AssumeYes = yes }()
	dir := t.TempDir()
	p := filepath.Join(dir, "c.luks")
	v, err := fde.CreateLUKS2(p, []byte("altes Kennwort"), fde.CreateOptions{Time: 4, Memory: 32, CPUs: 1, PBKDF2: 1000, MinSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	run := func(old, neu string, args ...string) error {
		t.Setenv("FPT_KEY", old)
		t.Setenv("FPT_KEY2", neu)
		return cmdPassword(args)
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fails := func(want string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("erwartet %q, bekommen: %v", want, err)
		}
	}
	old := filepath.Join(dir, "kopf")
	ok(run("", "", "backup", p, old))
	fails("gibt es schon", run("", "", "backup", p, old))
	before, _ := os.ReadFile(p)
	fails("stimmt nicht", run("falsches Kennwort", "neues Kennwort", "change", p))
	fails("zu kurz", run("altes Kennwort", "kurz", "change", p))
	fails("einzige Kennwort", run("altes Kennwort", "", "remove", p))
	if now, _ := os.ReadFile(p); !bytes.Equal(before, now) {
		t.Fatal("trotz Ablehnung verändert")
	}
	ok(run("altes Kennwort", "neues Kennwort", "change", p))
	ok(run("neues Kennwort", "Notfall-Kennwort", "add", p))
	ok(run("", "", "info", p))
	ok(run("neues Kennwort", "", "remove", p))
	fails("stimmt nicht", run("neues Kennwort", "egal egal", "change", p))

	// Kopf zerstört: Die Sicherung bringt ihn zurück, mit dem Kennwort von damals.
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	ok(err)
	_, err = f.WriteAt(make([]byte, 1<<20), 0)
	ok(err)
	f.Close()
	ok(run("", "", "restore", p, old))
	if now, _ := os.ReadFile(p); !bytes.Equal(before, now) {
		t.Error("nach dem Zurückspielen nicht wie vorher")
	}
	if m, _ := filepath.Glob(old + ".vorher-*"); len(m) != 1 {
		t.Errorf("Sicherung des vorigen Kopfs: %v", m)
	}
	ok(run("altes Kennwort", "ganz neues", "change", p))

	// Fremder Kopf, kaputte Sicherung, ganzer Container statt Sicherung
	q := filepath.Join(dir, "anderer.luks")
	w, err := fde.CreateLUKS2(q, []byte("x"), fde.CreateOptions{Time: 4, Memory: 32, CPUs: 1, PBKDF2: 1000, MinSize: 1 << 20})
	ok(err)
	w.Close()
	fails("anderen LUKS-Laufwerk", run("", "", "restore", q, old))
	fails("keine Kopfsicherung", run("", "", "restore", p, q))
	b, _ := os.ReadFile(old)
	b[5000] ^= 1
	bad := filepath.Join(dir, "kaputt")
	ok(os.WriteFile(bad, b, 0o600))
	if run("", "", "restore", p, bad) != nil { // eine heile Kopie genügt, beide kaputt nicht
		t.Log("beschädigte erste Kopie abgelehnt")
	}
	b[21000] ^= 1
	ok(os.WriteFile(bad, b, 0o600))
	fails("beschädigt", run("", "", "restore", p, bad))

	if testutil.Has(t, "cryptsetup") {
		cs := filepath.Join(dir, "cs")
		if out, err := exec.Command("cryptsetup", "luksHeaderBackup", q, "--header-backup-file", cs).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		mine := filepath.Join(dir, "meine")
		ok(run("", "", "backup", q, mine))
		x, _ := os.ReadFile(cs)
		y, _ := os.ReadFile(mine)
		if !bytes.Equal(x, y) {
			t.Errorf("anders als cryptsetup: %d und %d Bytes", len(x), len(y))
		}
		ok(run("", "", "restore", q, cs))
	}
}

func TestPasswordVeraCryptKopf(t *testing.T) {
	yes := ui.AssumeYes
	ui.AssumeYes = true
	defer func() { ui.AssumeYes = yes }()
	dir := t.TempDir()
	p, h := filepath.Join(dir, "v.hc"), filepath.Join(dir, "kopf")
	if err := fde.CreateVeraCrypt(p, []byte("altes Kennwort"), 1<<20); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FPT_KEY", "altes Kennwort")
	t.Setenv("FPT_KEY2", "neues Kennwort")
	if err := cmdPassword([]string{"backup", p, h}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	if err := cmdPassword([]string{"add", p}); err == nil {
		t.Error("zweites VeraCrypt-Kennwort angenommen")
	}
	if err := cmdPassword([]string{"change", p}); err != nil {
		t.Fatal(err)
	}
	if err := cmdPassword([]string{"restore", p, h}); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(p); !bytes.Equal(before, now) {
		t.Error("nach dem Zurückspielen nicht wie vorher")
	}
	b, _ := os.ReadFile(h)
	b[len(b)/2] ^= 1
	_ = os.WriteFile(h, b, 0o600)
	if err := cmdPassword([]string{"restore", p, h}); err == nil {
		t.Error("beschädigte Sicherung angenommen")
	}
}

// BitLocker: Startsektor und alle drei Kopien der Schlüsseldaten sind zerstört, die Sicherung bringt alles zurück.
func TestPasswordBitLockerKopf(t *testing.T) {
	yes := ui.AssumeYes
	ui.AssumeYes = true
	defer func() { ui.AssumeYes = yes }()
	dir := t.TempDir()
	p, h := filepath.Join(dir, "b.img"), filepath.Join(dir, "kopf")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(96 << 20)
	f.Close()
	d, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	const key = "110000-220000-330000-440000-550000-660000-121000-242000"
	v, err := fde.FormatBitLocker(d, 0, d.Size(), "altes Kennwort", key, "xts-aes256")
	if err != nil {
		t.Fatal(err)
	}
	text := bytes.Repeat([]byte("Inhalt! "), 512)
	if _, err := v.WriteAt(text, 5<<20); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if err := cmdPassword([]string{"backup", p, h}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	b, err := fde.LoadHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	broken := append([]byte(nil), before...)
	for _, a := range b.Areas {
		copy(broken[a[0]:a[0]+a[1]], make([]byte, a[1]))
	}
	_ = os.WriteFile(p, broken, 0o600)
	if err := cmdPassword([]string{"restore", p, h}); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(p); !bytes.Equal(before, now) {
		t.Error("nach dem Zurückspielen nicht wie vorher")
	}
	d, _ = disk.Open(p, disk.OpenOptions{})
	defer d.Close()
	for _, cr := range []fde.Credentials{{Password: "altes Kennwort"}, {RecoveryPassword: key}} {
		v, err := fde.OpenBitLocker(d, 0, cr)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(text))
		if _, err := v.ReadAt(got, 5<<20); err != nil || !bytes.Equal(got, text) {
			t.Errorf("Inhalt nicht lesbar: %v", err)
		}
	}
}
