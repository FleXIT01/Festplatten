package app

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const startMenuInternet = `SOFTWARE\Clients\StartMenuInternet`

// systemBrowsers: Jeder Browser trägt sich unter Windows in dieser Liste ein (für alle oder nur für den Benutzer).
func systemBrowsers() []browser {
	var out []browser
	seen := map[string]bool{}
	for _, root := range []syscall.Handle{syscall.HKEY_CURRENT_USER, syscall.HKEY_LOCAL_MACHINE} {
		for _, id := range regSubkeys(root, startMenuInternet) {
			exe := strings.Trim(regDefault(root, startMenuInternet+`\`+id+`\shell\open\command`), `" `)
			if st, err := os.Stat(exe); seen[id] || err != nil || st.IsDir() || strings.EqualFold(id, "IEXPLORE.EXE") {
				continue // Internet Explorer: GitHub zeigt er nicht mehr an
			}
			name := regDefault(root, startMenuInternet+`\`+id)
			if name == "" {
				name = id
			}
			seen[id] = true
			out = append(out, browser{ID: id, Name: name, cmd: []string{exe, urlMark}})
		}
	}
	return sortBrowsers(out)
}

func regOpen(root syscall.Handle, path string) (syscall.Handle, bool) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var k syscall.Handle
	return k, syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ, &k) == nil
}

func regSubkeys(root syscall.Handle, path string) []string {
	k, ok := regOpen(root, path)
	if !ok {
		return nil
	}
	defer syscall.RegCloseKey(k)
	var out []string
	for i := uint32(0); i < 200; i++ {
		var buf [256]uint16
		n := uint32(len(buf))
		if syscall.RegEnumKeyEx(k, i, &buf[0], &n, nil, nil, nil, nil) != nil {
			break
		}
		out = append(out, syscall.UTF16ToString(buf[:]))
	}
	return out
}

// regDefault liest den Standardwert eines Schlüssels.
func regDefault(root syscall.Handle, path string) string {
	k, ok := regOpen(root, path)
	if !ok {
		return ""
	}
	defer syscall.RegCloseKey(k)
	var buf [1024]uint16
	n, typ := uint32(len(buf)*2-2), uint32(0)
	if syscall.RegQueryValueEx(k, nil, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil || typ != syscall.REG_SZ {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}
