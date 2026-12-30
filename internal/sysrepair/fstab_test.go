package sysrepair

import (
	"strings"
	"testing"
)

func TestFstab(t *testing.T) {
	root := Ident{Dev: "/dev/sda3", Type: "ext4", UUID: "aaaa-1", Label: "wurzel", PartUUID: "p-3"}
	efi := Ident{Dev: "/dev/sda2", Type: "FAT32", UUID: "ABCD-0001"}
	home := Ident{Dev: "/dev/sdb1", Type: "ext4", UUID: "bbbb-2", Label: "Meine Daten"}
	all := []Ident{root, efi, home}
	src := strings.Join([]string{
		"# Kommentar",
		"UUID=aaaa-1 / ext4 errors=remount-ro 0 1",
		"UUID=dead-0001 /boot/efi vfat umask=0077 0 1",
		`LABEL=Meine\040Daten /home ext4 defaults 0 2`,
		"UUID=weg-1 /mnt/alt\\040e ext4 defaults 0 2",
		"UUID=weg-2 /mnt/egal ext4 defaults,nofail 0 2",
		"UUID=weg-3 none swap sw 0 0",
		"/dev/sdz9 /mnt/name ext4 defaults 0 0",
		"server:/x /mnt/nfs nfs defaults 0 0",
		"tmpfs /tmp tmpfs defaults 0 0",
		"UUID=weg-4 /var ext4 defaults 0 2",
		"kaputt", ""}, "\n")
	f := CheckFstab([]byte(src), map[string]Ident{"/": root, "/boot/efi": efi}, all)
	var got []string
	for _, x := range f {
		got = append(got, x.Entry.Dir+" → "+x.Fix)
	}
	want := []string{
		"/boot/efi → UUID=ABCD-0001\t/boot/efi\tvfat\tumask=0077\t0\t1",
		"/mnt/alt e → UUID=weg-1\t/mnt/alt\\040e\text4\tdefaults,nofail,x-systemd.device-timeout=10s\t0\t2",
		"none → UUID=weg-3\tnone\tswap\tsw,nofail\t0\t0",
		"/var → ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("bekommen:\n%s\nerwartet:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	fixed := FixFstab([]byte(src), f)
	if again := CheckFstab(fixed, map[string]Ident{"/": root, "/boot/efi": efi}, all); len(again) != 1 || again[0].Entry.Dir != "/var" {
		t.Errorf("nach dem Ausbessern noch: %v", again)
	}
	for _, l := range strings.Split(src, "\n") { // nichts geht verloren
		if !strings.Contains(string(fixed), l) {
			t.Errorf("Zeile fehlt: %q", l)
		}
	}
	for spec, ok := range map[string]bool{"PARTUUID=P-3": true, "/dev/disk/by-uuid/aaaa-1": true, "LABEL=Wurzel": false, "LABEL=wurzel": true, "UUID=": false, "PARTLABEL=": false} {
		if m, k := root.Is(spec); m != ok || !k {
			t.Errorf("%s: %v %v", spec, m, k)
		}
	}
}
