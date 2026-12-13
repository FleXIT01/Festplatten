package app

import "testing"

// Der Partitionseditor darf nur Wünsche der Form NR:start=…,size=… durchreichen – keine Optionen
// (--force, --no-journal …) und keine weiteren Befehle.
func TestValidWant(t *testing.T) {
	for _, s := range []string{"2:start=1048576,size=20971520", "1:size=max", "3:start=10M", "12:size=1.5GiB"} {
		if !validWant(s) {
			t.Errorf("%q abgelehnt", s)
		}
	}
	for _, s := range []string{"", "2", "x:size=1", "2:size=", "2:force=1", "--force", "2:size=1;rm", "2:size=1 --no-journal", "-1:size=1", "2:start=1,size=-5", ":size=1"} {
		if validWant(s) {
			t.Errorf("%q angenommen", s)
		}
	}
}
