package disk

import (
	"os"
	"testing"
)

func FuzzPlist(f *testing.F) {
	f.Add([]byte(`<plist><dict><key>a</key><array><integer>1</integer><true/></array></dict></plist>`))
	f.Fuzz(func(t *testing.T, data []byte) { ParsePlist(data) })
}

// Ausgaben anderer Programme: Nichts darin darf zum Absturz führen.
func FuzzLinkOutput(f *testing.F) {
	for _, name := range []string{"link_ioreg.plist", "link_sata.json", "link_nvme.json"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		ioregUSBLink(b, "disk4")
		profilerSATALink(b, "disk0")
		profilerNVMeLink(b, "disk4")
		SATAIdentifyLink(b)
	})
}
