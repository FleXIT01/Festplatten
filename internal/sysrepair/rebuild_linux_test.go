package sysrepair

import (
	"os"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

func TestMissingDeps(t *testing.T) {
	repo := map[string]*pkgrepo.Package{
		"iana-etc": {Name: "iana-etc", Depends: []string{"tief"}},
		"tief":     {Name: "tief", Depends: []string{"filesystem"}},
		"sh":       {Name: "sh"},
	}
	in := []*pkgrepo.Package{{Name: "filesystem", Depends: []string{"iana-etc"}}, {Name: "bash", Provides: []string{"sh"}},
		{Name: "make", Depends: []string{"sh", "libxy.so"}}}
	var got []string
	for _, p := range missingDeps(in, func(n string) *pkgrepo.Package { return repo[n] }) {
		got = append(got, p.Name)
	}
	if s := strings.Join(got, " "); s != "iana-etc tief" {
		t.Error(s)
	}
}

func TestSameBytes(t *testing.T) {
	f := t.TempDir() + "/f"
	big := strings.Repeat("x", 64<<10)
	for _, c := range []struct {
		disk, pkg string
		same      bool
	}{{"", "", true}, {"abc", "abc", true}, {"abc", "abd", false}, {"abc", "ab", false}, {"ab", "abc", false}, {big, big, true}, {big + "y", big, false}, {big, big + "y", false}} {
		if err := os.WriteFile(f, []byte(c.disk), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := sameBytes(f, strings.NewReader(c.pkg)); got != c.same {
			t.Errorf("%d gegen %d Bytes: %v", len(c.disk), len(c.pkg), got)
		}
	}
}
