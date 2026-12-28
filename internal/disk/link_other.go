//go:build !linux && !darwin && !windows

package disk

// LinkOf ist hier nicht bekannt.
func LinkOf(*Info) Link { return Link{} }
