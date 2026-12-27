// Package cli implements the gocutoff commands.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/phamviet86/public-gocutoff/internal/apichange"
	"github.com/phamviet86/public-gocutoff/internal/cutoff"
	"github.com/phamviet86/public-gocutoff/internal/notes"
	"github.com/phamviet86/public-gocutoff/internal/scan"
)

// Exit codes.
const (
	exitOK    = 0
	exitStale = 1 // status only
	exitError = 2
)

const (
	defaultMargin = 30
	defaultTokens = 1500
)

const usage = `gocutoff finds third-party Go APIs that changed after a model's training cutoff.

Usage:
  gocutoff scan   [flags] [dir]   print the changes
  gocutoff sync   [flags] [dir]   write notes into AGENTS.md
  gocutoff status [flags] [dir]   exit 1 if the notes are missing or stale

Give --cutoff or --model the first time. sync stores the settings in the notes
block, and later sync and status runs reuse them. Run a command with -h to see
its flags.
`

type options struct {
	cutoff, model, file  string
	margin, tokens       int
	json, all, outside   bool
	setMargin, setTokens bool
	dir                  string
}

// errWriter remembers the first write error, so that output lost to a full
// disk or a closed pipe does not look like success.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	n, err := e.w.Write(p)
	e.err = err
	return n, err
}

// Run executes one command and returns the process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	out := &errWriter{w: stdout}
	code := execute(ctx, args, out, stderr)
	if out.err != nil && code != exitError {
		fmt.Fprintf(stderr, "gocutoff: writing output: %v\n", out.err)
		return exitError
	}
	return code
}

func execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitError
	}
	var cmd func(context.Context, *options, io.Writer, io.Writer) (int, error)
	switch args[0] {
	case "scan":
		cmd = runScan
	case "sync":
		cmd = runSync
	case "status":
		cmd = runStatus
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "gocutoff: unknown command %q\n\n%s", args[0], usage)
		return exitError
	}
	o, err := parse(args[0], args[1:], stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		return exitError // the flag package has printed it
	}
	code, err := cmd(ctx, o, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gocutoff: %v\n", err)
		return exitError
	}
	return code
}

func parse(name string, args []string, stderr io.Writer) (*options, error) {
	o := &options{dir: "."}
	fl := flag.NewFlagSet("gocutoff "+name, flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.StringVar(&o.cutoff, "cutoff", "", "training cutoff `date`: YYYY-MM-DD, YYYY-MM or YYYY; a partial date means its first day")
	fl.StringVar(&o.model, "model", "", "look the cutoff up on models.dev for this `id`, or provider/id")
	fl.IntVar(&o.margin, "margin-days", defaultMargin, "`days` before the cutoff by which a release must exist to count as known")
	if name == "scan" {
		fl.BoolVar(&o.json, "json", false, "print JSON")
		fl.BoolVar(&o.all, "all", false, "show every API difference in the imported packages")
	} else {
		fl.StringVar(&o.file, "file", "AGENTS.md", "notes `file`, relative to dir")
		fl.BoolVar(&o.outside, "allow-outside", false, "allow the notes file to be a symbolic link that leads out of the project")
		fl.IntVar(&o.tokens, "max-tokens", defaultTokens, "size limit of the block, counting 4 bytes as one token")
	}
	// Accept flags after the directory as well as before it.
	var dirs []string
	for {
		if err := fl.Parse(args); err != nil {
			return nil, err
		}
		if fl.NArg() == 0 {
			break
		}
		dirs = append(dirs, fl.Arg(0))
		args = fl.Args()[1:]
	}
	fl.Visit(func(f *flag.Flag) {
		o.setMargin = o.setMargin || f.Name == "margin-days"
		o.setTokens = o.setTokens || f.Name == "max-tokens"
	})
	var err error
	switch {
	case len(dirs) > 1:
		err = fmt.Errorf("want at most one directory, got %s", strings.Join(dirs, " "))
	case o.cutoff != "" && o.model != "":
		err = errors.New("use either --cutoff or --model, not both")
	case o.margin < 0:
		err = errors.New("--margin-days must not be negative")
	case name != "scan" && o.tokens < 1:
		err = errors.New("--max-tokens must be positive")
	case strings.ContainsAny(o.model, " \t\r\n<>"):
		err = errors.New("--model must be a model id")
	}
	if err != nil {
		fmt.Fprintf(stderr, "gocutoff: %v\n", err)
		return nil, err
	}
	if len(dirs) == 1 {
		o.dir = dirs[0]
	}
	return o, nil
}

// settings combines flags with the settings stored in an existing block.
// Flags win.
func (o *options) settings(ctx context.Context, stored notes.Settings, stderr io.Writer) (notes.Settings, scan.Options, error) {
	s := notes.Settings{Model: o.model, MarginDays: o.margin, MaxTokens: o.tokens}
	if stored.Cutoff != "" {
		if !o.setMargin {
			s.MarginDays = stored.MarginDays
		}
		if !o.setTokens {
			s.MaxTokens = stored.MaxTokens
		}
	}
	date := o.cutoff
	switch {
	case o.model != "":
		url := os.Getenv("GOCUTOFF_MODELS_URL")
		if url == "" {
			url = cutoff.DefaultModelsURL
		}
		data, err := cutoff.Fetch(ctx, url)
		if err != nil {
			return s, scan.Options{}, err
		}
		if date, err = cutoff.Lookup(data, o.model); err != nil {
			return s, scan.Options{}, err
		}
	case date == "" && stored.Cutoff != "":
		date, s.Model = stored.Cutoff, stored.Model
	case date == "":
		return s, scan.Options{}, errors.New("no cutoff: use --cutoff <date> or --model <id>")
	}
	t, err := cutoff.Parse(date)
	if err != nil {
		return s, scan.Options{}, err
	}
	s.Cutoff = t.Format(time.DateOnly)
	if s.Cutoff != date {
		fmt.Fprintf(stderr, "gocutoff: cutoff %s taken as %s\n", date, s.Cutoff)
	}
	return s, scan.Options{Cutoff: t, MarginDays: s.MarginDays}, nil
}

// warn prints problems that did not stop the scan.
func warn(res *scan.Result, stderr io.Writer) {
	for _, w := range res.Warnings {
		fmt.Fprintf(stderr, "gocutoff: warning: %s\n", w)
	}
	for _, m := range res.Modules {
		if m.Status == scan.Failed {
			fmt.Fprintf(stderr, "gocutoff: warning: %s not checked: %s\n", m.Path, oneLine(m.Reason))
		}
		if m.Unresolved > 0 {
			fmt.Fprintf(stderr, "gocutoff: warning: %s: %d differences left out because a type could not be resolved\n", m.Path, m.Unresolved)
		}
		if m.Foreign > 0 {
			noun := "differences"
			if m.Foreign == 1 {
				noun = "difference"
			}
			fmt.Fprintf(stderr, "gocutoff: warning: %s: %d %s left out because they concern types of other packages\n", m.Path, m.Foreign, noun)
		}
	}
}

// oneLine joins the lines of an error message and drops control characters.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.Join(strings.Fields(s), " "))
}

