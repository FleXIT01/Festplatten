//go:build windows

package ata

import (
	"testing"
	"unsafe"
)

// Größen laut Windows-SDK (x64 bzw. x86).
func TestWindowsLayouts(t *testing.T) {
	want := map[uintptr][2]uintptr{8: {48, 56}, 4: {40, 44}}[unsafe.Sizeof(uintptr(0))]
	if s := unsafe.Sizeof(ataPassThroughEx{}); s != want[0] {
		t.Fatalf("sizeof(ATA_PASS_THROUGH_EX) = %d, erwartet %d", s, want[0])
	}
	if s := unsafe.Sizeof(scsiPassThrough{}); s != want[1] {
		t.Fatalf("sizeof(SCSI_PASS_THROUGH) = %d, erwartet %d", s, want[1])
	}
}
