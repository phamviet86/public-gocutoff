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