type jsonReport struct {
	Schema     int           `json:"schema"`
	Cutoff     string        `json:"cutoff"`
	Model      string        `json:"model,omitempty"`
	MarginDays int           `json:"margin_days"`
	Threshold  string        `json:"threshold"`
	Hidden     int           `json:"hidden"` // changes left out without --all
	Modules    []scan.Module `json:"modules"`
	Warnings   []string      `json:"warnings"`
}

func runScan(ctx context.Context, o *options, stdout, stderr io.Writer) (int, error) {
	s, opt, err := o.settings(ctx, notes.Settings{}, stderr)
	if err != nil {
		return 0, err
	}
	res, err := scan.Run(ctx, o.dir, opt)
	if err != nil {
		return 0, err
	}
	warn(res, stderr)
	hidden := 0
	if !o.all {
		for i := range res.Modules {
			var keep []apichange.Change
			for _, c := range res.Modules[i].Changes {
				if c.Relevant() {
					keep = append(keep, c)
				}
			}
			hidden += len(res.Modules[i].Changes) - len(keep)
			res.Modules[i].Changes = keep
		}
	}
	threshold := opt.Threshold().Format(time.DateOnly)
	if o.json {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return exitOK, enc.Encode(jsonReport{
			Schema: 1, Cutoff: s.Cutoff, Model: s.Model, MarginDays: s.MarginDays, Threshold: threshold,
			Hidden: hidden, Modules: res.Modules, Warnings: append([]string{}, res.Warnings...),
		})
	}
	printText(stdout, s, threshold, res, hidden, o.all)
	return exitOK, nil
}

