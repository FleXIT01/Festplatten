package app

import (
	"errors"
	"os"
	"runtime"
	"testing"
)

// Wurde in der Oberfläche ein anderes Laufwerk bestätigt als jetzt unter dem Namen steckt, repariert fpt nicht.
func TestSysRepairSameDrive(t *testing.T) {
	if os.Geteuid() != 0 || runtime.GOARCH != "amd64" {
		t.Skip("die Systemreparatur braucht root und amd64")
	}
	t.Setenv("FPT_SIM", "1")
	t.Setenv(expectEnv, "sim:ssd=EIN-ANDERES:123")
	for _, job := range []repairJob{{apply: true}, {undo: true}} {
		if err := repairSystems([]string{"sim:ssd"}, 0, job); !errors.Is(err, ErrOtherDrive) {
			t.Errorf("%+v: %v, erwartet ErrOtherDrive", job, err)
		}
	}
}
