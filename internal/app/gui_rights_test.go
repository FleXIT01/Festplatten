package app

import "testing"

func TestGUIRights(t *testing.T) {
	cases := []struct {
		args []string
		need int
	}{
		{[]string{"list"}, 1}, {[]string{"smart", "/dev/sda"}, 1}, {[]string{"bootsec"}, 1},
		{[]string{"hwtest", "/dev/sda"}, 1}, {[]string{"hwtest", "/dev/sda", "--destructive"}, 3},
		{[]string{"surface", "/dev/sda"}, 1}, {[]string{"surface", "/dev/sda", "--mode", "write"}, 3}, {[]string{"surface", "x", "--mode=remap"}, 3},
		{[]string{"cert", "verify", "a.json"}, 1}, {[]string{"cert", "save", "/dev/sdc"}, 2},
		{[]string{"undelete", "/dev/sda", "--out", "x"}, 2}, {[]string{"rescue", "/dev/sda", "x.img"}, 2},
		{[]string{"image", "create", "/dev/sda", "x.img"}, 2}, {[]string{"image", "restore", "x.img", "/dev/sda"}, 3},
		{[]string{"mobile", "backup"}, 2}, {[]string{"mobile", "wipe"}, 3},
		{[]string{"wipe", "/dev/sda"}, 3}, {[]string{"clean", "/dev/sda"}, 3}, {[]string{"sanitize", "/dev/sda"}, 3},
		{[]string{"part", "delete", "/dev/sda", "1"}, 3}, {[]string{"clone", "a", "b"}, 3}, {[]string{"firmware", "x"}, 3},
		{[]string{"loeschen", "/dev/sda"}, 3}, // deutscher Alias zählt wie das Original
		{[]string{"gibtsnicht"}, 3},           // Unbekanntes gilt als destruktiv
	}
	for _, c := range cases {
		if got := commandLevel(c.args); got != c.need {
			t.Errorf("%v: Stufe %d, erwartet %d", c.args, got, c.need)
		}
	}
	if rightsAllow("lesen", []string{"wipe", "/dev/sda"}) == nil || rightsAllow("retten", []string{"clean", "/dev/sda"}) == nil {
		t.Fatal("destruktiver Befehl mit eingeschränkten Rechten erlaubt")
	}
	if rightsAllow("retten", []string{"undelete", "/dev/sda"}) != nil || rightsAllow("alles", []string{"wipe", "/dev/sda"}) != nil {
		t.Fatal("erlaubter Befehl abgelehnt")
	}
}

// Kein Alias darf einen Befehlsnamen oder einen anderen Alias verdecken (sonst startet der falsche Befehl –
// so lief „fpt firmware“ eine Zeit lang die Boot-Sicherheitsprüfung statt des Firmware-Updates).
func TestCommandNamesUnique(t *testing.T) {
	seen := map[string]string{}
	for _, c := range commands {
		for _, n := range append([]string{c.name}, c.aliases...) {
			if other, ok := seen[n]; ok {
				t.Errorf("„%s“ gehört zu %s und %s", n, other, c.name)
			}
			seen[n] = c.name
		}
	}
	if c := find("firmware"); c == nil || c.name != "firmware" {
		t.Fatalf("fpt firmware startet %v", c)
	}
}
