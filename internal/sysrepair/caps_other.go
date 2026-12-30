//go:build !linux

package sysrepair

func setCaps(string, string) error { return errCaps }
