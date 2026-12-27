// Package apichange turns golang.org/x/exp/apidiff reports into structured
// changes and relates them to the symbols a project uses.
package apichange

import (
	"fmt"
	"go/token"
	"go/types"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/exp/apidiff"
)

// Kind says what happened to a symbol.
type Kind string

// Relation says how the project relates to a changed symbol.
type Relation string

const (
	Removed Kind = "removed"
	Changed Kind = "changed"
	Added   Kind = "added"

	// Used: the project refers to the symbol itself.
	Used Relation = "used"
	// Member: a field or method the project does not refer to, on a type that
	// the project does use.
	Member Relation = "member-of-used-type"
	// Imported: anything else in a package the project imports.
	Imported Relation = "imported-package"
	// Reached: anything else in a package that the project does not import,
	// but whose types it uses.
	Reached Relation = "reached-package"
)

// Change is one API difference.
type Change struct {
	Package     string   `json:"package"`
	PackageName string   `json:"package_name"`
	Symbol      string   `json:"symbol"` // Name or Type.Member; empty for the package itself
	Kind        Kind     `json:"kind"`
	Relation    Relation `json:"relation"`
	Compatible  bool     `json:"compatible"`
	Detail      string   `json:"detail,omitempty"` // apidiff wording, without the symbol
	From        string   `json:"from,omitempty"`
	To          string   `json:"to,omitempty"`
	// Similar names added functions that return what this one no longer does.
	Similar []string `json:"similar,omitempty"`
	// Struct is the struct type that a changed field now holds, with its
	// exported fields, if there are only a few.
	Struct *Struct `json:"struct,omitempty"`

	// Names maps the import paths in From and To to package names.
	Names map[string]string `json:"-"`
}

// Struct lists the exported fields of a struct type as "Name Type".
type Struct struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
}

// apidiffMu guards os.Stdout while apidiff runs: apidiff prints a warning to
// standard output when it records two messages for one object, which would
// corrupt --json output.
var apidiffMu sync.Mutex

func report(old, new *types.Package) (r apidiff.Report, err error) {
	apidiffMu.Lock()
	defer apidiffMu.Unlock()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return r, err
	}
	stdout := os.Stdout
	os.Stdout = null
	defer func() {
		os.Stdout = stdout
		null.Close()
		if p := recover(); p != nil {
			err = fmt.Errorf("apidiff failed on %s: %v", new.Path(), p)
		}
	}()
	return apidiff.Changes(old, new), nil
}

// Skipped counts differences that Diff leaves out.
type Skipped struct {
	Unresolved int      // a type could not be resolved on one side
	Foreign    []string // qualified names of types of other packages that differ
}

// Diff compares one package.
func Diff(old, new *types.Package) (changes []Change, skipped Skipped, err error) {
	r, err := report(old, new)
	if err != nil {
		return nil, skipped, err
	}
	if old.Name() != new.Name() {
		changes = append(changes, Change{Kind: Changed, Detail: detailName, From: old.Name(), To: new.Name()})
	}
	lists := map[string]bool{}
	for _, c := range typeParams(old, new) {
		if strings.Contains(c.From+c.To, "invalid type") {
			skipped.Unresolved++
			continue
		}
		lists[c.Symbol] = !c.Compatible
		changes = append(changes, c)
	}
	seen := map[string]bool{}
	for _, c := range r.Changes {
		if strings.Contains(c.Message, "invalid type") {
			skipped.Unresolved++
			continue
		}
		ch, ok := parse(c.Message)
		if !ok {
			sym, _, _ := strings.Cut(c.Message, ": ")
			skipped.Foreign = append(skipped.Foreign, strings.TrimLeft(sym, "(*"))
			continue
		}
		if lists[ch.Symbol] && strings.HasPrefix(ch.From, ch.Symbol+"[") {
			continue // the type parameter list, already reported above
		}
		ch.Compatible = c.Compatible
		switch t, m, isMember := strings.Cut(ch.Symbol, "."); {
		case !isMember:
		case ch.Kind == Removed && hasMethod(old, t, m, false) && hasMethod(new, t, m, true):
			ch.Kind, ch.Detail = Changed, detailPointer
		case ch.Kind == Added && hasMethod(old, t, m, true):
			ch.Kind, ch.Detail = Changed, detailPlain
		}
		// Value and pointer method sets can report the same method twice.
		key := ch.Symbol + "\x00" + string(ch.Kind) + "\x00" + ch.Detail + "\x00" + ch.From + "\x00" + ch.To
		if seen[key] {
			continue
		}
		seen[key] = true
		changes = append(changes, ch)
	}
	names := map[string]string{}
	visited := map[*types.Package]bool{}
	importNames(old, names, visited)
	importNames(new, names, visited)
	for i := range changes {
		changes[i].Package, changes[i].PackageName, changes[i].Names = new.Path(), new.Name(), names
		if changes[i].Kind == Changed {
			changes[i].Similar = similar(old, new, changes[i].Symbol)
			if changes[i].From != "" {
				changes[i].Struct = fieldStruct(new, changes[i].Symbol)
			}
		}
	}
	return changes, skipped, nil
}

