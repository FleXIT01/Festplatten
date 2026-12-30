package pkgrepo

import "testing"

func TestMintSources(t *testing.T) {
	for _, c := range []struct {
		osr  map[string]string
		want []string
	}{
		{map[string]string{"ID": "linuxmint", "VERSION_CODENAME": "zena", "UBUNTU_CODENAME": "noble"}, []string{"zena", "noble", "noble-updates", "noble-security"}},
		{map[string]string{"ID": "linuxmint", "VERSION_CODENAME": "faye", "DEBIAN_CODENAME": "bookworm"}, []string{"faye", "bookworm", "bookworm-updates", "bookworm-security"}},
	} {
		got := defaultSources(c.osr)
		if len(got) != len(c.want) || got[0].URI != "http://packages.linuxmint.com" {
			t.Fatalf("%+v", got)
		}
		for i, s := range got {
			if s.Suite != c.want[i] {
				t.Errorf("%d: %s statt %s", i, s.Suite, c.want[i])
			}
		}
	}
}
