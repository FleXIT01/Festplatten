//go:build linux

package smart

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/disk"
)

func fallback(d disk.Device, r *Report) (*Report, error) {
	return nil, fmt.Errorf("kein Fallback verfügbar")
}
