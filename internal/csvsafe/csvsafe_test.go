package csvsafe

import "testing"

func TestCell(t *testing.T) {
	for in, want := range map[string]string{
		"":                           "",
		"Platte":                     "Platte",
		`=HYPERLINK("http://x","a")`: `'=HYPERLINK("http://x","a")`,
		"+1+cmd|' /C calc'!A0":       "'+1+cmd|' /C calc'!A0",
		"-2+3":                       "'-2+3",
		"@SUM(A1)":                   "'@SUM(A1)",
		"\t=1":                       "'\t=1",
		"-5":                         "-5",
		"-1.5e3":                     "-1.5e3",
		"a=b":                        "a=b",
	} {
		if got := Cell(in); got != want {
			t.Errorf("Cell(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

func FuzzCell(f *testing.F) {
	f.Add("=1+1")
	f.Fuzz(func(t *testing.T, s string) {
		c := Cell(s)
		if c != "" && (c[0] == '=' || c[0] == '+' || c[0] == '-' || c[0] == '@' || c[0] == '\t' || c[0] == '\r') && !plainNumber.MatchString(c) {
			t.Fatalf("Cell(%q) = %q beginnt noch mit Formelzeichen", s, c)
		}
	})
}
