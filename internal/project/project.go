package project

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/tools/go/packages"

	"github.com/phamviet86/public-gocutoff/internal/gocmd"
)

// Dep is one direct dependency as the build list selects it.
type Dep struct {
	Path    string
	Version string
	Time    time.Time // zero if unknown
	Replace *Replace

	// Packages maps each imported package path of the dependency to its
	// types. The value is nil if the current version has no such package.
	Packages map[string]*types.Package
	// Reached holds further packages of the dependency that the project does
	// not import but whose types it uses, for example through an alias or as
	// the result of a call.
	Reached map[string]*types.Package
}

// Replace describes a replace directive in effect for a dependency.
type Replace struct {
	Path    string
	Version string // empty for a local directory
}

// Local reports whether the replacement is a directory.
func (r *Replace) Local() bool { return r.Version == "" }

// Project is a loaded module and its use of direct dependencies.
type Project struct {
	Dir      string
	Deps     []*Dep
	Warnings []string

	// Used holds "pkgpath.Name" and "pkgpath.Type.Member" for each symbol the
	// project refers to, including references that no longer resolve.
	Used map[string]bool
	// Held holds "pkgpath.Type" for each named type that the project names or
	// that is the type of one of its expressions.
	Held map[string]bool

	seen map[string]*types.Package // packages of used symbols and held types
}

// Open loads the module in dir. The project's go.mod and go.sum are copied to
// a temporary directory and passed with -modfile, so the originals cannot be
// changed.
func Open(ctx context.Context, dir string) (*Project, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no go.mod in %s", dir)
	} else if err != nil {
		return nil, err
	}
	mf, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return nil, err
	}

	tmp, err := os.MkdirTemp("", "gocutoff-mod-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	modCopy := filepath.Join(tmp, "go.mod")
	if err := os.WriteFile(modCopy, data, 0o644); err != nil {
		return nil, err
	}
	if sum, err := os.ReadFile(filepath.Join(dir, "go.sum")); err == nil {
		if err := os.WriteFile(filepath.Join(tmp, "go.sum"), sum, 0o644); err != nil {
			return nil, err
		}
	}
	flags := []string{"-mod=readonly", "-modfile=" + modCopy}

	p := &Project{Dir: dir, Used: map[string]bool{}, Held: map[string]bool{}, seen: map[string]*types.Package{}}
	p.resolveDeps(ctx, mf, flags)
	if len(p.Deps) == 0 {
		return p, nil
	}
	pkgs, err := Load(ctx, dir, Env(), true, dir, flags, []string{"./..."})
	if err != nil {
		return nil, fmt.Errorf("loading packages: %w", err)
	}
	p.collect(pkgs)
	return p, nil
}

// importedIndirect returns the requirements that go.mod marks as indirect
// although a file of the main module imports them. "go get" writes that mark,
// and it stays until "go mod tidy" runs. Like tidy, this ignores build tags.
func importedIndirect(dir string, mf *modfile.File) map[string]bool {
	found := map[string]bool{}
	marked := false
	for _, r := range mf.Require {
		marked = marked || r.Indirect
	}
	if !marked {
		return found
	}
	filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil // the package loader reports unreadable files
		}
		name := e.Name()
		if e.IsDir() {
			if path == dir {
				return nil
			}
			if name == "vendor" || name == "testdata" || name[0] == '.' || name[0] == '_' {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir // another module
			}
			return nil
		}
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".go") || name[0] == '.' || name[0] == '_' {
			return nil
		}
		f, _ := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if f == nil {
			return nil
		}
		for _, spec := range f.Imports {
			imp, _ := strconv.Unquote(spec.Path.Value)
			var best *modfile.Require
			for _, r := range mf.Require {
				if (imp == r.Mod.Path || strings.HasPrefix(imp, r.Mod.Path+"/")) && (best == nil || len(r.Mod.Path) > len(best.Mod.Path)) {
					best = r
				}
			}
			if best != nil && best.Indirect {
				found[best.Mod.Path] = true
			}
		}
		return nil
	})
	return found
}

