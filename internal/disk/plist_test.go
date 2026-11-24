package disk

import "testing"

func TestPlist(t *testing.T) {
	x := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>
<key>AllDisks</key><array><string>disk0</string><string>disk0s1</string></array>
<key>Size</key><integer>500107862016</integer><key>SolidState</key><true/><key>Name</key><string>Macintosh HD</string></dict></plist>`
	v, err := ParsePlist([]byte(x))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]interface{})
	if PlistInt(m, "Size") != 500107862016 || PlistString(m, "Name") != "Macintosh HD" {
		t.Fatalf("%v", m)
	}
	if b, ok := PlistBool(m, "SolidState"); !ok || !b {
		t.Fatal("bool")
	}
	if len(m["AllDisks"].([]interface{})) != 2 {
		t.Fatal("array")
	}
}

func TestPartitionInheritsSystemFlag(t *testing.T) {
	list := []Info{
		{Path: "/dev/sda", Model: "SSD", Serial: "S1", System: true, SystemReason: "Wurzeldateisystem (/)",
			Partitions: []PartInfo{{Name: "sda2", Path: "/dev/sda2", Size: 100, Mountpoints: []string{"/"}}}},
		{Path: "/dev/sdb", Model: "USB", Serial: "U1", Partitions: []PartInfo{{Name: "sdb1", Path: "/dev/sdb1", Size: 50}}},
	}
	p := findInfoIn(list, "/dev/sda2")
	if p == nil || !p.System || p.Serial != "S1" || p.Size != 100 {
		t.Fatalf("Systempartition nicht geschützt: %+v", p)
	}
	q := findInfoIn(list, "/dev/sdb1")
	if q == nil || q.System || q.Serial != "U1" {
		t.Fatalf("Datenpartition falsch: %+v", q)
	}
}
