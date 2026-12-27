package notes

import (
	"fmt"
	"strings"
	"testing"

	"github.com/phamviet86/public-gocutoff/internal/apichange"
	"github.com/phamviet86/public-gocutoff/internal/scan"
)

const blk = Begin + "\nx\n" + End

func TestWithKeepsOtherBytes(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty", "", blk + "\n"},
		{"append", "# A\n", "# A\n\n" + blk + "\n"},
		{"append without final newline", "# A", "# A\n\n" + blk + "\n"},
		{"replace", "a \t\n" + Begin + "\nold\n" + End + "\n\n\nb", "a \t\n" + blk + "\n\n\nb"},
		{"replace at end of file", "a\n" + Begin + "\n" + End, "a\n" + blk},
		{"crlf", "a\r\n" + Begin + "\r\nold\r\n" + End + "\r\nb\r\n", "a\r\n" + strings.ReplaceAll(blk, "\n", "\r\n") + "\r\nb\r\n"},
		{"inline mention", "use `" + Begin + "` here\n", "use `" + Begin + "` here\n\n" + blk + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Split([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			got := string(d.With(blk))
			if got != tc.want {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
			d, err = Split([]byte(got))
			if err != nil {
				t.Fatal(err)
			}
			if b, ok := d.Block(); !ok || b != blk {
				t.Errorf("Block() = %q, %v", b, ok)
			}
			if again := string(d.With(blk)); again != got {
				t.Errorf("second write changed the file: %q", again)
			}
		})
	}
}

func TestSplitDamagedMarkers(t *testing.T) {
	for in, want := range map[string]string{
		Begin + "\nx\n":                    "without an end",
		"x\n" + End + "\n":                 "without a begin",
		End + "\n" + Begin + "\n":          "before the begin",
		blk + "\n" + blk + "\n":            "2 begin and 2 end",
		Begin + "\n" + Begin + "\n" + End:  "2 begin and 1 end",
		Begin + "\nx\n" + End + "\n" + End: "1 begin and 2 end",
	} {
		if _, err := Split([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Split(%q) error = %v, want %q", in, err, want)
		}
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	for _, s := range []Settings{{"2025-01-01", "", 30, 1500}, {"2025-01-01", "prov/model-1", 0, 9}} {
		if got, ok := ParseSettings("x\n" + s.line() + "\ny"); !ok || got != s {
			t.Errorf("ParseSettings = %+v, %v; want %+v", got, ok, s)
		}
	}
	if _, ok := ParseSettings("<!-- gocutoff:settings cutoff=2025-01-01 margin-days=x -->"); ok {
		t.Error("accepted a damaged settings line")
	}
}

func bigResult() *scan.Result {
	m := scan.Module{Path: "example.test/m", Version: "v2.0.0", Baseline: "v1.0.0", Status: scan.Compared}
	add := func(n int, k apichange.Kind, r apichange.Relation) {
		for i := range n {
			m.Changes = append(m.Changes, apichange.Change{Package: "example.test/m", PackageName: "m",
				Symbol: fmt.Sprintf("%s%s%02d", k, r[:3], i), Kind: k, Relation: r, Compatible: k == apichange.Added})
		}
	}
	add(3, apichange.Removed, apichange.Used)
	add(40, apichange.Removed, apichange.Imported)
	add(20, apichange.Added, apichange.Imported)
	apichange.Sort(m.Changes)
	return &scan.Result{Modules: []scan.Module{m}}
}

func TestRenderBudget(t *testing.T) {
	res := bigResult()
	full := Render(res, Settings{"2025-01-01", "", 30, 100000})
	if !strings.Contains(full, "8 more added symbols not listed") || strings.Contains(full, "omitted") {
		t.Errorf("unlimited block:\n%s", full)
	}
	prev := -1
	for _, limit := range []int{1, 150, 200, 250, 300} {
		b := Render(res, Settings{"2025-01-01", "", 30, limit})
		n := strings.Count(b, "`m.removeduse") + strings.Count(b, "`removedimp") + strings.Count(b, "`addedimp")
		if limit > 1 && Tokens(b) > limit {
			t.Errorf("limit %d: block has %d tokens", limit, Tokens(b))
		}
		if n < prev {
			t.Errorf("limit %d shows %d notes, fewer than a smaller limit", limit, n)
		}
		if want := fmt.Sprintf("%d omitted to stay within %d tokens", 55-n, limit); !strings.Contains(b, want) {
			t.Errorf("limit %d: %q missing in\n%s", limit, want, b)
		}
		// The most harmful notes are taken first.
		if n > 0 && !strings.Contains(b, "removeduse00") {
			t.Errorf("limit %d: used removals are missing", limit)
		}
		prev = n
	}
	if prev == 0 {
		t.Error("no limit showed any note")
	}
}

func TestDescribe(t *testing.T) {
	long := strings.Repeat("x", 200)
	for _, tc := range []struct {
		c    apichange.Change
		want string
	}{
		{apichange.Change{From: "func(...a.b/go-c.T)", To: "[]a.b/c/v3.T", Names: map[string]string{"a.b/go-c": "c", "a.b/c/v3": "c"}}, "was `func(...c.T)`, now `[]c.T`"},
		{apichange.Change{From: "a.b/x/p.T", To: "a.b/y/p.T", Names: map[string]string{"a.b/x/p": "p", "a.b/y/p": "p"}}, "was `a.b/x/p.T`, now `a.b/y/p.T`"},
		{apichange.Change{From: "interface{A()}", To: "struct{b int}"}, "was `interface{...}`, now `struct{...}`"},
		{apichange.Change{Kind: apichange.Removed}, "removed"},
		{apichange.Change{Kind: apichange.Changed, Detail: "value changed"}, "value changed"},
		{apichange.Change{Kind: apichange.Changed, Detail: "no longer implements a.b/c.I`\n# x"}, "no longer implements `a.b/c.I??? x`"},
		{apichange.Change{Kind: apichange.Changed, Detail: "unknown `text`"}, "changed"},
		{apichange.Change{From: long + "A", To: long + "B"}, "was `..." + long[:30] + "A`, now `..." + long[:30] + "B`"},
	} {
		if got := Describe(tc.c); got != tc.want {
			t.Errorf("Describe(%+v)\n got %s\nwant %s", tc.c, got, tc.want)
		}
	}
}
