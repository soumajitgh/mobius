//go:build !linux && !darwin

package terminal

func processName(int) string { return "" }
