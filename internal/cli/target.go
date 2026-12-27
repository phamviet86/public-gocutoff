package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"

	"github.com/phamviet86/public-gocutoff/internal/notes"
)

// moduleFiles are never a valid destination for notes.
var moduleFiles = []string{"go.mod", "go.sum", "go.work", "go.work.sum"}

// resolveTarget turns --file into the real path to read and write. It refuses
// Go module files under any name, dangling links, and links that lead out of
// the project unless --allow-outside is given.
func (o *options) resolveTarget() (string, error) {
	dir, err := filepath.Abs(o.dir)
	if err != nil {
		return "", err
	}
	path := o.file
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	path = filepath.Clean(path)
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	named := filepath.Join(parent, filepath.Base(path))
	real, err := filepath.EvalSymlinks(named)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(named); lerr == nil {
			return "", fmt.Errorf("%s is a symbolic link to a file that does not exist", path)
		}
		real = named
	} else if err != nil {
		return "", err
	}

	for _, name := range moduleFiles {
		if strings.EqualFold(filepath.Base(real), name) {
			return "", fmt.Errorf("refusing to write notes into %s", real)
		}
	}
	if st, err := os.Stat(real); err == nil {
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", path)
		}
		// Hard links have no target to look at, so compare the files. A
		// go.work can be in any parent directory.
		for d := realDir; ; d = filepath.Dir(d) {
			for _, name := range moduleFiles {
				if ms, err := os.Stat(filepath.Join(d, name)); err == nil && os.SameFile(st, ms) {
					return "", fmt.Errorf("refusing to write notes into %s: it is the same file as %s", path, filepath.Join(d, name))
				}
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}

	// A path outside the project is fine if the user spelled it out, but not
	// if a link hides it.
	if !inside(realDir, real) && !o.outside && (inside(dir, path) || real != named) {
		return "", fmt.Errorf("%s leads to %s, outside the project; use --allow-outside to write there", path, real)
	}
	return real, nil
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// target is the notes file as it was at one moment.
type target struct {
	path   string
	exists bool
	data   []byte
	doc    *notes.Doc
}

func (o *options) readTarget() (*target, error) {
	path, err := o.resolveTarget()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	t := &target{path: path, exists: err == nil, data: data}
	if t.doc, err = notes.Split(data); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return t, nil
}

func (t *target) same(u *target) bool {
	return t.path == u.path && t.exists == u.exists && bytes.Equal(t.data, u.data)
}

// writeBlock puts block into the current content of the notes file. The scan
// can take a while, so the file is read again here; edits outside the block
// are kept, and a block that is no longer the one seen before is an error. It
// reports whether the file had to change.
func (o *options) writeBlock(before *target, block string) (bool, error) {
	seen, seenOK := before.doc.Block()
	for range 5 {
		now, err := o.readTarget()
		if err != nil {
			return false, err
		}
		if b, ok := now.doc.Block(); ok != seenOK || b != seen || now.path != before.path {
			return false, fmt.Errorf("the notes in %s changed while gocutoff was running; nothing was written, run it again", before.path)
		}
		out := now.doc.With(block)
		if now.exists && bytes.Equal(out, now.data) {
			return false, nil
		}
		done, err := replaceFile(now, out, o.readTarget)
		if done || err != nil {
			return done, err
		}
	}
	return false, fmt.Errorf("%s keeps changing; nothing was written", before.path)
}

// replaceFile writes data next to the target and renames it into place, if the
// target still is what was read. A new file gets its mode from the umask, and
// an existing one keeps its mode. Until then the copy of an existing file is
// private, because an interrupted run can leave it behind.
func replaceFile(t *target, data []byte, reread func() (*target, error)) (bool, error) {
	var tmp *os.File
	var err error
	perm := fs.FileMode(0o666)
	if t.exists {
		perm = 0o600
	}
	for range 100 {
		name := filepath.Join(filepath.Dir(t.path), fmt.Sprintf(".gocutoff-%08x", rand.Uint32()))
		tmp, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close() // before the removal; closing twice does no harm
	if _, err := tmp.Write(data); err != nil {
		return false, err
	}
	now, err := reread()
	if err != nil {
		return false, err
	}
	if !now.same(t) {
		return false, nil
	}
	if t.exists {
		st, err := os.Stat(t.path)
		if err != nil {
			return false, err
		}
		if err := tmp.Chmod(st.Mode().Perm()); err != nil {
			return false, err
		}
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), t.path)
}
