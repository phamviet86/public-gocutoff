//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSyncRespectsUmaskAndMode(t *testing.T) {
	dir := bareProject(t)
	path := filepath.Join(dir, "AGENTS.md")
	mode := func() os.FileMode {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	run(t, exitOK, "sync", testCutoff, dir)
	if got := mode(); got != 0o600 {
		t.Errorf("new file has mode %o, want 600", got)
	}
	if err := os.Chmod(path, 0o664); err != nil {
		t.Fatal(err)
	}
	run(t, exitOK, "sync", "--max-tokens=900", dir)
	if got := mode(); got != 0o664 {
		t.Errorf("existing file has mode %o, want 664", got)
	}
}

// An interrupted sync can leave the temporary copy behind, so it must not be
// more readable than the notes file.
func TestTemporaryCopyIsPrivate(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	write(t, path, "old\n")
	before := &target{path: path, exists: true, data: []byte("old\n")}
	seen := false
	done, err := replaceFile(before, []byte("new\n"), func() (*target, error) {
		tmp, _ := filepath.Glob(filepath.Join(dir, ".gocutoff-*"))
		for _, name := range tmp {
			st, err := os.Stat(name)
			if err != nil {
				return nil, err
			}
			if seen = true; st.Mode().Perm() != 0o600 {
				t.Errorf("temporary copy has mode %o, want 600", st.Mode().Perm())
			}
		}
		return before, nil
	})
	if !done || err != nil || !seen {
		t.Fatalf("done %v, err %v, temporary copy seen %v", done, err, seen)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o644 || read(t, path) != "new\n" {
		t.Errorf("target after the write: %v, %v", st, err)
	}
}
