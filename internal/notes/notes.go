// Package notes renders scan results as a Markdown block for coding agents and
// maintains that block inside an existing file.
package notes

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/phamviet86/public-gocutoff/internal/apichange"
	"github.com/phamviet86/public-gocutoff/internal/scan"
)

const (
	// MaxAdded is how many added symbols are listed per module.
	MaxAdded = 12
	// maxType is the longest type shown, in bytes.
	maxType = 160
	// maxName is the longest symbol, path or version shown, in runes.
	maxName = 120
)

// Tokens approximates the number of model tokens in s as one per four bytes,
// rounded up. Real tokenizers differ, more so for code.
func Tokens(s string) int { return (len(s) + 3) / 4 }

// Sections of the block, most harmful first.
const (
	secUsed = iota
	secNew
	secRemoved
	secMember
	secChanged
	secAdded
	secCount
)

var titles = [secCount]string{
	secUsed:    "Changed or removed, and used in this project:",
	secMember:  "Other changes to types used in this project:",
	secChanged: "Changed, but not used in this project yet:",
	secNew:     "New to the model as a whole:",
	secRemoved: "Removed from packages imported here:",
	secAdded:   "Added since the baseline:",
}

// item is one note. Items of a grouped section share a line per group.
type item struct {
	section int
	module  int
	group   string
	text    string
	paths   []string // import paths of packages that the text names
}

// left counts notes that are not in the block, by reason.
type left struct {
	omitted  int // over the size limit
	unlisted int // more than MaxAdded added symbols
	hidden   int // incompatible, but unlikely to matter
}

// Render builds the block. Notes are taken in order of likely harm until the
// next one would push the block over s.MaxTokens; the rest are counted. The
// fixed text around the notes is always written, even over the limit.
func Render(res *scan.Result, s Settings) string {
	items, l := collect(res)
	if all := render(res, s, items, l); Tokens(all) <= s.MaxTokens {
		return all
	}
	// Rendered length grows with the number of notes, so search for the limit.
	first := func(n int) string {
		l.omitted = len(items) - n
		return render(res, s, items[:n], l)
	}
	return first(sort.Search(len(items), func(n int) bool { return Tokens(first(n+1)) > s.MaxTokens }))
}

func collect(res *scan.Result) (items []item, l left) {
	ref := refs(res)
	described := map[string]bool{}
	for i, m := range res.Modules {
		switch m.Status {
		case scan.NewMajor:
			items = append(items, item{section: secNew, module: i, text: fmt.Sprintf("%s %s: new major version, the model knows %s at best; do not assume the older major's API or import path.", code(m.Path), current(m), code(m.KnownMajor))})
		case scan.NewModule:
			items = append(items, item{section: secNew, module: i, text: fmt.Sprintf("%s %s: no release is old enough for the model to know it.", code(m.Path), current(m))})
		}
		added := 0
		for _, c := range m.Changes {
			if !c.Relevant() {
				if !c.Compatible && c.Relation == apichange.Imported {
					l.hidden++
				}
				continue
			}
			if c.Kind == apichange.Added && c.Symbol != "" {
				if added++; added > MaxAdded {
					l.unlisted++
					continue
				}
			}
			if c.Struct != nil {
				// Once is enough for fields of the same type.
				if id := c.Package + " " + c.Struct.Name; described[id] {
					c.Struct = nil
				} else {
					described[id] = true
				}
			}
			items = append(items, note(c, i, ref))
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].section < items[j].section })
	return items, l
}

func note(c apichange.Change, module int, ref map[string]string) item {
	if c.Symbol == "" {
		if c.Kind != apichange.Added {
			return item{section: secUsed, module: module, text: fmt.Sprintf("package %s: %s.", code(c.Package), Describe(c))}
		}
		return item{section: secNew, module: module, text: fmt.Sprintf("package %s: not in the baseline release.", code(c.Package))}
	}
	switch {
	case c.Kind == apichange.Added:
		return item{section: secAdded, module: module, group: c.Package, text: code(c.Symbol)}
	case c.Relation == apichange.Imported && c.Kind == apichange.Removed:
		return item{section: secRemoved, module: module, group: c.Package, text: code(c.Symbol)}
	}
	section := secUsed
	switch c.Relation {
	case apichange.Member:
		section = secMember
	case apichange.Imported:
		section = secChanged
	}
	text := Describe(c)
	return item{section: section, module: module, text: code(ref[c.Package]+"."+c.Symbol) + ": " + text + ".", paths: newPaths(c, text)}
}

