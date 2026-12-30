package sysrepair

import (
	"encoding/binary"
	"fmt"
	"strings"
	"syscall"
)

var capBits = strings.Fields("chown dac_override dac_read_search fowner fsetid kill setgid setuid setpcap linux_immutable net_bind_service " +
	"net_broadcast net_admin net_raw ipc_lock ipc_owner sys_module sys_rawio sys_chroot sys_ptrace sys_pacct sys_admin sys_boot sys_nice " +
	"sys_resource sys_time sys_tty_config mknod lease audit_write audit_control setfcap mac_override mac_admin syslog wake_alarm block_suspend " +
	"audit_read perfmon bpf checkpoint_restore")

// parseCaps versteht die Schreibweise aus rpm, z. B. „cap_net_admin,cap_net_raw=ep“.
func parseCaps(s string) ([]byte, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "= "))
	i := strings.IndexAny(s, "=+")
	if i < 0 || strings.ContainsAny(s, " \t") {
		return nil, fmt.Errorf("%w: %q", errCaps, s)
	}
	var mask uint64
	for _, n := range strings.Split(s[:i], ",") {
		bit := -1
		for b, k := range capBits {
			if n == "cap_"+k {
				bit = b
			}
		}
		if bit < 0 {
			return nil, fmt.Errorf("%w: %q", errCaps, s)
		}
		mask |= 1 << uint(bit)
	}
	var perm, inh uint64
	magic := uint32(0x02000000)
	for _, f := range s[i+1:] {
		switch f {
		case 'e':
			magic |= 1
		case 'p':
			perm = mask
		case 'i':
			inh = mask
		default:
			return nil, fmt.Errorf("%w: %q", errCaps, s)
		}
	}
	out := make([]byte, 20)
	for i, v := range []uint32{magic, uint32(perm), uint32(inh), uint32(perm >> 32), uint32(inh >> 32)} {
		binary.LittleEndian.PutUint32(out[i*4:], v)
	}
	return out, nil
}

func setCaps(p, caps string) error {
	b, err := parseCaps(caps)
	if err != nil {
		return err
	}
	return syscall.Setxattr(p, "security.capability", b, 0)
}
