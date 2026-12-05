package disk

import "testing"

func TestVisibleHidesVirtualByDefault(t *testing.T) {
	list := []Info{
		{Name: "sda", Path: "/dev/sda"},
		{Name: "loop0", Path: "/dev/loop0", Virtual: true, Transport: "loop"},
		{Name: "sdb", Path: "/dev/sdb"},
		{Name: "loop1", Path: "/dev/loop1", Virtual: true, Transport: "loop"},
	}
	shown, hidden := Visible(list, false)
	if hidden != 2 {
		t.Fatalf("hidden = %d, erwartet 2", hidden)
	}
	if len(shown) != 2 || shown[0].Name != "sda" || shown[1].Name != "sdb" {
		t.Fatalf("falsche sichtbare Liste: %+v", shown)
	}
	// all=true: echte zuerst, virtuelle dahinter
	all, hidden := Visible(list, true)
	if hidden != 0 || len(all) != 4 {
		t.Fatalf("all: hidden=%d len=%d", hidden, len(all))
	}
	if all[0].Name != "sda" || all[1].Name != "sdb" || all[2].Name != "loop0" || all[3].Name != "loop1" {
		t.Fatalf("Reihenfolge falsch: %v %v %v %v", all[0].Name, all[1].Name, all[2].Name, all[3].Name)
	}
}

func TestVirtualMediaType(t *testing.T) {
	v := Info{Virtual: true, Transport: "loop"}
	if v.MediaType() != "virtuell" {
		t.Fatalf("MediaType = %q", v.MediaType())
	}
}
