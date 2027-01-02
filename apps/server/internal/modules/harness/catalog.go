// Package harness keeps the coding harnesses sessions run up to date. The
// sandbox image bundles one version of each; this package installs newer ones
// beside it, checks them before sessions use them, and goes back when one fails.
package harness

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"golang.org/x/mod/semver"
)

//go:embed catalog.json
var catalogJSON []byte

// Source types.
const (
	sourceNPM    = "npm"
	sourceGitHub = "github"
)

// Origin is where a harness publishes its versions.
type Origin struct {
	Type string `json:"type"`
	// Package is the npm package.
	Package string `json:"package,omitempty"`
	// Repository is the GitHub repository, and Asset the release file to
	// install, with {arch} for the architecture.
	Repository string `json:"repository,omitempty"`
	Asset      string `json:"asset,omitempty"`
}

// Entry is one harness in the catalogue.
type Entry struct {
	Source Origin `json:"source"`
	// Bundled is the version the sandbox image of this release includes.
	Bundled string `json:"bundled"`
	// Blocked lists versions no server installs, because they are known to
	// break sessions.
	Blocked []string `json:"blocked"`
}

// Catalog returns the managed harnesses by kind.
func Catalog() (map[string]Entry, error) {
	var catalog map[string]Entry
	if err := json.Unmarshal(catalogJSON, &catalog); err != nil {
		return nil, fmt.Errorf("parse harness catalogue: %w", err)
	}
	for kind, entry := range catalog {
		if err := entry.validate(); err != nil {
			return nil, fmt.Errorf("harness catalogue: %s: %w", kind, err)
		}
	}
	return catalog, nil
}

func (e Entry) validate() error {
	switch e.Source.Type {
	case sourceNPM:
		if e.Source.Package == "" {
			return errors.New("missing npm package")
		}
	case sourceGitHub:
		if e.Source.Repository == "" || e.Source.Asset == "" {
			return errors.New("missing GitHub repository or asset")
		}
	default:
		return fmt.Errorf("unknown source %q", e.Source.Type)
	}
	for _, version := range append([]string{e.Bundled}, e.Blocked...) {
		if !stable(version) {
			return fmt.Errorf("%q is not a release version", version)
		}
	}
	return nil
}

func (e Entry) blocks(version string) bool { return slices.Contains(e.Blocked, version) }

// stable reports whether version is a complete x.y.z version that is not a
// prerelease.
func stable(version string) bool {
	v := "v" + version
	return protocol.ValidHarnessVersion(version) && semver.IsValid(v) && semver.Canonical(v) == v && semver.Prerelease(v) == ""
}

// newer reports whether version a is newer than b.
func newer(a, b string) bool { return semver.Compare("v"+a, "v"+b) > 0 }
