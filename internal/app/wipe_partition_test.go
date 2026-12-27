package app

import (
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/wipe"
)

// fpt wipe auf eine Partition darf nie die Firmware-Löschung planen – die leert das ganze Laufwerk.
func TestAutoPlanPartition(t *testing.T) {
	defer func(f func(string) bool) { disk.IsPartition = f }(disk.IsPartition)
	for _, kind := range []string{"ata", "nvme"} {
		s := ata.NewSimDrive(kind, 8<<20)
		s.Start()
		defer s.Close()
		inf := &disk.Info{Path: "/dev/x", Transport: kind, RotationalKnown: true}
		disk.IsPartition = func(string) bool { return false }
		if p := makeAutoPlan(s, inf, wipe.VerifyAll); p.Hardware == "" {
			t.Fatalf("%s: ganzes Laufwerk ohne Firmware-Löschung: %s %s", kind, p.Class.ID, p.NoHWReason)
		}
		disk.IsPartition = func(string) bool { return true }
		for _, p := range []*wipePlan{makeAutoPlan(s, inf, wipe.VerifyAll), manualPlan(s, inf, wipe.Methods["random"], wipe.VerifyAll, true, true)} {
			if p.Hardware != "" || p.Fallback != nil || p.RemoveHPA || p.Overwrite == nil {
				t.Fatalf("%s: %+v", kind, p)
			}
		}
	}
}