// newPaths lists the packages of other modules or directories that the new
// type of c needs and that text only gives by name. The standard library is
// left out.
func newPaths(c apichange.Change, text string) (paths []string) {
	for _, q := range qualified.FindAllString(c.To, -1) {
		path := strings.TrimPrefix(strings.TrimSuffix(q, "."), "...")
		first, _, _ := strings.Cut(path, "/")
		name := c.Names[path]
		if name != "" && path != c.Package && strings.Contains(first, ".") && !strings.Contains(text, path+".") && strings.Contains(text, name+".") {
			paths = append(paths, path)
		}
	}
	return paths
}

// refs maps each package to its name, or to its import path if two reported
// packages share the name.
func refs(res *scan.Result) map[string]string {
	paths := map[string]map[string]bool{}
	for _, m := range res.Modules {
		for _, c := range m.Changes {
			if paths[c.PackageName] == nil {
				paths[c.PackageName] = map[string]bool{}
			}
			paths[c.PackageName][c.Package] = true
		}
	}
	ref := map[string]string{}
	for name, ps := range paths {
		for p := range ps {
			if ref[p] = name; len(ps) > 1 {
				ref[p] = p
			}
		}
	}
	return ref
}

func render(res *scan.Result, s Settings, items []item, l left) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("%s", Begin)
	line("%s", s.line())
	line("## Go dependency changes after %s", s.Cutoff)
	line("")
	line("Generated by gocutoff from an API diff; do not edit. Code written from memory may use the old API below. Check with `go doc <package>.<Symbol>`.")

	if len(items) == 0 && l.omitted == 0 && allChecked(res) {
		line("")
		line("No relevant API changes found in the direct dependencies.")
	}
	shown := map[int]bool{}
	for _, it := range items {
		shown[it.module] = true
	}
	first := true
	for i, m := range res.Modules {
		if !shown[i] || m.Status != scan.Compared {
			continue
		}
		if first {
			line("")
			line("Compared (baseline to current):")
			line("")
			first = false
		}
		line("- %s %s to %s", code(m.Path), code(m.Baseline), current(m))
	}
	for sec := range secCount {
		var lines []string
		at := map[string]int{} // line of each group
		for _, it := range items {
			if it.section != sec {
				continue
			}
			if i, ok := at[it.group]; ok && it.group != "" {
				lines[i] += ", " + it.text
				continue
			}
			at[it.group] = len(lines)
			if it.group != "" {
				it.text = code(it.group) + ": " + it.text
			}
			lines = append(lines, "- "+it.text)
		}
		if len(lines) > 0 {
			line("\n%s\n\n%s", titles[sec], strings.Join(lines, "\n"))
		}
	}
	var paths []string
	for _, it := range items {
		paths = append(paths, it.paths...)
	}
	if len(paths) > 0 {
		sort.Strings(paths)
		paths = slices.Compact(paths)
		for i, p := range paths {
			paths[i] = code(p)
		}
		line("")
		line("Import paths of other packages in the new types: %s.", strings.Join(paths, ", "))
	}
	var failed, untagged []string
	dropped := 0
	for _, m := range res.Modules {
		switch {
		case m.Status == scan.Failed:
			failed = append(failed, code(m.Path))
		case m.Untagged():
			untagged = append(untagged, code(m.Path))
		}
		dropped += m.Unresolved + m.Foreign
	}
	if len(failed) > 0 {
		line("")
		line("Not checked because of an error: %s.", strings.Join(failed, ", "))
	}
	if len(untagged) > 0 {
		line("")
		line("Not checked because there is no tagged release: %s.", strings.Join(untagged, ", "))
	}
	if dropped > 0 {
		line("")
		line("Differences that could not be compared: %d.", dropped)
	}
	if l != (left{}) {
		var parts []string
		if l.omitted > 0 {
			parts = append(parts, fmt.Sprintf("%d omitted to stay within %d tokens", l.omitted, s.MaxTokens))
		}
		if l.hidden > 0 {
			parts = append(parts, fmt.Sprintf("%d more differences in symbols not used here", l.hidden))
		}
		if l.unlisted > 0 {
			parts = append(parts, fmt.Sprintf("%d more added symbols not listed", l.unlisted))
		}
		line("")
		line("Notes left out: %s. Run `gocutoff scan --cutoff %s --margin-days %d --all` to see everything.", strings.Join(parts, "; "), s.Cutoff, s.MarginDays)
	}
	b.WriteString(End)
	return b.String()
}

