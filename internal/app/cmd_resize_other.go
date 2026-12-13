//go:build !windows

package app

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/resize"
)

func windowsResize(dev string, t *part.Table, wants []resize.Want, o umbauOpts) error {
	return fmt.Errorf("nur unter Windows")
}
