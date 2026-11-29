package cert

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Das PDF ist gültig (pdfinfo) und enthält alle Angaben samt Umlauten (pdftotext).
func TestPDFCertificate(t *testing.T) {
	for _, x := range []string{"pdfinfo", "pdftotext"} {
		if _, err := exec.LookPath(x); err != nil {
			t.Skipf("%s nicht installiert", x)
		}
	}
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	p := NewPayload("disk-wipe", "Festplatten-Toolkit", "test")
	p.Device = &DeviceSection{Model: "Samsung SSD 870 EVO", Serial: "S6PNNX0T123456", Size: 1e12, MediaType: "SSD", Transport: "SATA"}
	p.Standard, p.Result, p.Operator, p.Customer = "NIST SP 800-88 Clear (Zufall)", "ERFOLGREICH", "Mag. Jürgen Größ", "Österreichische Musterfirma"
	p.Computer = &ComputerSection{Vendor: "LENOVO", Model: "ThinkPad T14", Serial: "PF3ABC12"}
	files, err := Write(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	var pdfFile string
	for _, f := range files {
		if strings.HasSuffix(f, ".pdf") {
			pdfFile = f
		}
	}
	if pdfFile == "" {
		t.Fatal("keine PDF-Datei")
	}
	info, err := exec.Command("pdfinfo", pdfFile).CombinedOutput()
	if err != nil || !strings.Contains(string(info), "Pages:") || strings.Contains(string(info), "Syntax Error") {
		t.Fatalf("pdfinfo: %v\n%s", err, info)
	}
	txt, err := exec.Command("pdftotext", "-layout", pdfFile, "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Löschzertifikat", "ERFOLGREICH", "S6PNNX0T123456", "Mag. Jürgen Größ", "Österreichische Musterfirma", "ThinkPad T14", "Ed25519", p.CertificateID, "Unterschrift Bearbeiter"} {
		if !strings.Contains(string(txt), want) {
			t.Errorf("PDF ohne %q", want)
		}
	}
	os.WriteFile(filepath.Join(t.TempDir(), "x"), nil, 0o644)
}
