// Package gocmd runs the go command for module queries. Going through the go
// command, instead of speaking the GOPROXY protocol directly, means GOPROXY
// (including file:// and direct), GOPRIVATE, GOAUTH, retractions and the
// module cache behave exactly as they do for the user's own builds.
package gocmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	gover "go/version"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
)

// Module is the part of `go list -m -json` output that gocutoff uses.
type Module struct {
	Path     string
	Version  string
	Versions []string
	Time     *time.Time
	Dir      string
	Replace  *Module
	Error    *ModuleError
}

// ModuleError is a per-module failure reported by the go command.
type ModuleError struct{ Err string }

// Env returns the environment for go commands. Workspaces are switched off so
// that no command can write a go.work.sum file.
func Env() []string { return append(os.Environ(), "GOWORK=off") }

// scratchEnv is Env without GOFLAGS entries that point at the user's module.
func scratchEnv() []string {
	var keep []string
	for _, f := range strings.Fields(os.Getenv("GOFLAGS")) {
		name, _, _ := strings.Cut(strings.TrimLeft(f, "-"), "=")
		if name == "mod" || name == "modfile" || name == "overlay" {
			continue
		}
		keep = append(keep, f)
	}
	return append(Env(), "GOFLAGS="+strings.Join(keep, " "))
}

// Run executes go in dir and returns stdout.
func Run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = env
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.Bytes(), failure(msg)
	}
	return out.Bytes(), nil
}

// failure is an error with the message of the go command. If the go command
// is too old and may not switch toolchains, it adds what to do.
func failure(msg string) error {
	if strings.Contains(msg, "requires go >= ") {
		msg += "; put a newer Go on PATH or set GOTOOLCHAIN=auto"
	}
	return errors.New(msg)
}

// DecodeModules parses the concatenated JSON objects printed by go list -m -json.
func DecodeModules(data []byte) ([]Module, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var mods []Module
	for {
		var m Module
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return mods, nil
		} else if err != nil {
			return nil, err
		}
		mods = append(mods, m)
	}
}

// Scratch is a throwaway module used to query and load other modules without
// touching the user's go.mod or go.sum.
type Scratch struct {
	Dir string
	Env []string

	need string // go directive of the required module, if any
}

// NewScratch creates a scratch module in a new temporary directory.
func NewScratch(ctx context.Context) (*Scratch, error) {
	dir, err := os.MkdirTemp("", "gocutoff-")
	if err != nil {
		return nil, err
	}
	s := &Scratch{Dir: dir, Env: scratchEnv()}
	if err := s.write(ctx, ""); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Require makes path@version, unpacked in dir, the only requirement of the
// scratch module. If that release needs a newer Go version than the go command
// has, the scratch module asks for it, so that the go command switches
// toolchains as far as GOTOOLCHAIN allows.
func (s *Scratch) Require(ctx context.Context, path, version, dir string) error {
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		if mf, err := modfile.ParseLax("go.mod", data, nil); err == nil && mf.Go != nil {
			s.need = mf.Go.Version
		}
	}
	return s.write(ctx, fmt.Sprintf("\nrequire %s %s\n", path, version))
}

func (s *Scratch) write(ctx context.Context, extra string) error {
	out, err := Run(ctx, s.Dir, s.Env, "env", "GOVERSION")
	if err != nil {
		return err
	}
	// GOVERSION may carry a suffix, as in "go1.24.7 X:nocoverageredesign".
	v, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(string(out)), "go"), " ")
	v, _, _ = strings.Cut(v, "-")
	if v == "" || v[0] < '0' || v[0] > '9' {
		v = "1.24"
	}
	if gover.Compare("go"+s.need, "go"+v) > 0 {
		v = s.need
	}
	return os.WriteFile(filepath.Join(s.Dir, "go.mod"),
		[]byte("module gocutoff.invalid/scratch\n\ngo "+v+"\n"+extra), 0o644)
}

// Close removes the scratch module.
func (s *Scratch) Close() { os.RemoveAll(s.Dir) }

// Versions lists the tagged, non-retracted versions of path, oldest first.
func (s *Scratch) Versions(ctx context.Context, path string) ([]string, error) {
	mods, err := s.list(ctx, "-versions", path)
	if err != nil {
		return nil, err
	}
	if len(mods) != 1 {
		return nil, fmt.Errorf("go list returned %d modules for %s", len(mods), path)
	}
	if mods[0].Error != nil {
		return nil, errors.New(mods[0].Error.Err)
	}
	return mods[0].Versions, nil
}

// Times returns the publication time of each version of path.
func (s *Scratch) Times(ctx context.Context, path string, versions []string) (map[string]time.Time, error) {
	args := make([]string, len(versions))
	for i, v := range versions {
		args[i] = path + "@" + v
	}
	mods, err := s.list(ctx, args...)
	if err != nil {
		return nil, err
	}
	times := map[string]time.Time{}
	for _, m := range mods {
		if m.Error != nil {
			return nil, errors.New(m.Error.Err)
		}
		if m.Time == nil {
			return nil, fmt.Errorf("%s@%s has no publication time", path, m.Version)
		}
		times[m.Version] = *m.Time
	}
	return times, nil
}

func (s *Scratch) list(ctx context.Context, args ...string) ([]Module, error) {
	out, err := Run(ctx, s.Dir, s.Env, append([]string{"list", "-m", "-e", "-json"}, args...)...)
	if err != nil {
		return nil, err
	}
	return DecodeModules(out)
}

// Download fetches path@version into the module cache and returns its directory.
func (s *Scratch) Download(ctx context.Context, path, version string) (string, error) {
	out, err := Run(ctx, s.Dir, s.Env, "mod", "download", "-json", path+"@"+version)
	var m struct{ Dir, Error string }
	if jerr := json.Unmarshal(out, &m); jerr == nil && m.Error != "" {
		return "", failure(m.Error)
	}
	if err != nil {
		return "", err
	}
	if m.Dir == "" {
		return "", fmt.Errorf("go mod download returned no directory for %s@%s", path, version)
	}
	return m.Dir, nil
}
