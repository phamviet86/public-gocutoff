package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phamviet86/public-gocutoff/internal/apichange"
	"github.com/phamviet86/public-gocutoff/internal/gocmd"
	"github.com/phamviet86/public-gocutoff/internal/scan"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// release is one module version served by the fixture proxy.
type release struct {
	path, version, date string
	files               map[string]string // go.mod is added if absent
}

const (
	libOld = `package lib

type Client struct {
	Name    string
	Retries int
}

type Handler interface{ Handle(string) }
type Unrelated struct{ A, B int }

func NewClient(name string) *Client        { return nil }
func (c *Client) Do(path string) error     { return nil }
func (c *Client) Close()                   {}
func Gone()                                {}
func Unused(a int)                         {}
`
	libNew = `package lib

type Client struct {
	Name    string
	Retries uint
}

type Option func(*Client)
type Handler interface {
	Handle(string)
	Stop()
}
type Unrelated struct{ A string }

func NewClient(name string, opts ...Option) (*Client, error) { return nil, nil }
func (c *Client) Do(path string, n int) error                { return nil }
func (c *Client) Ping()                                      {}
func Fresh()                                                 {}
func Unused(a string)                                        {}
`
)

func fixtures() []release {
	lib := func(version, date, src string, extra ...string) release {
		files := map[string]string{"lib.go": src}
		for i := 0; i < len(extra); i += 2 {
			files[extra[i]] = extra[i+1]
		}
		return release{"example.test/lib", version, date, files}
	}
	one := func(path, version, date, src string) release {
		return release{path, version, date, map[string]string{"x.go": src}}
	}
	return []release{
		lib("v1.0.0", "2024-01-01", "package lib\n"),
		lib("v1.1.0", "2024-05-01", libOld, "oldpkg/o.go", "package oldpkg\n\nfunc F() {}\n"),
		lib("v1.2.0-rc.1", "2024-05-01", libNew),
		lib("v1.2.0", "2024-05-10", libNew),
		lib("v1.3.0", "2024-09-01", libNew, "newpkg/n.go", "package newpkg\n\nfunc G() {}\n"),
		one("example.test/major", "v1.4.0", "2023-01-01", "package major\n\nfunc A() {}\n"),
		one("example.test/major/v2", "v2.0.0", "2024-09-01", "package major\n\nfunc B() {}\n"),
		one("example.test/fresh", "v0.1.0", "2024-10-01", "package fresh\n\nfunc A() {}\n"),
		one("example.test/stable", "v1.0.0", "2023-01-01", "package stable\n\nfunc A() {}\n"),
		one("example.test/broken", "v1.0.0", "2024-10-01", "package broken\n\nfunc A() {}\n"),
		one("example.test/untagged", "v0.0.0-20241001000000-abcdefabcdef", "2024-10-01", "package untagged\n\nfunc A() {}\n"),
		one("example.test/retracted", "v1.0.0", "2023-01-01", "package retracted\n\nfunc A() {}\n"),
		one("example.test/retracted", "v1.1.0", "2023-02-01", "package retracted\n\nfunc A() {}\n"),
		{"example.test/retracted", "v1.2.0", "2024-10-01", map[string]string{
			"go.mod": "module example.test/retracted\n\ngo 1.21\n\nretract v1.1.0\n",
			"x.go":   "package retracted\n\nfunc A(int) {}\n",
		}},
		one("example.test/fork", "v1.1.1", "2024-02-01", strings.Replace(libOld, "Gone", "Forked", 1)),
	}
}

// extraFixtures are additional releases for one test.
var extraFixtures []release

