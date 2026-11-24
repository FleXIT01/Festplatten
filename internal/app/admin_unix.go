//go:build !windows

package app

import "os"

func isAdmin() bool { return os.Geteuid() == 0 }
