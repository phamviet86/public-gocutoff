// Package scan compares each direct dependency of a project with the release
// that a model with a given training cutoff is likely to know.
package scan

import (
	"context"
	"fmt"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/phamviet86/public-gocutoff/internal/apichange"
	"github.com/phamviet86/public-gocutoff/internal/gocmd"
	"github.com/phamviet86/public-gocutoff/internal/project"
)

// Status is the outcome for one module.
type Status string

const (
	Compared  Status = "compared"   // baseline and current version were diffed
	Current   Status = "current"    // the current version is not newer than the baseline
	NewModule Status = "new-module" // no release before the threshold
	NewMajor  Status = "new-major"  // only an older major version is before the threshold
	Skipped   Status = "skipped"    // nothing to compare; see Reason
	Failed    Status = "error"      // lookup or loading failed; see Reason
)

// Module is the result for one direct dependency.
type Module struct {
	Path         string             `json:"path"`
	Status       Status             `json:"status"`
	Version      string             `json:"version"`
	Time         *time.Time         `json:"time,omitempty"`
	Replace      string             `json:"replace,omitempty"`
	Baseline     string             `json:"baseline,omitempty"`
	BaselineTime *time.Time         `json:"baseline_time,omitempty"`
	KnownMajor   string             `json:"known_major,omitempty"` // path@version, for new-major
	Reason       string             `json:"reason,omitempty"`
	Changes      []apichange.Change `json:"changes,omitempty"`
	Unresolved   int                `json:"unresolved,omitempty"` // differences dropped for unresolved types
	Foreign      int                `json:"foreign,omitempty"`    // differences dropped because they concern types of other packages
}

const noRelease = "the module has no tagged releases to use as a baseline"

// Untagged reports whether the module was skipped for lack of a baseline.
func (m Module) Untagged() bool { return m.Status == Skipped && m.Reason == noRelease }

// Options control a scan.
type Options struct {
	Cutoff     time.Time
	MarginDays int
}

// Threshold is the latest release time that counts as known to the model.
func (o Options) Threshold() time.Time { return o.Cutoff.AddDate(0, 0, -o.MarginDays) }

// Result is a full scan, with every change found.
type Result struct {
	Modules  []Module
	Warnings []string
}

// timeBatch is how many versions are dated per go command call.
const timeBatch = 12

// Run scans the module in dir.
func Run(ctx context.Context, dir string, opt Options) (*Result, error) {
	p, err := project.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	res := &Result{Warnings: p.Warnings, Modules: make([]Module, len(p.Deps))}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i, d := range p.Deps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			m := Module{Path: d.Path, Version: d.Version}
			if d.Replace != nil {
				m.Replace = d.Replace.Path
				if !d.Replace.Local() {
					m.Replace += "@" + d.Replace.Version
				}
			}
			if err := check(ctx, p, d, opt, &m); err != nil {
				m.Status, m.Reason, m.Changes = Failed, err.Error(), nil
			}
			res.Modules[i] = m
		}()
	}
	wg.Wait()
	return res, ctx.Err()
}

