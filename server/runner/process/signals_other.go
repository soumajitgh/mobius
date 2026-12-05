//go:build !linux

package process

import "os/exec"

const supportsProcesses = false

func startCommand(*exec.Cmd) error { return ErrUnsupportedPlatform }

func (*Supervisor) monitor(*Process, *exec.Cmd, error) {}
