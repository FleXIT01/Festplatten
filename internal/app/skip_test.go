package app

import (
	"runtime"
	"testing"
)

// skipOnWindows überspringt Tests, deren Vorlage es unter Windows nicht geben kann (Grund angeben).
func skipOnWindows(t *testing.T, why string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("nicht unter Windows: " + why)
	}
}
