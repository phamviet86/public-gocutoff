package apichange

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"strings"
	"testing"
)

func check(t *testing.T, src string) *types.Package {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", "package p\n"+src, 0)
	if err != nil {
		t.Fatal(err)
	}
	conf := types.Config{Importer: importer.Default()}
	pkg, err := conf.Check("example.test/p", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func TestDiff(t *testing.T) {
	old := check(t, `
type inner struct{}
func (inner) Promoted() {}
type Outer struct{ inner }
type T struct { F int; G struct{ X int "json:\"x to y\"" } }
func (*T) M(a int) {}
type List[K any] struct{}
func (*List[K]) Push(k K) {}
type I interface{ A() }
const C = "a"
func Gone() {}
`)
	new := check(t, `
type inner struct{}
type Outer struct{ inner }
type T struct { F string; G struct{ Y int } }
func (*T) M(a string) {}
type List[K any] struct{}
type I interface{ A(); B() }
const C = "b"
func Fresh() {}
`)
	changes, unresolved, err := Diff(old, new)
	if err != nil || unresolved != 0 {
		t.Fatalf("Diff: %v, %d unresolved", err, unresolved)
	}
	Relate(changes, map[string]bool{"example.test/p.T.M": true}, map[string]bool{"example.test/p.T": true, "example.test/p.I": true})
	Sort(changes)
	var got []string
	for _, c := range changes {
		got = append(got, fmt.Sprintf("%s %s %s|%s|%s|%s", c.Relation, c.Kind, c.Symbol, c.From, c.To, c.Detail))
	}
	want := []string{
		`used changed T.M|func(int)|func(string)|`,
		`member-of-used-type changed I.B|||method added to the interface; implementations need it`,
		`member-of-used-type changed T.F|int|string|`,
		`member-of-used-type changed T.G|struct{X int}|struct{Y int}|`,
		`imported-package removed Gone|||`,
		`imported-package removed List.Push|||`,
		`imported-package removed Outer.Promoted|||`,
		`imported-package changed C|||value changed from "a" to "b"`,
		`imported-package added Fresh|||`,
	}
	if g, w := strings.Join(got, "\n"), strings.Join(want, "\n"); g != w {
		t.Errorf("got:\n%s\nwant:\n%s", g, w)
	}
	relevant := map[string]bool{}
	for _, c := range changes {
		relevant[c.Symbol] = c.Relevant()
	}
	for sym, want := range map[string]bool{"T.M": true, "T.F": true, "Gone": true, "Fresh": true, "C": false, "List.Push": false} {
		if relevant[sym] != want {
			t.Errorf("%s: Relevant() = %v, want %v", sym, relevant[sym], want)
		}
	}
}

// apidiff can print to os.Stdout; nothing of that may reach --json output.
func TestDiffKeepsStdoutClean(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = w
	// Field A moves into an embedded struct and changes type: apidiff records
	// both "removed" and "changed" for T.A, and prints a notice.
	old := check(t, "type T struct{ A int }")
	new := check(t, "type E struct{ A string }\ntype T struct{ E }")
	_, _, derr := Diff(old, new)
	restored := os.Stdout == w
	os.Stdout = saved
	w.Close()
	out, _ := io.ReadAll(r)
	if derr != nil || !restored || len(out) != 0 {
		t.Errorf("err %v, stdout restored %v, output %q", derr, restored, out)
	}
}

func TestParseSkipsOtherPackages(t *testing.T) {
	for _, msg := range []string{"other.test/q.T.F: removed", "./sub.T: removed", "no separator"} {
		if c, ok := parse(msg); ok {
			t.Errorf("parse(%q) = %+v, want it skipped", msg, c)
		}
	}
	c, ok := parse("Ch, element type: changed from int to string")
	if !ok || c.Symbol != "Ch" || c.Detail != "element type changed from int to string" {
		t.Errorf("parse(element type) = %+v, %v", c, ok)
	}
}
