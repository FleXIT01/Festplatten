package sanitize

import (
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// Eine Partition als Ziel: keine Firmware-Löschung, auch keine Marker davor – der Befehl träfe das ganze Laufwerk.
func TestRefusePartition(t *testing.T) {
	defer func(f func(string) bool) { disk.IsPartition = f }(disk.IsPartition)
	for _, verified := range []bool{false, true} {
		s := newSim(t, "nvme", nil)
		disk.IsPartition = func(string) bool { return false }
		c, err := Detect(s)
		if err != nil {
			t.Fatal(err)
		}
		before := make([]byte, s.Size())
		if _, err := s.ReadAt(before, 0); err != nil {
			t.Fatal(err)
		}
		disk.IsPartition = func(string) bool { return true }
		run := Run
		if verified {
			run = RunVerified
		}
		r := run(s, c, "auto", "", 1)
		if r.Success || !strings.Contains(r.Error, "Partition") {
			t.Fatalf("verified=%v: %+v", verified, r)
		}
		after := make([]byte, len(before))
		if _, err := s.ReadAt(after, 0); err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Fatalf("verified=%v: Laufwerk verändert", verified)
		}
	}
}