// allChecked reports whether finding nothing means that there is nothing.
func allChecked(res *scan.Result) bool {
	return !slices.ContainsFunc(res.Modules, func(m scan.Module) bool {
		return m.Status == scan.Failed || m.Untagged() || m.Unresolved+m.Foreign > 0
	})
}

func current(m scan.Module) string {
	if m.Replace != "" {
		return code(m.Version) + ", replaced by " + code(m.Replace)
	}
	return code(m.Version)
}

// code formats a name from a dependency or from go.mod as inline code.
func code(s string) string { return span(s, maxName) }

// span is the only way for text that gocutoff did not write itself to enter
// the notes. Agents may follow what the notes say, so it lets through only
// characters that occur in identifiers, types, paths and versions, and only up
// to a length limit.
func span(s string, limit int) string {
	r := []rune(s)
	if len(r) > limit {
		r = append(r[:limit-3:limit-3], []rune("...")...)
	}
	for i, c := range r {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune(" _./-~+@*[]{}();,<>:=|&\\", c) {
			r[i] = '?'
		}
	}
	return "`" + string(r) + "`"
}

// Describe says what happened to a symbol, without naming it.
func Describe(c apichange.Change) string {
	text := describe(c)
	if len(c.Similar) > 0 {
		names := make([]string, len(c.Similar))
		for i, n := range c.Similar {
			names[i] = code(n)
		}
		text += "; new, with the old result type: " + strings.Join(names, ", ")
	}
	if c.Struct != nil {
		fields := make([]string, len(c.Struct.Fields))
		for i, f := range c.Struct.Fields {
			fields[i] = code(f)
		}
		text += "; exported fields of " + code(c.Struct.Name) + ": " + strings.Join(fields, ", ")
	}
	return text
}

func describe(c apichange.Change) string {
	words, name := c.Describe()
	if c.From != c.To {
		from, to := shorten(c.From, c.Names), shorten(c.To, c.Names)
		if literal(from) != literal(to) && literal(from) != "" && literal(to) != "" {
			// The kind of type changed; its fields and methods would only
			// take space, and most fields of a struct are not exported.
			from, to = literal(from)+"{...}", literal(to)+"{...}"
		}
		if from == to { // the difference is in the import paths
			from, to = c.From, c.To
		}
		from, to = clip(from, to)
		if words != "" {
			words += " "
		}
		return words + "was " + span(from, maxType) + ", now " + span(to, maxType)
	}
	if name != "" {
		return words + " " + code(name)
	}
	if words == "" {
		return "changed"
	}
	return words
}

var qualified = regexp.MustCompile(`[\w.~-]+(?:/[\w.~-]+)+\.`)

// literal returns "struct" or "interface" for a literal of that kind.
func literal(t string) string {
	kind, _, _ := strings.Cut(t, "{")
	if kind == "struct" || kind == "interface" {
		return kind
	}
	return ""
}

// shorten replaces the import paths inside a type by package names.
func shorten(t string, names map[string]string) string {
	return qualified.ReplaceAllStringFunc(t, func(q string) string {
		path := strings.TrimSuffix(q, ".")
		// A variadic parameter puts three dots right before the path.
		dots := ""
		if rest, ok := strings.CutPrefix(path, "..."); ok {
			dots, path = "...", rest
		}
		if name := names[path]; name != "" {
			return dots + name + "."
		}
		return q
	})
}

// clip shortens two long types. If they only differ after the limit, the
// common start is cut instead of the difference.
func clip(a, b string) (string, string) {
	if len(a) > maxType && len(b) > maxType && a[:maxType] == b[:maxType] {
		i := 0
		for i < len(a) && i < len(b) && a[i] == b[i] {
			i++
		}
		i -= 30
		a, b = "..."+a[i:], "..."+b[i:]
	}
	cut := func(s string) string {
		if len(s) <= maxType {
			return s
		}
		return strings.ToValidUTF8(s[:maxType-3], "") + "..."
	}
	return cut(a), cut(b)
}
