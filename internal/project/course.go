package project

import (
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
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Course is what Ensure brings from a course into the project (plan of
// step 3, "Projekt mit Kurs"): its ai-briefing/ and ai-skills/ into the
// from-kingo/ folders, at each start; its course-material/ into the
// project's, whole at a new version, else only what is missing.
type Course struct {
	Name, Title, Version string
	// Dir is the course, unpacked (course.Installed). "" if it is missing
	// on this laptop: then Ensure keeps the course's lines in .gitignore
	// and AGENTS.md, and places no file.
	Dir   string
	Lines []string // the course's lines for .gitignore
	// New is a version this project has not had yet.
	New bool
	// Written is the list of what kingo wrote into the project from the
	// course, with each file's SHA-256 (places.Written): outside the
	// project, so that no agent can make kingo delete a student's file.
	Written string
}

// OutOfGit are the lines a commit keeps out of git for the course c,
// as kingo's block in .gitignore does: also when an agent took them out
// of .gitignore. None without a course.
func (c *Course) OutOfGit() []string {
	if c == nil {
		return nil
	}
	return append(slices.Clone(c.Lines), materialLine)
}

// materialLine keeps course-material/ out of git: only the folder at the
// top of the project, with the / in front. "course-material/" would keep
// out kingo-saved/<date-time>/course-material/ too, the student's saved
// changes, which must go into git.
const materialLine = "/course-material/"

// title is how AGENTS.md names the course.
func (c *Course) title() string {
	if c.Title == "" {
		return c.Name
	}
	return fmt.Sprintf("%q (%s)", c.Title, c.Name)
}

// Placed is what came from the course in one Ensure.
type Placed struct {
	Changed []string // files new, changed or gone, by their path in the project
	Saved   []string // files the student had changed, now in SavedIn
	SavedIn string   // kingo-saved/<date-time>
}

// SavedDir holds the files kingo replaced with a course's version after
// the student changed them. It is in git, so nothing is lost.
const SavedDir = "kingo-saved"

type writtenList struct {
	Course  string            `toml:"course"`
	Version string            `toml:"version"`
	Files   map[string]string `toml:"files"`
}

const writtenHeader = `# The files kingo wrote into the project from its course, with their
# SHA-256. kingo writes this list; a file that differs, the student changed.

`

// loadWritten reads the list; a missing or damaged one is empty, and then
// kingo saves each file it would replace, as if the student had changed it.
func loadWritten(file string) (map[string]string, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var w writtenList
	if toml.Unmarshal(data, &w) != nil || w.Files == nil {
		return map[string]string{}, nil
	}
	return w.Files, nil
}

// projectPath is where a file of the course goes in the project.
func projectPath(name string) (string, bool) {
	top, rest, ok := strings.Cut(name, "/")
	switch {
	case !ok:
		return "", false
	case top == "ai-briefing" || top == "ai-skills":
		return top + "/from-kingo/" + rest, true
	case top == "course-material":
		return name, true
	}
	return "", false
}

// area is the folder of the project that a course file p lies in.
func area(p string) string {
	if strings.HasPrefix(p, "course-material/") {
		return "course-material"
	}
	top, _, _ := strings.Cut(p, "/")
	return top + "/from-kingo"
}

// placeCourse writes the course's files into the project. A file that the
// student changed since kingo wrote it, or that kingo never wrote, goes to
// kingo-saved/ first. A file the new version no longer has goes only if it
// is as kingo wrote it. The list follows only when all went well, so that
// the next start finishes what this one did not.
func placeCourse(root *os.Root, c *Course, now time.Time) (out Placed, notes []string, err error) {
	had, err := loadWritten(c.Written)
	if err != nil {
		return out, nil, err
	}
	src, err := os.OpenRoot(c.Dir)
	if err != nil {
		return out, nil, err
	}
	defer src.Close()
	want := map[string]string{} // project path → course path
	err = fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if pp, ok := projectPath(p); ok && d.Type().IsRegular() {
			want[pp] = p
		}
		return nil
	})
	if err != nil {
		return out, nil, err
	}

	saved := path.Join(SavedDir, now.Format("2006-01-02-150405"))
	save := func(p string) error {
		ns, err := realDir(root, path.Join(saved, path.Dir(p)))
		notes = append(notes, ns...)
		if err != nil {
			return err
		}
		if err := root.Rename(p, path.Join(saved, p)); err != nil {
			return err
		}
		out.Saved = append(out.Saved, p)
		if fi, err := root.Lstat(path.Join(saved, p)); err == nil && fi.Mode().IsRegular() {
			root.Chmod(path.Join(saved, p), 0o644) // a copy to change
		}
		return nil
	}
	next := map[string]string{}
	real := map[string]bool{}
	for _, p := range slices.Sorted(maps.Keys(want)) {
		material := area(p) == "course-material"
		perm := fs.FileMode(0o644)
		if material {
			perm = 0o444 // it belongs to the course: copy it to change it
		}
		if d := path.Dir(p); !real[d] {
			ns, err := realDir(root, d)
			notes = append(notes, ns...)
			if err != nil {
				return out, notes, err
			}
			real[d] = true
		}
		fi, err := root.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return out, notes, err
		case fi.Mode()&fs.ModeSymlink != 0:
			if err := root.Remove(p); err != nil {
				return out, notes, err
			}
			notes = append(notes, linkNote(p))
		case !fi.Mode().IsRegular(): // a folder where the course has a file
			if err := save(p); err != nil {
				return out, notes, err
			}
		case material && !c.New: // not a new version: the student's file stays
			if sum, ok := had[p]; ok {
				next[p] = sum
			}
			continue
		default:
			cur, err := hashIn(root, p)
			if err != nil {
				return out, notes, err
			}
			sum, err := hashIn(src, want[p])
			if err != nil {
				return out, notes, err
			}
			if cur == sum {
				next[p] = sum
				if fi.Mode().Perm() != perm {
					root.Chmod(p, perm)
				}
				continue
			}
			if had[p] != cur {
				if err := save(p); err != nil {
					return out, notes, err
				}
			}
		}
		sum, err := copyIn(src, want[p], root, p, perm)
		if err != nil {
			return out, notes, err
		}
		next[p] = sum
		out.Changed = append(out.Changed, p)
	}

	// what the course no longer has: gone, if the student did not change it
	for _, p := range slices.Sorted(maps.Keys(had)) {
		if _, ok := want[p]; ok {
			continue
		}
		fi, err := root.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if cur, err := hashIn(root, p); err != nil || cur != had[p] {
			continue // changed: the student's now
		}
		if err := root.Remove(p); err != nil {
			return out, notes, err
		}
		for d, top := path.Dir(p), area(p); strings.HasPrefix(d, top+"/"); d = path.Dir(d) {
			if root.Remove(d) != nil { // not empty
				break
			}
		}
		out.Changed = append(out.Changed, p)
	}
	slices.Sort(out.Changed)

	if !maps.Equal(had, next) {
		body, err := toml.Marshal(writtenList{Course: c.Name, Version: c.Version, Files: next})
		if err != nil {
			return out, notes, err
		}
		if err := fsx.WriteFile(c.Written, append([]byte(writtenHeader), body...), 0o600, 0o700); err != nil {
			return out, notes, err
		}
	}
	if len(out.Saved) > 0 {
		out.SavedIn = saved
		notes = append(notes, savedNote(out.Saved, saved))
	}
	return out, notes, nil
}

func savedNote(files []string, dir string) string {
	list := files
	if len(list) > 5 {
		list = append(slices.Clone(list[:5]), fmt.Sprintf("and %d more", len(files)-5))
	}
	return fmt.Sprintf("These files of the course were changed: %s. kingo kept them in %s/ and put in the course's own.",
		strings.Join(list, ", "), dir)
}

// openIn opens the file name in root for reading, without waiting on a
// pipe someone put there.
func openIn(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func hashIn(root *os.Root, name string) (string, error) {
	f, err := openIn(root, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyIn copies from in src to to in dst and returns its SHA-256.
func copyIn(src *os.Root, from string, dst *os.Root, to string, perm fs.FileMode) (string, error) {
	f, err := openIn(src, from)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if err := fsx.WriteIn(dst, to, io.TeeReader(f, h), perm, 0o755); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