func printText(w io.Writer, s notes.Settings, threshold string, res *scan.Result, hidden int, all bool) {
	fmt.Fprintf(w, "cutoff %s, baselines are the newest releases up to %s\n", s.Cutoff, threshold)
	if len(res.Modules) == 0 {
		fmt.Fprintln(w, "no direct dependencies")
	}
	groups := []struct {
		title string
		match func(apichange.Change) bool
	}{
		{"changed or removed, used here", func(c apichange.Change) bool { return c.Rank() <= 1 }},
		{"other changes to types used here", func(c apichange.Change) bool { return c.Rank() == 3 || c.Rank() == 4 }},
		{"changed or removed, not used here", func(c apichange.Change) bool { return c.Rank() == 2 || c.Rank() == 5 }},
		{"compatible changes", func(c apichange.Change) bool { return c.Rank() == 6 }},
		{"added", func(c apichange.Change) bool { return c.Rank() >= 7 }},
	}
	for _, m := range res.Modules {
		version := m.Version
		if m.Replace != "" {
			version += " (replaced by " + m.Replace + ")"
		}
		fmt.Fprintf(w, "\n%s ", m.Path)
		switch m.Status {
		case scan.Compared:
			fmt.Fprintf(w, "%s (%s) -> %s%s\n", m.Baseline, m.BaselineTime.Format(time.DateOnly), version, date(m.Time))
		case scan.NewMajor:
			fmt.Fprintf(w, "%s%s: new major version, the model knows %s at best\n", version, date(m.Time), m.KnownMajor)
		case scan.NewModule:
			fmt.Fprintf(w, "%s%s: new to the model, no release is old enough for a baseline\n", version, date(m.Time))
		case scan.Current:
			fmt.Fprintf(w, "%s%s: %s\n", version, date(m.Time), m.Reason)
		default:
			fmt.Fprintf(w, "%s: %s: %s\n", version, m.Status, oneLine(m.Reason))
		}
		if m.Status == scan.Compared && len(m.Changes) == 0 && m.Unresolved+m.Foreign == 0 {
			fmt.Fprintln(w, "  no relevant API changes")
		}
		for _, g := range groups {
			added, started := 0, false
			for _, c := range m.Changes {
				if !g.match(c) {
					continue
				}
				if !started {
					fmt.Fprintf(w, "  %s:\n", g.title)
					started = true
				}
				if c.Kind == apichange.Added && !all {
					if added++; added > notes.MaxAdded {
						hidden++
						continue
					}
				}
				name := c.PackageName + "." + c.Symbol
				if c.Symbol == "" {
					name = "package " + c.Package
				}
				if d := notes.Describe(c); d == string(c.Kind) {
					fmt.Fprintf(w, "    %s %s\n", d, name)
				} else {
					fmt.Fprintf(w, "    changed %s: %s\n", name, d)
				}
			}
		}
	}
	if hidden > 0 {
		fmt.Fprintf(w, "\n%d more differences hidden, use --all to show them\n", hidden)
	}
}

func date(t *time.Time) string {
	if t == nil {
		return ""
	}
	return " (" + t.Format(time.DateOnly) + ")"
}

// build renders the block that the file should contain.
func (o *options) build(ctx context.Context, doc *notes.Doc, stderr io.Writer) (string, *scan.Result, error) {
	block, _ := doc.Block()
	stored, ok := notes.ParseSettings(block)
	if !ok {
		stored = notes.Settings{}
	}
	s, opt, err := o.settings(ctx, stored, stderr)
	if err != nil {
		return "", nil, err
	}
	res, err := scan.Run(ctx, o.dir, opt)
	if err != nil {
		return "", nil, err
	}
	warn(res, stderr)
	return notes.Render(res, s), res, nil
}

// failures counts the modules that could not be checked and that the existing
// block does not already list as such.
func failures(res *scan.Result, block string) (unexpected int) {
	_, known, _ := strings.Cut(block, "\nNot checked because of an error: ")
	known, _, _ = strings.Cut(known, "\n")
	for _, m := range res.Modules {
		if m.Status == scan.Failed {
			if !strings.Contains(known, "`"+m.Path+"`") {
				unexpected++
			}
		}
	}
	return unexpected
}

// nothingChecked reports whether errors kept every imported dependency from
// being checked.
func nothingChecked(res *scan.Result) bool {
	failed := false
	for _, m := range res.Modules {
		switch m.Status {
		case scan.Failed:
			failed = true
		case scan.Skipped:
		default:
			return false
		}
	}
	return failed
}

func runSync(ctx context.Context, o *options, stdout, stderr io.Writer) (int, error) {
	before, err := o.readTarget()
	if err != nil {
		return 0, err
	}
	path := before.path
	block, res, err := o.build(ctx, before.doc, stderr)
	if err != nil {
		return 0, err
	}
	if nothingChecked(res) {
		return 0, fmt.Errorf("no dependency could be checked; %s was not changed", path)
	}
	changed, err := o.writeBlock(before, block)
	if err != nil {
		return 0, err
	}
	if !changed {
		fmt.Fprintf(stdout, "%s is up to date\n", path)
		return exitOK, nil
	}
	fmt.Fprintf(stdout, "%s updated, about %d tokens\n", path, notes.Tokens(block))
	return exitOK, nil
}

func runStatus(ctx context.Context, o *options, stdout, stderr io.Writer) (int, error) {
	t, err := o.readTarget()
	if err != nil {
		return 0, err
	}
	path, doc := t.path, t.doc
	have, ok := doc.Block()
	if !ok {
		fmt.Fprintf(stdout, "%s has no gocutoff block\n", path)
		return exitStale, nil
	}
	want, res, err := o.build(ctx, doc, stderr)
	if err != nil {
		return 0, err
	}
	if have == want {
		fmt.Fprintf(stdout, "%s is current\n", path)
		return exitOK, nil
	}
	if unexpected := failures(res, have); unexpected > 0 {
		return 0, fmt.Errorf("cannot tell whether %s is current: %d dependencies could not be checked", path, unexpected)
	}
	fmt.Fprintf(stdout, "%s is stale, run gocutoff sync\n", path)
	return exitStale, nil
}
