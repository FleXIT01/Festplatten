//go:build !linux

package app

import "errors"

// Das Live-System ist ein Linux.
func saveToLiveStick([][2]string) (int, error) { return 0, errors.New("nur im fpt-Live-System") }
