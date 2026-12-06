package project

import (
	"archive/tar"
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

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Snapshot is the project's files as git holds them, read without git: the
// agent can change .git/, so a backup holds a packed copy of these, from
// which kingo undo takes them when .git/ is broken (Skizze, "Projekt-
// Ordner", Runde 34).
type Snapshot struct {
	Files   []File
	Sum     string   // the same files with the same content have the same
	LeftOut []string // files over MaxFile, as in kingo's commits
}

// File is one file of a Snapshot.
type File struct {
	Path string // in the project, with /
	Exec bool
	Size int64
	Sum  string
}

// ErrTooMany: the files have more than MaxCommit together, too many to copy
// at each start.
var ErrTooMany = errors.New("the files of the project are too big together")

// Snap reads which files of dir git would hold: as .gitignore (in every
// folder) and .git/info/exclude say, without kingo's own lines and the
// lines in outOfGit, without .git/, links and other files that are no
// regular files, and without files over MaxFile.
func Snap(dir string, outOfGit ...string) (Snapshot, error) { return snap(dir, true, outOfGit) }

// Files is Snap without the sums: only which files git would hold.
func Files(dir string, outOfGit ...string) (Snapshot, error) { return snap(dir, false, outOfGit) }

func snap(dir string, sums bool, outOfGit []string) (Snapshot, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Snapshot{}, err
	}
	defer root.Close()
	ps, err := gitignore.ReadPatterns(&rootFS{r: root, path: dir}, nil)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, err
	}
	for _, p := range slices.Concat(ignored, outOfGit) {
		ps = append(ps, gitignore.ParsePattern(p, nil))
	}
	match := gitignore.NewMatcher(ps)
	var out Snapshot
	var total int64
	h := sha256.New()
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		parts := strings.Split(name, "/")
		switch {
		case d.IsDir() && (d.Name() == ".git" || match.Match(parts, true)):
			return fs.SkipDir
		case d.IsDir() || !d.Type().IsRegular() || match.Match(parts, false):
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.Size() > MaxFile {
			out.LeftOut = append(out.LeftOut, name)
			return nil
		}
		if total += fi.Size(); total > MaxCommit {
			return fmt.Errorf("%w. They have more than %d MB", ErrTooMany, MaxCommit>>20)
		}
		out.Files = append(out.Files, File{Path: name, Exec: fi.Mode()&0o111 != 0, Size: fi.Size()})
		return nil
	})
	if err != nil {
		return Snapshot{}, err
	}
	// the sums only once the sizes passed: a folder over MaxCommit costs a
	// walk, not the reading of all its files (code review of 7o)
	for i := range out.Files {
		f := &out.Files[i]
		if sums {
			if f.Sum, f.Size, err = fsx.HashIn(root, f.Path); err != nil {
				return Snapshot{}, err
			}
		}
		fmt.Fprintf(h, "%s\x00%t\x00%d\x00%s\n", f.Path, f.Exec, f.Size, f.Sum)
	}
	if sums {
		out.Sum = hex.EncodeToString(h.Sum(nil))
	}
	return out, nil
}

// Pack writes the files of s in dir to w as a tar. A file that changed
// since Snap goes in as it is now.
func (s Snapshot) Pack(dir string, w io.Writer) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tw := tar.NewWriter(w)
	for _, file := range s.Files {
		if err := packOne(tw, root, file); err != nil {
			return err
		}
	}
	return tw.Close()
}

func packOne(tw *tar.Writer, root *os.Root, file File) error {
	f, size, err := fsx.OpenIn(root, path.Clean(file.Path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // gone since
	}
	if err != nil {
		return err
	}
	defer f.Close()
	mode, when := int64(0o644), time.Time{}
	if file.Exec {
		mode = 0o755
	}
	if fi, err := f.Stat(); err == nil {
		when = fi.ModTime()
	}
	if err := tw.WriteHeader(&tar.Header{Name: file.Path, Mode: mode, Size: size, ModTime: when, Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, size)
	return err
}