func check(ctx context.Context, p *project.Project, d *project.Dep, opt Options, m *Module) error {
	if len(d.Packages) == 0 {
		m.Status, m.Reason = Skipped, "no package of this module is imported"
		return nil
	}
	s, err := gocmd.NewScratch(ctx)
	if err != nil {
		return err
	}
	defer s.Close()

	// A replacement from another path is never the code the model knew, so
	// only an unreplaced version can be recognised as old enough.
	fork := d.Replace != nil && (d.Replace.Local() || d.Replace.Path != d.Path)
	cur := d.Current()
	if d.Time.IsZero() && !fork {
		times, err := s.Times(ctx, d.Path, []string{cur})
		if err != nil {
			return fmt.Errorf("dating the current version: %w", err)
		}
		for _, t := range times {
			d.Time = t
		}
	}
	if !d.Time.IsZero() {
		m.Time = &d.Time
	}
	threshold := opt.Threshold()
	if !fork && !d.Time.After(threshold) {
		m.Status, m.Reason = Current, "released before the threshold"
		return nil
	}

	versions, err := s.Versions(ctx, d.Path)
	if err != nil {
		return fmt.Errorf("listing versions: %w", err)
	}
	if len(versions) == 0 {
		m.Status, m.Reason = Skipped, noRelease
		return nil
	}
	base, baseTime, err := baseline(ctx, s, d.Path, versions, threshold)
	if err != nil {
		return fmt.Errorf("dating releases: %w", err)
	}
	if base == "" {
		return noBaseline(ctx, s, d.Path, threshold, m)
	}
	m.Baseline, m.BaselineTime = base, &baseTime
	if !fork && !newer(cur, d.Time, base, baseTime) {
		m.Status, m.Reason = Current, "not newer than the baseline"
		return nil
	}
	m.Status = Compared
	return compare(ctx, s, p, d, base, m)
}

// newer reports whether cur is newer than base. Pseudo-versions are compared
// by commit time, because v0.0.0-<date> sorts below every tag.
func newer(cur string, curTime time.Time, base string, baseTime time.Time) bool {
	if module.IsPseudoVersion(cur) {
		return curTime.After(baseTime)
	}
	return semver.Compare(cur, base) > 0
}

// baseline returns the highest stable version published at or before the
// threshold, or "" if there is none. Pre-releases count only for a module
// that has no stable release at all.
func baseline(ctx context.Context, s *gocmd.Scratch, path string, versions []string, threshold time.Time) (string, time.Time, error) {
	var stable []string
	for _, v := range versions {
		if semver.Prerelease(v) == "" {
			stable = append(stable, v)
		}
	}
	if len(stable) == 0 {
		stable = append(stable, versions...)
	}
	sort.Slice(stable, func(i, j int) bool { return semver.Compare(stable[i], stable[j]) > 0 })
	for len(stable) > 0 {
		batch := stable[:min(timeBatch, len(stable))]
		stable = stable[len(batch):]
		times, err := s.Times(ctx, path, batch)
		if err != nil {
			return "", time.Time{}, err
		}
		for _, v := range batch {
			if t, ok := times[v]; ok && !t.After(threshold) {
				return v, t, nil
			}
		}
	}
	return "", time.Time{}, nil
}

var gopkgMajor = regexp.MustCompile(`^(gopkg\.in/.+)\.v(\d+)$`)

// previousMajors lists the module paths of lower major versions, highest first.
func previousMajors(path string) []string {
	var out []string
	if m := gopkgMajor.FindStringSubmatch(path); m != nil {
		n, _ := strconv.Atoi(m[2])
		for n--; n >= 0; n-- {
			out = append(out, fmt.Sprintf("%s.v%d", m[1], n))
		}
		return out
	}
	prefix, major, ok := module.SplitPathVersion(path)
	if !ok || major == "" {
		return nil
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(major, "/v"))
	for n--; n >= 2; n-- {
		out = append(out, fmt.Sprintf("%s/v%d", prefix, n))
	}
	return append(out, prefix)
}

func noBaseline(ctx context.Context, s *gocmd.Scratch, path string, threshold time.Time, m *Module) error {
	m.Status = NewModule
	var failed string
	for _, prev := range previousMajors(path) {
		versions, err := s.Versions(ctx, prev)
		if err != nil {
			failed = prev // may simply not exist
			continue
		}
		v, _, err := baseline(ctx, s, prev, versions, threshold)
		if err != nil {
			failed = prev
			continue
		}
		if v != "" {
			m.Status, m.KnownMajor = NewMajor, prev+"@"+v
			return nil
		}
	}
	if failed != "" {
		m.Reason = "could not look up " + failed
	}
	return nil
}