// resolveDeps finds the selected version of each direct requirement. If the go
// command cannot build the module graph, the versions written in go.mod are
// used: since Go 1.17 a tidy go.mod lists the selected versions.
func (p *Project) resolveDeps(ctx context.Context, mf *modfile.File, flags []string) {
	byPath := map[string]*Dep{}
	args := append([]string{"list", "-m", "-e", "-json"}, flags...)
	imported := importedIndirect(p.Dir, mf)
	for _, r := range mf.Require {
		if r.Indirect && !imported[r.Mod.Path] {
			continue
		}
		d := &Dep{Path: r.Mod.Path, Version: r.Mod.Version, Packages: map[string]*types.Package{}, Reached: map[string]*types.Package{}}
		for _, rep := range mf.Replace {
			if rep.Old.Path == r.Mod.Path && (rep.Old.Version == "" || rep.Old.Version == r.Mod.Version) {
				d.Replace = &Replace{Path: rep.New.Path, Version: rep.New.Version}
			}
		}
		p.Deps = append(p.Deps, d)
		byPath[d.Path] = d
		args = append(args, d.Path)
	}
	sort.Slice(p.Deps, func(i, j int) bool { return p.Deps[i].Path < p.Deps[j].Path })
	if len(p.Deps) == 0 {
		return
	}
	out, err := gocmd.Run(ctx, p.Dir, Env(), args...)
	var mods []gocmd.Module
	if err == nil {
		mods, err = gocmd.DecodeModules(out)
	}
	if err != nil {
		p.Warnings = append(p.Warnings, "could not read the build list, using the versions in go.mod: "+firstLine(err.Error()))
	}
	for _, m := range mods {
		d := byPath[m.Path]
		if d == nil || m.Version == "" {
			continue
		}
		d.Version, d.Replace = m.Version, nil
		if m.Time != nil {
			d.Time = *m.Time
		}
		if m.Replace != nil {
			d.Replace = &Replace{Path: m.Replace.Path, Version: m.Replace.Version}
			d.Time = time.Time{}
			if m.Replace.Time != nil {
				d.Time = *m.Replace.Time
			}
		}
	}
	for _, d := range p.Deps {
		if v := d.Current(); d.Time.IsZero() && module.IsPseudoVersion(v) {
			d.Time, _ = module.PseudoVersionTime(v)
		}
	}
}

