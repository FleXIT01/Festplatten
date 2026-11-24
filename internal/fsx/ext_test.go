package fsx

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func debugfs(t *testing.T, img string, cmds ...string) string {
	cmd := exec.Command("debugfs", "-w", "-f", "-", img)
	cmd.Stdin = strings.NewReader(strings.Join(cmds, "\n") + "\n")
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// TestExtUndeleteJournal: Dateien mit debugfs anlegen/löschen; eine davon wie der
// Linux-Kernel mit genullter Blockliste – Rettung dann nur über das Journal.
func TestExtUndeleteJournal(t *testing.T) {
	if _, err := exec.LookPath("debugfs"); err != nil {
		t.Skip("e2fsprogs fehlt")
	}
	for _, fsType := range []string{"ext4", "ext3"} {
		dir := t.TempDir()
		img := filepath.Join(dir, "fs.img")
		os.WriteFile(img, make([]byte, 32<<20), 0o644)
		if out, err := exec.Command("mkfs."+fsType, "-q", "-b", "1024", img).CombinedOutput(); err != nil {
			t.Fatalf("mkfs: %v %s", err, out)
		}
		data := make([]byte, 50000)
		rand.Read(data)
		src := filepath.Join(dir, "d.bin")
		os.WriteFile(src, data, 0o644)
		debugfs(t, img, "mkdir docs", "write "+src+" docs/wichtig.bin")
		stat := debugfs(t, img, "stat docs/wichtig.bin")
		ino := regexp.MustCompile(`Inode: (\d+)`).FindStringSubmatch(stat)[1]
		imap := debugfs(t, img, "imap <"+ino+">")
		blk := regexp.MustCompile(`block (\d+)`).FindStringSubmatch(imap)[1]
		var b int64
		fmt.Sscan(blk, &b)
		raw, _ := os.ReadFile(img)
		itb := filepath.Join(dir, "itb")
		os.WriteFile(itb, raw[b*1024:(b+1)*1024], 0o644)
		debugfs(t, img, "jo", "jw -b "+blk+" "+itb, "jc")
		debugfs(t, img, "rm docs/wichtig.bin")
		var cmds []string
		for _, k := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "IND", "DIND", "TIND"} {
			cmds = append(cmds, "sif <"+ino+"> block["+k+"] 0")
		}
		debugfs(t, img, cmds...)
		raw, _ = os.ReadFile(img)
		e, err := OpenExt(memR(raw), 0)
		if err != nil {
			t.Fatal(err)
		}
		files, _ := e.List(true, nil)
		ok := false
		for _, f := range files {
			if f.Path == "/docs/wichtig.bin" {
				var buf bytes.Buffer
				if err := e.Recover(f, &buf); err != nil {
					t.Fatalf("%s: %v", fsType, err)
				}
				ok = bytes.Equal(buf.Bytes(), data)
			}
		}
		if !ok {
			t.Errorf("%s: gelöschte Datei nicht über das Journal gerettet", fsType)
		}
	}
}