// writeProxy lays releases out as a file system GOPROXY. Pseudo-versions are
// not listed, and neither is example.test/broken, which makes it fail.
func writeProxy(t *testing.T, releases []release) string {
	t.Helper()
	root := t.TempDir()
	for _, r := range releases {
		dir := filepath.Join(root, filepath.FromSlash(r.path), "@v")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		put := func(name string, data []byte) {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		mod := r.files["go.mod"]
		if mod == "" {
			mod = "module " + r.path + "\n\ngo 1.21\n"
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		add := func(name, content string) {
			w, err := zw.Create(r.path + "@" + r.version + "/" + name)
			if err == nil {
				_, err = w.Write([]byte(content))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		add("go.mod", mod)
		for name, content := range r.files {
			if name != "go.mod" {
				add(name, content)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		put(r.version+".info", fmt.Appendf(nil, `{"Version":%q,"Time":"%sT00:00:00Z"}`, r.version, r.date))
		put(r.version+".mod", []byte(mod))
		put(r.version+".zip", buf.Bytes())
		if r.path == "example.test/broken" {
			continue
		}
		list, _ := os.ReadFile(filepath.Join(dir, "list"))
		if !strings.HasPrefix(r.version, "v0.0.0-") {
			list = append(list, r.version+"\n"...)
		}
		put("list", list)
	}
	return root
}

// newProject writes a module and resolves it against the fixture proxy. The
// environment points at the proxy only, so nothing can reach the network.
func newProject(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(writeProxy(t, append(fixtures(), extraFixtures...))))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GOWORK", "")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOMODCACHE", t.TempDir())
	dir := t.TempDir()
	for name, content := range files {
		write(t, filepath.Join(dir, name), content)
	}
	if _, err := gocmd.Run(context.Background(), dir, gocmd.Env(), "mod", "tidy", "-e"); err != nil {
		t.Fatalf("go mod tidy: %v", err)
	}
	return dir
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func run(t *testing.T, wantCode int, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	if code := Run(context.Background(), args, &out, &errb); code != wantCode {
		t.Fatalf("gocutoff %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), code, wantCode, &out, &errb)
	}
	return out.String(), errb.String()
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		write(t, path, got)
		return
	}
	if want := read(t, path); got != want {
		t.Errorf("%s differs (run go test ./internal/cli -update to accept)\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}

// The cutoff leaves lib v1.1.0 as the baseline: 2024-05-31 minus 30 days is
// 2024-05-01, the day it was published.
const testCutoff = "--cutoff=2024-05-31"

const mainGo = `package main

import (
	"example.test/fresh"
	"example.test/lib"
	"example.test/lib/newpkg"
	major "example.test/major/v2"
	"example.test/stable"
	"example.test/untagged"
)

type handler struct{}

func (handler) Handle(string) {}
func (handler) Stop()         {}

var _ lib.Handler = handler{}

func main() {
	c, _ := lib.NewClient("x")
	_ = c.Do("/", 1)
	newpkg.G()
	major.B()
	fresh.A()
	stable.A()
	untagged.A()
}
`

const goMod = `module example.test/app

go 1.24

require (
	example.test/fresh v0.1.0
	example.test/lib v1.3.0
	example.test/major/v2 v2.0.0
	example.test/stable v1.0.0
	example.test/untagged v0.0.0-20241001000000-abcdefabcdef
)
`

func appFiles() map[string]string { return map[string]string{"go.mod": goMod, "main.go": mainGo} }

func TestSyncAndStatus(t *testing.T) {
	dir := newProject(t, appFiles())
	mod, sum := read(t, filepath.Join(dir, "go.mod")), read(t, filepath.Join(dir, "go.sum"))
	agents := filepath.Join(dir, "AGENTS.md")
	const before, after = "# Rules  \n\nKeep this.\n", "\n\tand this, without a final newline"

	run(t, exitStale, "status", dir) // no block, no cutoff needed
	write(t, agents, before)
	run(t, exitStale, "status", testCutoff, dir)
	run(t, exitError, "sync", dir) // no cutoff known yet
	run(t, exitOK, "sync", dir, testCutoff)
	block, ok := strings.CutPrefix(read(t, agents), before+"\n")
	if !ok {
		t.Fatalf("text before the block changed:\n%s", read(t, agents))
	}
	golden(t, "block.golden", block)

	write(t, agents, read(t, agents)+after)
	first := read(t, agents)
	out, _ := run(t, exitOK, "sync", dir) // settings come from the block
	if read(t, agents) != first || !strings.Contains(out, "up to date") {
		t.Errorf("second sync was not a no-op: %s\n%s", out, read(t, agents))
	}
	run(t, exitOK, "status", dir)

	// Different settings, or an edited block, make the notes stale.
	run(t, exitStale, "status", dir, "--margin-days=0")
	write(t, agents, strings.Replace(first, "lib.Client.Do", "lib.Client.Doo", 1))
	run(t, exitStale, "status", dir)
	run(t, exitOK, "sync", dir)
	if read(t, agents) != first {
		t.Error("sync did not restore the edited block")
	}

	if read(t, filepath.Join(dir, "go.mod")) != mod || read(t, filepath.Join(dir, "go.sum")) != sum {
		t.Error("go.mod or go.sum changed")
	}
}

func TestSyncDamagedMarkers(t *testing.T) {
	dir := newProject(t, appFiles())
	path := filepath.Join(dir, "CLAUDE.md")
	const damaged = "text\n<!-- gocutoff:begin -->\nrest\n"
	write(t, path, damaged)
	for _, cmd := range []string{"sync", "status"} {
		_, stderr := run(t, exitError, cmd, testCutoff, "--file=CLAUDE.md", dir)
		if !strings.Contains(stderr, "without an end marker") {
			t.Errorf("%s: unclear error %q", cmd, stderr)
		}
	}
	if read(t, path) != damaged {
		t.Error("a file with damaged markers was changed")
	}
}

func TestSyncFollowsSymlink(t *testing.T) {
	dir := newProject(t, map[string]string{"go.mod": "module example.test/app\n\ngo 1.24\n", "main.go": "package main\n\nfunc main() {}\n"})
	write(t, filepath.Join(dir, "AGENTS.md"), "# A\n")
	link := filepath.Join(dir, "CLAUDE.md")
	if err := os.Symlink("AGENTS.md", link); err != nil {
		t.Skip(err)
	}
	run(t, exitOK, "sync", testCutoff, "--file=CLAUDE.md", dir)
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the symbolic link was replaced")
	}
	if !strings.Contains(read(t, filepath.Join(dir, "AGENTS.md")), "No relevant API changes") {
		t.Error("the link target was not updated")
	}
}

func scanJSON(t *testing.T, args ...string) map[string]scan.Module {
	t.Helper()
	out, _ := run(t, exitOK, append([]string{"scan", "--json"}, args...)...)
	var r jsonReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v in\n%s", err, out)
	}
	mods := map[string]scan.Module{}
	for _, m := range r.Modules {
		mods[m.Path] = m
	}
	return mods
}

func find(m scan.Module, symbol string) *apichange.Change {
	for i, c := range m.Changes {
		if c.Symbol == symbol {
			return &m.Changes[i]
		}
	}
	return nil
}

func TestScan(t *testing.T) {
	dir := newProject(t, appFiles())
	mods := scanJSON(t, testCutoff, dir)
	for path, want := range map[string]scan.Status{
		"example.test/fresh":    scan.NewModule,
		"example.test/lib":      scan.Compared,
		"example.test/major/v2": scan.NewMajor,
		"example.test/stable":   scan.Current,
		"example.test/untagged": scan.Skipped,
	} {
		if mods[path].Status != want {
			t.Errorf("%s: status %q (%s), want %q", path, mods[path].Status, mods[path].Reason, want)
		}
	}
	if got := mods["example.test/major/v2"].KnownMajor; got != "example.test/major@v1.4.0" {
		t.Errorf("known major = %q", got)
	}
	lib := mods["example.test/lib"]
	if lib.Baseline != "v1.1.0" {
		t.Errorf("baseline = %s, want v1.1.0", lib.Baseline)
	}
	if find(lib, "Unused") == nil || find(lib, "Unrelated.A") == nil {
		t.Error("changed types of unused symbols are not shown")
	}
	if find(lib, "Unrelated.B") != nil {
		t.Error("a removed field of an unused type is shown without --all")
	}
	if all := scanJSON(t, testCutoff, "--all", dir)["example.test/lib"]; find(all, "Unrelated.B") == nil {
		t.Error("--all hides a removed field")
	}
	text, _ := run(t, exitOK, "scan", testCutoff, dir)
	golden(t, "scan.golden", text)

	// A partial date means its first day, and the margin moves the baseline.
	if got := scanJSON(t, "--cutoff=2024-07", "--margin-days=31", dir)["example.test/lib"].Baseline; got != "v1.2.0" {
		t.Errorf("baseline for 2024-07 = %s, want v1.2.0", got)
	}
}

func TestScanCodeWrittenForTheOldAPI(t *testing.T) {
	files := appFiles()
	files["main.go"] = `package main

import (
	"example.test/lib"
	"example.test/lib/oldpkg"
)

func main() {
	c := lib.NewClient("x")
	c.Close()
	lib.Gone()
	oldpkg.F()
}
`
	files["go.mod"] = "module example.test/app\n\ngo 1.24\n\nrequire example.test/lib v1.3.0\n"
	dir := newProject(t, files)
	lib := scanJSON(t, testCutoff, dir)["example.test/lib"]
	for _, sym := range []string{"", "Gone", "NewClient"} {
		if c := find(lib, sym); c == nil || c.Relation != apichange.Used {
			t.Errorf("symbol %q: %+v, want a used change", sym, c)
		}
	}
	if c := lib.Changes[0]; c.Kind != apichange.Removed || c.Relation != apichange.Used {
		t.Errorf("first change is %+v, want a used removal", c)
	}
}

func TestFailingModule(t *testing.T) {
	files := map[string]string{
		"go.mod":  "module example.test/app\n\ngo 1.24\n\nrequire (\n\texample.test/broken v1.0.0\n\texample.test/lib v1.3.0\n)\n",
		"main.go": "package main\n\nimport (\n\t\"example.test/broken\"\n\t\"example.test/lib\"\n)\n\nfunc main() {\n\tbroken.A()\n\tlib.Fresh()\n\tlib.NewClient(\"\")\n}\n",
	}
	dir := newProject(t, files)
	mods := scanJSON(t, testCutoff, dir)
	if m := mods["example.test/broken"]; m.Status != scan.Failed || m.Reason == "" {
		t.Errorf("broken: %+v", m)
	}
	if find(mods["example.test/lib"], "NewClient") == nil {
		t.Error("the good module was not checked")
	}
	_, stderr := run(t, exitOK, "sync", testCutoff, dir)
	if !strings.Contains(stderr, "example.test/broken not checked") {
		t.Errorf("no warning in %q", stderr)
	}
	agents := filepath.Join(dir, "AGENTS.md")
	block := read(t, agents)
	if !strings.Contains(block, "Not checked because of an error: `example.test/broken`.") {
		t.Errorf("block does not name the failed module:\n%s", block)
	}
	run(t, exitOK, "status", dir) // the failure is already recorded

	// With every lookup failing, the notes must survive and status must not
	// claim that they are stale.
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	run(t, exitError, "sync", dir)
	if read(t, agents) != block {
		t.Error("sync replaced good notes after a total failure")
	}
	run(t, exitError, "status", dir)
}

func TestReplace(t *testing.T) {
	for name, target := range map[string]string{"local": "./third_party/lib", "fork": "example.test/fork v1.1.1"} {
		t.Run(name, func(t *testing.T) {
			dir := newProject(t, map[string]string{
				"go.mod":                 "module example.test/app\n\ngo 1.24\n\nrequire example.test/lib v1.1.0\n\nreplace example.test/lib => " + target + "\n",
				"main.go":                "package main\n\nimport \"example.test/lib\"\n\nfunc main() { lib.Unused(1) }\n",
				"third_party/lib/go.mod": "module example.test/lib\n\ngo 1.21\n",
				"third_party/lib/lib.go": strings.Replace(libOld, "Gone", "Forked", 1),
			})
			m := scanJSON(t, testCutoff, dir)["example.test/lib"]
			if m.Status != scan.Compared || m.Baseline != "v1.1.0" || m.Replace == "" {
				t.Fatalf("got %+v", m)
			}
			if find(m, "Gone") == nil || find(m, "Forked") == nil {
				t.Errorf("replacement was not compared: %+v", m.Changes)
			}
		})
	}
}

func TestRetractedVersionIsNoBaseline(t *testing.T) {
	dir := newProject(t, map[string]string{
		"go.mod":  "module example.test/app\n\ngo 1.24\n\nrequire example.test/retracted v1.2.0\n",
		"main.go": "package main\n\nimport \"example.test/retracted\"\n\nfunc main() { retracted.A(1) }\n",
	})
	if m := scanJSON(t, testCutoff, dir)["example.test/retracted"]; m.Baseline != "v1.0.0" || find(m, "A") == nil {
		t.Errorf("got %+v", m)
	}
}

func TestModelFlag(t *testing.T) {
	dir := newProject(t, appFiles())
	cat := filepath.Join(t.TempDir(), "api.json")
	write(t, cat, `{"p":{"models":{"m1":{"knowledge":"2024-05-31"},"m2":{"knowledge":"2024"}}},"q":{"models":{"m2":{"knowledge":"2025"}}}}`)
	t.Setenv("GOCUTOFF_MODELS_URL", cat)
	run(t, exitOK, "sync", "--model=m1", dir)
	block := read(t, filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(block, "cutoff=2024-05-31 model=m1 ") {
		t.Errorf("settings not stored:\n%s", block)
	}
	// Later runs use the stored date and do not need the catalogue.
	t.Setenv("GOCUTOFF_MODELS_URL", filepath.Join(dir, "missing.json"))
	run(t, exitOK, "status", dir)
	t.Setenv("GOCUTOFF_MODELS_URL", cat)
	if _, stderr := run(t, exitError, "scan", "--model=m2", dir); !strings.Contains(stderr, "different knowledge dates") {
		t.Errorf("ambiguity not reported: %q", stderr)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{}, {"frobnicate"}, {"scan"}, {"scan", "--nope"}, {"scan", "--cutoff=yesterday"},
		{"scan", "--cutoff=2024", "--model=x"}, {"scan", "a", "b"}, {"sync", "--max-tokens=0"},
		{"scan", "--cutoff=2024", t.TempDir()}, // no go.mod
	} {
		if _, stderr := run(t, exitError, args...); stderr == "" {
			t.Errorf("%v: no message", args)
		}
	}
	run(t, exitOK, "help")
	run(t, exitOK, "scan", "-h")
}

func TestThreshold(t *testing.T) {
	o := scan.Options{Cutoff: time.Date(2024, 5, 31, 0, 0, 0, 0, time.UTC), MarginDays: 30}
	if got := o.Threshold().Format(time.DateOnly); got != "2024-05-01" {
		t.Errorf("threshold = %s", got)
	}
}
