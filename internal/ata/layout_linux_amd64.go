//go:build linux && amd64

package ata

import "unsafe"

// Compile-Zeit-Prüfung: Strukturgrößen müssen exakt den Kernel-Headern entsprechen
// (sizeof(struct sg_io_hdr) = 88, sizeof(struct nvme_passthru_cmd) = 72).
var (
	_ [88 - unsafe.Sizeof(sgIOHdr{})]byte
	_ [unsafe.Sizeof(sgIOHdr{}) - 88]byte
	_ [72 - unsafe.Sizeof(nvmePassthru{})]byte
	_ [unsafe.Sizeof(nvmePassthru{}) - 72]byte
)
