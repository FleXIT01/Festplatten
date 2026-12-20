//go:build !windows

package disk

// MountedVolume: ein eingehängtes Windows-Volume (nur unter Windows belegt).
type MountedVolume struct {
	Letter string
	Path   string
	Offset int64
}

// MountedVolumes ist nur unter Windows verfügbar.
func MountedVolumes(path string) []MountedVolume { return nil }
