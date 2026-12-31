package pgp

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// gpgKey erzeugt mit dem echten GnuPG einen Schlüssel samt Unterschlüssel zum Signieren und liefert den Aufruf von gpg.
func gpgKey(t *testing.T, algo, subAlgo string) (run func(args ...string) []byte, dir string) {
	t.Helper()
	if _, err := exec.LookPath("gpg"); err != nil || runtime.GOOS == "windows" { // das gpg von Git versteht keine Windows-Pfade
		t.Skip("gpg fehlt")
	}
	dir, err := os.MkdirTemp("", "pgp") // kurzer Pfad: der gpg-agent legt darin einen Socket an
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec.Command("gpgconf", "--homedir", dir, "--kill", "all").Run()
		os.RemoveAll(dir)
	})
	run = func(args ...string) []byte {
		t.Helper()
		c := exec.Command("gpg", append([]string{"--homedir", dir, "--batch", "--yes", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...)
		var e bytes.Buffer
		c.Stderr = &e
		out, err := c.Output()
		if err != nil {
			t.Fatalf("gpg %v: %v\n%s", args, err, e.String())
		}
		return out
	}
	run("--quick-gen-key", "Test <test@example.invalid>", algo, "sign", "never")
	if subAlgo != "" {
		fp := bytes.Split(bytes.Split(run("--with-colons", "--list-keys"), []byte("fpr:::::::::"))[1], []byte(":"))[0]
		run("--quick-add-key", string(fp), subAlgo, "sign", "never")
	}
	return run, dir
}

func TestVerifyAgainstGnuPG(t *testing.T) {
	msg := []byte("Origin: Test\n- Strich\n-- zwei\n\nLeerzeichen am Ende  \t\nEnde\n")
	for _, c := range [][2]string{{"rsa3072", ""}, {"ed25519", ""}, {"nistp256", ""}, {"nistp384", ""}, {"nistp521", ""}, {"rsa2048", "ed25519"}, {"ed25519", "rsa2048"}} {
		t.Run(c[0]+"_"+c[1], func(t *testing.T) {
			run, dir := gpgKey(t, c[0], c[1])
			f := filepath.Join(dir, "msg")
			os.WriteFile(f, msg, 0o600)
			for _, exp := range [][]byte{run("--export"), run("--armor", "--export")} {
				ring, err := ReadKeyring(exp)
				if err != nil {
					t.Fatal(err)
				}
				for _, sig := range [][]byte{run("-o", "-", "--detach-sign", f), run("-o", "-", "--armor", "--detach-sign", f)} {
					if _, err := ring.Verify(bytes.NewReader(msg), sig); err != nil {
						t.Fatalf("gültige Signatur abgelehnt: %v", err)
					}
					if _, err := ring.Verify(bytes.NewReader(append([]byte("x"), msg...)), sig); !errors.Is(err, ErrBad) {
						t.Fatalf("veränderte Daten: %v", err)
					}
				}
				clear := run("-o", "-", "--clear-sign", f)
				text, _, err := ring.VerifyClear(clear)
				if err != nil {
					t.Fatalf("Klartext-Signatur: %v", err)
				}
				if want := bytes.Replace(msg, []byte("  \t\n"), []byte("\n"), 1); !bytes.Equal(text, want) {
					t.Fatalf("Text %q, erwartet %q", text, want)
				}
				if _, _, err := ring.VerifyClear(bytes.Replace(clear, []byte("Origin: Test"), []byte("Origin: Best"), 1)); !errors.Is(err, ErrBad) {
					t.Fatalf("veränderter Text: %v", err)
				}
				for _, bad := range [][]byte{append([]byte("davor\n"), clear...), append(append([]byte{}, clear...), "danach\n"...)} {
					if _, _, err := ring.VerifyClear(bad); err == nil {
						t.Fatal("ungeprüfter Text neben dem signierten nicht bemerkt")
					}
				}
			}
			// SHA-1 und fremder Schlüssel
			ring, _ := ReadKeyring(run("--export"))
			if !strings.HasPrefix(c[0], "nistp") { // dort verweigert schon GnuPG selbst das Signieren mit SHA-1
				if _, err := ring.Verify(bytes.NewReader(msg), run("-o", "-", "--digest-algo", "SHA1", "--allow-weak-digest-algos", "--detach-sign", f)); err == nil {
					t.Error("SHA-1 angenommen")
				}
			}
			other, _ := gpgKey(t, "ed25519", "")
			fremd, _ := ReadKeyring(other("--export"))
			if _, err := fremd.Verify(bytes.NewReader(msg), run("-o", "-", "--detach-sign", f)); !errors.Is(err, ErrNoKey) {
				t.Errorf("fremder Schlüssel: %v", err)
			}
		})
	}
}

// TestForeignSubkey: Ein Unterschlüssel ohne Bestätigung des Hauptschlüssels darf nicht zählen.
func TestForeignSubkey(t *testing.T) {
	a, _ := gpgKey(t, "ed25519", "")
	b, dir := gpgKey(t, "ed25519", "ed25519")
	pa, _ := packets(a("--export"))
	pb, _ := packets(b("--export"))
	ps := pa
	for i, p := range pb {
		if p.tag == tagSubkey {
			ps = append(ps, pb[i:]...)
		}
	}
	ring := readEntity(ps)
	if len(ring) != 1 {
		t.Fatalf("fremder Unterschlüssel übernommen: %d Schlüssel", len(ring))
	}
	f := filepath.Join(dir, "m")
	os.WriteFile(f, []byte("x"), 0o600)
	if _, err := ring.Verify(bytes.NewReader([]byte("x")), b("-o", "-", "--detach-sign", f)); !errors.Is(err, ErrNoKey) {
		t.Errorf("Signatur des fremden Unterschlüssels: %v", err)
	}
}

// TestUbuntuInRelease prüft gegen die echten Schlüssel und eine echte Paketliste (FPT_INRELEASE=DATEI).
func TestUbuntuInRelease(t *testing.T) {
	f := os.Getenv("FPT_INRELEASE")
	k, err := os.ReadFile("/usr/share/keyrings/ubuntu-archive-keyring.gpg")
	if f == "" || err != nil {
		t.Skip("FPT_INRELEASE nicht gesetzt oder kein Ubuntu-Schlüssel")
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	ring, err := ReadKeyring(k)
	if err != nil {
		t.Fatal(err)
	}
	text, res, err := ring.VerifyClear(b)
	if err != nil || !bytes.HasPrefix(text, []byte("Origin: Ubuntu\n")) {
		t.Fatalf("%v %.40q", err, text)
	}
	t.Log(res.Key.UserID, res.Key.Fingerprint, res.Created)
}

func FuzzPGP(f *testing.F) {
	f.Add([]byte("-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA512\n\na\n-----BEGIN PGP SIGNATURE-----\n\nwsE=\n-----END PGP SIGNATURE-----\n"))
	f.Add([]byte{0x99, 0, 8, 4, 0, 0, 0, 0, 1, 0, 8})
	f.Add([]byte{0xc2, 10, 4, 0, 1, 8, 0, 0, 0, 0, 1, 2})
	k, _ := os.ReadFile("/usr/share/keyrings/ubuntu-archive-keyring.gpg")
	good, _ := ReadKeyring(k)
	f.Fuzz(func(t *testing.T, b []byte) {
		ring, _ := ReadKeyring(b)
		for _, r := range []Keyring{ring, good} {
			if _, err := r.Verify(bytes.NewReader(b), b); err == nil && len(b) < 64 {
				t.Fatal("Zufallsdaten als gültig signiert")
			}
			r.VerifyClear(b)
		}
	})
}
