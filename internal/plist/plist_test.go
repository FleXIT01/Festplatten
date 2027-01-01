package plist

import (
	"reflect"
	"strings"
	"testing"
)

const sample = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple Computer//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>name</key><string>a &lt;b&gt;</string>
<key>n</key><integer>0x10</integer><key>ja</key><true/><key>nein</key><false/>
<key>d</key><data> SGFs
 bG8= </data>
<key>l</key><array><string>x</string><dict><key>y</key><string>z</string></dict><string>w</string></array>
</dict></plist>`

func TestParse(t *testing.T) {
	d, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := Dict{"name": "a <b>", "n": int64(16), "ja": true, "nein": false, "d": []byte("Hallo"), "l": []any{"x", Dict{"y": "z"}, "w"}}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("%#v", d)
	}
	if d.Str("name") != "a <b>" || d.Int("n") != 16 || len(d.Strings("l")) != 2 || d.Dicts("l")[0].Str("y") != "z" || d.Str("n") != "" || d.Dict("x") != nil {
		t.Error("Zugriff auf die Werte stimmt nicht")
	}
	for i := range sample {
		if i < strings.Index(sample, "</dict></plist>") {
			if _, err := Parse(strings.NewReader(sample[:i])); err == nil {
				t.Fatalf("abgeschnitten bei %d ohne Fehler gelesen", i)
			}
		}
	}
	if _, err := Parse(strings.NewReader("<plist><dict>" + strings.Repeat("<key>a</key><dict>", 100))); err == nil {
		t.Error("zu tief verschachtelt ohne Fehler")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(sample)
	f.Fuzz(func(t *testing.T, s string) { _, _ = Parse(strings.NewReader(s)) })
}
