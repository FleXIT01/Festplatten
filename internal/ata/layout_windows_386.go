//go:build windows && 386

package ata

import "unsafe"

// x86: sizeof(ATA_PASS_THROUGH_EX) = 40, sizeof(SCSI_PASS_THROUGH) = 44.
var (
	_ [40 - unsafe.Sizeof(ataPassThroughEx{})]byte
	_ [unsafe.Sizeof(ataPassThroughEx{}) - 40]byte
	_ [44 - unsafe.Sizeof(scsiPassThrough{})]byte
	_ [unsafe.Sizeof(scsiPassThrough{}) - 44]byte
)
