//go:build !linux

package disk

func mappedInfo([]Info, string) *Info { return nil }
