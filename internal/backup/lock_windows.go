package backup

import (
	"syscall"
	"unsafe"
)

// bootID kennzeichnet diesen Rechner: die Kennung, die Windows beim Einrichten vergibt ("": nicht lesbar).
func bootID() string {
	path, _ := syscall.UTF16PtrFromString(`SOFTWARE\Microsoft\Cryptography`)
	name, _ := syscall.UTF16PtrFromString("MachineGuid")
	const wow64Key64 = 0x100 // auch das 32-Bit-fpt liest den echten Schlüssel
	var k syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_QUERY_VALUE|wow64Key64, &k) != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	var buf [128]uint16
	n, typ := uint32(len(buf)*2-2), uint32(0)
	if syscall.RegQueryValueEx(k, name, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil || typ != syscall.REG_SZ {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}

// processGone meldet nur dann true, wenn es den Prozess sicher nicht mehr gibt.
func processGone(pid int) bool {
	const queryLimited, invalidParameter, stillActive = 0x1000, syscall.Errno(87), 259
	h, err := syscall.OpenProcess(queryLimited, false, uint32(pid))
	if err != nil {
		return err == invalidParameter // so meldet Windows eine unbekannte Nummer
	}
	defer syscall.CloseHandle(h)
	var code uint32
	return syscall.GetExitCodeProcess(h, &code) == nil && code != stillActive
}
