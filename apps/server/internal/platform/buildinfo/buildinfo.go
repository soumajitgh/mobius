// Package buildinfo reports the version a server binary was built as.
package buildinfo

import "runtime/debug"

// version is stamped by release builds with
// -ldflags "-X github.com/soumajitgh/mobius/apps/server/internal/platform/buildinfo.version=0.1.0+beta.1".
var version string

// Version returns the stamped release version. Without one, it returns the module
// version that Go recorded for the build, or "dev" for a local build.
func Version() string {
	if version != "" {
		return version
	}
	if build, ok := debug.ReadBuildInfo(); ok && build.Main.Version != "" && build.Main.Version != "(devel)" {
		return build.Main.Version
	}
	return "dev"
}
