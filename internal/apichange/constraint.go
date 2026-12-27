package apichange

import (
	"fmt"
	"go/types"
	"strings"
)

// apidiff ignores the type parameters of functions, and compares constraints
// of types by their methods only, so a change from any to comparable or to a
// union goes unnoticed. typeParams compares the type parameter lists of every
// exported function, type and alias, and the types that exported constraint
// interfaces accept.
func typeParams(old, new *types.Package) []Change {
	var out []Change
	for _, name := range old.Scope().Names() {
		o, n := old.Scope().Lookup(name), new.Scope().Lookup(name)
		if !o.Exported() || n == nil {
			continue
		}
		if c, ok := constraintChange(o, n, old, new); ok {
			out = append(out, c)
		}
		ol, ok1 := paramList(o)
		nl, ok2 := paramList(n)
		if !ok1 || !ok2 {
			continue
		}
		breaking, differs := compareLists(ol, nl)
		if !differs {
			continue
		}
		c := Change{Symbol: name, Kind: Changed, Compatible: !breaking, From: listString(ol, old, nil), To: listString(nl, new, nil)}
		if c.From == c.To {
			// Same names with another meaning, so write out what they accept.
			c.From, c.To = listString(ol, old, nl), listString(nl, new, ol)
		}
		if c.From == c.To {
			c.From, c.To, c.Detail = "", "", detailConstraint
		}
		out = append(out, c)
	}
	return out
}

// constraintChange compares what two versions of an interface accept as a type
// argument. Methods are left to apidiff. Accepting more types can break generic
// code that uses the interface as its own constraint, so any change counts.
func constraintChange(o, n types.Object, old, new *types.Package) (Change, bool) {
	_, ok1 := o.(*types.TypeName)
	_, ok2 := n.(*types.TypeName)
	if !ok1 || !ok2 || !types.IsInterface(o.Type()) || !types.IsInterface(n.Type()) {
		return Change{}, false
	}
	so, sn := setOf(o.Type()), setOf(n.Type())
	from, to := so.describe(old), sn.describe(new)
	so.methods, sn.methods = nil, nil
	if so.accepts(sn) && sn.accepts(so) {
		return Change{}, false
	}
	c := Change{Symbol: o.Name(), Kind: Changed, From: from, To: to}
	if from == to {
		c.From, c.To, c.Detail = "", "", detailConstraint
	}
	return c, true
}

func paramList(obj types.Object) (*types.TypeParamList, bool) {
	switch obj := obj.(type) {
	case *types.Func:
		return obj.Signature().TypeParams(), true
	case *types.TypeName:
		switch t := obj.Type().(type) {
		case *types.Alias:
			return t.TypeParams(), true
		case *types.Named:
			if !obj.IsAlias() {
				return t.TypeParams(), true
			}
		}
	}
	return nil, false
}

