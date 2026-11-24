//go:build windows && amd64

package ata

import "unsafe"

// Compile-Zeit-Prüfung gegen die Windows-SDK-Layouts (x64):
// sizeof(ATA_PASS_THROUGH_EX) = 48, sizeof(SCSI_PASS_THROUGH) = 56.
var (
	_ [48 - unsafe.Sizeof(ataPassThroughEx{})]byte
	_ [unsafe.Sizeof(ataPassThroughEx{}) - 48]byte
	_ [56 - unsafe.Sizeof(scsiPassThrough{})]byte
	_ [unsafe.Sizeof(scsiPassThrough{}) - 56]byte
)