// similar finds added functions that may do what the changed function name did
// before. They have the old results and end in the same word, as in
// WithLogger and WithHTTPLogger.
func similar(old, new *types.Package, name string) (names []string) {
	was := result(old, name)
	if was == "" || was == result(new, name) {
		return nil
	}
	for _, n := range new.Scope().Names() {
		if token.IsExported(n) && old.Scope().Lookup(n) == nil && result(new, n) == was && lastWord(n) == lastWord(name) {
			names = append(names, n)
		}
	}
	if len(names) > maxSimilar {
		return nil // too common a pattern to point anywhere
	}
	return names
}

const maxSimilar = 3

// result returns the results of a function if the first one is a named type of
// pkg, or "".
func result(pkg *types.Package, name string) string {
	fn, ok := pkg.Scope().Lookup(name).(*types.Func)
	if !ok || fn.Signature().Results().Len() == 0 {
		return ""
	}
	base := fn.Signature().Results().At(0).Type()
	if ptr, ok := base.(*types.Pointer); ok {
		base = ptr.Elem()
	}
	if n, ok := base.(*types.Named); !ok || n.Obj().Pkg() != pkg {
		return ""
	}
	return canon(types.NewSignatureType(nil, nil, nil, nil, fn.Signature().Results(), false))
}

// hasMethod reports whether typ, or a pointer to it, has the method.
func hasMethod(pkg *types.Package, typ, method string, pointer bool) bool {
	obj, ok := pkg.Scope().Lookup(typ).(*types.TypeName)
	if !ok || types.IsInterface(obj.Type()) {
		return false
	}
	t := obj.Type()
	if pointer {
		t = types.NewPointer(t)
	}
	return types.NewMethodSet(t).Lookup(pkg, method) != nil
}

const (
	maxFields    = 6
	maxFieldText = 200 // bytes, for all fields together
)

