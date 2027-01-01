package app_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// layers are the packages in internal that are not features.
var layers = []string{"app", "config", "platform", "runtime", "transport"}

func within(pkg, root string) bool { return pkg == root || strings.HasPrefix(pkg, root+"/") }

// isFeature reports whether pkg belongs to a feature, such as project.
func isFeature(pkg string) bool {
	return !slices.ContainsFunc(layers, func(layer string) bool { return within(pkg, layer) })
}

// isHTTP reports whether pkg serves a feature over HTTP: its API package, such
// as project/projectapi, or the session editor proxy.
func isHTTP(pkg string) bool {
	return isFeature(pkg) && strings.HasSuffix(pkg, "api") || within(pkg, "session/editor")
}

// boundary names the rule that pkg breaks by importing dep, or returns "".
func boundary(pkg, dep string) string {
	in := func(roots ...string) bool {
		return slices.ContainsFunc(roots, func(root string) bool { return within(dep, root) })
	}
	switch {
	case in("transport/apitest"):
		return "only tests use transport/apitest"
	case isFeature(pkg) && in("app"):
		return "features do not know the application"
	case isHTTP(pkg) && in("transport") && !in("transport/rest", "transport/middleware"):
		return "a feature's HTTP package uses only transport/rest and transport/middleware"
	case isFeature(pkg) && !isHTTP(pkg) && (in("transport", "config") || isHTTP(dep)):
		return "business logic does not depend on HTTP or configuration"
	case within(pkg, "session/editor") && isHTTP(dep), isHTTP(pkg) && in("session/editor"):
		return "the API and the editor proxy are independent"
	case isFeature(pkg) && !within(pkg, "llm") && in("llm/eino"):
		return "only llm uses its Eino adapter"
	case within(pkg, "transport/rest") && (isFeature(dep) || in("config")):
		return "transport/rest knows no feature"
	case within(pkg, "platform") && !in("platform"):
		return "platform depends on no other layer"
	case within(pkg, "runtime/runner") && (isFeature(dep) || in("transport", "config", "app")):
		return "the runner talks to the host only through runtime/protocol"
	}
	return ""
}

func TestBoundaryRules(t *testing.T) {
	for _, tc := range []struct {
		pkg, dep string
		ok       bool
	}{
		{"project", "transport/rest", false},
		{"project", "project/projectapi", false},
		{"project/projectapi", "transport/rest", true},
		{"project/projectapi", "transport/httpserver", false},
		{"gitprovider", "transport/middleware", false},
		{"gitprovider/gitapi", "transport/middleware", true},
		{"identity/identityapi", "llm/llmapi", true},
		{"session/sessionapi", "session/editor", false},
		{"session/editor", "session/sessionapi", false},
		{"session", "llm/eino", false},
		{"llm/sessionagent", "llm/eino", true},
		{"platform/database", "session", false},
		{"runtime/runner/browser", "session", false},
		{"runtime/runner/browser", "runtime/protocol", true},
	} {
		if rule := boundary(tc.pkg, tc.dep); (rule == "") != tc.ok {
			t.Errorf("boundary(%q, %q) = %q, want allowed = %t", tc.pkg, tc.dep, rule, tc.ok)
		}
	}
}

func TestImportBoundaries(t *testing.T) {
	const prefix = "github.com/soumajitgh/mobius/apps/server/internal/"
	const root = ".."
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		source := strings.TrimPrefix(filepath.ToSlash(filepath.Dir(path)), "../")
		for _, imp := range file.Imports {
			name, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			dep, ok := strings.CutPrefix(name, prefix)
			if !ok {
				continue
			}
			if rule := boundary(source, dep); rule != "" {
				t.Errorf("%s imports %s: %s", path, dep, rule)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