// Current is the version whose code is built, or "" for a local directory.
func (d *Dep) Current() string {
	if d.Replace != nil {
		return d.Replace.Version
	}
	return d.Version
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// owner returns the direct dependency that should provide an import path.
func (p *Project) owner(path string) *Dep {
	var best *Dep
	for _, d := range p.Deps {
		if (path == d.Path || strings.HasPrefix(path, d.Path+"/")) && (best == nil || len(d.Path) > len(best.Path)) {
			best = d
		}
	}
	return best
}

func (p *Project) collect(roots []*packages.Package) {
	errs := 0
	for _, pkg := range roots {
		if strings.HasSuffix(pkg.PkgPath, ".test") {
			continue // generated test main
		}
		if len(pkg.Errors) > 0 {
			if errs == 0 {
				p.Warnings = append(p.Warnings, "the project does not type-check cleanly, first error: "+firstLine(pkg.Errors[0].Error()))
			}
			errs++
		}
		for _, f := range pkg.Syntax {
			for _, im := range f.Imports {
				path, err := strconv.Unquote(im.Path.Value)
				if err != nil {
					continue
				}
				dep := pkg.Imports[path]
				if dep != nil && dep.Module != nil && dep.Types != nil && len(dep.GoFiles) > 0 {
					if d := p.owner(path); d != nil && dep.Module.Path == d.Path {
						d.Packages[path] = dep.Types
					}
				} else if d := p.owner(path); d != nil {
					if _, ok := d.Packages[path]; !ok {
						d.Packages[path] = nil
					}
				}
			}
			if pkg.TypesInfo != nil {
				p.uses(pkg.TypesInfo, f)
			}
		}
	}

	modules := map[string]string{} // package path to module path
	packages.Visit(roots, nil, func(pkg *packages.Package) {
		if pkg.Module != nil {
			modules[pkg.PkgPath] = pkg.Module.Path
		}
	})
	for path, pkg := range p.seen {
		d := p.owner(path)
		if d == nil || modules[path] != d.Path {
			continue
		}
		if _, imported := d.Packages[path]; !imported {
			d.Reached[path] = pkg
		}
	}
}

func symbol(pkg *types.Package, name string) string { return pkg.Path() + "." + name }

// named strips pointers and aliases and returns the origin named type, if any.
func named(t types.Type) *types.TypeName {
	if t == nil {
		return nil
	}
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil {
		return n.Origin().Obj()
	}
	return nil
}

func (p *Project) holdName(tn *types.TypeName) {
	p.Held[symbol(tn.Pkg(), tn.Name())] = true
	p.seen[tn.Pkg().Path()] = tn.Pkg()
}

// hold records the named types that t is made of.
func (p *Project) hold(t types.Type) {
	for t != nil {
		if tn := named(t); tn != nil {
			p.holdName(tn)
			return
		}
		switch u := types.Unalias(t).(type) {
		case *types.Slice:
			t = u.Elem()
		case *types.Array:
			t = u.Elem()
		case *types.Map:
			p.hold(u.Key())
			t = u.Elem()
		case *types.Chan:
			t = u.Elem()
		case *types.Pointer:
			t = u.Elem()
		default:
			return
		}
	}
}

func (p *Project) useMember(t types.Type, member string) {
	if tn := named(t); tn != nil {
		p.Used[symbol(tn.Pkg(), tn.Name())+"."+member] = true
		p.seen[tn.Pkg().Path()] = tn.Pkg()
	}
}

func (p *Project) uses(info *types.Info, f *ast.File) {
	ast.Inspect(f, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok {
			if tv, ok := info.Types[e]; ok {
				p.hold(tv.Type)
			}
		}
		switch n := n.(type) {
		case *ast.Ident:
			obj := info.Uses[n]
			if obj == nil || obj.Pkg() == nil {
				return true
			}
			if tn, ok := obj.(*types.TypeName); ok {
				p.holdName(tn)
				p.hold(tn.Type())
			}
			if obj.Parent() == obj.Pkg().Scope() {
				p.Used[symbol(obj.Pkg(), obj.Name())] = true
			}
			p.hold(obj.Type())
			if fn, ok := obj.(*types.Func); ok {
				// The arguments may be untyped or unnamed, such as a function
				// literal, so look at the parameters as well.
				for i := range fn.Signature().Params().Len() {
					p.hold(fn.Signature().Params().At(i).Type())
				}
				if recv := fn.Signature().Recv(); recv != nil {
					p.useMember(recv.Type(), fn.Name())
				}
			}
		case *ast.SelectorExpr:
			p.selector(info, n)
		case *ast.CompositeLit:
			t := info.TypeOf(n)
			for _, el := range n.Elts {
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if key, ok := kv.Key.(*ast.Ident); ok {
						p.useMember(t, key.Name)
					}
				}
			}
		}
		return true
	})
}

func (p *Project) selector(info *types.Info, n *ast.SelectorExpr) {
	if x, ok := n.X.(*ast.Ident); ok {
		if pn, ok := info.Uses[x].(*types.PkgName); ok {
			// Recorded by name even if it does not resolve, so that code still
			// written against a removed symbol is noticed.
			p.Used[symbol(pn.Imported(), n.Sel.Name)] = true
			return
		}
	}
	sel := info.Selections[n]
	if sel == nil {
		p.useMember(info.TypeOf(n.X), n.Sel.Name)
		return
	}
	// Record the member under the selected type and under each embedded type
	// on the way to it, because the API diff may report either.
	t := sel.Recv()
	p.useMember(t, n.Sel.Name)
	for _, i := range sel.Index()[:len(sel.Index())-1] {
		if ptr, ok := types.Unalias(t).Underlying().(*types.Pointer); ok {
			t = ptr.Elem()
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return
		}
		t = st.Field(i).Type()
		p.useMember(t, n.Sel.Name)
	}
}
