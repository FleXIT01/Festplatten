package sysrepair

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestWithoutLostTheme(t *testing.T) {
	in := "#! /bin/sh\nset -e\nGRUB_FONT=\"/boot/grub/fonts/UbuntuMono16.pf2\"\nif true; then\n\tGRUB_THEME=/boot/x/theme.txt\nfi\nexport GRUB_BACKGROUND='/da.png' # Bild\n#GRUB_THEME=/weg\nGRUB_TIMEOUT=5\n"
	out, lost := withoutLostTheme(in, func(p string) bool { return p == "/da.png" })
	if !reflect.DeepEqual(lost, []string{"/boot/grub/fonts/UbuntuMono16.pf2", "/boot/x/theme.txt"}) {
		t.Fatalf("%q", lost)
	}
	sh, err := exec.Command("sh", "-c", out+"\necho \"[$GRUB_FONT][$GRUB_THEME][$GRUB_BACKGROUND][$GRUB_TIMEOUT]\"").CombinedOutput()
	if err != nil || strings.TrimSpace(string(sh)) != "[][][/da.png][5]" {
		t.Errorf("%v\n%s\n%s", err, sh, out)
	}
	if again, lost := withoutLostTheme(out, func(string) bool { return false }); len(lost) != 1 || !strings.Contains(again, ": # export") {
		t.Errorf("zweiter Lauf: %q\n%s", lost, again)
	}
}