// listString writes a type parameter list. A constraint that accepts other
// types than the one in the same place of other is written out.
func listString(l *types.TypeParamList, pkg *types.Package, other *types.TypeParamList) string {
	if l.Len() == 0 {
		return "no type parameters"
	}
	parts := make([]string, l.Len())
	for i := range parts {
		tp := l.At(i)
		text := typeString(tp.Constraint(), pkg)
		if other != nil && i < other.Len() {
			if s, o := setOf(tp.Constraint()), setOf(other.At(i).Constraint()); !s.accepts(o) || !o.accepts(s) {
				text = s.describe(pkg)
			}
		}
		parts[i] = tp.Obj().Name() + " " + text
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func typeString(t types.Type, pkg *types.Package) string {
	return tags.ReplaceAllString(types.TypeString(t, types.RelativeTo(pkg)), "")
}

func compareLists(old, new *types.TypeParamList) (breaking, differs bool) {
	if old.Len() != new.Len() {
		return true, true
	}
	for i := range old.Len() {
		o, n := old.At(i).Constraint(), new.At(i).Constraint()
		so, sn := setOf(o), setOf(n)
		switch {
		case !sn.accepts(so):
			return true, true
		case !so.accepts(sn):
			differs = true
		}
	}
	return false, differs
}

// term is one element of a union.
type term struct {
	typ   types.Type
	tilde bool
}

func (t term) within(u term) bool {
	if canon(t.typ) == canon(u.typ) {
		return u.tilde || !t.tilde
	}
	return u.tilde && canon(t.typ.Underlying()) == canon(u.typ)
}

// typeSet describes the types that satisfy a constraint.
type typeSet struct {
	methods    map[string]string
	iface      *types.Interface // nil if the constraint is a plain type
	comparable bool
	terms      []term
	all        bool // no restriction by terms
}

func setOf(constraint types.Type) typeSet {
	iface, ok := constraint.Underlying().(*types.Interface)
	if !ok {
		return typeSet{terms: []term{{typ: constraint}}, comparable: types.Comparable(constraint)}
	}
	s := typeSet{methods: map[string]string{}, iface: iface, comparable: iface.IsComparable()}
	for i := range iface.NumMethods() {
		m := iface.Method(i)
		s.methods[methodName(m)] = canon(m.Type())
	}
	s.terms, s.all = termsOf(constraint)
	return s
}

// describe writes the set with all embedded interfaces resolved.
func (s typeSet) describe(pkg *types.Package) string {
	var parts []string
	if s.iface != nil {
		for i := range s.iface.NumMethods() {
			m := s.iface.Method(i)
			parts = append(parts, m.Name()+strings.TrimPrefix(typeString(m.Type(), pkg), "func"))
		}
	}
	if s.all && s.comparable {
		parts = append(parts, "comparable")
	}
	if !s.all {
		terms := make([]string, len(s.terms))
		for i, t := range s.terms {
			if t.tilde {
				terms[i] = "~"
			}
			terms[i] += typeString(t.typ, pkg)
		}
		parts = append(parts, strings.Join(terms, " | "))
	}
	return "interface{" + strings.Join(parts, "; ") + "}"
}

// termsOf returns the union terms of a constraint, or all if there are none.
func termsOf(t types.Type) (terms []term, all bool) {
	switch u := t.Underlying().(type) {
	case *types.Interface:
		all = true
		for i := range u.NumEmbeddeds() {
			sub, subAll := termsOf(u.EmbeddedType(i))
			switch {
			case subAll:
			case all:
				terms, all = sub, false
			default:
				terms = intersect(terms, sub)
			}
		}
		return terms, all
	case *types.Union:
		for i := range u.Len() {
			ut := u.Term(i)
			if types.IsInterface(ut.Type()) {
				sub, subAll := termsOf(ut.Type())
				if subAll {
					return nil, true
				}
				terms = append(terms, sub...)
				continue
			}
			terms = append(terms, term{ut.Type(), ut.Tilde()})
		}
		return terms, false
	default:
		return []term{{typ: t}}, false
	}
}

func intersect(a, b []term) []term {
	var out []term
	for _, x := range a {
		for _, y := range b {
			if x.within(y) {
				out = append(out, x)
			} else if y.within(x) {
				out = append(out, y)
			}
		}
	}
	return out
}

// accepts reports whether every type in t is also in s.
func (s typeSet) accepts(t typeSet) bool {
	if s.comparable && !t.comparable {
		return false
	}
	for name, sig := range s.methods {
		if t.methods[name] != sig {
			return false
		}
	}
	if s.all {
		return true
	}
	if t.all {
		return false
	}
	for _, x := range t.terms {
		ok := false
		for _, y := range s.terms {
			ok = ok || x.within(y)
		}
		if !ok {
			return false
		}
	}
	return true
}

func methodName(m *types.Func) string {
	if m.Exported() || m.Pkg() == nil {
		return m.Name()
	}
	return m.Pkg().Path() + "." + m.Name()
}

// canon writes a type so that equal strings mean corresponding types, even if
// the types come from separate loads. Named types are compared by path and
// name, and type parameters by position, not by name.
func canon(t types.Type) string {
	var b strings.Builder
	writeCanon(&b, t)
	return b.String()
}

func writeCanon(b *strings.Builder, t types.Type) {
	elem := func(prefix string, e types.Type) { b.WriteString(prefix); writeCanon(b, e) }
	tuple := func(tup *types.Tuple) {
		b.WriteByte('(')
		for i := range tup.Len() {
			writeCanon(b, tup.At(i).Type())
			b.WriteByte(',')
		}
		b.WriteByte(')')
	}
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		if p := t.Obj().Pkg(); p != nil {
			b.WriteString(p.Path() + ".")
		}
		b.WriteString(t.Obj().Name())
		for i := range t.TypeArgs().Len() {
			elem("|", t.TypeArgs().At(i))
		}
		b.WriteByte(';')
	case *types.TypeParam:
		fmt.Fprintf(b, "$%d", t.Index())
	case *types.Pointer:
		elem("*", t.Elem())
	case *types.Slice:
		elem("[]", t.Elem())
	case *types.Array:
		elem(fmt.Sprintf("[%d]", t.Len()), t.Elem())
	case *types.Map:
		elem("map[", t.Key())
		elem("]", t.Elem())
	case *types.Chan:
		elem(fmt.Sprintf("chan%d ", t.Dir()), t.Elem())
	case *types.Signature:
		b.WriteString("func")
		if t.Variadic() {
			b.WriteString("...")
		}
		tuple(t.Params())
		tuple(t.Results())
	case *types.Struct:
		b.WriteString("struct{")
		for i := range t.NumFields() {
			elem(fmt.Sprintf("%s %t %q ", t.Field(i).Name(), t.Field(i).Anonymous(), t.Tag(i)), t.Field(i).Type())
			b.WriteByte(';')
		}
		b.WriteByte('}')
	case *types.Interface:
		b.WriteString("interface{")
		for i := range t.NumMethods() { // sorted by go/types
			elem(methodName(t.Method(i))+" ", t.Method(i).Type())
			b.WriteByte(';')
		}
		if t.IsComparable() {
			b.WriteString("comparable;")
		}
		if terms, all := termsOf(t); !all {
			for _, x := range terms {
				elem(fmt.Sprintf("|%t ", x.tilde), x.typ)
			}
		}
		b.WriteByte('}')
	default: // basic types
		b.WriteString(t.String())
	}
}
