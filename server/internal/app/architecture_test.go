package app_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestImportBoundaries(t *testing.T) {
	const prefix = "github.com/soumajitgh/mobius/server/internal/"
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
		source := strings.TrimPrefix(filepath.ToSlash(path), "../")
		for _, imp := range file.Imports {
			name, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			dep, ok := strings.CutPrefix(name, prefix)
			if !ok {
				continue
			}
			for _, rule := range []struct{ from, to string }{
				{"modules", "transport"}, {"modules", "app"}, {"modules", "integrations/llm/eino"},
				{"platform", "modules"}, {"platform", "transport"}, {"platform", "app"},
				{"transport/api", "transport/spa"}, {"transport/spa", "transport/api"},
				{"transport/api", "transport/editor"}, {"transport/editor", "transport/api"},
				{"runtime/runner", "modules"}, {"runtime/runner", "transport"},
			} {
				if strings.HasPrefix(source, rule.from+"/") && (dep == rule.to || strings.HasPrefix(dep, rule.to+"/")) {
					t.Errorf("%s imports %s across an architecture boundary", source, dep)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
