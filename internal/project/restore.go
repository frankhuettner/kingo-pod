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
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// kingo undo brings files back from the packed copy in a backup (Pack's
// tar; plan of step 4, part 4g): "Your files only", and one file.

// packedFile is a file of a packed copy.
type packedFile struct {
	sum  string
	exec bool
}

// readPacked reads the files of the packed copy r, with their sums.
func readPacked(r io.Reader) (map[string]packedFile, error) {
	out := map[string]packedFile{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || !packedName(h.Name) {
			continue
		}
		sum := sha256.New()
		if _, err := io.Copy(sum, tr); err != nil {
			return nil, err
		}
		out[h.Name] = packedFile{hex.EncodeToString(sum.Sum(nil)), h.Mode&0o111 != 0}
	}
}

// packedName says whether name can be a file of the project that Snap
// takes: in the project, not in a .git/ folder.
func packedName(name string) bool {
	if !fs.ValidPath(name) || name == "." || strings.Contains(name, `\`) {
		return false
	}
	return !slices.Contains(strings.Split(name, "/"), ".git")
}

// Differ are the files of the packed copy r that differ from the files in
// dir now: changed since, or gone.
func Differ(dir string, r io.Reader) ([]string, error) {
	files, err := readPacked(r)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if sum, _, err := fsx.HashIn(root, name); err != nil || sum != files[name].sum {
			out = append(out, name)
		}
	}
	return out, nil
}

// Back puts the files of a packed copy into dir as they were; open gives
// the copy, as often as Back needs it. A file that is the same stays as it
// is. With only, just that file. Without, also the files git would hold
// now that the copy lacks go, because they came after it; files git does
// not hold (.env, big files, outOfGit) stay as they are. Back returns the
// files it changed.
func Back(dir string, open func() (io.ReadCloser, error), only string, outOfGit ...string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var changed []string
	if only == "" {
		r, err := open()
		if err != nil {
			return nil, err
		}
		files, err := readPacked(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		now, err := Snap(dir, outOfGit...)
		if err != nil {
			return nil, err
		}
		// first what came after: a file may stand where the copy has a folder
		for _, f := range now.Files {
			if _, ok := files[f.Path]; ok {
				continue
			}
			if err := root.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return changed, err
			}
			changed = append(changed, f.Path)
			for d := path.Dir(f.Path); d != "." && root.Remove(d) == nil; d = path.Dir(d) {
			}
		}
	}
	r, err := open()
	if err != nil {
		return changed, err
	}
	defer r.Close()
	tr := tar.NewReader(r)
	found := false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return changed, err
		}
		if h.Typeflag != tar.TypeReg || !packedName(h.Name) || only != "" && h.Name != only {
			continue
		}
		found = true
		wrote, err := putBack(root, h, tr)
		if err != nil {
			return changed, fmt.Errorf("%s: %w", h.Name, err)
		}
		if wrote {
			changed = append(changed, h.Name)
		}
	}
	if only != "" && !found {
		return nil, fmt.Errorf("%s is not in it: %w", only, fs.ErrNotExist)
	}
	slices.Sort(changed)
	return slices.Compact(changed), nil
}

// putBack writes the file h of a packed copy, which r gives, at its place
// in root, unless the file there is the same; it reports whether it wrote.
func putBack(root *os.Root, h *tar.Header, r io.Reader) (bool, error) {
	data, err := io.ReadAll(io.LimitReader(r, h.Size))
	if err != nil {
		return false, err
	}
	perm := fs.FileMode(0o644)
	if h.Mode&0o111 != 0 {
		perm = 0o755
	}
	want := sha256.Sum256(data)
	if sum, _, err := fsx.HashIn(root, h.Name); err == nil && sum == hex.EncodeToString(want[:]) {
		if fi, err := root.Lstat(h.Name); err == nil && fi.Mode().Perm()&0o111 != 0 == (perm&0o111 != 0) {
			return false, nil
		}
	}
	// a link the agent put on the way is no way out, but it is no folder
	// of the project either
	if _, err := fsx.RealDir(root, path.Dir(h.Name), 0o755); err != nil {
		return false, err
	}
	return true, fsx.WriteIn(root, h.Name, bytes.NewReader(data), perm, 0o755)
}
