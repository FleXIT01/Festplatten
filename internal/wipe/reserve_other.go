//go:build !linux

package wipe

func fillReserve(dir, workDir string, block []byte, stop *int32) int64 { return 0 }
