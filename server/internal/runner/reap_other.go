//go:build !linux

package runner

// The runner runs only in Linux containers; elsewhere these are no-ops.
func adoptOrphans()    {}
func reapDescendants() {}
