//go:build linux

package mem

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSystemLinux: meminfo und die Grenzen von Containern beider Fassungen, auch wenn erst die Gruppe darüber begrenzt.
func TestSystemLinux(t *testing.T) {
	const info = "MemTotal: 4096000 kB\nMemFree: 100 kB\nMemAvailable: 2048000 kB\nSwapFree: 1024 kB\n"
	for name, c := range map[string]struct {
		files              map[string]string
		total, avail, swap int64
	}{
		"ohne Grenze": {map[string]string{"proc/meminfo": info, "proc/self/cgroup": "0::/a\n", "sys/fs/cgroup/a/memory.max": "max\n"},
			4096000 << 10, 2048000 << 10, 1 << 20},
		"Fassung 2, Gruppe darüber": {map[string]string{"proc/meminfo": info, "proc/self/cgroup": "0::/a/b\n",
			"sys/fs/cgroup/a/b/memory.max": "max\n", "sys/fs/cgroup/a/memory.max": "268435456\n",
			"sys/fs/cgroup/a/memory.current": "200000000\n", "sys/fs/cgroup/a/memory.stat": "anon 5\ninactive_file 50000000\nactive_file 1000\nfile_dirty 300\nfile_writeback 200\n"},
			268435456, 268435456 - 200000000 + 50000500, 0},
		"Fassung 1": {map[string]string{"proc/meminfo": info, "proc/self/cgroup": "5:cpu,cpuacct:/\n4:memory:/x\n",
			"sys/fs/cgroup/memory/x/memory.limit_in_bytes": "268435456\n", "sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n",
			"sys/fs/cgroup/memory/x/memory.usage_in_bytes": "200000000\n", "sys/fs/cgroup/memory/x/memory.stat": "total_inactive_file 1000\n"},
			268435456, 268435456 - 200000000 + 1000, 0},
		"alter Kernel": {map[string]string{"proc/meminfo": "MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 300 kB\nShmem: 40 kB\n"},
			1000 << 10, 410 << 10, 0},
	} {
		root = t.TempDir()
		for f, s := range c.files {
			p := filepath.Join(root, f)
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if s, ok := system(); !ok || s != (state{c.total, c.avail, c.swap}) {
			t.Errorf("%s: %+v", name, s)
		}
	}
	root = ""
}
