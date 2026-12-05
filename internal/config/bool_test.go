package config

import "testing"

func TestParseBoolAndShowVirtual(t *testing.T) {
	for _, s := range []string{"ja", "an", "1", "true", "on", "ein"} {
		if b, err := ParseBool(s); err != nil || !b {
			t.Fatalf("%q sollte wahr sein: %v %v", s, b, err)
		}
	}
	for _, s := range []string{"nein", "aus", "0", "false", "off", ""} {
		if b, err := ParseBool(s); err != nil || b {
			t.Fatalf("%q sollte falsch sein: %v %v", s, b, err)
		}
	}
	if _, err := ParseBool("vielleicht"); err == nil {
		t.Fatal("ungültiger Wert sollte Fehler geben")
	}
	c := &Config{}
	if err := c.Set("show-virtual", "ja"); err != nil || !c.ShowVirtual {
		t.Fatalf("Set show-virtual: %v %v", err, c.ShowVirtual)
	}
	if err := c.Set("virtuelle", "aus"); err != nil || c.ShowVirtual {
		t.Fatalf("Set virtuelle aus: %v %v", err, c.ShowVirtual)
	}
}
