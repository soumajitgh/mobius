package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestCatalogMatchesImage fails when the catalogue names a bundled version the
// sandbox image does not install. make harness-catalog updates them together.
func TestCatalogMatchesImage(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join("..", "..", "..", "..", "..", "infra", "docker", "sandbox")
	dockerfile, err := os.ReadFile(filepath.Join(image, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	label := regexp.MustCompile(`(?m)^LABEL mobius\.sandbox\.harnesses="([^"]*)"$`).FindSubmatch(dockerfile)
	if label == nil {
		t.Fatal("the Dockerfile does not label the harness versions")
	}
	labelled := strings.Split(string(label[1]), ",")
	if len(labelled) != len(catalog) {
		t.Errorf("the Dockerfile labels %q, but the catalogue has %d harnesses", labelled, len(catalog))
	}
	for kind, entry := range catalog {
		if !slices.Contains(labelled, kind+"="+entry.Bundled) {
			t.Errorf("the Dockerfile labels %q, not %s=%s", labelled, kind, entry.Bundled)
		}
		if programs[kind] == "" {
			t.Errorf("%s has no installer", kind)
		}
		if entry.blocks(entry.Bundled) {
			t.Errorf("%s bundles the blocked version %s", kind, entry.Bundled)
		}
		if entry.Source.Type == sourceGitHub {
			// The image takes a harness from its publisher's image or, when there is
			// none, from the release archive.
			archive := "ARG " + strings.ToUpper(kind) + "_VERSION=" + entry.Bundled + "\n"
			if !strings.Contains(string(dockerfile), "FROM ghcr.io/"+entry.Source.Repository+":"+entry.Bundled+"@sha256:") && !strings.Contains(string(dockerfile), archive) {
				t.Errorf("the Dockerfile does not build %s from %s", kind, entry.Bundled)
			}
			continue
		}
		var manifest struct {
			Dependencies map[string]string `json:"dependencies"`
		}
		var lock struct {
			Packages map[string]struct {
				Version string `json:"version"`
			} `json:"packages"`
		}
		for name, into := range map[string]any{"package.json": &manifest, "package-lock.json": &lock} {
			data, err := os.ReadFile(filepath.Join(image, kind, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, into); err != nil {
				t.Fatalf("%s %s: %v", kind, name, err)
			}
		}
		if got := manifest.Dependencies[entry.Source.Package]; got != entry.Bundled {
			t.Errorf("%s package.json has %q, not %s", kind, got, entry.Bundled)
		}
		if got := lock.Packages["node_modules/"+entry.Source.Package].Version; got != entry.Bundled {
			t.Errorf("%s package-lock.json has %q, not %s", kind, got, entry.Bundled)
		}
	}
}

func TestStable(t *testing.T) {
	for version, want := range map[string]bool{
		"2.6.7": true, "0.120.1": true, "1.2": false, "1": false, "1.2.3-preview.1": false, "1.2.3+build": false,
		"v1.2.3": false, "": false, "../1.2.3": false, "1.2.3/..": false,
	} {
		if stable(version) != want {
			t.Errorf("stable(%q) = %v", version, !want)
		}
	}
}
