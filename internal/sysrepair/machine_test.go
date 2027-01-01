//go:build linux

package sysrepair

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"os"
	"testing"
)

func elfHead(machine, class byte) []byte {
	b := make([]byte, 64)
	copy(b, "\x7fELF")
	b[4], b[18] = class, machine
	return b
}

// TestSystemArch: Ein System für einen anderen Prozessor darf fpt nicht anfassen, einzelne fremde Programme zählen nicht.
func TestSystemArch(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string][]byte
		want  string
	}{
		{"Raspberry Pi", map[string][]byte{"ls": elfHead(0xB7, 2), "cp": elfHead(0xB7, 2), "qemu": elfHead(0x3E, 2), "x.sh": []byte("#!/bin/sh\n")}, "arm64"},
		{"PC", map[string][]byte{"ls": elfHead(0x3E, 2)}, "amd64"},
		{"32 Bit mit 64-Bit-Kernel", map[string][]byte{"ls": elfHead(0x28, 1)}, "armhf"},
		{"alter PC", map[string][]byte{"ls": elfHead(0x03, 1)}, "i386"},
		{"alles Müll", map[string][]byte{"ls": bytes.Repeat([]byte{7}, 99)}, ""},
	} {
		root := t.TempDir()
		if err := os.MkdirAll(root+"/usr/bin", 0o755); err != nil {
			t.Fatal(err)
		}
		for n, b := range c.files {
			if err := os.WriteFile(root+"/usr/bin/"+n, b, 0o755); err != nil { // #nosec G306 -- Test
				t.Fatal(err)
			}
		}
		if got := SystemArch(root); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
		var other *OtherMachineError
		if err := checkMachine(root, "amd64"); errors.As(err, &other) != (c.want != "" && c.want != "amd64") {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	root := t.TempDir()
	if err := os.MkdirAll(root+"/usr/lib/aarch64-linux-gnu/x", 0o755); err != nil {
		t.Fatal(err)
	}
	if got := SystemArch(root); got != "arm64" {
		t.Errorf("nur noch der Ordner: %q", got)
	}
}

// TestARMKernel: roh, gepackt und als UEFI-Programm, jeweils heil und kaputt.
func TestARMKernel(t *testing.T) {
	raw := bytes.Repeat([]byte("kernel"), 30000)
	copy(raw[56:], "ARM\x64")
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	flip := append([]byte(nil), z.Bytes()...)
	flip[len(flip)/2] ^= 0xFF
	pe := make([]byte, 9000)
	copy(pe, "MZ\x00\x00zimg")
	binary.LittleEndian.PutUint32(pe[8:], 1000)
	binary.LittleEndian.PutUint32(pe[12:], 8000)
	var other bytes.Buffer
	w = gzip.NewWriter(&other)
	if _, err := w.Write(bytes.Repeat([]byte("kein Kernel "), 99)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		b    []byte
		ok   bool
	}{
		{"roh", raw, true}, {"gepackt", z.Bytes(), true}, {"UEFI", pe, true},
		{"gepackt, ein Byte falsch", flip, false}, {"gepackt, abgeschnitten", z.Bytes()[:z.Len()-9], false}, {"gepackt, etwas anderes", other.Bytes(), false},
		{"UEFI, abgeschnitten", pe[:8999], false}, {"Müll", bytes.Repeat([]byte{9}, 5000), false}, {"leer", nil, false},
	} {
		f := t.TempDir() + "/vmlinuz"
		if err := os.WriteFile(f, c.b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := checkImage(f); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestMachineNames(t *testing.T) {
	pe := make([]byte, 0x200)
	copy(pe, "MZ")
	pe[0x3C] = 0x80
	copy(pe[0x80:], "PE\x00\x00\x64\xAA")
	if !arm64.checkPE(pe) || amd64.checkPE(pe) {
		t.Error("ein Startprogramm für ARM muss zum Prozessor passen")
	}
	if arm64.boot() != "BOOTAA64.EFI" || amd64.boot() != "BOOTX64.EFI" || arm64.grub() != "grubaa64.efi" || amd64.sdboot() != "systemd-bootx64.efi" {
		t.Error("Namen der Startprogramme")
	}
}
