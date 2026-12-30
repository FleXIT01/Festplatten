package sysrepair

import "os"

func copyOwner(string, os.FileInfo) error { return nil }

func owner(os.FileInfo) (uid, gid int) { return 0, 0 }
