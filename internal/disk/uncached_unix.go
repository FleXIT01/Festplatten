//go:build !windows

package disk

import "os"

func openUncached(path string) (*os.File, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	_ = f.Sync()
	_ = dropCache(f) // was schon im Speicher liegt, verwerfen; setNoCache allein liest es sonst teils von dort
	return f, setNoCache(f), nil
}