func compare(ctx context.Context, s *gocmd.Scratch, p *project.Project, d *project.Dep, base string, m *Module) error {
	dir, err := s.Download(ctx, d.Path, base)
	if err != nil {
		return fmt.Errorf("downloading the baseline: %w", err)
	}
	current := maps.Clone(d.Reached)
	maps.Copy(current, d.Packages)
	paths := make([]string, 0, len(current))
	for path := range current {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	// Only load packages that exist: asking the go command for a missing one
	// can make it upgrade the module to a version that has it.
	var present []string
	for _, path := range paths {
		if hasGoFiles(filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(path, d.Path)))) {
			present = append(present, path)
		}
	}
	old := map[string]*types.Package{}
	if len(present) > 0 {
		if err := s.Require(ctx, d.Path, base, dir); err != nil {
			return err
		}
		pkgs, err := project.Load(ctx, s.Dir, s.Env, false, "", []string{"-mod=mod"}, present)
		if err != nil {
			return fmt.Errorf("loading the baseline: %w", err)
		}
		for _, pkg := range pkgs {
			if pkg.Module != nil && pkg.Module.Version != base {
				return fmt.Errorf("the baseline loaded as %s instead of %s", pkg.Module.Version, base)
			}
			if pkg.Types == nil || len(pkg.GoFiles) == 0 {
				return fmt.Errorf("loading the baseline of %s failed", pkg.PkgPath)
			}
			old[pkg.PkgPath] = pkg.Types
		}
	}
	for _, path := range paths {
		o, n := old[path], current[path]
		_, reached := d.Reached[path]
		if o != nil && n == nil {
			if err := confirmRemoved(ctx, s, p.Dir, d, path); err != nil {
				return err
			}
		}
		switch {
		case o == nil && n == nil:
			// An import that neither version provides is not an API change.
		case n == nil:
			m.Changes = append(m.Changes, apichange.Change{Package: path, PackageName: o.Name(), Kind: apichange.Removed, Relation: apichange.Used})
		case o == nil && reached:
			// The type lives in a new package that the project never names.
		case o == nil:
			m.Changes = append(m.Changes, apichange.Change{Package: path, PackageName: n.Name(), Kind: apichange.Added, Relation: apichange.Used, Compatible: true})
		default:
			changes, skipped, err := apichange.Diff(o, n)
			if err != nil {
				return err
			}
			apichange.Relate(changes, p.Used, p.Held, !reached)
			m.Changes = append(m.Changes, changes...)
			m.Unresolved += skipped.Unresolved
			// A type of a package that is compared anyway is not missed.
			for _, sym := range skipped.Foreign {
				if !slices.ContainsFunc(paths, func(p string) bool {
					rest, ok := strings.CutPrefix(sym, p+".")
					return ok && !strings.Contains(rest, "/") && old[p] != nil && current[p] != nil
				}) {
					m.Foreign++
				}
			}
		}
	}
	apichange.Sort(m.Changes)
	return nil
}

// confirmRemoved checks that a package which did not load is really absent
// from the current version, and not just impossible to download or build here.
func confirmRemoved(ctx context.Context, s *gocmd.Scratch, projectDir string, d *project.Dep, path string) error {
	var dir string
	var err error
	switch {
	case d.Replace == nil:
		dir, err = s.Download(ctx, d.Path, d.Version)
	case d.Replace.Local():
		if dir = filepath.FromSlash(d.Replace.Path); !filepath.IsAbs(dir) {
			dir = filepath.Join(projectDir, dir)
		}
		_, err = os.Stat(dir)
	default:
		dir, err = s.Download(ctx, d.Replace.Path, d.Replace.Version)
	}
	if err != nil {
		return fmt.Errorf("reading the current version: %w", err)
	}
	if hasGoFiles(filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(path, d.Path)))) {
		return fmt.Errorf("package %s exists but could not be loaded", path)
	}
	return nil
}

func hasGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			return true
		}
	}
	return false
}
