package terminal

import (
	"os"
	"strconv"
	"strings"
)

// processName is the command name of a process, as ps shows it.
func processName(pid int) string {
	comm, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(comm))
}
