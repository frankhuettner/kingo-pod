package project

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// kingo undo brings files back from the packed copy in a backup (Pack's
// tar; plan of step 4, part 4g): "Your files only", and one file.

// errStop ends eachPacked early.
var errStop = errors.New("stop")

// eachPacked calls fn for each file of the packed copy r that Snap can have
// taken, with r at its content; fn's errStop ends it.
func eachPacked(r io.Reader, fn func(h *tar.Header, r io.Reader) error) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg || !ValidName(h.Name) {
			continue
		}
		if err := fn(h, tr); errors.Is(err, errStop) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// ValidName says whether name can be a file of a project, as Snap takes
// it and a packed file holds it: in the project, not in a .git/ folder,
// whichever case it is written in (a Mac does not tell .GIT from .git).
func ValidName(name string) bool {
	if !fs.ValidPath(name) || name == "." || strings.Contains(name, `\`) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(name, "/"), func(p string) bool { return strings.EqualFold(p, ".git") })
}

// Differ are the files of the packed copy r that differ from the files in
// dir now: changed since, or gone.
func Differ(dir string, r io.Reader) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out []string
	err = eachPacked(r, func(h *tar.Header, r io.Reader) error {
		was := sha256.New()
		if _, err := io.Copy(was, r); err != nil {
			return err
		}
		if sum, _, err := fsx.HashIn(root, h.Name); err != nil || sum != hex.EncodeToString(was.Sum(nil)) {
			out = append(out, h.Name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(out)
	return out, nil
}

// Back puts the files of a packed copy into dir as they were at since;
// open gives the copy, twice. A file that is the same stays as it is. The
// files git would hold now that the copy lacks go, if they changed after
// since: they came after it (Frank, 2 Dec: "ja"). One older stays: git did
// not hold it then, as with a line of [gitignore] that went since (code
// review of 4g). Files git does not hold (.env, big files, outOfGit) stay
// as they are. Back returns the files it changed.
func Back(dir string, open func() (io.ReadCloser, error), since time.Time, outOfGit ...string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	r, err := open()
	if err != nil {
		return nil, err
	}
	had := map[string]bool{}
	err = eachPacked(r, func(h *tar.Header, _ io.Reader) error { had[h.Name] = true; return nil })
	r.Close()
	if err != nil {
		return nil, err
	}
	now, err := Files(dir, outOfGit...)
	if err != nil {
		return nil, err
	}
	var changed []string
	// first what came after: a file may stand where the copy has a folder
	for _, f := range now.Files {
		if fi, err := root.Lstat(f.Path); had[f.Path] || err != nil || !fi.ModTime().After(since) {
			continue
		}
		if err := root.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return changed, err
		}
		changed = append(changed, f.Path)
		for d := path.Dir(f.Path); d != "." && root.Remove(d) == nil; d = path.Dir(d) {
		}
	}
	if r, err = open(); err != nil {
		return changed, err
	}
	defer r.Close()
	err = eachPacked(r, func(h *tar.Header, r io.Reader) error {
		wrote, err := putBack(root, h, r)
		if wrote {
			changed = append(changed, h.Name)
		}
		return err
	})
	slices.Sort(changed)
	return slices.Compact(changed), err
}

// BackFile puts the file name of the packed copy r back into dir as it
// was, unless it is the same now; fs.ErrNotExist when the copy lacks it.
func BackFile(dir string, r io.Reader, name string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	found := false
	err = eachPacked(r, func(h *tar.Header, r io.Reader) error {
		if h.Name != name {
			return nil
		}
		found = true
		if _, err := putBack(root, h, r); err != nil {
			return err
		}
		return errStop
	})
	if err == nil && !found {
		err = fmt.Errorf("%s is not in the backup: %w", name, fs.ErrNotExist)
	}
	return err
}

// putBack writes the file h of a packed copy, which r gives, at its place
// in root, unless the file there is the same; it reports whether it wrote.
func putBack(root *os.Root, h *tar.Header, r io.Reader) (bool, error) {
	data, err := io.ReadAll(io.LimitReader(r, h.Size))
	if err != nil {
		return false, fmt.Errorf("kingo-pod cannot read %s in the backup: %w", h.Name, err)
	}
	perm := fs.FileMode(0o644)
	if h.Mode&0o111 != 0 {
		perm = 0o755
	}
	if sum, _, err := fsx.HashIn(root, h.Name); err == nil && sum == sha(data) {
		if fi, err := root.Lstat(h.Name); err == nil && fi.Mode().Perm()&0o111 != 0 == (perm&0o111 != 0) {
			return false, nil
		}
	}
	// a link the agent put on the way is no way out, but it is no folder
	// of the project either
	if _, err := fsx.RealDir(root, path.Dir(h.Name), 0o755); err != nil {
		return false, fmt.Errorf("kingo-pod could not make the folder of %s: %w", h.Name, err)
	}
	if err := fsx.WriteIn(root, h.Name, bytes.NewReader(data), perm, 0o755); err != nil {
		return false, fmt.Errorf("kingo-pod could not put back %s: %w", h.Name, err)
	}
	return true, nil
}
