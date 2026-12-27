// Package project loads a Go module and records which dependency symbols it uses.
package project

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/phamviet86/public-gocutoff/internal/gocmd"
)

// loadMode type-checks everything from source. Export data would be faster,
// but it needs every dependency to compile, and a released binary cannot read
// export data written by a newer Go toolchain.
const loadMode = packages.LoadAllSyntax | packages.NeedModule

// Load type-checks patterns in dir. Function bodies are only kept for files
// under keepBodies, because only the API of dependencies matters.
func Load(ctx context.Context, dir string, env []string, tests bool, keepBodies string, flags, patterns []string) ([]*packages.Package, error) {
	return packages.Load(&packages.Config{
		Context:    ctx,
		Mode:       loadMode,
		Dir:        dir,
		Env:        env,
		Tests:      tests,
		BuildFlags: flags,
		ParseFile: func(fset *token.FileSet, name string, src []byte) (*ast.File, error) {
			f, err := parser.ParseFile(fset, name, src, parser.AllErrors|parser.SkipObjectResolution)
			if f != nil && (keepBodies == "" || !within(keepBodies, name)) {
				dropBodies(f)
			}
			return f, err
		},
	}, patterns...)
}

// dropBodies removes function bodies. go/types accepts a missing body except
// for init and for generic functions.
func dropBodies(f *ast.File) {
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Type.TypeParams == nil && fd.Name.Name != "init" {
			fd.Body = nil
		}
	}
}

func within(dir, name string) bool {
	rel, err := filepath.Rel(dir, name)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Env is the environment used to load the user's module.
func Env() []string { return gocmd.Env() }
