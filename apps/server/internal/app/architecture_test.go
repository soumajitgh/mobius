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
var layers = []string{"app", "config", "platform", "restapi", "runtime", "webui"}

func within(pkg, root string) bool { return pkg == root || strings.HasPrefix(pkg, root+"/") }

// isFeature reports whether pkg belongs to a feature, such as project.
func isFeature(pkg string) bool {
	return !slices.ContainsFunc(layers, func(layer string) bool { return within(pkg, layer) })
}

// boundary names the rule that pkg breaks by importing dep, or returns "".
func boundary(pkg, dep string) string {
	in := func(roots ...string) bool {
		return slices.ContainsFunc(roots, func(root string) bool { return within(dep, root) })
	}
	switch {
	case isFeature(pkg) && in("app", "config", "restapi", "webui"):
		return "features do not depend on HTTP, configuration or the application"
	case isFeature(pkg) && !within(pkg, "llm") && in("llm/eino"):
		return "only llm uses its Eino adapter"
	case within(pkg, "restapi") && in("app"):
		return "the API does not know the application"
	case strings.HasPrefix(pkg, "restapi/") && in("restapi") && !in("restapi/middleware"):
		return "the editor proxy and the middleware are independent of the API"
	case within(pkg, "webui"):
		return "webui only serves files"
	case within(pkg, "platform") && !in("platform"):
		return "platform depends on no other layer"
	case within(pkg, "runtime") && in("app", "config", "restapi", "webui"):
		return "the runtime does not depend on HTTP, configuration or the application"
	case within(pkg, "runtime") && isFeature(dep):
		return "the runtime does not depend on features"
	}
	return ""
}

func TestBoundaryRules(t *testing.T) {
	for _, tc := range []struct {
		pkg, dep string
		ok       bool
	}{
		{"project", "restapi", false},
		{"identity", "restapi/middleware", false},
		{"gitprovider", "config", false},
		{"session", "project", true},
		{"session", "llm/eino", false},
		{"llm/filestore", "llm", true},
		{"restapi", "project", true},
		{"restapi", "restapi/editorproxy", true},
		{"restapi", "app", false},
		{"restapi/editorproxy", "restapi/middleware", true},
		{"restapi/editorproxy", "restapi", false},
		{"restapi/middleware", "restapi", false},
		{"restapi", "webui", true},
		{"webui", "restapi", false},
		{"session", "webui", false},
		{"platform/database", "session", false},
		{"runtime/sandbox", "project", false},
		{"runtime/sandbox", "monitoring", false},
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
