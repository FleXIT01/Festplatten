//go:build !linux

package atomicfile

// syncFS: nur unter Linux, sonst wird jede Datei für sich gesichert.
func syncFS(string) error { return nil }
