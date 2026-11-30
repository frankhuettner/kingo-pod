// Package fsx writes files and folders so that a reader never sees half of
// one.
//
// kingo 1.4 learned this the hard way: nono read a half-written profile in
// 19 of 400 tries, until the profiles were written to a temporary file and
// renamed (kingo 1.4.32, cmd_claude).
package fsx

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// WriteFile writes data to a temporary file next to path, syncs it and
// renames it over path. The folder is created with dirPerm if missing; an
// existing folder keeps its permissions.
func WriteFile(path string, data []byte, perm, dirPerm os.FileMode) error {
	return Write(path, bytes.NewReader(data), perm, dirPerm)
}

// Write is WriteFile for what r gives, without holding it all in memory (a
// program of 100 MB).
func Write(path string, r io.Reader, perm, dirPerm os.FileMode) error {
	return WriteWith(path, perm, dirPerm, copyFrom(r))
}

// WriteWith is WriteFile for what fill writes. If fill fails, path stays as
// it was.
func WriteWith(path string, perm, dirPerm os.FileMode, fill func(io.Writer) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return write(root, filepath.Base(path), fill, perm, true)
}

func copyFrom(r io.Reader) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.Copy(w, r)
		return err
	}
}

// WriteNew is WriteFile for a file that must not be there yet. If it is,
// WriteNew fails with fs.ErrExist and leaves it as it is, also when two
// kingo write at the same time: a teacher's signing key is never replaced
// (plan of step 3, 3a).
func WriteNew(path string, data []byte, perm, dirPerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return write(root, filepath.Base(path), copyFrom(bytes.NewReader(data)), perm, false)
}

// WriteFileIn is WriteFile for the file name in root's folder. Nothing it
// does leaves that folder, and a link at name is replaced, not followed:
// kingo writes into projects, where an agent may have put links (plan of
// step 3, part 0).
func WriteFileIn(root *os.Root, name string, data []byte, perm, dirPerm os.FileMode) error {
	return WriteIn(root, name, bytes.NewReader(data), perm, dirPerm)
}

// WriteIn is WriteFileIn for what r gives.
func WriteIn(root *os.Root, name string, r io.Reader, perm, dirPerm os.FileMode) error {
	if err := root.MkdirAll(filepath.Dir(name), dirPerm); err != nil {
		return err
	}
	return write(root, name, copyFrom(r), perm, true)
}

// write writes a temporary file next to name and puts it in place: renamed
// over name if replace, else linked as name, which fails if name is there.
func write(root *os.Root, name string, fill func(io.Writer) error, perm os.FileMode, replace bool) error {
	tmp := filepath.Join(filepath.Dir(name), "."+filepath.Base(name)+"."+strings.ToLower(rand.Text()[:10]))
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			root.Remove(tmp)
		}
	}()
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if err := fill(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if !replace {
		return root.Link(tmp, name) // the deferred Remove drops tmp
	}
	if err := root.Rename(tmp, name); err != nil {
		return fmt.Errorf("cannot replace %s: %w", filepath.Join(root.Name(), name), err)
	}
	ok = true
	return nil
}

// RealDir makes the folder name in root, and each folder on its way, a real
// folder. A link there it removes (only the link: what it points to stays)
// and returns, by its name in root. kingo makes its folders so where an
// agent can write: else a link the agent put there leads kingo, which runs
// outside the sandbox, out of the folder (plan of step 3, part 0).
func RealDir(root *os.Root, name string, perm os.FileMode) (links []string, err error) {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(name)), "/")
	for i := range parts {
		p := filepath.Join(parts[:i+1]...)
		fi, err := root.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return links, root.MkdirAll(name, perm)
		case err != nil:
			return links, err
		case fi.Mode()&fs.ModeSymlink != 0:
			if err := root.Remove(p); err != nil {
				return links, err
			}
			if err := root.Mkdir(p, perm); err != nil {
				return links, err
			}
			links = append(links, filepath.ToSlash(p))
		case !fi.IsDir():
			return links, fmt.Errorf("%s is a file, but kingo needs a folder there. Rename the file, then start again", filepath.Join(root.Name(), p))
		}
	}
	return links, nil
}

// ReplaceDir fills a new folder next to dir and then renames it over dir,
// so that dir is either the old folder or the whole new one. Until then the
// new folder's name starts with a dot (Prune leaves it alone). One writer
// of dir at a time: a caller that may run twice at once locks (fetch.Get).
func ReplaceDir(dir string, fill func(tmp string) error) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(dir)+"-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := fill(tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil { // a half one from before
		return err
	}
	return os.Rename(tmp, dir)
}

// halfAfter is when a folder that ReplaceDir left behind counts as given up
// (kingo was stopped while it unpacked).
const halfAfter = time.Hour

// Prune removes the folders in parent other than keep, all but the newest of
// them: a session started before an update may still run from that one. A
// folder that is being filled (its name starts with a dot) stays, unless it
// was left behind more than an hour ago.
func Prune(parent, keep string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	var others []os.FileInfo
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || !e.IsDir() || e.Name() == keep {
			continue
		}
		if strings.HasPrefix(e.Name(), ".") {
			if time.Since(fi.ModTime()) > halfAfter {
				os.RemoveAll(filepath.Join(parent, e.Name()))
			}
			continue
		}
		others = append(others, fi)
	}
	slices.SortFunc(others, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for i, fi := range others {
		if i > 0 {
			os.RemoveAll(filepath.Join(parent, fi.Name()))
		}
	}
}
