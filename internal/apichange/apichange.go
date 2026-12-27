// Package apichange turns golang.org/x/exp/apidiff reports into structured
// changes and relates them to the symbols a project uses.
package apichange

import (
	"fmt"
	"go/types"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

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

// Diff compares one package. It also returns how many differences were left
// out because a type could not be resolved on one side.
func Diff(old, new *types.Package) (changes []Change, unresolved int, err error) {
	r, err := report(old, new)
	if err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	for _, c := range r.Changes {
		if strings.Contains(c.Message, "invalid type") {
			unresolved++
			continue
		}
		ch, ok := parse(c.Message)
		if !ok {
			continue
		}
		ch.Package, ch.PackageName, ch.Compatible = new.Path(), new.Name(), c.Compatible
		// Value and pointer method sets can report the same method twice.
		key := ch.Symbol + "\x00" + string(ch.Kind) + "\x00" + ch.Detail + "\x00" + ch.From + "\x00" + ch.To
		if seen[key] {
			continue
		}
		seen[key] = true
		changes = append(changes, ch)
	}
	return changes, unresolved, nil
}

var (
	typeArgs = regexp.MustCompile(`\[[^\]]*\]`)
	tags     = regexp.MustCompile(` "(?:[^"\\]|\\.)*"`)
)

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
	} else if part != "" {
		text = part + " " + text
	}
	if strings.Contains(sym, "/") || strings.Count(sym, ".") > 1 {
		return Change{}, false
	}
	c := Change{Symbol: sym, Kind: Changed, Detail: text}
	switch text {
	case "removed":
		c.Kind, c.Detail = Removed, ""
	case "added":
		c.Kind, c.Detail = Added, ""
	}
	if rest, ok := strings.CutPrefix(text, "changed from "); ok {
		// Struct tags are the only free text in a type; they are noise here.
		rest = tags.ReplaceAllString(rest, "")
		if from, to, ok := strings.Cut(rest, " to "); ok {
			c.From, c.To, c.Detail = from, to, ""
		}
	}
	return c, true
}

// Relate sets the relation of each change and rewrites "added" interface
// methods, which break implementations, as changes to the interface.
func Relate(changes []Change, used, held map[string]bool) {
	for i := range changes {
		c := &changes[i]
		id := c.Package + "." + c.Symbol
		typ, _, isMember := strings.Cut(c.Symbol, ".")
		switch {
		case used[id] || (!isMember && held[id]):
			c.Relation = Used
		case isMember && held[c.Package+"."+typ]:
			c.Relation = Member
		default:
			c.Relation = Imported
		}
		if c.Kind == Added && !c.Compatible {
			c.Kind = Changed
			c.Detail = "method added to the interface; implementations need it"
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
		return 2
	case c.Kind == Changed && c.Relation == Member:
		return 3
	case c.Kind == Removed:
		return 4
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
// group, because old code samples are likely to use them.
func (c Change) Relevant() bool {
	switch {
	case c.Kind == Changed && c.Compatible:
		return false
	case c.Relation != Imported:
		return true
	default:
		return c.Kind != Changed && !c.IsMember()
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