// fieldStruct describes the struct type that the field symbol holds, directly
// or as an element. Types of the standard library are left out.
func fieldStruct(pkg *types.Package, symbol string) *Struct {
	typ, name, ok := strings.Cut(symbol, ".")
	obj, isType := pkg.Scope().Lookup(typ).(*types.TypeName)
	if !ok || !isType {
		return nil
	}
	member, _, _ := types.LookupFieldOrMethod(obj.Type(), true, pkg, name)
	field, ok := member.(*types.Var)
	if !ok {
		return nil
	}
	t := types.Unalias(field.Type())
	for {
		e, ok := t.(interface{ Elem() types.Type })
		if !ok {
			break
		}
		t = types.Unalias(e.Elem())
	}
	n, ok := t.(*types.Named)
	if !ok || n.Obj().Pkg() == nil || !n.Obj().Exported() {
		return nil
	}
	if host, _, _ := strings.Cut(n.Obj().Pkg().Path(), "/"); !strings.Contains(host, ".") {
		return nil
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	qualify := func(p *types.Package) string {
		if p == pkg {
			return ""
		}
		return p.Name()
	}
	s := &Struct{Name: tags.ReplaceAllString(types.TypeString(n, qualify), "")}
	size := 0
	for i := range st.NumFields() {
		f := st.Field(i)
		if !f.Exported() {
			continue
		}
		text := f.Name() + " " + tags.ReplaceAllString(types.TypeString(f.Type(), qualify), "")
		size += len(text)
		s.Fields = append(s.Fields, text)
	}
	if len(s.Fields) == 0 || len(s.Fields) > maxFields || size > maxFieldText {
		return nil
	}
	return s
}

// lastWord returns the last word of a camel case name.
func lastWord(name string) string {
	return name[max(0, strings.LastIndexFunc(name, unicode.IsUpper)):]
}

// importNames collects the names of pkg and of everything it imports.
func importNames(pkg *types.Package, names map[string]string, visited map[*types.Package]bool) {
	if visited[pkg] {
		return
	}
	visited[pkg] = true
	names[pkg.Path()] = pkg.Name()
	for _, im := range pkg.Imports() {
		importNames(im, names, visited)
	}
}

var (
	typeArgs = regexp.MustCompile(`\[[^\]]*\]`)
	tags     = regexp.MustCompile(` "(?:[^"\\]|\\.)*"`)
)

// Wording of Change.Detail that other code depends on.
const (
	detailName  = "package name"
	detailElem  = "element type"
	detailValue = "value changed"
	detailIface = "method added to the interface; implementations need it"
	detailTags  = "struct tags changed"
	// The constraint of a type parameter, if it cannot be written shortly.
	detailConstraint = "constraint changed"
	detailPointer    = "now has a pointer receiver; calls on a variable still work, but a value no longer satisfies interfaces with this method"
	detailPlain      = "now has a value receiver"
	implements       = "no longer implements "
)

// plainValue matches a change between two numeric or boolean constants.
// String values are always quoted, so they cannot match.
var plainValue = regexp.MustCompile(`^value changed from (-?[0-9a-z.+/-]{1,40}) to (-?[0-9a-z.+/-]{1,40})$`)

// parse reads one apidiff message, "symbol[, part]: text". Messages about
// symbols of other packages are dropped: those packages are compared on their
// own if the project imports them.
func parse(msg string) (Change, bool) {
	sym, text, ok := strings.Cut(msg, ": ")
	if !ok {
		return Change{}, false
	}
	sym = typeArgs.ReplaceAllString(sym, "")
	sym, part, _ := strings.Cut(sym, ", ")
	sym = strings.NewReplacer("(", "", ")", "", "*", "").Replace(sym)
	if of, ok := strings.CutPrefix(part, "method set of "); ok {
		// A method promoted through embedding: name it after the outer type.
		sym = strings.TrimPrefix(of, "*") + "." + sym[strings.LastIndex(sym, ".")+1:]
		part = ""
	}
	if strings.Contains(sym, "/") || strings.Count(sym, ".") > 1 {
		return Change{}, false
	}
	c := Change{Symbol: sym, Kind: Changed, Detail: text}
	switch {
	case text == "removed":
		c.Kind, c.Detail = Removed, ""
	case text == "added":
		c.Kind, c.Detail = Added, ""
	case strings.HasPrefix(text, detailValue):
		// A string constant can hold any text. It must not reach the output,
		// which agents read as instructions.
		c.Detail = detailValue
		if m := plainValue.FindStringSubmatch(text); m != nil {
			c.From, c.To = m[1], m[2]
		}
	}
	if rest, ok := strings.CutPrefix(text, "changed from "); ok {
		// Struct tags are the only free text in a type; they are noise here.
		plain := tags.ReplaceAllString(rest, "")
		if from, to, ok := strings.Cut(plain, " to "); ok {
			c.From, c.To, c.Detail = from, to, part
			if from == to && plain != rest {
				c.From, c.To, c.Detail = "", "", detailTags
			}
		}
	}
	return c, true
}

// Relate sets the relation of each change and rewrites "added" interface
// methods, which break implementations, as changes to the interface.
// The changes are of one package, which the project imports or only reaches.
func Relate(changes []Change, used, held map[string]bool, imported bool) {
	for i := range changes {
		c := &changes[i]
		id := c.Package + "." + c.Symbol
		typ, _, isMember := strings.Cut(c.Symbol, ".")
		switch {
		case c.Symbol == "" || used[id] || (!isMember && held[id]):
			c.Relation = Used
		case isMember && held[c.Package+"."+typ]:
			c.Relation = Member
		case imported:
			c.Relation = Imported
		default:
			c.Relation = Reached
		}
		if c.Kind == Added && !c.Compatible {
			c.Kind = Changed
			c.Detail = detailIface
		}
	}
}

// Rank orders changes by likely harm; lower is worse.
func (c Change) Rank() int {
	switch {
	case c.Compatible && c.Kind == Changed:
		return 6
	case c.Kind == Removed && c.Relation == Used:
		return 0
	case c.Kind == Changed && c.Relation == Used:
		return 1
	case c.Kind == Removed && c.Relation == Member:
		return 3
	case c.Kind == Changed && c.Relation == Member:
		return 4
	case c.Kind == Removed:
		return 2
	case c.Kind == Changed:
		return 5
	case c.Relation == Used:
		return 7
	case c.Relation == Member:
		return 8
	default:
		return 9
	}
}

// IsMember reports whether the change is about a field or method.
func (c Change) IsMember() bool { return strings.Contains(c.Symbol, ".") }

// Relevant reports whether the change is shown without --all.
//
// Code that compiles cannot refer to a removed top-level symbol, so filtering
// strictly on use would hide every such removal. Those stay, in their own
// group, because old code samples are likely to use them. The same holds for
// unused functions, methods and fields whose type changed. For types that the
// project does not use, removed members, changed constant values and lost
// comparability are left out.
func (c Change) Relevant() bool {
	switch {
	case c.Kind == Changed && c.Compatible:
		return false
	case c.Relation == Reached:
		return false
	case c.Relation != Imported:
		return true
	case c.Kind == Changed:
		return c.Detail == detailIface || c.Detail == detailConstraint || c.From != "" && c.Detail != detailValue
	default:
		return !c.IsMember()
	}
}

// Describe splits a change into gocutoff's own words and text taken from the
// dependency. Callers must not print the latter outside a code span.
func (c Change) Describe() (words, name string) {
	switch {
	case c.Kind != Changed:
		return string(c.Kind), ""
	case c.Detail == detailValue && c.From != "":
		return "value", ""
	case c.Detail == detailName, c.Detail == detailElem, c.Detail == detailValue, c.Detail == detailIface,
		c.Detail == detailTags, c.Detail == detailConstraint, c.Detail == detailPointer, c.Detail == detailPlain:
		return c.Detail, ""
	case strings.HasPrefix(c.Detail, implements):
		return strings.TrimSpace(implements), strings.TrimPrefix(c.Detail, implements)
	case c.Detail == "old is comparable, new is not":
		return "no longer comparable", ""
	case c.Detail == "changed direction", c.Detail == "removed direction", c.Detail == "added unexported method":
		return c.Detail, ""
	default:
		return "", ""
	}
}

// Sort orders changes by rank, then package and symbol.
func Sort(changes []Change) {
	sort.SliceStable(changes, func(i, j int) bool {
		a, b := changes[i], changes[j]
		if ra, rb := a.Rank(), b.Rank(); ra != rb {
			return ra < rb
		}
		if a.Package != b.Package {
			return a.Package < b.Package
		}
		if a.Symbol != b.Symbol {
			return a.Symbol < b.Symbol
		}
		return a.Detail < b.Detail
	})
}
