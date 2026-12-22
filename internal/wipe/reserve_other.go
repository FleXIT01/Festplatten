//go:build !linux

package wipe

func fillReserve(dir, workDir string, block []byte) int64 { return 0 }
