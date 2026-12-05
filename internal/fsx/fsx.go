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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// WriteFile writes data to a temporary file next to path, syncs it and
// renames it over path. The folder is created with dirPerm if missing; an
// existing folder keeps its permissions.
func WriteFile(path string, data []byte, perm, dirPerm os.FileMode) error {
	return Write(path, bytes.NewReader(data), perm, dirPerm)
}

// Write is WriteFile for what r gives, without holding it all in memory (a
// program of 100 MB). If reading r fails, path stays as it was.
func Write(path string, r io.Reader, perm, dirPerm os.FileMode) error {
	root, err := openDir(filepath.Dir(path), dirPerm)
	if err != nil {
		return err
	}
	defer root.Close()
	return write(root, filepath.Base(path), r, perm, true, true)
}

// WriteNew is WriteFile for a file that must not be there yet. If it is,
// WriteNew fails with fs.ErrExist and leaves it as it is, also when two
// kingo write at the same time: a teacher's signing key is never replaced
// (plan of step 3, 3a).
func WriteNew(path string, data []byte, perm, dirPerm os.FileMode) error {
	root, err := openDir(filepath.Dir(path), dirPerm)
	if err != nil {
		return err
	}
	defer root.Close()
	return write(root, filepath.Base(path), bytes.NewReader(data), perm, false, true)
}

// openDir makes dir if it is missing and opens it as a root.
func openDir(dir string, dirPerm os.FileMode) (*os.Root, error) {
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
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
	return write(root, name, r, perm, true, true)
}

// CopyIn copies the file from in src to to in dst, as WriteIn writes, and
// returns its SHA-256 (hex). It does not wait for the disk (no sync): it
// copies a course's files, which kingo has elsewhere and checks by their
// SHA-256, so a file a crash cut short it notices and copies again. A Mac
// takes about 5 ms to sync each file (efficiency review of step 3).
func CopyIn(src *os.Root, from string, dst *os.Root, to string, perm, dirPerm os.FileMode) (string, error) {
	f, _, err := OpenIn(src, from)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := dst.MkdirAll(filepath.Dir(to), dirPerm); err != nil {
		return "", err
	}
	h := sha256.New()
	if err := write(dst, to, io.TeeReader(f, h), perm, true, false); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// OpenIn opens the file name in root for reading, and its size: without
// waiting on a pipe someone put there, and only if it is a regular file.
func OpenIn(root *os.Root, name string) (*os.File, int64, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a file", name)
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

// HashIn is the SHA-256 (hex) of the file name in root, and its size.
func HashIn(root *os.Root, name string) (string, int64, error) {
	f, _, err := OpenIn(root, name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// write writes a temporary file next to name and puts it in place: renamed
// over name if replace, else linked as name, which fails if name is there.
// With sync it waits until the file is on the disk first.
func write(root *os.Root, name string, r io.Reader, perm os.FileMode, replace, sync bool) error {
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
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if sync {
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if !replace {
		return root.Link(tmp, name) // the deferred Remove drops tmp
	}
	if err := root.Rename(tmp, name); err != nil {
		return fmt.Errorf("kingo-pod cannot replace %s: %w", filepath.Join(root.Name(), name), err)
	}
	ok = true
	return nil
}

// Lock takes the lock in file, which it makes if it is missing (with its
// folder, readable by the student alone), and waits while another kingo
// holds it. unlock lets go of it.
func Lock(file string) (unlock func(), err error) {
	return lock(file, syscall.LOCK_EX)
}

// LockShared is Lock, shared with others who take it shared: it waits
// only while one holds it alone (Lock, TryLock).
func LockShared(file string) (unlock func(), err error) {
	return lock(file, syscall.LOCK_SH)
}

// TryLockShared is LockShared without the wait: ErrHeld while one holds it
// alone.
func TryLockShared(file string) (unlock func(), err error) {
	unlock, err = lock(file, syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, ErrHeld
	}
	return unlock, err
}

// ErrHeld: another kingo-pod holds the lock (TryLock).
var ErrHeld = errors.New("another kingo-pod holds the lock")

// TryLock is Lock without the wait: ErrHeld while another kingo-pod holds
// the lock, another error when it could not be taken at all (a file it
// cannot open, a file system without locks), which a caller must not take
// for a held one (code review of 6o).
func TryLock(file string) (unlock func(), err error) {
	unlock, err = lock(file, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, ErrHeld
	}
	return unlock, err
}

func lock(file string, how int) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(func() { f.Close() }) }, nil // closing lets go of it
}

// FreeName is the path of base+ext in dir, or, when that is taken,
// base-2+ext, base-3+ext and on: the first that is free.
func FreeName(dir, base, ext string) string {
	name := base + ext
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, fs.ErrNotExist) {
			return filepath.Join(dir, name)
		}
		name = fmt.Sprintf("%s-%d%s", base, i, ext)
	}
}

// LinkNote says that RealDir replaced the link name.
func LinkNote(name string) string {
	return name + " was a link. kingo-pod made it a folder again; what the link pointed to is untouched."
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
			return links, fmt.Errorf("%s is a file, but kingo-pod needs a folder there. Rename the file, then start again", filepath.Join(root.Name(), p))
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
