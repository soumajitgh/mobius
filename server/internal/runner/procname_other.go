//go:build !linux && !darwin

package runner

func processName(int) string { return "" }
