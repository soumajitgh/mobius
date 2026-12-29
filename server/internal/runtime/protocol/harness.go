package protocol

import (
	"path"
	"regexp"
)

// HarnessRoot holds the harness versions the server installed, mounted
// read-only: each version is in <harness>/<version>, with its programs in bin.
const HarnessRoot = "/var/lib/mobius-harnesses"

// HarnessCheckCommand starts a harness once and opens a session, without a
// prompt. It reads a StartRequest line and writes one ready or error Event.
const HarnessCheckCommand = "harness-check"

var harnessVersion = regexp.MustCompile(`^[0-9]+(\.[0-9A-Za-z][0-9A-Za-z+-]*)*$`)

// ValidHarnessVersion reports whether version can name a version directory.
func ValidHarnessVersion(version string) bool {
	return len(version) <= 64 && harnessVersion.MatchString(version)
}

// HarnessBinary returns the path in a container of one of a harness's
// programs: from an installed version, or from the image when version is empty.
func HarnessBinary(harness, version, name string) string {
	if version == "" {
		return path.Join("/usr/local/bin", name)
	}
	return path.Join(HarnessRoot, harness, version, "bin", name)
}
