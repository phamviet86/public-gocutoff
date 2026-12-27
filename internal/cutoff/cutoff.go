// Package cutoff turns dates and public model ids into a training cutoff date.
package cutoff

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// DefaultModelsURL is the public model catalogue used for --model.
const DefaultModelsURL = "https://models.dev/api.json"

// maxCatalogue bounds how much of the catalogue is read.
const maxCatalogue = 64 << 20

// Parse resolves YYYY, YYYY-MM or YYYY-MM-DD to a UTC date. A partial date
// resolves to its first day. That is the earliest reading, so the baseline is
// older and the notes may repeat something the model already knows; the latest
// reading could instead hide a change the model never saw.
func Parse(s string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if len(s) != len(layout) {
			continue
		}
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q: want YYYY-MM-DD, YYYY-MM or YYYY", s)
}

// Match is one catalogue entry for a model id.
type Match struct {
	Provider  string
	Knowledge string
}

// AmbiguousError reports a model id whose providers list conflicting dates.
type AmbiguousError struct {
	Model   string
	Matches []Match
}

func (e *AmbiguousError) Error() string {
	byDate := map[string][]string{}
	for _, m := range e.Matches {
		byDate[m.Knowledge] = append(byDate[m.Knowledge], m.Provider)
	}
	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	var b strings.Builder
	fmt.Fprintf(&b, "model %q has different knowledge dates under different providers:", e.Model)
	for _, d := range dates {
		p := byDate[d]
		sort.Strings(p)
		more := ""
		if len(p) > 5 {
			more = fmt.Sprintf(" and %d more", len(p)-5)
			p = p[:5]
		}
		fmt.Fprintf(&b, "\n  %s: %s%s", d, strings.Join(p, ", "), more)
	}
	b.WriteString("\nuse --model <provider>/<id> or --cutoff <date>")
	return b.String()
}

type catalogue map[string]struct {
	Models map[string]struct {
		Knowledge string `json:"knowledge"`
	} `json:"models"`
}

// Lookup finds the knowledge date of model in the catalogue JSON. The model
// may be a bare id, looked up under every provider, or provider/id. Dates that
// only differ in precision (2025-01 and 2025-01-31) agree, and the most
// precise one is returned.
func Lookup(data []byte, model string) (string, error) {
	var cat catalogue
	if err := json.Unmarshal(data, &cat); err != nil {
		return "", fmt.Errorf("reading model catalogue: %w", err)
	}
	var matches []Match
	found := false
	if provider, id, ok := strings.Cut(model, "/"); ok {
		if m, ok := cat[provider].Models[id]; ok {
			found = true
			if m.Knowledge != "" {
				matches = append(matches, Match{provider, m.Knowledge})
			}
		}
	}
	if !found {
		for provider, p := range cat {
			if m, ok := p.Models[model]; ok {
				found = true
				if m.Knowledge != "" {
					matches = append(matches, Match{provider, m.Knowledge})
				}
			}
		}
	}
	if !found {
		return "", fmt.Errorf("model %q is not in the catalogue; use --cutoff <date>", model)
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("model %q has no knowledge date in the catalogue; use --cutoff <date>", model)
	}
	best := ""
	for _, m := range matches {
		if len(m.Knowledge) > len(best) {
			best = m.Knowledge
		}
	}
	for _, m := range matches {
		if !strings.HasPrefix(best, m.Knowledge) {
			return "", &AmbiguousError{model, matches}
		}
	}
	return best, nil
}

// Fetch reads the catalogue from an http(s) URL or a local file path.
func Fetch(ctx context.Context, url string) ([]byte, error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return os.ReadFile(strings.TrimPrefix(url, "file://"))
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "gocutoff")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching model catalogue: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching model catalogue: %s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogue))
	if err != nil {
		return nil, fmt.Errorf("fetching model catalogue: %w", err)
	}
	return data, nil
}
