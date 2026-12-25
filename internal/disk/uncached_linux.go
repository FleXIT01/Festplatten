package disk

import "os"

func dropCache(f *os.File) error { return fadviseDontNeed(f.Fd()) }
