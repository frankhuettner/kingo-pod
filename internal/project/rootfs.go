package project

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/go-git/go-billy/v5"
)

// rootFS is a folder for go-git, through os.Root: no path and no link leads
// out of it. go-git's own way in (go-billy 5.9, osfs.New, "ChrootOS by
// default for v5 compatibility") follows links, a .git file ("gitdir: …")
// and .git/commondir to any place. An agent can write all three in its
// project, and kingo commits outside the sandbox (plan of step 3, part 0).
type rootFS struct {
	r    *os.Root
	path string // what Root says; go-git compares two Roots in Init only
}

var _ billy.Filesystem = (*rootFS)(nil)

// rel is name as os.Root takes it: go-git gives paths from the folder, at
// times with a "/" in front; like go-billy, ".." stops at the folder.
func rel(name string) string {
	name = strings.TrimPrefix(filepath.Clean("/"+name), "/")
	if name == "" {
		return "."
	}
	return name
}

// outside makes a path that leads out of the folder one that is not there,
// as go-billy's BoundOS does: go-git then reads a .gitignore that is a link
// to elsewhere as no .gitignore, and still commits (kingo's own lines hold:
// Save). go-git asks os.IsNotExist, which unwraps only a *fs.PathError.
func outside(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) && pe.Err.Error() == "path escapes from parent" {
		return &fs.PathError{Op: pe.Op, Path: pe.Path, Err: fs.ErrNotExist}
	}
	return err
}

func (f *rootFS) Create(name string) (billy.File, error) {
	return f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (f *rootFS) Open(name string) (billy.File, error) {
	return f.OpenFile(name, os.O_RDONLY, 0)
}

func (f *rootFS) OpenFile(name string, flag int, perm os.FileMode) (billy.File, error) {
	name = rel(name)
	if flag&os.O_CREATE != 0 {
		// as go-billy's osfs: the folders on the way too
		if err := f.r.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return nil, outside(err)
		}
	}
	file, err := f.r.OpenFile(name, flag, perm)
	if err != nil {
		return nil, outside(err)
	}
	return &rootFile{File: file, name: name}, nil
}

func (f *rootFS) Stat(name string) (os.FileInfo, error) {
	fi, err := f.r.Stat(rel(name))
	return fi, outside(err)
}

func (f *rootFS) Rename(from, to string) error {
	to = rel(to)
	if err := f.r.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return outside(err)
	}
	return outside(f.r.Rename(rel(from), to))
}

func (f *rootFS) Remove(name string) error { return outside(f.r.Remove(rel(name))) }

func (f *rootFS) Join(elem ...string) string { return filepath.Join(elem...) }

// TempFile makes a new file in dir; its Name is from the folder, for Rename.
func (f *rootFS) TempFile(dir, prefix string) (billy.File, error) {
	name := filepath.Join(rel(dir), prefix+strings.ToLower(rand.Text()[:10]))
	return f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
}

func (f *rootFS) ReadDir(name string) ([]os.FileInfo, error) {
	d, err := f.r.Open(rel(name))
	if err != nil {
		return nil, outside(err)
	}
	defer d.Close()
	infos, err := d.Readdir(-1) // as lstat: a link stays a link
	slices.SortFunc(infos, func(a, b os.FileInfo) int { return strings.Compare(a.Name(), b.Name()) })
	return infos, err
}

func (f *rootFS) MkdirAll(name string, perm os.FileMode) error {
	return outside(f.r.MkdirAll(rel(name), perm))
}

func (f *rootFS) Lstat(name string) (os.FileInfo, error) {
	fi, err := f.r.Lstat(rel(name))
	return fi, outside(err)
}

func (f *rootFS) Symlink(target, link string) error {
	link = rel(link)
	if err := f.r.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return outside(err)
	}
	return outside(f.r.Symlink(target, link))
}

func (f *rootFS) Readlink(name string) (string, error) {
	target, err := f.r.Readlink(rel(name))
	return target, outside(err)
}

func (f *rootFS) Chmod(name string, mode os.FileMode) error {
	return outside(f.r.Chmod(rel(name), mode))
}

func (f *rootFS) Chroot(name string) (billy.Filesystem, error) {
	sub, err := f.r.OpenRoot(rel(name))
	if err != nil {
		return nil, outside(err)
	}
	return &rootFS{r: sub, path: filepath.Join(f.path, rel(name))}, nil
}

func (f *rootFS) Root() string { return f.path }

// rootFile is a file of rootFS: its name from the folder, and a lock, as
// go-billy's osfs has (go-git locks packed-refs while it writes them).
type rootFile struct {
	*os.File
	name string
}

func (f *rootFile) Name() string { return f.name }

func (f *rootFile) Lock() error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }

func (f *rootFile) Unlock() error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
