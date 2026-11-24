package disk

import "testing"

func FuzzPlist(f *testing.F) {
	f.Add([]byte(`<plist><dict><key>a</key><array><integer>1</integer><true/></array></dict></plist>`))
	f.Fuzz(func(t *testing.T, data []byte) { ParsePlist(data) })
}
