//go:build !linux

package proc

// AdoptOrphans and ReapDescendants are no-ops outside Linux containers.
func AdoptOrphans()    {}
func ReapDescendants() {}
