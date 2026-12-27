package cutoff

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"2025-01-31": "2025-01-31",
		"2025-03":    "2025-03-01",
		"2024":       "2024-01-01",
	} {
		got, err := Parse(in)
		if err != nil || got.Format(time.DateOnly) != want {
			t.Errorf("Parse(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	for _, in := range []string{"", "25-01", "2025-13", "2025-02-30", "2025/01/01", "20250101", "soon"} {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %v, want an error", in, got)
		}
	}
}

const catalogueJSON = `{
  "a": {"models": {
    "one": {"knowledge": "2025-01"},
    "agree": {"knowledge": "2025-01"},
    "clash": {"knowledge": "2025-01"},
    "none": {},
    "partly": {}
  }},
  "b": {"models": {
    "agree": {"knowledge": "2025-01-31"},
    "clash": {"knowledge": "2025-06"},
    "partly": {"knowledge": "2024"},
    "a/one": {"knowledge": "2020-01"}
  }}
}`

func TestLookup(t *testing.T) {
	for model, want := range map[string]string{
		"one":     "2025-01",
		"agree":   "2025-01-31",
		"b/clash": "2025-06",
		"partly":  "2024",
		"a/one":   "2025-01", // provider/id wins over an id that contains a slash
		"b/a/one": "2020-01",
	} {
		if got, err := Lookup([]byte(catalogueJSON), model); err != nil || got != want {
			t.Errorf("Lookup(%q) = %q, %v; want %q", model, got, err, want)
		}
	}
	_, err := Lookup([]byte(catalogueJSON), "clash")
	var amb *AmbiguousError
	if !errors.As(err, &amb) {
		t.Fatalf("Lookup(clash) error = %v, want AmbiguousError", err)
	}
	for _, s := range []string{"2025-01: a", "2025-06: b", "--cutoff"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not mention %q", err, s)
		}
	}
	for model, want := range map[string]string{"none": "no knowledge date", "missing": "not in the catalogue"} {
		if _, err := Lookup([]byte(catalogueJSON), model); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Lookup(%q) error = %v, want %q", model, err, want)
		}
	}
	if _, err := Lookup([]byte("<html>"), "one"); err == nil {
		t.Error("Lookup accepted invalid JSON")
	}
}
