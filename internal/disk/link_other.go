//go:build !linux

package disk

// LinkOf ist hier nicht bekannt.
func LinkOf(*Info) Link { return Link{} }
