package sysrepair

import "os"

func copyOwner(string, os.FileInfo) error { return nil }

func owner(os.FileInfo) (uid, gid int) { return 0, 0 }

func syncDir(string) error { return nil } // Windows kennt das bei Ordnern nicht
