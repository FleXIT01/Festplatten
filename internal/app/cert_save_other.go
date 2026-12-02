//go:build !linux

package app

import "fmt"

// mountForCerts: Außerhalb von Linux hängt das System USB-Sticks selbst ein – dann den Ordner angeben.
func mountForCerts(target string, force bool) (string, func() error, error) {
	return "", nil, fmt.Errorf("%s ist kein Ordner – bitte den Ordner des USB-Sticks angeben, z. B. E:\\ (Windows) oder /Volumes/STICK (Mac)", target)
}
