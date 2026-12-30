package sysrepair

import (
	"os"
	"testing"
)

func TestSELinuxPolicy(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(root+"/etc/selinux", 0o755); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"# SELINUX=disabled\nSELINUX=enforcing\nSELINUXTYPE=targeted \n": "targeted",
		"SELINUX=permissive\nSELINUXTYPE=mls\n":                          "mls",
		"SELINUX=disabled\nSELINUXTYPE=targeted\n":                       "",
		"SELINUX=enforcing\nSELINUXTYPE=../../x\n":                       "",
		"SELINUX=enforcing\n":                                            "",
		"\x00\x00\x00":                                                   "",
	} {
		if err := os.WriteFile(root+"/etc/selinux/config", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := selinuxPolicy(root); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}
