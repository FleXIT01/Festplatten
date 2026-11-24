//go:build linux && amd64

package ata

import (
	"testing"
	"unsafe"
)

// Strukturgrößen müssen exakt den Kernel-Headern entsprechen.
func TestKernelLayouts(t *testing.T) {
	if s := unsafe.Sizeof(sgIOHdr{}); s != 88 {
		t.Fatalf("sizeof(sg_io_hdr) = %d, erwartet 88", s)
	}
	if s := unsafe.Sizeof(nvmePassthru{}); s != 72 {
		t.Fatalf("sizeof(nvme_passthru_cmd) = %d, erwartet 72", s)
	}
}
