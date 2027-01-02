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

func within(pkg, root string) bool { return pkg == root || strings.HasPrefix(pkg, root+"/") }

// isFeatureCore reports whether pkg is domain/business logic under internal/modules (not an HTTP adapter).
func isFeatureCore(pkg string) bool {
	return within(pkg, "modules") && !isFeatureHTTP(pkg)
}

// isFeatureHTTP reports whether pkg is a module's HTTP transport adapter (any
// httpapi or editorproxy subpackage under internal/modules).
func isFeatureHTTP(pkg string) bool {
	if !strings.HasPrefix(pkg, "modules/") {
		return false
	}
	parts := strings.Split(pkg, "/")
	last := parts[len(parts)-1]
	return len(parts) >= 3 && (last == "httpapi" || last == "editorproxy")
}

// moduleName returns "<f>" for "modules/<f>/..." or "".
func moduleName(pkg string) string {
	rest, ok := strings.CutPrefix(pkg, "modules/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	return name
}

// boundary names the rule that pkg breaks by importing dep, or returns "".
func boundary(pkg, dep string) string {
	in := func(roots ...string) bool {
		return slices.ContainsFunc(roots, func(root string) bool { return within(dep, root) })
	}
	switch {
	case isFeatureCore(pkg) && (in("app", "config", "httpkit", "restapi", "webui") || isFeatureHTTP(dep)):
		return "feature core does not depend on HTTP, configuration, or the application"
	case isFeatureHTTP(pkg) && in("app", "restapi", "webui"):
		return "module HTTP adapters do not depend on app, router assembly, or webui"
	case isFeatureHTTP(pkg) && isFeatureHTTP(dep) && moduleName(pkg) != moduleName(dep):
		return "module HTTP adapters do not import other modules' HTTP adapters"
	case within(pkg, "modules") && !within(pkg, "modules/llm") && in("modules/llm/eino"):
		return "only llm uses its Eino adapter"
	case within(pkg, "httpkit") && in("app", "restapi", "webui"):
		return "httpkit does not depend on the application, router, or webui"
	case pkg == "httpkit" && within(dep, "modules"):
		return "httpkit core does not depend on feature modules"
	case within(pkg, "restapi") && in("app"):
		return "the API router does not know the application"
	case within(pkg, "webui"):
		return "webui only serves files"
	case within(pkg, "platform") && !in("platform"):
		return "platform depends on no other layer"
	case within(pkg, "runtime") && in("app", "config", "httpkit", "restapi", "webui"):
		return "the runtime does not depend on HTTP, configuration or the application"
	case within(pkg, "runtime") && within(dep, "modules"):
		return "the runtime does not depend on features"
	}
	return ""
}

func TestBoundaryRules(t *testing.T) {
	for _, tc := range []struct {
		pkg, dep string
		ok       bool
	}{
		{"modules/project", "restapi", false},
		{"modules/project", "httpkit", false},
		{"modules/project", "modules/project/httpapi", false},
		{"modules/identity", "httpkit/middleware", false},
		{"modules/gitprovider", "config", false},
		{"modules/session", "modules/project", true},
		{"modules/session", "modules/llm/eino", false},
		{"modules/llm/filestore", "modules/llm", true},
		{"modules/project/httpapi", "modules/project", true},
		{"modules/project/httpapi", "httpkit", true},
		{"modules/project/httpapi", "modules/session/httpapi", false},
		{"modules/session/task/httpapi", "modules/session/task", true},
		{"modules/session/task/httpapi", "modules/project/httpapi", false},
		{"modules/session/task", "modules/session/task/httpapi", false},
		{"modules/gitprovider/httpapi", "modules/gitprovider", true},
		{"modules/preferences", "httpkit", false},
		{"modules/project/httpapi", "restapi", false},
		{"modules/project/httpapi", "app", false},
		{"modules/session/editorproxy", "httpkit/middleware", true},
		{"modules/session/editorproxy", "restapi", false},
		{"httpkit", "modules/project", false},
		{"httpkit/middleware", "restapi", false},
		{"restapi", "modules/project/httpapi", true},
		{"restapi", "modules/session/editorproxy", true},
		{"restapi", "app", false},
		{"restapi", "webui", true},
		{"webui", "restapi", false},
		{"modules/session", "webui", false},
		{"platform/database", "modules/session", false},
		{"runtime/sandbox", "modules/project", false},
		{"runtime/sandbox", "modules/monitoring", false},
		{"runtime/runner/browser", "modules/session", false},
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
